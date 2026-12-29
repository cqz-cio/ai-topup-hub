package integrationtest

import (
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/modules/coupon/application"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	store "github.com/dujiao-next/internal/modules/coupon/infrastructure/gormstore"
	"gorm.io/gorm"
	"testing"
	"time"
)

func TestRewardTiers(t *testing.T) {
	for i, tc := range []struct {
		k                    string
		s                    int64
		n                    int
		base, add, threshold int64
	}{
		{"welcome", 4999, 1, 0, 0, 0}, {"welcome", 5000, 1, 2, 0, 50}, {"welcome", 10000, 1, 5, 0, 100}, {"welcome", 30000, 1, 10, 0, 200}, {"welcome", 100000, 1, 20, 0, 500},
		{"monthly", 4999, 12, 0, 0, 0}, {"monthly", 5000, 1, 2, 0, 50}, {"monthly", 10000, 2, 3, 2, 100}, {"monthly", 30000, 3, 5, 3, 100}, {"monthly", 50000, 6, 10, 5, 200}, {"monthly", 100000, 11, 15, 5, 300}, {"monthly", 300000, 12, 25, 7, 500},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			v, ok := d.Entitlement(2, "2026-12", tc.k, tc.s, tc.n)
			if ok != (tc.base > 0) || v.Base != tc.base*100 || v.Bonus != tc.add*100 || v.Minimum != tc.threshold*100 {
				t.Fatal(v)
			}
		})
	}
}
func fixture(t *testing.T) (*gorm.DB, *store.Store) {
	t.Helper()
	_, db := newCouponServiceForTest(t)
	if err := db.AutoMigrate(&d.Reward{}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE orders (id INTEGER PRIMARY KEY,user_id INTEGER,total_amount decimal(20,2),paid_at datetime, status text, parent_id integer,refunded_amount decimal(20,2) default 0,currency text default 'CNY',deleted_at datetime,reseller_id integer)",
		"CREATE TABLE order_refund_records(order_id integer,amount decimal(20,2),deleted_at datetime)",
		"CREATE TABLE user_product_prices(user_id integer,product_id integer,price_amount decimal(20,2))",
		"CREATE TABLE users(id integer,email text,status text,deleted_at datetime,x_pricing boolean NOT NULL DEFAULT false)",
		"INSERT INTO users(id,email,status,deleted_at) VALUES(1,'test@example.com','active',null),(2,'other@example.com','active',null),(3,'old@example.com','active',null)",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, store.New(db)
}
func buy(t *testing.T, db *gorm.DB, u int, amt float64, at time.Time) {
	t.Helper()
	if err := db.Exec("INSERT INTO orders(user_id,total_amount,paid_at,status) VALUES(?,?,?,'delivered')", u, amt, at.UTC()).Error; err != nil {
		t.Fatal(err)
	}
}
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestRewardWelcomeBoundaryAndMail(t *testing.T) {
	db, s := fixture(t)
	a := d.RewardStart
	ctx := t.Context()
	buy(t, db, 1, 100, a)
	buy(t, db, 2, 800, a.Add(-time.Second))
	check(t, s.SyncRewards(ctx, a.Add(-time.Second)))
	for range 2 {
		check(t, s.SyncRewards(ctx, a))
	}
	var grants []d.Reward
	check(t, db.Find(&grants).Error)
	if len(grants) != 1 || grants[0].UserID != 1 || grants[0].Face() != 500 || grants[0].Kind != d.Welcome {
		t.Fatal(grants)
	}
	r := grants[0]
	if !r.ExpiresAt.Equal(d.RewardDeadline(a)) {
		t.Fatal(r)
	}
	cs, err := s.AvailableRewards(1, a)
	check(t, err)
	if len(cs) != 1 {
		t.Fatal(cs)
	}
	admin := application.NewAdminService(s)
	if admin.Delete(cs[0].ID) == nil {
		t.Fatal("deletion allowed")
	}
	if _, err = admin.Update(cs[0].ID, application.UpdateCouponInput{Code: "new"}); err == nil {
		t.Fatal("edit allowed")
	}
	if _, _, err = application.NewService(s, store.NewUsageStore(db)).ApplyCoupon(cs[0].Value, cs[0].Code, 1, nil, false, 0); err == nil {
		t.Fatal("manual claim")
	}
	for _, tc := range []struct {
		u   uint
		now time.Time
		n   int
	}{{2, a, 0}, {0, a, 0}, {1, r.ExpiresAt.Add(-time.Second), 1}, {1, r.ExpiresAt, 0}} {
		cards, err := s.AvailableRewards(tc.u, tc.now)
		check(t, err)
		if len(cards) != tc.n {
			t.Fatal(tc, cards)
		}
	}
	sent := 0
	for range 2 {
		check(t, s.MailRewards(ctx, a, func(to string, r d.Reward) (bool, error) {
			if to != "test@example.com" {
				t.Fatal(to)
			}
			sent++
			return false, nil
		}))
	}
	if sent != 1 {
		t.Fatal(sent)
	}
	buy(t, db, 1, 999, a.Add(time.Hour))
	check(t, s.SyncRewards(ctx, time.Date(2027, 1, 1, 0, 0, 0, 0, d.Beijing)))
	var n int64
	check(t, db.Model(&d.Coupon{}).Count(&n).Error)
	if n != 1 {
		t.Fatalf("double award %v", n)
	}
}
func TestRewardAgentAndRefund(t *testing.T) {
	db, s := fixture(t)
	ctx := t.Context()
	a := d.RewardStart
	for i := 1; i <= 3; i++ {
		buy(t, db, i, 120, a)
	}
	check(t, db.Exec("INSERT INTO user_product_prices VALUES(1,30,119.99),(2,125,120),(3,66,20)").Error)
	check(t, s.SyncRewards(ctx, a))
	for i, n := range []int{0, 1, 1} {
		cards, e := s.AvailableRewards(uint(i+1), a)
		check(t, e)
		if len(cards) != n {
			t.Fatal(i, cards)
		}
	}
	check(t, db.Exec("UPDATE user_product_prices SET price_amount=119 WHERE user_id=2").Error)
	check(t, db.Exec("INSERT INTO order_refund_records VALUES(3,25,NULL)").Error)
	for _, user := range []uint{2, 3} {
		cards, e := s.AvailableRewards(user, a)
		check(t, e)
		if len(cards) != 0 {
			t.Fatal(cards)
		}
	}
	check(t, s.SyncRewards(ctx, a))
	var valid int64
	check(t, db.Model(&d.Coupon{}).Where("is_active = ?", true).Count(&valid).Error)
	if valid != 0 {
		t.Fatal(valid)
	}
}
func TestRewardMonthlyNetSpend(t *testing.T) {
	db, s := fixture(t)
	ctx := t.Context()
	a := d.RewardStart
	jan := time.Date(2027, 1, 1, 0, 0, 0, 0, d.Beijing)
	buy(t, db, 1, 3000, a.Add(-time.Minute))
	buy(t, db, 1, 200, a)
	buy(t, db, 1, 120, jan.Add(-time.Second))
	buy(t, db, 1, 300, jan)
	buy(t, db, 2, 30, a)
	buy(t, db, 2, 20, a.Add(time.Second))
	check(t, db.Exec("UPDATE orders SET refunded_amount=21,status='partially_refunded' WHERE id=2").Error)
	check(t, db.Exec("INSERT INTO order_refund_records VALUES(2,21,NULL)").Error)
	buy(t, db, 3, 500, a)
	check(t, db.Exec("UPDATE orders SET status='refunded' WHERE user_id=3").Error)
	check(t, s.SyncRewards(ctx, jan.Add(-time.Second)))
	var n int64
	check(t, db.Model(&d.Reward{}).Count(&n).Error)
	if n != 0 {
		t.Fatal(n)
	}
	for range 2 {
		check(t, s.SyncRewards(ctx, jan))
	}
	check(t, s.SyncRewards(ctx, jan.AddDate(0, 1, 0)))
	var rs []d.Reward
	check(t, db.Order("user_id,period").Find(&rs).Error)
	if len(rs) != 3 || rs[0].Spend != 29900 || rs[0].Face() != 300 || rs[1].Face() != 700 || rs[1].Streak != 2 || rs[2].Spend != 5000 {
		t.Fatal(rs)
	}
}
func TestRewardOutboxRetry(t *testing.T) {
	db, s := fixture(t)
	ctx := t.Context()
	a := d.RewardStart
	buy(t, db, 1, 100, a)
	buy(t, db, 2, 100, a)
	check(t, s.SyncRewards(ctx, a))
	if err := s.MailRewards(ctx, a, func(_ string, r d.Reward) (bool, error) { return r.UserID == 1, errors.New("simulated") }); err == nil {
		t.Fatal("delivery not flagged")
	}
	called := 0
	for _, delay := range []time.Duration{time.Second, time.Minute, time.Hour} {
		check(t, s.MailRewards(ctx, a.Add(delay), func(_ string, r d.Reward) (bool, error) {
			called++
			if r.UserID != 1 || delay != time.Minute {
				t.Fatal("duplicate")
			}
			return false, nil
		}))
	}
	if called != 1 {
		t.Fatal(called)
	}
}

func giftFixture(t *testing.T) (*gorm.DB, *store.Store) {
	db, s := fixture(t)
	check(t, db.Exec("alter table users add column email_verified_at datetime").Error)
	check(t, db.Exec("update users set email_verified_at=?", d.GiftStart.UTC()).Error)
	return db, s
}
func TestDecemberOneTime(t *testing.T) {
	db, s := giftFixture(t)
	now := d.GiftCutoff.Add(time.Minute)
	ctx := t.Context()
	buy(t, db, 1, 0.01, d.GiftStart)
	buy(t, db, 1, 200, d.GiftCutoff)
	buy(t, db, 2, 100, d.GiftStart.Add(-time.Second))
	buy(t, db, 2, 50, d.GiftCutoff.Add(time.Second))
	buy(t, db, 3, 100, d.GiftStart)
	check(t, db.Exec("insert into user_product_prices values(3,125,119.99),(1,30,120)").Error)
	if s.IssueDecemberGift(ctx, now, 2) == nil {
		t.Fatal("expected rollback")
	}
	var count int64
	check(t, db.Model(&d.Coupon{}).Count(&count).Error)
	if count != 0 {
		t.Fatal("partial gift issue")
	}
	for range 2 {
		check(t, s.IssueDecemberGift(ctx, now, 1))
	}
	check(t, s.SyncRewards(ctx, now))
	var r d.Reward
	check(t, db.Where("kind = ?", d.DecemberGift).First(&r).Error)
	if r.UserID != 1 || r.Spend != 20001 || r.Face() != 500 || r.Minimum != 10000 || !r.ExpiresAt.Equal(d.RewardDeadline(now)) {
		t.Fatal(r)
	}
	cs, e := s.AvailableRewards(1, now)
	check(t, e)
	if len(cs) != 1 || cs[0].MinAmount.Decimal.IntPart() != 100 || cs[0].Value.Decimal.IntPart() != 5 {
		t.Fatal(cs)
	}
	check(t, s.SyncRewards(ctx, time.Date(2027, 1, 1, 0, 0, 0, 0, d.Beijing)))
	cs, e = s.AvailableRewards(1, time.Date(2027, 1, 1, 0, 0, 0, 0, d.Beijing))
	check(t, e)
	if len(cs) != 2 || cs[1].Value.Decimal.IntPart() != 3 {
		t.Fatal("regular December award suppressed or incorrect", cs)
	}
	check(t, db.Exec("update orders set status='refunded' where user_id=1").Error)
	check(t, s.SyncRewards(ctx, now.Add(time.Hour)))
	cs, e = s.AvailableRewards(1, now.Add(time.Hour))
	check(t, e)
	if len(cs) != 0 {
		t.Fatal("refund")
	}
	check(t, s.IssueDecemberGift(ctx, now.Add(2*time.Hour), 1))
	check(t, db.Model(&d.Reward{}).Where("kind=?", d.DecemberGift).Count(&count).Error)
	if count != 1 {
		t.Fatal("reissued")
	}
}
func TestDecemberQuotaAndPacing(t *testing.T) {
	db, s := giftFixture(t)
	now := d.GiftCutoff.Add(time.Minute)
	ctx := t.Context()
	for i := 1; i <= 3; i++ {
		buy(t, db, i, 1, d.GiftStart)
	}
	check(t, s.IssueDecemberGift(ctx, now, 3))
	sent := map[uint]int{}
	send := func(_ string, r d.Reward) (bool, error) {
		sent[r.UserID]++
		if r.UserID == 2 && sent[2] == 1 {
			return true, d.ErrMailQuota
		}
		return false, nil
	}
	for _, n := range []int{0, 1, 9} {
		check(t, s.MailRewards(ctx, now.Add(time.Duration(n)*time.Second), send))
	}
	if len(sent) != 1 {
		t.Fatal(sent)
	}
	if e := s.MailRewards(ctx, now.Add(10*time.Second), send); !errors.Is(e, d.ErrMailQuota) {
		t.Fatal(e)
	}
	check(t, s.MailRewards(ctx, now.Add(24*time.Hour), send))
	if len(sent) != 2 || sent[2] != 1 {
		t.Fatal("quota not respected", sent)
	}
	check(t, s.MailRewards(ctx, now.Add(25*time.Hour), send))
	if len(sent) != 2 || sent[2] != 2 {
		t.Fatal("burst after quota", sent)
	}
	for range 2 {
		check(t, s.MailRewards(ctx, now.Add(26*time.Hour), send))
	}
	if len(sent) != 3 || sent[1] != 1 || sent[3] != 1 || sent[2] != 2 {
		t.Fatal(sent)
	}
}

func TestHistoryGiftNoRepeatOrAgents(t *testing.T) {
	db, s := giftFixture(t)
	ctx := t.Context()
	now := d.HistoryCutoff.Add(time.Minute)
	old := d.GiftStart.AddDate(0, -1, -3)
	buy(t, db, 1, 100, d.GiftStart)
	buy(t, db, 1, 200, old)
	buy(t, db, 2, 0.01, old)
	buy(t, db, 2, 100, d.HistoryCutoff.Add(time.Second))
	buy(t, db, 3, 250, old)
	check(t, db.Exec("insert into user_product_prices values(2,30,120),(3,125,119.99)").Error)
	check(t, s.IssueDecemberGift(ctx, d.GiftCutoff.Add(time.Minute), 1))
	original, e := s.AvailableRewards(1, now)
	check(t, e)
	if len(original) != 1 {
		t.Fatal(original)
	}
	check(t, s.IncrementUsedCount(original[0].ID, 1))
	if s.IssueHistoryGift(ctx, now, 2) == nil {
		t.Fatal("failed to reject wrong count")
	}
	for range 2 {
		check(t, s.IssueHistoryGift(ctx, now, 1))
	}
	check(t, s.SyncRewards(ctx, now))
	var rewards []d.Reward
	check(t, db.Order("id").Find(&rewards).Error)
	if len(rewards) != 2 || rewards[0].Kind != d.DecemberGift || rewards[0].RevokedAt != nil || rewards[1].UserID != 2 || rewards[1].Spend != 1 || rewards[1].Kind != d.HistoryGift || rewards[1].Base != 500 || rewards[1].Minimum != 10000 {
		t.Fatal(rewards)
	}
	mailed := 0
	for range 2 {
		check(t, s.MailRewards(ctx, now, func(_ string, r d.Reward) (bool, error) {
			if r.UserID != 2 {
				t.Fatal("wrong recipient")
			}
			mailed++
			return false, nil
		}))
	}
	if mailed != 1 {
		t.Fatal(mailed)
	}
	cs, e := s.AvailableRewards(2, now)
	check(t, e)
	if len(cs) != 1 {
		t.Fatal(cs)
	}
	check(t, db.Exec("update user_product_prices set price_amount=119.99 where user_id=2").Error)
	cs, e = s.AvailableRewards(2, now)
	check(t, e)
	if len(cs) != 0 {
		t.Fatal("agent at redemption")
	}
	check(t, s.SyncRewards(ctx, now))
	check(t, db.Exec("delete from user_product_prices where user_id=3").Error)
	check(t, s.IssueHistoryGift(ctx, now, 1))
	var count int64
	check(t, db.Model(&d.Reward{}).Count(&count).Error)
	if count != 2 {
		t.Fatal("batch replayed")
	}
}

func TestHistoryGiftRefundAndIdentity(t *testing.T) {
	db, s := giftFixture(t)
	now := d.HistoryCutoff.Add(time.Minute)
	old := d.GiftStart.AddDate(0, -1, 0)
	buy(t, db, 1, 10, d.GiftStart)
	buy(t, db, 2, 90, old)
	buy(t, db, 3, 150, old)
	check(t, s.IssueDecemberGift(t.Context(), d.GiftCutoff.Add(time.Minute), 1))
	check(t, db.Exec("update users set email='TEST@example.com' where id=2").Error)
	check(t, s.IssueHistoryGift(t.Context(), now, 1))
	cs, e := s.AvailableRewards(3, now)
	check(t, e)
	if len(cs) != 1 {
		t.Fatal("old purchase excluded")
	}
	check(t, db.Exec("update orders set refunded_amount=150,status='partially_refunded' where user_id=3").Error)
	cs, e = s.AvailableRewards(3, now)
	check(t, e)
	if len(cs) != 0 {
		t.Fatal("full refund not excluded")
	}
	cs, e = s.AvailableRewards(1, now)
	check(t, e)
	if len(cs) != 1 {
		t.Fatal("first gift lost")
	}
}

func TestXExistingOnly(t *testing.T) {
	db, s := fixture(t)
	ctx, a := t.Context(), d.RewardStart
	buy(t, db, 1, 120, a)
	check(t, s.SyncRewards(ctx, a))
	var old d.Reward
	check(t, db.Where("user_id=1").First(&old).Error)
	check(t, db.Exec("UPDATE users SET x_pricing=true WHERE id IN (1,2)").Error)
	buy(t, db, 2, 120, a)
	buy(t, db, 3, 120, a)
	check(t, s.SyncRewards(ctx, a))
	for _, tc := range []struct {
		uid       uint
		available int
		eligible  bool
	}{{1, 1, false}, {2, 0, false}, {3, 1, true}} {
		p, err := s.RewardProgress(ctx, tc.uid, a)
		check(t, err)
		if p.Eligible != tc.eligible || len(p.Available) != tc.available {
			t.Fatalf("progress %d %+v", tc.uid, p)
		}
		if !p.Eligible && (p.Mode != "existing_only" || p.Next != nil || p.Offer != nil || p.Spend != 0 || p.Streak != 0) {
			t.Fatal(p)
		}
	}
	for _, uid := range []int{1, 2, 3} {
		buy(t, db, uid, 900, a.AddDate(0, 1, 0))
	}
	for range 2 {
		check(t, s.SyncRewards(ctx, time.Date(2027, 2, 1, 0, 0, 0, 0, d.Beijing)))
	}
	for _, tc := range []struct {
		uid   int
		count int64
	}{{1, 1}, {2, 0}, {3, 2}} {
		var n int64
		check(t, db.Model(&d.Reward{}).Where("user_id=?", tc.uid).Count(&n).Error)
		if n != tc.count {
			t.Fatalf("uid %d got %d rewards, want %d", tc.uid, n, tc.count)
		}
	}
	cs, err := s.AvailableRewards(1, old.ExpiresAt.Add(-time.Second))
	check(t, err)
	if len(cs) != 1 || cs[0].ID != old.CouponID || !cs[0].EndsAt.Equal(old.ExpiresAt) {
		t.Fatal(cs)
	}
	cs, err = s.AvailableRewards(1, old.ExpiresAt)
	check(t, err)
	if len(cs) != 0 {
		t.Fatal("expired reward")
	}
	check(t, db.Exec("UPDATE orders SET status='refunded' WHERE user_id=1").Error)
	check(t, s.SyncRewards(ctx, a.Add(time.Hour)))
	cs, err = s.AvailableRewards(1, a.Add(time.Hour))
	check(t, err)
	if len(cs) != 0 {
		t.Fatal("refunded reward")
	}
}

func reminderFixture(t *testing.T) (*gorm.DB, *store.Store, d.Reward) {
	db, s := fixture(t)
	check(t, db.AutoMigrate(&d.RewardReminder{}))
	check(t, db.Exec("ALTER TABLE users ADD COLUMN email_verified_at datetime").Error)
	check(t, db.Exec("UPDATE users SET email_verified_at=?", d.RewardStart.UTC()).Error)
	a := d.RewardStart.Add(13*time.Hour + 12*time.Minute + 45*time.Second)
	buy(t, db, 1, 130, a)
	check(t, s.SyncRewards(t.Context(), a))
	var r d.Reward
	check(t, db.First(&r).Error)
	return db, s, r
}
func TestRewardExtensionSafety(t *testing.T) {
	for _, how := range []string{"available", "held", "expired", "withdrawn", "disabled", "rollback", "agent"} {
		t.Run(how, func(t *testing.T) {
			db, s, r := reminderFixture(t)
			old := r.IssuedAt.Add(31 * 24 * time.Hour)
			check(t, db.Exec("update coupon_rewards set expires_at=?,mail_state='sent',attempts=1,sent_at=issued_at", old).Error)
			check(t, db.Exec("update coupons set ends_at=?", old).Error)
			now := r.IssuedAt.Add(time.Hour)
			switch how {
			case "held":
				check(t, db.Exec("update coupons set used_count=1").Error)
			case "expired":
				now = old
			case "withdrawn":
				check(t, db.Exec("update coupon_rewards set revoked_at=?", now).Error)
			case "disabled":
				check(t, db.Exec("update coupons set is_active=0").Error)
			case "agent":
				check(t, db.Exec("insert into user_product_prices values (1,125,119.99)").Error)
			case "rollback":
				check(t, db.Exec("create trigger fail_extension before update of expires_at on coupon_rewards begin select raise(abort, 'fixture');end").Error)
			}
			for range 2 {
				err := s.SyncRewards(t.Context(), now)
				if how == "rollback" {
					if err == nil {
						t.Fatal("expected rollback")
					}
				} else {
					check(t, err)
				}
			}
			var cp d.Coupon
			var got d.Reward
			check(t, db.First(&cp).Error)
			check(t, db.First(&got).Error)
			want := old
			if how == "available" {
				want = time.Date(2027, 2, 5, 23, 59, 59, 999999999, d.Beijing)
			}
			if !got.ExpiresAt.Equal(want) || !cp.EndsAt.Equal(want) || got.MailState != "sent" || got.Attempts != 1 || got.CouponID != r.CouponID || !got.IssuedAt.Equal(r.IssuedAt) {
				t.Fatal("changed identity or unexpected expiry", got.ExpiresAt, cp.EndsAt)
			}
			if how == "held" {
				check(t, db.Exec("update coupons set used_count=0").Error)
				check(t, s.SyncRewards(t.Context(), now))
				check(t, db.First(&got).Error)
				if !got.ExpiresAt.Equal(r.ExpiresAt) {
					t.Fatal("not extended after release")
				}
			}
			if how == "available" {
				for _, c := range []struct {
					at    time.Time
					count int
				}{{old, 1}, {want.Add(-time.Second), 1}, {want, 0}} {
					cs, e := s.AvailableRewards(1, c.at)
					check(t, e)
					if len(cs) != c.count {
						t.Fatal(c)
					}
				}
			}
		})
	}
}
func TestRewardReminderOnce(t *testing.T) {
	db, s, r := reminderFixture(t)
	at := time.Date(2027, 1, 29, 10, 0, 0, 0, d.Beijing)
	n := 0
	send := func(to string, got d.Reward) (bool, error) {
		if to != "test@example.com" || got.ID != r.ID {
			t.Fatal("wrong recipient")
		}
		n++
		check(t, s.MailRewardReminders(t.Context(), at, func(string, d.Reward) (bool, error) { t.Fatal("replayed in flight"); return false, nil }))
		return false, nil
	}
	for _, p := range []struct {
		when time.Time
		want int
	}{{at.Add(-time.Second), 0}, {at, 1}, {at.Add(time.Minute), 1}, {r.ExpiresAt.Add(-time.Hour), 1}, {r.ExpiresAt, 1}} {
		check(t, store.New(db).MailRewardReminders(t.Context(), p.when, send))
		if n != p.want {
			t.Fatal(p.when, n)
		}
	}
	var j d.RewardReminder
	check(t, db.First(&j).Error)
	if j.State != "sent" || j.SentAt == nil || j.Attempts != 1 {
		t.Fatal(j)
	}
	var old d.Reward
	check(t, db.First(&old).Error)
	if old.MailState != r.MailState || old.Attempts != r.Attempts {
		t.Fatal("receipt overwritten")
	}
}
func TestRewardReminderExclusions(t *testing.T) {
	for _, sql := range []string{"update coupons set used_count=1", "update coupons set is_active=0", "update coupon_rewards set revoked_at=issued_at", "update users set email_verified_at=null", "update users set status='disabled'", "update orders set status='refunded'", "insert into user_product_prices values(1,30,110)", "update coupons set deleted_at=starts_at", "update coupon_rewards set expires_at=issued_at"} {
		db, s, r := reminderFixture(t)
		check(t, db.Exec(sql).Error)
		check(t, s.MailRewardReminders(t.Context(), d.ReminderFrom(r.ExpiresAt), func(string, d.Reward) (bool, error) { t.Fatal(sql); return false, nil }))
	}
}
func TestRewardReminderFailures(t *testing.T) {
	for _, kind := range []string{"ambiguous", "retry", "quota", "late"} {
		t.Run(kind, func(t *testing.T) {
			db, s, r := reminderFixture(t)
			at := d.ReminderFrom(r.ExpiresAt)
			n := 0
			send := func(string, d.Reward) (bool, error) {
				n++
				if n > 1 || kind == "late" {
					return false, nil
				}
				if kind == "quota" {
					return true, d.ErrMailQuota
				}
				return kind == "retry", errors.New("transport")
			}
			if kind == "late" {
				at = at.Add(48 * time.Hour)
			}
			e := s.MailRewardReminders(t.Context(), at, send)
			if (e == nil) != (kind == "late") {
				t.Fatal(e)
			}
			check(t, s.MailRewardReminders(t.Context(), at.Add(45*time.Second), send))
			if n != 1 {
				t.Fatal(n)
			}
			check(t, s.MailRewardReminders(t.Context(), at.Add(time.Minute), send))
			if kind == "quota" && n != 1 {
				t.Fatal(n)
			}
			check(t, s.MailRewardReminders(t.Context(), at.Add(24*time.Hour), send))
			var j d.RewardReminder
			check(t, db.First(&j).Error)
			if kind == "ambiguous" && (n != 1 || j.State != "review") || kind == "late" && n != 1 || (kind == "quota" || kind == "retry") && (n != 2 || j.State != "sent") {
				t.Fatal(n, j)
			}
		})
	}
}
func TestRewardProgressMatchesGrants(t *testing.T) {
	db, s := fixture(t)
	ctx := t.Context()
	dec := d.RewardStart
	jan := time.Date(2027, 1, 3, 11, 0, 0, 0, d.Beijing)
	read := func(u uint, at time.Time) d.RewardProgress {
		p, e := s.RewardProgress(ctx, u, at)
		check(t, e)
		return p
	}
	p := read(1, dec)
	if p.Mode != "first" || p.Next.Face != 200 || p.Remaining != 5000 || p.Offer != nil {
		t.Fatal(p)
	}
	buy(t, db, 1, 130, dec)
	if read(1, dec).Mode != "issuing" {
		t.Fatal("first")
	}
	check(t, s.SyncRewards(ctx, dec))
	buy(t, db, 1, 550, dec.Add(time.Hour))
	p = read(1, dec.Add(2*time.Hour))
	if p.Mode != "issued" || p.Next != nil || p.Spend != 68000 || p.Offer.Face != 500 || len(p.Available) != 1 {
		t.Fatal(p)
	}
	if read(2, dec).Spend != 0 {
		t.Fatal("other user")
	}
	p = read(1, jan)
	if p.Spend != 0 || p.Streak != 0 || p.Next.Face != 400 {
		t.Fatal(p)
	}
	buy(t, db, 1, 398, jan)
	p = read(1, jan)
	if p.Streak != 2 || p.Mode != "monthly" || p.Offer.Face != 700 || p.Offer.Base != 500 || p.Offer.Bonus != 200 || p.Next.Face != 1200 || p.Remaining != 10200 || p.Next.Minimum != 20000 {
		t.Fatal(p)
	}
	check(t, db.Exec("update orders set status='partially_refunded',refunded_amount=110 where total_amount=398").Error)
	p = read(1, jan)
	if p.Spend != 28800 || p.Offer.Face != 500 || p.Remaining != 1200 {
		t.Fatal(p)
	}
	check(t, s.SyncRewards(ctx, jan.AddDate(0, 1, 0)))
	var r d.Reward
	check(t, db.Where("period='2027-01'").First(&r).Error)
	if r.Face() != p.Offer.Face || r.Minimum != p.Offer.Minimum {
		t.Fatal(r)
	}
	buy(t, db, 2, 10, dec)
	buy(t, db, 2, 3000, jan)
	if x := read(2, jan); x.Next != nil || x.Offer.Face != 2700 {
		t.Fatal(x)
	}
	check(t, db.Exec("insert into user_product_prices values(1,30,119.99)").Error)
	if x := read(1, jan); x.Eligible || x.Spend > 0 || x.Offer != nil || x.Next != nil {
		t.Fatal(x)
	}
	buy(t, db, 3, 110, dec.Add(-time.Minute))
	buy(t, db, 3, 50, dec)
	if x := read(3, dec); x.Mode != "monthly" || x.Offer.Face != 200 {
		t.Fatal(x)
	}
}
