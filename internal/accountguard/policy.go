// Package accountguard applies the same account rules on every sign-in source.
package accountguard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dujiao-next/internal/platform/ratelimit"
	"gorm.io/gorm"
)

type Policy struct {
	Owners       []uint   `json:"owners"`
	Operators    []string `json:"operators"`
	RequireAdmin bool     `json:"require_admin"`
}
type Sender interface {
	SendCustomEmail(string, string, string) error
}
type Verifier interface {
	VerifyChallengeCode(uint, string) error
	VerifyChallengeRecoveryCode(uint, string) error
}
type Guard struct {
	Policy
	DB     *gorm.DB
	Mail   Sender
	TOTP   Verifier
	Quota  ratelimit.Reserver
	Prefix string
	queue  chan notice
}
type notice struct{ recipient, subject, body string }

var active atomic.Pointer[Guard]

func Current() *Guard     { return active.Load() }
func AdminRequired() bool { g := Current(); return g != nil && g.RequireAdmin }
func (g *Guard) Owner(id uint) bool {
	if g != nil && id > 0 {
		for _, v := range g.Owners {
			if v == id {
				return true
			}
		}
	}
	return false
}
func LoadPolicy(exe string) (Policy, error) {
	var p Policy
	dir := filepath.Dir(exe)
	path := strings.TrimSpace(os.Getenv("ACCOUNT_PROTECTION_POLICY"))
	if path == "" && filepath.Base(filepath.Dir(dir)) != "releases" {
		return p, nil
	}
	if !filepath.IsAbs(path) {
		return p, errors.New("absolute account protection policy path required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if !p.RequireAdmin || len(p.Owners) != 2 || p.Owners[0] == 0 || p.Owners[1] == 0 || p.Owners[0] == p.Owners[1] || len(p.Operators) == 0 {
		return p, errors.New("incomplete identity protection policy")
	}
	for _, addr := range p.Operators {
		v, e := mail.ParseAddress(addr)
		if e != nil || v.Address != addr {
			return p, errors.New("invalid security alert destination")
		}
	}
	return p, nil
}
func Install(db *gorm.DB, mail Sender, otp Verifier, q ratelimit.Reserver, prefix string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p, err := LoadPolicy(exe)
	if err != nil {
		return err
	}
	g := &Guard{Policy: p, DB: db, Mail: mail, TOTP: otp, Quota: q, Prefix: prefix, queue: make(chan notice, 48)}
	if db == nil || otp == nil || q == nil {
		return errors.New("incomplete identity dependencies")
	}
	if p.RequireAdmin {
		log.Printf("account_protection_ready mandatory_admin=true owner_count=%d", len(p.Owners))
	}
	if g.Mail != nil {
		go g.sendNotices()
	}
	active.Store(g)
	return nil
}

type Risk struct{ Ten, Thirty, Hour, Sources int }

func (r Risk) Image() bool      { return r.Ten >= 5 || r.Thirty >= 10 || r.High() }
func (r Risk) Delay() bool      { return r.Thirty >= 10 || r.High() }
func (r Risk) High() bool       { return r.Hour >= 20 || r.Sources >= 8 }
func Normalize(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
func (g *Guard) Measure(account string, admin bool) (Risk, error) {
	var r Risk
	if g == nil {
		return r, nil
	}
	table, field := "user_login_logs", "email"
	if admin {
		table, field = "admin_login_logs", "username"
	}
	now := time.Now()
	// Bound the work for a heavily targeted address. Only failed authentication
	// events count. Do not let blocked volume indefinitely renew a lock.
	var rows []struct {
		CreatedAt time.Time
		ClientIP  string
	}
	err := g.DB.Table(table).Select("created_at,client_ip").Where("LOWER(TRIM("+field+"))=? AND status=? AND created_at>=? AND fail_reason IN ?", Normalize(account), "failed", now.Add(-61*time.Minute), []string{"invalid_credentials", "invalid_totp_code", "invalid_recovery_code", "invalid_2fa_code", "invalid_password"}).Order("id DESC").Limit(150).Find(&rows).Error
	if err != nil {
		return r, err
	}
	seen := map[string]bool{}
	for _, e := range rows {
		age := now.Sub(e.CreatedAt)
		if age < 0 || age > time.Hour {
			continue
		}
		r.Hour++
		if age <= 30*time.Minute {
			r.Thirty++
		}
		if age <= 10*time.Minute {
			r.Ten++
			if e.ClientIP != "" {
				seen[e.ClientIP] = true
			}
		}
	}
	r.Sources = len(seen)
	return r, nil
}
func (g *Guard) IsAgent(id uint) (bool, error) {
	if g == nil || id == 0 {
		return false, nil
	}
	var n int64
	err := g.DB.Table("user_product_prices").Where("user_id=? and product_id in (30,125) and price_amount<120", id).Count(&n).Error
	return n > 0, err
}

var (
	ErrUnderReview = errors.New("当前账号异常登录尝试过多，请一小时后重试，或联系站方人工核实")
	ErrPaused      = errors.New("该账号暂不支持邮箱自助找回，请通过已验证的联系方式联系站方人工核实")
	ErrSlow        = errors.New("操作频繁，请稍后再试")
	ErrConfirm     = errors.New("请在邮箱验证码后加空格，再输入验证器动态码或一次性恢复码")
	ErrSecond      = errors.New("二次验证未通过，请重新确认")
	ErrBind        = errors.New("该账号需由站点管理人员在可信设备上完成首次验证器绑定")
	ErrUnavailable = errors.New("账号安全校验暂不可用，请稍后再试")
)

func Public(err error) bool {
	return errors.Is(err, ErrUnderReview) || errors.Is(err, ErrPaused) || errors.Is(err, ErrSlow) || errors.Is(err, ErrConfirm) || errors.Is(err, ErrSecond) || errors.Is(err, ErrBind) || errors.Is(err, ErrUnavailable)
}
func (g *Guard) Reserve(ctx context.Context, kind, subject string, max int, window time.Duration) error {
	if g == nil {
		return nil
	}
	k := fmt.Sprintf("%s:ag:v1:%s:%x", g.Prefix, kind, sha256.Sum256([]byte(Normalize(subject))))
	retry, err := g.Quota.Reserve(ctx, []ratelimit.Limit{{Key: k, Max: max, Window: window}})
	if err != nil {
		return ErrUnavailable
	}
	if retry > 0 {
		return ErrSlow
	}
	return nil
}
func (g *Guard) AllowReset(id uint, email string, enabled bool) error {
	if g == nil {
		return nil
	}
	if g.Owner(id) {
		return ErrPaused
	}
	r, err := g.Measure(email, false)
	if err != nil {
		return ErrUnavailable
	}
	if !enabled {
		agent, e := g.IsAgent(id)
		if e != nil {
			return ErrUnavailable
		}
		if agent || r.High() {
			return ErrPaused
		}
	}
	return nil
}
func (g *Guard) VerifyExtra(id uint, proof string) error {
	if g == nil {
		return ErrUnavailable
	}
	proof = strings.TrimSpace(proof)
	if proof == "" {
		return ErrConfirm
	}
	subject := fmt.Sprint(id)
	if e := g.Reserve(context.Background(), "factor", subject, 5, 10*time.Minute); e != nil {
		return e
	}
	if len(proof) > 80 {
		return ErrSecond
	}
	if len(proof) == 6 {
		if g.TOTP.VerifyChallengeCode(id, proof) != nil {
			return ErrSecond
		}
		if g.Reserve(context.Background(), "otp-once", subject+"-"+proof, 1, 95*time.Second) != nil {
			return ErrSecond
		}
	} else if g.TOTP.VerifyChallengeRecoveryCode(id, proof) != nil {
		return ErrSecond
	}
	return nil
}
func SplitProof(mailCode, extra string) (string, string) {
	pair := strings.Fields(mailCode)
	if extra == "" && len(pair) == 2 {
		return pair[0], pair[1]
	}
	return strings.TrimSpace(mailCode), strings.TrimSpace(extra)
}
func (g *Guard) sendNotices() {
	for n := range g.queue {
		if e := g.Mail.SendCustomEmail(n.recipient, n.subject, n.body); e != nil {
			log.Print("account_security_mail_failed")
		}
	}
}
func (g *Guard) deliver(to, subject, body string) {
	if to == "" || g == nil || g.Mail == nil || g.queue == nil {
		return
	}
	if err := g.Reserve(context.Background(), "mail-cap", "global", 30, 24*time.Hour); err != nil {
		log.Print("account_security_mail_limit")
		return
	}
	select {
	case g.queue <- notice{to, subject, body}:
	default:
		log.Print("account_security_mail_queue_full")
	}
}
func (g *Guard) Alert(account string, admin bool, r Risk) {
	if g == nil || (!r.Delay() && r.Sources < 5) {
		return
	}
	role := "member"
	if admin {
		role = "admin"
		var n int64
		if e := g.DB.Table("admins").Where("LOWER(username)=? AND deleted_at IS NULL", Normalize(account)).Count(&n).Error; e != nil || n != 1 {
			return
		}
	}
	if g.Reserve(context.Background(), "notice-"+role, account, 1, 6*time.Hour) != nil {
		return
	}
	var id uint
	var recipient string
	if !admin {
		var rec struct {
			ID    uint
			Email string
		}
		if e := g.DB.Table("users").Select("id,email").Where("LOWER(email)=? AND email_verified_at IS NOT NULL AND status='active' AND deleted_at IS NULL", Normalize(account)).Limit(1).Scan(&rec).Error; e != nil || rec.ID == 0 {
			return
		}
		id = rec.ID
		recipient = rec.Email
	}
	log.Printf("account_guard_alert role=%s member=%d failures=%d sources=%d", role, id, r.Hour, r.Sources)
	g.deliver(recipient, "π星卡社 · 异常登录提醒", "你的账号出现多次登录失败。若非本人操作，请从官网进入安全设置检查登录记录、启用验证器，并检查邮箱安全。请勿向任何人提供验证码。")
	for _, op := range g.Operators {
		if strings.EqualFold(op, recipient) {
			continue
		}
		g.deliver(op, "π星卡社 · 账号安全告警", fmt.Sprintf("检测到异常登录。类型 %s，会员编号 %d，近一小时失败 %d 次，近十分钟来源 %d 个。请核查登录审计。", role, id, r.Hour, r.Sources))
	}
}
func (g *Guard) Changed(email string) {
	if g != nil {
		g.deliver(email, "π星卡社 · 密码已更改", "你的会员密码已更改，旧登录会话已失效。若非本人操作，请立即联系站方并保护邮箱。请勿向任何人提供验证码。")
	}
}
