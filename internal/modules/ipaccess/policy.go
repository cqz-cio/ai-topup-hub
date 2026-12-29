// Package ipaccess owns the shared IP policy for gateway, application and imported order restrictions.
package ipaccess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	Global    = "global"
	OrderOnly = "order"
	Inactive  = "inactive"
)

var (
	ErrAddress   = errors.New("请输入有效的 IPv4、IPv6 或对齐的 CIDR 网段")
	ErrProtected = errors.New("该地址范围包含当前管理员、内部服务或可信代理")
	ErrInput     = errors.New("请填写封禁原因并选择有效的时长")
	ErrConflict  = errors.New("规则已存在或已变更，请刷新记录")
)

type Rule struct {
	ID      uint   `gorm:"primaryKey" json:"id"`
	Address string `gorm:"size:64;not null;index" json:"address"`
	// A released or historical rule has a NULL slot. The unique constraint serializes competing creates.
	Slot   *string `gorm:"size:64;uniqueIndex" json:"-"`
	Scope  string  `gorm:"size:12;not null;index" json:"scope"`
	Reason string  `gorm:"size:300;not null" json:"reason"`
	// PublicReason is opt-in. Reason may contain internal case notes and must never be exported.
	PublicReason string     `gorm:"size:100" json:"public_reason"`
	CreatedBy    uint       `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    *time.Time `json:"expires_at"`
	RevokedAt    *time.Time `json:"revoked_at"`
	RevokedBy    uint       `json:"revoked_by"`
	ReplacesID   *uint      `json:"replaces_id,omitempty"`
}

func (Rule) TableName() string { return "ip_access_rules" }

func Prefix(raw string) (netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if addr, err := netip.ParseAddr(raw); err == nil && addr.Zone() == "" {
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	p, err := netip.ParsePrefix(raw)
	if err != nil {
		return netip.Prefix{}, ErrAddress
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p, nil
}
func Address(p netip.Prefix) string {
	p = p.Masked()
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

type Version struct {
	ID       uint  `gorm:"primaryKey"`
	Revision int64 `gorm:"not null"`
}

func (Version) TableName() string { return "ip_access_versions" }

type Store interface {
	Active(context.Context, time.Time) ([]Rule, int64, error)
	History(context.Context, string, string, int, int) ([]Rule, int64, error)
	Create(context.Context, *Rule, uint) error
	Revoke(context.Context, uint, uint, time.Time) error
}

type Service struct {
	store     Store
	protected []netip.Prefix
	mu        sync.Mutex
	snapshot  *snapshot
}
type snapshot struct {
	revision       int64
	next           time.Time
	global, orders map[netip.Prefix]bool
	prefixes       []string
	publicReasons  map[string]string
	windows        map[string]Window
	digest         string
}

// Window uses Unix milliseconds. Only an explicitly permanent rule has a zero expiry.
type Window struct {
	StartedMS int64 `json:"started_ms"`
	ExpiresMS int64 `json:"expires_ms"`
}
type Export struct {
	Revision      int64             `json:"revision"`
	Addresses     []string          `json:"addresses"`
	PublicReasons map[string]string `json:"public_reasons,omitempty"`
	Windows       map[string]Window `json:"windows"`
	Digest        string            `json:"digest"`
}

func New(store Store, proxies []string) *Service {
	s := &Service{store: store}
	ranges := append([]string{"127.0.0.0/8", "::1", "0.0.0.0/8", "::", "169.254.0.0/16", "fe80::/10", "224.0.0.0/4", "ff00::/8"}, proxies...)
	for _, v := range ranges {
		if p, err := Prefix(v); err == nil {
			s.protected = append(s.protected, p.Masked())
		}
	}
	return s
}
func (s *Service) Create(ctx context.Context, address, reason string, hours int, actor uint, client string, replaces uint) error {
	return s.CreateWithNotice(ctx, address, reason, "", hours, actor, client, replaces)
}

func validNotice(text string) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= 100 && strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func (s *Service) CreateWithNotice(ctx context.Context, address, reason, publicReason string, hours int, actor uint, client string, replaces uint) error {
	p, err := Prefix(address)
	if err != nil || p != p.Masked() {
		return ErrAddress
	}
	self, err := netip.ParseAddr(client)
	if err != nil || actor == 0 || p.Contains(self.Unmap()) || p.Bits() == 0 {
		return ErrProtected
	}
	for _, v := range s.protected {
		if p.Overlaps(v) {
			return ErrProtected
		}
	}
	reason = strings.TrimSpace(reason)
	publicReason = strings.TrimSpace(publicReason)
	if !validNotice(publicReason) {
		return ErrInput
	}
	if reason == "" || utf8.RuneCountInString(reason) > 300 || (hours != 0 && hours != 1 && hours != 24 && hours != 168) {
		return ErrInput
	}
	now := time.Now().UTC()
	key := Address(p)
	r := Rule{Address: key, Slot: &key, Scope: Global, Reason: reason, PublicReason: publicReason, CreatedAt: now, CreatedBy: actor}
	if hours > 0 {
		end := now.Add(time.Duration(hours) * time.Hour)
		r.ExpiresAt = &end
	}
	if err = s.store.Create(ctx, &r, replaces); err != nil {
		return err
	}
	s.invalidate()
	return nil
}
func (s *Service) Revoke(ctx context.Context, id, actor uint) error {
	if actor == 0 || id == 0 {
		return ErrInput
	}
	if err := s.store.Revoke(ctx, id, actor, time.Now().UTC()); err != nil {
		return err
	}
	s.invalidate()
	return nil
}
func (s *Service) History(ctx context.Context, address, state string, page, size int) ([]Rule, int64, error) {
	return s.store.History(ctx, strings.TrimSpace(address), state, page, size)
}
func (s *Service) invalidate() {
	s.mu.Lock()
	s.snapshot = nil
	s.mu.Unlock()
}
func (s *Service) load(ctx context.Context, fresh bool) (*snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if !fresh && s.snapshot != nil && now.Before(s.snapshot.next) {
		return s.snapshot, nil
	}
	rows, revision, err := s.store.Active(ctx, now)
	if err != nil {
		return nil, err
	}
	v := &snapshot{revision: revision, next: now.Add(time.Second), global: map[netip.Prefix]bool{}, orders: map[netip.Prefix]bool{}, prefixes: []string{}}
	v.publicReasons = make(map[string]string)
	v.windows = make(map[string]Window)
	for _, r := range rows {
		p, err := Prefix(r.Address)
		if err != nil {
			return nil, err
		}
		if r.ExpiresAt != nil && r.ExpiresAt.Before(v.next) {
			v.next = *r.ExpiresAt
		}
		if r.Scope == Global {
			v.global[p.Masked()] = true
			key := Address(p)
			v.prefixes = append(v.prefixes, key)
			window := Window{StartedMS: r.CreatedAt.UnixMilli()}
			if r.ExpiresAt != nil {
				window.ExpiresMS = r.ExpiresAt.UnixMilli()
			}
			v.windows[key] = window
			if text := strings.TrimSpace(r.PublicReason); text != "" && validNotice(text) {
				v.publicReasons[key] = text
			}
		} else if r.Scope == OrderOnly {
			v.orders[p.Masked()] = true
		}
	}
	sort.Strings(v.prefixes)
	// Include stable timestamps, never the current time or private operator notes.
	var payload strings.Builder
	payload.WriteString(strconv.FormatInt(revision, 10) + "\n" + strings.Join(v.prefixes, "\n"))
	for _, address := range v.prefixes {
		if text, ok := v.publicReasons[address]; ok {
			payload.WriteString("\nnotice:" + address + "=" + text)
		}
	}
	for _, address := range v.prefixes {
		w := v.windows[address]
		payload.WriteString("\nwindow:" + address + "=" + strconv.FormatInt(w.StartedMS, 10) + "," + strconv.FormatInt(w.ExpiresMS, 10))
	}
	sum := sha256.Sum256([]byte(payload.String()))
	v.digest = hex.EncodeToString(sum[:])
	s.snapshot = v
	return v, nil
}
func (s *Service) Export(ctx context.Context) (Export, error) {
	v, err := s.load(ctx, true)
	if err != nil {
		return Export{}, err
	}
	return Export{Revision: v.revision, Addresses: v.prefixes, PublicReasons: v.publicReasons, Windows: v.windows, Digest: v.digest}, nil
}
func (s *Service) Blocked(ctx context.Context, client string, includeOrders bool) (bool, error) {
	v, err := s.load(ctx, false)
	if err != nil {
		return false, err
	}
	if len(v.global) == 0 && (!includeOrders || len(v.orders) == 0) {
		return false, nil
	}
	a, err := netip.ParseAddr(strings.TrimSpace(client))
	if err != nil {
		return false, ErrAddress
	}
	a = a.Unmap()
	// Bounded by address width, independent of how many networks an operator has added.
	for bits := a.BitLen(); bits >= 0; bits-- {
		p := netip.PrefixFrom(a, bits).Masked()
		if v.global[p] || (includeOrders && v.orders[p]) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) OrderBlocked(client string) (bool, error) {
	return s.Blocked(context.Background(), client, true)
}
