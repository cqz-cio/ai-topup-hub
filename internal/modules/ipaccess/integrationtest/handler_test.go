package integrationtest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/ipaccess"
	ipstore "github.com/dujiao-next/internal/modules/ipaccess/infrastructure/gormstore"
	iphttp "github.com/dujiao-next/internal/modules/ipaccess/transport/http"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestGatewayAndAdminLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	t.Cleanup(func() { conn.Close() })
	if err = db.AutoMigrate(&ipaccess.Rule{}, &ipaccess.Version{}); err != nil {
		t.Fatal(err)
	}
	svc := ipaccess.New(ipstore.New(db), []string{"127.0.0.1"})
	file := filepath.Join(t.TempDir(), "receipt.json")
	engine := gin.New()
	if err = engine.SetTrustedProxies([]string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	engine.Use(iphttp.Guard(svc))
	token := strings.Repeat("x", 32)
	iphttp.RegisterSnapshot(engine, svc, token)
	admin := engine.Group("/admin", func(c *gin.Context) { c.Set("admin_id", uint(42)); c.Next() })
	iphttp.RegisterAdmin(admin, svc, file)
	protected := []string{"/products/demo", "/assets/photo.png", "/checkout", "/redeem", "/support", "/payments"}
	hits := 0
	for _, path := range protected {
		engine.Any(path, func(c *gin.Context) { hits++; c.Status(204) })
	}
	request := func(method, path, peer, header, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = peer
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set("X-Forwarded-For", header)
		}
		resp := httptest.NewRecorder()
		engine.ServeHTTP(resp, req)
		return resp
	}
	provider := func() ipaccess.Export {
		v, err := svc.Export(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	original := provider()
	if r := request("GET", "/_internal/ip-access/snapshot", "127.0.0.1:1234", "", ""); r.Code != 404 {
		t.Fatal("unauthorized export", r.Code)
	}
	req := httptest.NewRequest("GET", "/_internal/ip-access/snapshot", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	engine.ServeHTTP(rr, req)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), original.Digest) {
		t.Fatal("local export", rr.Code)
	}
	for _, text := range []string{strings.Repeat("字", 101), "line\nbreak", "test\u202espoof"} {
		buf, _ := json.Marshal(map[string]any{"address": "192.0.2.9", "reason": "private", "hours": 24, "public_reason": text})
		if bad := request("POST", "/admin/ip-bans", "198.51.100.12:2345", "", string(buf)); !strings.Contains(bad.Body.String(), `"status_code":400`) {
			t.Fatal(bad.Body)
		}
	}
	body := `{"address":"192.0.2.9","reason":"test rule","public_reason":"  该 IP 多次取消订单。  ","hours":24}`
	if r := request("POST", "/admin/ip-bans", "198.51.100.12:2345", "", body); r.Code != 200 || !strings.Contains(r.Body.String(), `"status_code":0`) {
		t.Fatal(r.Body)
	}
	for _, path := range protected {
		if r := request("POST", path, "192.0.2.9:1234", "", ""); r.Code != 403 || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(path, r.Code)
		}
	}
	if hits != 0 {
		t.Fatal("blocked handler ran")
	}
	if r := request("GET", protected[0], "127.0.0.1:1234", "192.0.2.9", ""); r.Code != 403 {
		t.Fatal("trusted edge real IP", r.Code)
	}
	if r := request("GET", protected[0], "198.51.100.12:1234", "192.0.2.9", ""); r.Code != 204 {
		t.Fatal("untrusted header changed the client identity", r.Code)
	}
	export := provider()
	window, ok := export.Windows["192.0.2.9"]
	if !ok || window.StartedMS <= 0 || window.ExpiresMS-window.StartedMS != (24*time.Hour).Milliseconds() {
		t.Fatalf("invalid timed ban: %+v", window)
	}
	payload, _ := json.Marshal(export)
	if export.PublicReasons["192.0.2.9"] != "该 IP 多次取消订单。" || strings.Contains(string(payload), "test rule") {
		t.Fatal("public notices must exclude private notes")
	}
	adminList := request("GET", "/admin/ip-bans", "198.51.100.12:2345", "", "")
	if !strings.Contains(adminList.Body.String(), "test rule") || !strings.Contains(adminList.Body.String(), "该 IP 多次取消订单。") {
		t.Fatal("missing public or private reason in admin history")
	}
	if len(export.Addresses) != 1 || export.Addresses[0] != "192.0.2.9" {
		t.Fatal(export)
	}
	gateway := func() string {
		t.Helper()
		r := request("GET", "/admin/ip-bans", "198.51.100.12:2345", "", "")
		var result struct {
			StatusCode int `json:"status_code"`
			Data       struct {
				Gateway string `json:"gateway"`
			} `json:"data"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil || r.Code != 200 || result.StatusCode != 0 || result.Data.Gateway == "" {
			t.Fatalf("gateway status response %d %s", r.Code, r.Body)
		}
		return result.Data.Gateway
	}
	if gateway() != "unverified" {
		t.Fatal("missing receipt")
	}
	save := func(v ipaccess.Export, now time.Time) {
		b, _ := json.Marshal(map[string]any{"digest": v.Digest, "checked_at": now.Unix()})
		if err = os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(original, time.Now())
	if gateway() != "pending" {
		t.Fatal("stale policy acknowledged")
	}
	save(export, time.Now())
	if gateway() != "ready" {
		t.Fatal("fresh receipt ignored")
	}
	save(export, time.Now().Add(-time.Minute))
	if gateway() != "unverified" {
		t.Fatal("expired heartbeat")
	}
	if r := request(http.MethodPost, "/admin/ip-bans/1/revoke", "198.51.100.12:2345", "", ""); !strings.Contains(r.Body.String(), `"status_code":0`) {
		t.Fatal(r.Body)
	}
	if r := request("GET", protected[0], "192.0.2.9:1234", "", ""); r.Code != 204 {
		t.Fatal("release", r.Code)
	}
	if provider().Digest == original.Digest {
		t.Fatal("an old receipt could acknowledge a later release")
	}
	if len(provider().Windows) != 0 {
		t.Fatal("revoked rule still has a public window")
	}
}

func TestGatewayWindows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "windows.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	t.Cleanup(func() { conn.Close() })
	if err = db.AutoMigrate(&ipaccess.Rule{}, &ipaccess.Version{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	expired := now.Add(-time.Hour)
	for i, address := range []string{"2001:db8::/64", "192.0.2.8", "192.0.2.9"} {
		rule := ipaccess.Rule{Address: address, Slot: &address, Scope: ipaccess.Global, Reason: "private", CreatedAt: now.Add(-2 * time.Hour)}
		if i == 1 {
			rule.Scope = ipaccess.OrderOnly
		}
		if i == 2 {
			rule.ExpiresAt = &expired
		}
		if err = db.Create(&rule).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := ipaccess.New(ipstore.New(db), nil)
	first, err := svc.Export(context.Background())
	if err != nil || len(first.Windows) != 1 || first.Windows["2001:db8::/64"] != (ipaccess.Window{StartedMS: now.Add(-2 * time.Hour).UnixMilli()}) {
		t.Fatalf("only permanent global rule expected: %+v %v", first, err)
	}
	if err = db.Model(&ipaccess.Rule{}).Where("address = ?", "2001:db8::/64").Update("expires_at", now.Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	second, err := svc.Export(context.Background())
	if err != nil || first.Revision != second.Revision || first.Digest == second.Digest {
		t.Fatal("time-only change must invalidate gateway receipt", err)
	}
}
