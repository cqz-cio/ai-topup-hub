package xchannelhttp

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"github.com/dujiao-next/internal/modules/xchannel"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type dbFixture struct {
	*xchannel.Service
	data *sql.DB
	at   int64
}

func sample(t *testing.T) *dbFixture {
	t.Helper()
	d := t.TempDir()
	f := &dbFixture{at: time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC).Unix()}
	name := filepath.Join(d, "test.db")
	db, e := sql.Open("sqlite", filepath.ToSlash(name))
	must(t, e)
	_, e = db.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY,created_at TEXT,status TEXT, x_pricing INTEGER,deleted_at TEXT);
 CREATE TABLE orders(id INTEGER PRIMARY KEY,user_id INTEGER,parent_id INTEGER,reseller_id INTEGER,total_amount NUMERIC,refunded_amount NUMERIC,paid_at TEXT,status TEXT,currency TEXT,deleted_at TEXT);`)
	must(t, e)
	f.data = db
	f.Service, e = xchannel.Open(filepath.Join(d, "events.db"), name, bytes.Repeat([]byte{7}, 32), func() time.Time { return time.Unix(f.at, 0) })
	must(t, e)
	t.Cleanup(func() { f.Close(); db.Close() })
	return f
}
func iso(when int64) string {
	return time.Unix(when, 0).In(time.UTC).Format("2006-01-02 15:04:05.000000000Z07:00")
}
func (f *dbFixture) user(t *testing.T, id int, x bool) {
	_, err := f.data.Exec("INSERT INTO users VALUES (?,?,'active',?,null)", id, iso(f.at), x)
	must(t, err)
}
func (f *dbFixture) order(t *testing.T, id, user int, at int64, amount, refund, status string) {
	_, err := f.data.Exec("INSERT INTO orders VALUES (?,?,null,null,?,?,?,?,'CNY',null)", id, user, amount, refund, iso(at), status)
	must(t, err)
}
func req(method, path string, b *http.Cookie) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, "https://"+shopHost+path, nil)
	c.Request.Header.Set("User-Agent", "Browser")
	if b != nil {
		c.Request.AddCookie(b)
	}
	return c, w
}
func (f *dbFixture) invite(t *testing.T, query string, b *http.Cookie) *http.Cookie {
	c, w := req("GET", "/join/mock?"+query, b)
	bind(f.Service)(c)
	Invite(c)
	v := w.Result().Cookies()
	if len(v) != 1 || v[0].Name != cookieName || !v[0].Secure || !v[0].HttpOnly || v[0].SameSite != http.SameSiteLaxMode || v[0].MaxAge != 1800 || v[0].Path != "/" {
		t.Fatal("invalid marker")
	}
	return v[0]
}
func (f *dbFixture) arriveAt(b *http.Cookie, origin string) int {
	c, w := req("POST", "/api/v1/public/x-channel/arrival", b)
	c.Request.Header.Set("Origin", origin)
	c.Request.Header.Set("X-Qz-X-Arrival", "1")
	bind(f.Service)(c)
	Arrive(c)
	c.Writer.WriteHeaderNow()
	return w.Code
}
func (f *dbFixture) reg(b *http.Cookie, id uint) {
	c, _ := req("POST", "/api/v1/auth/x/register", b)
	bind(f.Service)(c)
	Registered(c, id)
}

const origin = "https://www.qzweb.cloud"

func TestOnlyVisibleValidVisits(t *testing.T) {
	f := sample(t)
	for _, pair := range [][2]string{{"DNT", "1"}, {"Sec-GPC", "1"}, {"User-Agent", "Twitterbot/1.0"}, {"Purpose", "prefetch"}, {"Sec-Purpose", "prefetch;prerender"}} {
		c, r := req("GET", "/join/mock", nil)
		c.Request.Header.Set(pair[0], pair[1])
		bind(f.Service)(c)
		Invite(c)
		if len(r.Result().Cookies()) != 0 {
			t.Fatal(pair)
		}
	}
	c, r := req("HEAD", "/join/mock", nil)
	bind(f.Service)(c)
	Invite(c)
	if len(r.Result().Cookies()) != 0 {
		t.Fatal("link preview issued a marker")
	}
	tag := f.invite(t, "utm_content=bio&email=ignored", nil)
	if strings.Contains(tag.Value, "ignored") {
		t.Fatal("raw query collected")
	}
	f.reg(tag, 4)
	if f.arriveAt(tag, "https://other.invalid") != 204 || f.arriveAt(nil, origin) != 204 {
		t.Fatal("unverified visit")
	}
	wrong := *tag
	wrong.Value = strings.ReplaceAll(wrong.Value, ".bio.", ".p01.")
	if f.arriveAt(&wrong, origin) != 204 {
		t.Fatal("edited tag")
	}
	if f.arriveAt(tag, origin) != 201 || f.arriveAt(tag, origin) != 204 {
		t.Fatal("refresh counted twice")
	}
	f.user(t, 4, true)
	if !strings.Contains(f.report(t), `"registered":0`) {
		t.Fatal("attributed signup before arrival")
	}
	f.at += 1800
	if f.arriveAt(f.invite(t, "", nil), "") != 204 {
		t.Fatal("missing origin")
	}
	f.reg(tag, 4)
	if !strings.Contains(f.report(t), `"registered":0`) {
		t.Fatal("expired entry was credited")
	}
	for _, v := range []string{"", "freeform", "p00", "p100", "p1", "P01", "bio&utm_content=pinned", "p01%0a"} {
		mark := f.invite(t, "utm_content="+v, nil)
		if !strings.Contains(mark.Value, ".unmarked.") {
			t.Fatal(v)
		}
	}
}

const base = "/api/v1/admin/dashboard/overview?report=x-conversions&from=2026-12-10&to=2026-12-10"

func (f *dbFixture) report(t *testing.T) string {
	t.Helper()
	c, w := req("GET", base, nil)
	bind(f.Service)(c)
	if !Dashboard(c) || w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code)
	}
	var result struct {
		StatusCode int             `json:"status_code"`
		Data       json.RawMessage `json:"data"`
	}
	must(t, json.Unmarshal(w.Body.Bytes(), &result))
	if result.StatusCode != 0 || len(result.Data) == 0 {
		t.Fatal("wrong response envelope")
	}
	return string(result.Data)
}
func TestBoundAccountAndReport(t *testing.T) {
	f := sample(t)
	c, _ := req("GET", "/api/v1/admin/dashboard/overview", nil)
	if Dashboard(c) {
		t.Fatal("intercepted normal dashboard")
	}
	c, w := req("GET", base, nil)
	if !Dashboard(c) || w.Code != 503 {
		t.Fatal("disabled reporting")
	}
	c, w = req("GET", base+"x", nil)
	bind(f.Service)(c)
	if !Dashboard(c) || w.Code != 400 {
		t.Fatal("bad range")
	}
	mark := f.invite(t, "utm_content=pinned", nil)
	if f.arriveAt(mark, origin) != 201 {
		t.Fatal("expected landing")
	}
	f.user(t, 15, true)
	c, w = req("POST", "/register", mark)
	bind(f.Service)(c)
	Registered(c, 15)
	if cookies := w.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != cookieName || cookies[0].MaxAge >= 0 {
		t.Fatal("marker cleanup")
	}
	c, _ = req("GET", "/product", nil)
	bind(f.Service)(c)
	ProductViewed(c, 15)
	f.order(t, 1, 15, f.at+20, "24.26", "0", "paid")
	f.at += 21
	for _, v := range []string{`"payers":1`, `"net_cents":2426`, `"placement":"pinned"`, `"registered":1`, `"viewed":1`} {
		if !strings.Contains(f.report(t), v) {
			t.Fatal(v)
		}
	}
}
