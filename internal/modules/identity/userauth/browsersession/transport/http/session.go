package browsersession

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dujiao-next/internal/cache"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

const CookieName = "__Host-cardnet-session"
const marker = "Storefront"
const contextKey = "storefront_browser_sessions"

type Repository interface {
	Replace(context.Context, string, *userdomain.BrowserSession) error
	Lookup(context.Context, string) (uint, string, error)
	Revoke(context.Context, string) error
	RevokeAll(context.Context, uint) error
	CanBindFirstEmail(context.Context, uint, string) (bool, error)
}
type Store struct {
	repository Repository
	origins    []string
}

func New(repository Repository, origins []string) *Store { return &Store{repository, origins} }
func Attach(store *Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		if store != nil {
			c.Set(contextKey, store)
		}
		c.Next()
	}
}
func from(c *gin.Context) *Store    { x, _ := c.Get(contextKey); s, _ := x.(*Store); return s }
func fingerprint(raw string) string { h := sha256.Sum256([]byte(raw)); return hex.EncodeToString(h[:]) }
func csrf(raw string) string {
	sum := sha256.Sum256([]byte("customer-csrf-v1\x00" + raw))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func (s *Store) allowedOrigin(c *gin.Context) bool {
	origin := c.GetHeader("Origin")
	if origin == "" {
		return c.GetHeader("Sec-Fetch-Site") != "cross-site"
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	if strings.EqualFold(u.Host, c.Request.Host) && (u.Scheme == "https" || u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") {
		return true
	}
	for _, allowed := range s.origins {
		if allowed == origin {
			return true
		}
	}
	return false
}
func cookie(c *gin.Context, value string, expiry time.Time, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: CookieName, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, Expires: expiry, MaxAge: maxAge})
}
func ClearCookie(c *gin.Context)    { cookie(c, "", time.Unix(1, 0), -1) }
func HasCookie(c *gin.Context) bool { _, err := c.Cookie(CookieName); return err == nil }
func failure(c *gin.Context) {
	response.ErrorWithHTTPStatus(c, 503, 503, "客户登录服务暂不可用")
	c.Abort()
}

// Issue preserves bearer responses for non-browser API clients. Browsers only
// receive a CSRF value in JSON. Neither it nor the database digest authenticates.
func Issue(c *gin.Context, user *userdomain.User, token string, expires time.Time, proof string) (string, string, bool) {
	return issue(c, user, token, expires, true, proof)
}

// Rotate preserves recovery codes if session reissuance after enabling 2FA fails.
func Rotate(c *gin.Context, user *userdomain.User, token string, expires time.Time) (string, string, bool) {
	return issue(c, user, token, expires, false, "")
}
func issue(c *gin.Context, user *userdomain.User, token string, expires time.Time, report bool, proof string) (string, string, bool) {
	fail := func() (string, string, bool) {
		if report {
			failure(c)
		}
		return "", "", false
	}
	browser := c.GetHeader("X-Requested-With") == marker || HasCookie(c) || c.GetHeader("Origin") != "" || c.GetHeader("Sec-Fetch-Mode") != ""
	c.Header("Cache-Control", "private, no-store")
	if !browser {
		return token, "", true
	}
	s := from(c)
	if s == nil || s.repository == nil || user == nil {
		return fail()
	}
	if c.GetHeader("X-Requested-With") != marker || !s.allowedOrigin(c) {
		if report {
			response.Forbidden(c, "请从当前商城重新登录")
			c.Abort()
		}
		return "", "", false
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return fail()
	}
	raw := base64.RawURLEncoding.EncodeToString(secret[:])
	previous, _ := c.Cookie(CookieName)
	now := time.Now()
	if !expires.After(now) {
		return fail()
	}
	err := s.repository.Replace(c.Request.Context(), fingerprint(previous), &userdomain.BrowserSession{ID: fingerprint(raw), UserID: user.ID, TokenVersion: user.TokenVersion, ExpiresAt: expires, LoginProof: proof, CreatedAt: now})
	if err != nil {
		return fail()
	}
	cookie(c, raw, expires, int(time.Until(expires).Seconds())+1)
	return "", csrf(raw), true
}

func bind(c *gin.Context, uid uint, id string) {
	ctx := walletcontract.WithSpendActor(c.Request.Context(), walletcontract.SpendActor{UserID: uid, Session: id})
	c.Request = c.Request.WithContext(ctx)
}
func BindBearer(c *gin.Context, uid uint, raw string) { bind(c, uid, fingerprint("bearer\x00"+raw)) }

// Authenticate checks the authoritative account version together with the session.
func Authenticate(c *gin.Context) bool { return authenticate(c, false) }
func Optional(c *gin.Context) bool     { return authenticate(c, true) }
func authenticate(c *gin.Context, optional bool) bool {
	raw, err := c.Cookie(CookieName)
	if err != nil {
		return false
	}
	s := from(c)
	if s == nil || s.repository == nil {
		failure(c)
		return true
	}
	key := fingerprint(raw)
	uid, email, err := s.repository.Lookup(c.Request.Context(), key)
	if err != nil {
		failure(c)
		return true
	}
	if uid == 0 {
		if optional && c.Request.Method == http.MethodGet {
			c.Next()
			return true
		}
		response.Unauthorized(c, "登录已过期，请重新登录")
		c.Abort()
		return true
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions {
		if !s.allowedOrigin(c) || subtle.ConstantTimeCompare([]byte(c.GetHeader("X-CSRF-Token")), []byte(csrf(raw))) != 1 {
			response.Forbidden(c, "请刷新页面后重试")
			c.Abort()
			return true
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.Set("user_id", uid)
	c.Set("user_email", email)
	bind(c, uid, key)
	c.Next()
	return true
}

func Logout(c *gin.Context) {
	s := from(c)
	if s == nil || s.repository == nil {
		failure(c)
		return
	}
	raw, err := c.Cookie(CookieName)
	if err != nil {
		response.ErrorWithData(c, response.CodeBadRequest, "API 登录可使用退出所有设备", nil)
		return
	}
	if err := s.repository.Revoke(c.Request.Context(), fingerprint(raw)); err != nil {
		failure(c)
		return
	}
	ClearCookie(c)
	response.Success(c, gin.H{})
}
func LogoutAll(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	s := from(c)
	if s == nil || s.repository == nil {
		failure(c)
		return
	}
	err := s.repository.RevokeAll(c.Request.Context(), uid)
	if err != nil {
		failure(c)
		return
	}
	_ = cache.DelUserAuthState(c.Request.Context(), uid)
	ClearCookie(c)
	response.Success(c, gin.H{})
}

// A funded Telegram-only account must prove its existing identity before
// making a new email address its wallet approval factor.
func ProtectFirstEmail() gin.HandlerFunc {
	return func(c *gin.Context) {
		uid, ok := ginutil.GetUserID(c)
		if !ok {
			return
		}
		s := from(c)
		if s == nil || s.repository == nil {
			failure(c)
			return
		}
		actor := walletcontract.SpendActorFrom(c.Request.Context())
		allowed, err := s.repository.CanBindFirstEmail(c.Request.Context(), uid, actor.Session)
		if err != nil {
			failure(c)
			return
		}
		if !allowed {
			response.Forbidden(c, "请使用原绑定的 Telegram 账号在商城重新登录，再绑定邮箱")
			c.Abort()
			return
		}
		c.Next()
	}
}
