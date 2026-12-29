package xchannel

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var postName = regexp.MustCompile(`^p(0[1-9]|[1-9][0-9])$`)
var idFormat = regexp.MustCompile(`^[a-zA-Z0-9_-]{22}$`)

func placement(v string) string {
	if v == "bio" || v == "pinned" || postName.MatchString(v) {
		return v
	}
	return "unmarked"
}
func randomID() string {
	var b [16]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (s *Service) encode(p claim) string {
	a := strings.Join([]string{p.visitor, p.flow, p.placement, strconv.FormatInt(p.issued, 10)}, ".")
	return a + "." + s.tag("entry", a)
}
func (s *Service) decode(raw string, now int64) (claim, bool) {
	if len(raw) > 128 {
		return claim{}, false
	}
	v := strings.Split(raw, ".")
	if len(v) != 5 || !idFormat.MatchString(v[0]) || !idFormat.MatchString(v[1]) || placement(v[2]) != v[2] || !hmac.Equal([]byte(v[4]), []byte(s.tag("entry", strings.Join(v[:4], ".")))) {
		return claim{}, false
	}
	t, err := strconv.ParseInt(v[3], 10, 64)
	if err != nil || t <= now-int64(Lifetime/time.Second) || t > now {
		return claim{}, false
	}
	return claim{v[0], v[1], v[2], t}, true
}

// Issue rotates the flow on each verified invite and preserves an anonymous
// browser identity only within the active half-hour.
func (s *Service) Issue(old string, values []string) string {
	t := s.now().Unix()
	visitor := randomID()
	if p, ok := s.decode(old, t); ok {
		visitor = p.visitor
	}
	tag := "unmarked"
	if len(values) == 1 {
		tag = placement(values[0])
	}
	return s.encode(claim{visitor, randomID(), tag, t})
}
func (s *Service) Arrive(ctx context.Context, raw string) (bool, error) {
	now := s.now().Unix()
	p, ok := s.decode(raw, now)
	if !ok {
		return false, nil
	}
	return s.arrive(ctx, p, now)
}
func (s *Service) Register(ctx context.Context, raw string, uid uint) error {
	now := s.now().Unix()
	p, ok := s.decode(raw, now)
	if !ok {
		return nil
	}
	return s.signup(ctx, p, uid, now)
}
func (s *Service) View(ctx context.Context, uid uint) error {
	return s.viewed(ctx, uid, s.now().Unix())
}

var ErrPeriod = errors.New("invalid report range")

func (s *Service) Summary(ctx context.Context, from, to string) (*report, error) {
	now := s.now()
	lo, hi, ok := period(from, to, now)
	if !ok {
		return nil, ErrPeriod
	}
	return s.summary(ctx, lo, hi, now.Unix())
}
