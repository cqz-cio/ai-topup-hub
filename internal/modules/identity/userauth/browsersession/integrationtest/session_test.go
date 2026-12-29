package integrationtest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	user "github.com/dujiao-next/internal/modules/identity/user/domain"
	sessionstore "github.com/dujiao-next/internal/modules/identity/userauth/browsersession/infrastructure/gormstore"
	browser "github.com/dujiao-next/internal/modules/identity/userauth/browsersession/transport/http"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func TestBrowserSessionCSRFAndRevocation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:browser_session_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if err := db.AutoMigrate(&user.User{}, &user.BrowserSession{}); err != nil {
		t.Fatal(err)
	}
	buyer := user.User{Email: "session@example.invalid", PasswordHash: "unused", Status: "active"}
	if err := db.Create(&buyer).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(browser.Attach(browser.New(sessionstore.New(db), nil)))
	router.POST("/login", func(c *gin.Context) {
		var u user.User
		if err := db.First(&u, buyer.ID).Error; err != nil {
			t.Fatal(err)
		}
		bearer, csrf, ok := browser.Issue(c, &u, "fixture-native-bearer", time.Now().Add(time.Hour), "")
		if ok {
			c.JSON(200, gin.H{"csrf": csrf, "bearer": bearer})
		}
	})
	group := router.Group("/", func(c *gin.Context) {
		if !browser.Authenticate(c) {
			c.AbortWithStatus(401)
		}
	})
	group.POST("/write", func(c *gin.Context) {
		a := wallet.SpendActorFrom(c.Request.Context())
		if a.UserID != buyer.ID || a.Session == "" {
			t.Fatal("missing session identity")
		}
		c.Status(204)
	})
	group.POST("/logout", browser.Logout)
	group.POST("/all", browser.LogoutAll)
	request := func(path string, cookie *http.Cookie, token, origin string, marker bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "https://shop.example.invalid"+path, nil)
		if marker {
			req.Header.Set("X-Requested-With", "Storefront")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if token != "" {
			req.Header.Set("X-CSRF-Token", token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	const origin = "https://shop.example.invalid"
	login := func() (*http.Cookie, string) {
		t.Helper()
		w := request("/login", nil, "", origin, true)
		var body map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["csrf"] == "" || body["bearer"] != "" {
			t.Fatal("browser response contained no CSRF, or exposed bearer")
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("missing browser cookie")
		}
		c := cookies[0]
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Domain != "" || c.Path != "/" || c.Name != browser.CookieName {
			t.Fatal("cookie attributes")
		}
		var saved user.BrowserSession
		if err := db.Where("id=?", fmt.Sprintf("%x", sha256.Sum256([]byte(c.Value)))).First(&saved).Error; err != nil || saved.ID == c.Value {
			t.Fatal("opaque session digest", err)
		}
		return c, body["csrf"]
	}
	denied := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code == 204 {
			t.Fatal("unverified request authorized")
		}
		var b struct {
			Status int `json:"status_code"`
		}
		if w.Code < 400 && (json.Unmarshal(w.Body.Bytes(), &b) != nil || b.Status == 0) {
			t.Fatal("expected denial", w.Code)
		}
	}
	denied(request("/login", nil, "", "https://foreign.example.invalid", true))
	a, csrfA := login()
	b, csrfB := login()
	denied(request("/write", a, "", origin, true))
	denied(request("/write", a, csrfB, origin, true))
	denied(request("/write", a, csrfA, "https://foreign.example.invalid", true))
	if w := request("/write", a, csrfA, origin, true); w.Code != 204 {
		t.Fatal("valid write", w.Code, w.Body.String())
	}
	request("/logout", a, csrfA, origin, true)
	denied(request("/write", a, csrfA, origin, true))
	if w := request("/write", b, csrfB, origin, true); w.Code != 204 {
		t.Fatal("unrelated session revoked")
	}
	c, csrfC := login()
	request("/all", b, csrfB, origin, true)
	denied(request("/write", c, csrfC, origin, true))
	denied(request("/write", b, csrfB, origin, true))
	d, csrfD := login()
	if err := db.Model(&buyer).UpdateColumn("token_version", gorm.Expr("token_version+1")).Error; err != nil {
		t.Fatal(err)
	}
	denied(request("/write", d, csrfD, origin, true))
	native := request("/login", nil, "", "", false)
	if len(native.Result().Cookies()) != 0 {
		t.Fatal("native client received a browser session")
	}
}

func TestFundedPlaceholderRequiresExistingLoginProofToBindEmail(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:first_email_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&user.User{}, &user.BrowserSession{}, &domain.Account{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	buyer := user.User{Email: "telegram_7654321@login.local", Status: "active"}
	if err := db.Create(&buyer).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&domain.Account{UserID: buyer.ID, Balance: money.FromDecimal(decimal.NewFromInt(25)), CreatedAt: now.Add(-time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	store := sessionstore.New(db)
	ctx := context.Background()
	for i, tc := range []struct {
		proof string
		age   time.Duration
		want  bool
	}{
		{"", time.Minute, false}, {"telegram", 6 * time.Minute, false}, {"telegram", time.Minute, true}, {"authenticator", time.Minute, false},
	} {
		session := user.BrowserSession{ID: fmt.Sprint(i), UserID: buyer.ID, LoginProof: tc.proof, CreatedAt: now.Add(-tc.age), ExpiresAt: now.Add(time.Hour)}
		if err := db.Create(&session).Error; err != nil {
			t.Fatal(err)
		}
		allowed, err := store.CanBindFirstEmail(ctx, buyer.ID, session.ID)
		if err != nil || allowed != tc.want {
			t.Fatal(i, allowed, err)
		}
	}
}
