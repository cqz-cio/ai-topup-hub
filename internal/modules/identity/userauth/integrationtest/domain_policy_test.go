package integrationtest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	captchahttp "github.com/dujiao-next/internal/modules/captcha/transport/http"
	authhttp "github.com/dujiao-next/internal/modules/identity/userauth/transport/http"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"

	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	emailverificationdomain "github.com/dujiao-next/internal/modules/identity/emailverification/domain"
	emailverificationstore "github.com/dujiao-next/internal/modules/identity/emailverification/infrastructure/gormstore"
	externalidentitydomain "github.com/dujiao-next/internal/modules/identity/externalidentity/domain"
	externalidentitystore "github.com/dujiao-next/internal/modules/identity/externalidentity/infrastructure/gormstore"
	userauthapp "github.com/dujiao-next/internal/modules/identity/userauth/application"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/shared/mailbrand"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type verificationEmailSenderStub struct{}

func (verificationEmailSenderStub) SendVerifyCode(_, _, _, _ string, _ mailbrand.Brand) error {
	return nil
}

type capturingVerificationEmailSender struct {
	brand mailbrand.Brand
}

func (s *capturingVerificationEmailSender) SendVerifyCode(_, _, _, _ string, brand mailbrand.Brand) error {
	s.brand = brand
	return nil
}

type verificationEmailBrandResolverStub struct {
	brand       mailbrand.Brand
	resellerID  uint
	resolverRun bool
}

func (s *verificationEmailBrandResolverStub) ResolveEmailBrand(ctx context.Context, _ mailbrand.Scope) (mailbrand.Brand, error) {
	s.resolverRun = true
	tenant, ok := resellercontract.TenantFromContext(ctx)
	if ok && tenant.ResellerID != nil {
		s.resellerID = *tenant.ResellerID
	}
	return s.brand, nil
}

func newRegistrationDomainPolicyAuthService(t *testing.T) (*userauthapp.Service, *settingsapp.Service, *gorm.DB) {
	return newRegistrationDomainPolicyAuthServiceWithSender(t, verificationEmailSenderStub{})
}

func newRegistrationDomainPolicyAuthServiceWithSender(t *testing.T, sender userauthapp.VerificationEmailSender) (*userauthapp.Service, *settingsapp.Service, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:user_auth_domain_policy_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.AutoMigrate(&userdomain.User{}, &externalidentitydomain.Identity{}, &emailverificationdomain.Code{}, &settingsstore.SettingRecord{}); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}
	cfg := &config.Config{
		App:     config.AppConfig{SecretKey: "test-app-secret-domain-policy"},
		UserJWT: config.JWTConfig{SecretKey: "user-jwt-domain-policy-secret", ExpireHours: 24},
		Email:   config.EmailConfig{Enabled: false},
	}
	settingSvc := settingsapp.NewService(settingsstore.New(db))
	return userauthapp.NewService(
		cfg,
		userstore.New(db),
		externalidentitystore.New(db),
		emailverificationstore.New(db),
		settingSvc,
		sender,
		nil,
	), settingSvc, db
}

func TestRegisterRejectsEmailDomainNotAllowed(t *testing.T) {
	svc, settings, _ := newRegistrationDomainPolicyAuthService(t)
	if _, err := settings.Update(constants.SettingKeyRegistrationConfig, map[string]interface{}{
		constants.SettingFieldEmailDomainAllowlistEnabled: true,
		constants.SettingFieldAllowedEmailDomains:         []interface{}{"qq.com"},
	}); err != nil {
		t.Fatalf("update registration config failed: %v", err)
	}

	user, token, _, err := svc.Register("buyer@example.com", "secret123", "", true, false)
	if !errors.Is(err, settingsapp.ErrEmailDomainNotAllowed) {
		t.Fatalf("expected ErrEmailDomainNotAllowed, got user=%+v token=%q err=%v", user, token, err)
	}
}

func TestRegisterAllowsExactEmailDomain(t *testing.T) {
	svc, settings, _ := newRegistrationDomainPolicyAuthService(t)
	if _, err := settings.Update(constants.SettingKeyRegistrationConfig, map[string]interface{}{
		constants.SettingFieldEmailDomainAllowlistEnabled: true,
		constants.SettingFieldAllowedEmailDomains:         []interface{}{"qq.com"},
	}); err != nil {
		t.Fatalf("update registration config failed: %v", err)
	}

	user, token, _, err := svc.Register("buyer@qq.com", "secret123", "", true, false)
	if err != nil {
		t.Fatalf("register should allow qq.com: %v", err)
	}
	if user == nil || user.Email != "buyer@qq.com" || token == "" {
		t.Fatalf("unexpected register result user=%+v token=%q", user, token)
	}
}

func TestSendVerifyCodeRejectsEmailDomainBeforeEmailSend(t *testing.T) {
	svc, settings, _ := newRegistrationDomainPolicyAuthService(t)
	if _, err := settings.Update(constants.SettingKeyRegistrationConfig, map[string]interface{}{
		constants.SettingFieldEmailDomainAllowlistEnabled: true,
		constants.SettingFieldAllowedEmailDomains:         []interface{}{"qq.com"},
	}); err != nil {
		t.Fatalf("update registration config failed: %v", err)
	}

	err := svc.SendVerifyCode(context.Background(), "buyer@example.com", constants.VerifyPurposeRegister, constants.LocaleZhCN)
	if !errors.Is(err, settingsapp.ErrEmailDomainNotAllowed) {
		t.Fatalf("expected ErrEmailDomainNotAllowed, got %v", err)
	}
}

func TestSendVerifyCodePropagatesRequestTenantBrandToSender(t *testing.T) {
	sender := &capturingVerificationEmailSender{}
	svc, _, _ := newRegistrationDomainPolicyAuthServiceWithSender(t, sender)
	resolver := &verificationEmailBrandResolverStub{brand: mailbrand.Brand{
		SiteName: "White Label Store",
		SiteURL:  "https://shop.example.test",
		FromName: "White Label Store",
	}}
	svc.SetEmailBrandResolver(resolver)
	tenant := resellercontract.ResellerTenantContext("shop.example.test", 31, 310, "shop.example.test")
	ctx := resellercontract.WithTenantContext(context.Background(), tenant)

	if err := svc.SendVerifyCode(ctx, "brand-buyer@example.com", constants.VerifyPurposeRegister, constants.LocaleZhCN); err != nil {
		t.Fatalf("send verify code failed: %v", err)
	}
	if !resolver.resolverRun || resolver.resellerID != 31 {
		t.Fatalf("request tenant did not reach brand resolver: %+v", resolver)
	}
	if sender.brand.SiteName != "White Label Store" || sender.brand.SiteURL != "https://shop.example.test" || sender.brand.FromName != "White Label Store" {
		t.Fatalf("resolved brand did not reach sender: %+v", sender.brand)
	}
}

type xChallenge struct {
	reject bool
	scene  string
}

func (v *xChallenge) Verify(scene string, _ captchahttp.CaptchaPayloadRequest, _ string) error {
	v.scene = scene
	if v.reject {
		return errors.New("challenge required")
	}
	return nil
}

func TestXRegistrationIsBoundToTheSameVerifiedChallenge(t *testing.T) {
	svc, settings, db := newRegistrationDomainPolicyAuthService(t)
	if _, err := settings.Update(constants.SettingKeyRegistrationConfig, map[string]interface{}{
		constants.SettingFieldEmailDomainAllowlistEnabled: true,
		constants.SettingFieldAllowedEmailDomains:         []interface{}{"example.org"},
	}); err != nil {
		t.Fatal(err)
	}
	invite := "testOnly_01-abcdefghijklmnopqrstuvwxyz"[:32]
	t.Setenv("QZWEB_X_INVITE_SHA256", fmt.Sprintf("%x", sha256.Sum256([]byte(invite))))
	challenge := &xChallenge{reject: true}
	r := gin.New()
	authhttp.RegisterXEntryRoutes(r)
	landing := httptest.NewRecorder()
	r.ServeHTTP(landing, httptest.NewRequest(http.MethodGet, "/join/"+invite, nil))
	if len(landing.Result().Cookies()) != 1 {
		t.Fatal("missing link proof")
	}
	proof := landing.Result().Cookies()[0]
	authhttp.RegisterUserVerifyAuthRoutes(r, authhttp.NewUserVerifyHandler(settings, challenge, svc))
	send := func(path, email string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"purpose":"register","email":"`+email+`"}`))
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(path, "/x/") {
			req.AddCookie(proof)
		}
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	path := "/x/send-verify-code"
	const address = "x-buyer@example.org"
	send(path, address)
	if challenge.scene != constants.CaptchaSceneRegisterSendCode {
		t.Fatal("skipped existing captcha scene")
	}
	challenge.reject = false
	send(path, "temp@example.com")
	var count int64
	if err := db.Model(&emailverificationdomain.Code{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("invalid email or captcha accepted", err)
	}
	send(path, address)
	var code emailverificationdomain.Code
	if err := db.Where("email=?", address).First(&code).Error; err != nil || !code.XRegistration {
		t.Fatal("entry missing", err)
	}
	if _, _, _, err := svc.RegisterFromX("temp@example.com", "Secret123!", code.Code, true); err == nil {
		t.Fatal("bypassed suffix restriction")
	}
	if _, _, _, err := svc.RegisterFromX(address, "Secret123!", code.Code, false); err == nil {
		t.Fatal("bypassed agreement")
	}
	if _, _, _, err := svc.Register(address, "Secret123!", code.Code, true, true); err == nil {
		t.Fatal("X code used as domestic")
	}
	if _, _, _, err := svc.RegisterFromX(address, "Secret123!", "invalid", true); err == nil {
		t.Fatal("invalid email code accepted")
	}
	user, token, _, err := svc.RegisterFromX(address, "Secret123!", code.Code, true)
	if err != nil || token == "" || !user.XPricing {
		t.Fatal("X registration failed", err)
	}
	user.XPricing = false
	if err := db.Save(user).Error; err != nil {
		t.Fatal(err)
	}
	login, err := svc.LoginStep1(address, "Secret123!", false)
	if err != nil || !login.User.XPricing {
		t.Fatal("X price lost on profile update/login", err)
	}
	const normal = "normal@example.org"
	send("/send-verify-code", normal)
	var ordinary emailverificationdomain.Code
	if err := db.Where("email=?", normal).First(&ordinary).Error; err != nil || ordinary.XRegistration {
		t.Fatal(err)
	}
	if _, _, _, err := svc.RegisterFromX(normal, "Secret123!", ordinary.Code, true); err == nil {
		t.Fatal("ordinary code used for X")
	}
	domestic, _, _, err := svc.Register(normal, "Secret123!", ordinary.Code, true, true)
	if err != nil || domestic.XPricing {
		t.Fatal("domestic user changed", err)
	}
	if _, _, _, err := svc.RegisterFromX(normal, "Secret123!", code.Code, true); err == nil {
		t.Fatal("existing user rebound")
	}
	if err := db.First(&domestic, domestic.ID).Error; err != nil || domestic.XPricing {
		t.Fatal(err)
	}
}

func TestXEntryRequiresTheOriginalLink(t *testing.T) {
	key := "aBcD_abc-DEF0_23aBcD_abc-DEF0_23"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	r := gin.New()
	authhttp.RegisterXEntryRoutes(r)
	// Empty handlers make it observable if the entry gate lets an invalid request through.
	group := r.Group("/api/v1/auth")
	authhttp.RegisterUserRegisterAuthRoutes(group, &authhttp.UserLoginHandler{})
	authhttp.RegisterUserVerifyAuthRoutes(group, &authhttp.UserVerifyHandler{})
	call := func(method, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	for _, env := range []string{"", "invalid", digest[:32], strings.Repeat("0", 64)} {
		t.Setenv("QZWEB_X_INVITE_SHA256", env)
		if w := call("GET", "/join/"+key, nil); w.Code != 404 || w.Header().Get("Set-Cookie") != "" {
			t.Fatal("invalid configuration opened the entry")
		}
	}
	t.Setenv("QZWEB_X_INVITE_SHA256", digest)
	for _, path := range []string{"/x", "/join/x", "/join/" + key[:31], "/join/" + strings.ToLower(key), "/join/" + key + "q", "/join/" + key + "/other"} {
		if w := call("GET", path, nil); w.Code != 404 || w.Header().Get("Set-Cookie") != "" {
			t.Fatal("guessed entry accepted")
		}
	}
	if w := call("HEAD", "/join/"+key, nil); w.Code != 302 || len(w.Result().Cookies()) != 0 {
		t.Fatal("link preview must not issue proof")
	}
	w := call("GET", "/join/"+key+"?utm_source=x", nil)
	if w.Code != 302 || w.Header().Get("Location") != "/auth/register#x" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Header().Get("X-Robots-Tag") != "noindex, nofollow" || w.Header().Get("Referrer-Policy") != "no-referrer" || len(w.Result().Cookies()) != 1 {
		t.Fatal("incorrect entry response")
	}
	proof := w.Result().Cookies()[0]
	if !proof.Secure || !proof.HttpOnly || proof.SameSite != http.SameSiteLaxMode || proof.MaxAge != 1800 || proof.Path != "/api/v1/auth/x/" || proof.Domain != "" {
		t.Fatal("cookie must be secure, scoped and short-lived")
	}
	for _, path := range []string{"/api/v1/auth/x/send-verify-code", "/api/v1/auth/x/register"} {
		for _, bad := range []*http.Cookie{nil, {Name: proof.Name, Value: "x"}, {Name: proof.Name, Value: strings.ToLower(key)}, proof} {
			if bad == proof {
				t.Setenv("QZWEB_X_INVITE_SHA256", strings.Repeat("0", 64))
			}
			res := call("POST", path, bad)
			var body struct {
				Code int `json:"status_code"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body.Code != http.StatusForbidden {
				t.Fatal("invalid or rotated link must not reach registration", res.Code, res.Body.String())
			}
		}
		t.Setenv("QZWEB_X_INVITE_SHA256", digest)
	}
}
