package xchannel

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type dbFixture struct {
	*Service
	data *sql.DB
	at   int64
}

func sample(t *testing.T) *dbFixture {
	t.Helper()
	d := t.TempDir()
	f := &dbFixture{at: time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC).Unix()}
	name := filepath.Join(d, "test.db")
	db, e := sql.Open("sqlite", fileDSN(name, false))
	must(t, e)
	_, e = db.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY,created_at TEXT,status TEXT, x_pricing INTEGER,deleted_at TEXT);
 CREATE TABLE orders(id INTEGER PRIMARY KEY,user_id INTEGER,parent_id INTEGER,reseller_id INTEGER,total_amount NUMERIC,refunded_amount NUMERIC,paid_at TEXT,status TEXT,currency TEXT,deleted_at TEXT);`)
	must(t, e)
	f.data = db
	f.Service, e = Open(filepath.Join(d, "events.db"), name, bytes.Repeat([]byte{7}, 32), func() time.Time { return time.Unix(f.at, 0) })
	must(t, e)
	t.Cleanup(func() { f.Close(); db.Close() })
	return f
}
func iso(when int64) string {
	return time.Unix(when, 0).In(beijing).Format("2006-01-02 15:04:05.000000000Z07:00")
}
func (f *dbFixture) user(t *testing.T, id int, x bool) {
	_, err := f.data.Exec("INSERT INTO users VALUES (?,?,'active',?,null)", id, iso(f.at), x)
	must(t, err)
}
func (f *dbFixture) order(t *testing.T, id, user int, at int64, amount, refund, status string) {
	_, err := f.data.Exec("INSERT INTO orders VALUES (?,?,null,null,?,?,?,?,'CNY',null)", id, user, amount, refund, iso(at), status)
	must(t, err)
}

func TestVerifiedInviteWindowAndFreshness(t *testing.T) {
	f := sample(t)
	ctx := t.Context()
	a := f.Issue("", []string{"bio"})
	must(t, f.Register(ctx, a, 4))
	var n int
	count := func() {
		must(t, f.events.QueryRow("SELECT count(*) FROM conversions").Scan(&n))
		if n != 0 {
			t.Fatal("unexpected attribution")
		}
	}
	count()
	for _, raw := range []string{"", a + "a", strings.Replace(a, ".bio.", ".p01.", 1)} {
		ok, err := f.Arrive(ctx, raw)
		must(t, err)
		if ok {
			t.Fatal("invalid marker")
		}
	}
	for _, want := range []bool{true, false, false} {
		ok, err := f.Arrive(ctx, a)
		must(t, err)
		if ok != want {
			t.Fatal("deduplication")
		}
	}
	for _, v := range [][]string{nil, {"bad"}, {"p00"}, {"p100"}, {"P01"}, {"bio", "pinned"}, {"p01\n"}, {"p1"}} {
		m, ok := f.decode(f.Issue("", v), f.at)
		if !ok || m.placement != "unmarked" {
			t.Fatal("unsafe placement")
		}
	}
	f.at += 1800
	must(t, f.Register(ctx, a, 4))
	count()
	if _, e := f.shop.Exec("UPDATE users SET x_pricing=1"); e == nil {
		t.Fatal("shop writable")
	}
}
func TestSevenDayAndCalendarSalesRemainSeparate(t *testing.T) {
	f := sample(t)
	ctx := context.Background()
	initial := f.at
	entry := func(last, slot string, id int) string {
		p := f.Issue(last, []string{slot})
		ok, e := f.Arrive(ctx, p)
		must(t, e)
		if !ok {
			t.Fatal("not fresh")
		}
		if id > 0 {
			f.user(t, id, true)
			must(t, f.Register(ctx, p, uint(id)))
			must(t, f.Register(ctx, p, uint(id)))
			must(t, f.Register(ctx, p, uint(id+500)))
		}
		return p
	}
	old := entry("", "bio", 0)
	entry(old, "pinned", 10)
	f.at++
	must(t, f.View(ctx, 10))
	must(t, f.View(ctx, 10))
	entry("", "p01", 11)
	f.user(t, 12, false)
	f.user(t, 13, true) // no marker; account data only
	week := int64(observation / time.Second)
	f.at = initial + week - 1
	entry("", "", 14)
	f.order(t, 1, 10, initial+60, "30.91", "1.03", "partially_refunded")
	f.order(t, 2, 10, initial+week-1, "15", "0", "refunded")
	f.order(t, 3, 10, initial+week, "12.01", "0", "paid")
	f.order(t, 4, 11, initial+2, "50", "0", "delivered")
	f.order(t, 5, 13, initial+20, "12.00", "0", "completed")
	f.order(t, 6, 12, initial+21, "900", "0", "paid")
	for i, change := range []string{"parent_id=1", "reseller_id=1", "currency='USD'", "paid_at=NULL", "status='canceled'", "status='pending_payment'", "deleted_at='x'"} {
		id := 24 + i
		f.order(t, id, 10, initial+60, "650", "0", "completed")
		_, err := f.data.Exec("UPDATE orders SET "+change+" WHERE id=?", id)
		must(t, err)
	}
	f.at = initial + week
	must(t, f.View(ctx, 10))
	must(t, f.View(ctx, 11))
	f.at++
	rep, err := f.Summary(ctx, "2026-12-10", "2026-12-17")
	must(t, err)
	got := rep.Total
	if got.Registered != 3 || got.Visitors != 3 || got.Viewed != 2 || got.Payers != 2 || got.Mature != 2 || got.MaturePaid != 2 || got.Orders != 3 || got.Gross != 9591 || got.Refund != 1603 || got.Net != 7988 || len(rep.Rows) != 4 {
		t.Fatalf("unexpected funnel %+v", *got)
	}
	if rep.AccountSignups != 4 || rep.Accounts.Payers != 3 || rep.Accounts.Orders != 5 || rep.Accounts.Net != 10389 {
		t.Fatalf("calendar sales %+v", rep.Accounts)
	}
	day, e := f.Summary(ctx, "2026-12-10", "2026-12-10")
	must(t, e)
	if day.Total.Registered != 2 || day.Total.Orders != 3 || day.Accounts.Orders != 3 || day.Total.Net != 7988 {
		t.Fatal("cohort follow-up")
	}
	text, e := json.Marshal(rep)
	must(t, e)
	for _, raw := range []string{old, f.subject(10), "@", "order_no", "user_id", "subject", "flow"} {
		if strings.Contains(string(text), raw) {
			t.Fatal("report contains identifiers")
		}
	}
	if !strings.Contains(string(text), "\"net_cents\":7988") {
		t.Fatal("missing serialized sales")
	}
	_, err = f.data.Exec("UPDATE orders SET refunded_amount=30.91 WHERE id=1")
	must(t, err)
	changed, e := f.Summary(ctx, "2026-12-10", "2026-12-10")
	must(t, e)
	if changed.Total.Net != 5000 || changed.Total.Orders != 3 || changed.Total.MaturePaid != 2 {
		t.Fatal("refund or repeat read")
	}
}
func TestPeriodPrivacyAndMaturity(t *testing.T) {
	f := sample(t)
	for _, pair := range [][2]string{{"", ""}, {"2026-12-09", "2026-12-08"}, {"2026-12-10", "2026-12-12"}, {"2026-01-01", "2026-12-01"}} {
		if _, e := f.Summary(t.Context(), pair[0], pair[1]); e != ErrPeriod {
			t.Fatal(pair, e)
		}
	}
	lo, hi, ok := period("2026-12-10", "2026-12-10", f.now())
	if !ok || hi-lo != 86400 || time.Unix(lo, 0).UTC().Hour() != 16 {
		t.Fatal("wrong timezone")
	}
	p := f.Issue("", nil)
	_, e := f.Arrive(t.Context(), p)
	must(t, e)
	f.user(t, 1, true)
	must(t, f.Register(t.Context(), p, 1))
	r, e := f.summary(t.Context(), lo, hi, f.at)
	must(t, e)
	if r.Total.Mature != 0 || r.Total.Registered != 1 || r.Rows[0].Placement != "unmarked" {
		t.Fatal("immature registration")
	}
	f.at += int64(retention/time.Second) + 1
	_, e = f.Arrive(t.Context(), f.Issue("", nil))
	must(t, e)
	var n int
	must(t, f.events.QueryRow("SELECT count(*) FROM conversions").Scan(&n))
	if n != 0 {
		t.Fatal("attribution retention")
	}
}
