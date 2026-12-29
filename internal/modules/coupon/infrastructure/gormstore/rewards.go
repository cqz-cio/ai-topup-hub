package gormstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/constants"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	"github.com/dujiao-next/internal/shared/jsonslice"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/telegramidentity"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"net/mail"
	"strings"
	"time"
)

// Shop product 30 = Plus redemption; 125 = Plus account. Never use the
// public price or a discounted checkout price to classify a customer.
func (s *Store) agent(uid uint) (bool, error) {
	var count int64
	err := s.db.Table("user_product_prices").Where("user_id = ? AND product_id IN ? AND price_amount < ?", uid, []uint{30, 125}, 120).Count(&count).Error
	return count > 0, err
}

type periodStats struct {
	hasOrder   bool
	giftNet    int64
	historyNet int64
	totals     map[string]int64
	firstMonth string
	first      int64
}
type payment struct {
	PaidAt time.Time
	Status string
	Net    int64
}

func (s *Store) history(uid uint, now time.Time) (periodStats, error) {
	var orders []payment
	// Only paid root orders; child lines, wallet topups and customer fees never
	// increase the basis. Parent refunds and refund records describe the same money.
	err := s.db.Raw(`SELECT o.paid_at,o.status,ROUND(o.total_amount*100) -
 CASE WHEN COALESCE(o.refunded_amount,0)>COALESCE(r.principal,0) THEN ROUND(o.refunded_amount*100) ELSE ROUND(COALESCE(r.principal,0)*100) END AS net
 FROM orders o LEFT JOIN (SELECT order_id,SUM(amount) principal FROM order_refund_records WHERE deleted_at IS NULL GROUP BY order_id) r ON r.order_id=o.id
 WHERE o.user_id=? AND o.paid_at IS NOT NULL AND o.deleted_at IS NULL AND o.parent_id IS NULL AND o.reseller_id IS NULL AND o.currency='CNY'
 AND o.status IN ('delivered','completed','partially_refunded','refunded') ORDER BY o.paid_at,o.id`, uid).Scan(&orders).Error
	st := periodStats{hasOrder: len(orders) > 0, totals: map[string]int64{}}
	if err != nil {
		return st, err
	}
	for i, o := range orders {
		if !o.PaidAt.IsZero() && !o.PaidAt.After(d.HistoryCutoff) && !o.PaidAt.After(now) && o.Status != "refunded" && o.Net > 0 {
			st.historyNet += o.Net
		}
		if !o.PaidAt.Before(d.GiftStart) && !o.PaidAt.After(d.GiftCutoff) && !o.PaidAt.After(now) && o.Status != "refunded" && o.Net > 0 {
			st.giftNet += o.Net
		}
		if o.PaidAt.Before(d.RewardStart) || o.PaidAt.After(now) || o.Status == "refunded" || o.Net <= 0 {
			continue
		}
		m := o.PaidAt.In(d.Beijing).Format("2006-01")
		st.totals[m] += o.Net
		if i == 0 {
			st.firstMonth = m
			st.first = o.Net
		}
	}
	return st, nil
}
func (st periodStats) award(m time.Time) (d.Reward, bool) {
	period := m.Format("2006-01")
	if period == st.firstMonth {
		if r, ok := d.Entitlement(0, period, d.Welcome, st.first, 1); ok {
			return r, true
		}
	}
	n := 0
	for t := m; st.totals[t.Format("2006-01")] > 0; t = t.AddDate(0, -1, 0) {
		n++
	}
	return d.Entitlement(0, period, d.Monthly, st.totals[period], n)
}
func (st periodStats) covers(r d.Reward) bool {
	if r.IsGift() {
		return r.Period == d.GiftPeriod && r.FirstOwner == nil && r.Base == 500 && r.Bonus == 0 && r.Minimum == 10000 && st.giftSpend(r.Kind) > 0
	}
	m, err := time.ParseInLocation("2006-01", r.Period, d.Beijing)
	if err != nil {
		return false
	}
	actual, ok := st.award(m)
	return ok && actual.Kind == r.Kind && actual.Face() >= r.Face()
}
func moneyFromCents(n int64) money.Amount { return money.FromDecimal(decimal.New(n, -2)) }

// Keep issuance separate from agent exclusions: an X customer's existing
// rewards are still subject to normal ownership, expiry, usage and refunds.
func (s *Store) xCustomer(uid uint) (bool, error) {
	var user struct{ XPricing bool }
	err := s.db.Table("users").Select("x_pricing").Where("id=? AND deleted_at IS NULL", uid).Take(&user).Error
	return user.XPricing, err
}

func (s *Store) issue(r d.Reward, uid uint, now time.Time) error {
	if x, err := s.xCustomer(uid); err != nil {
		return err
	} else if x {
		return errors.New("customer is not eligible for new rewards")
	}
	// A unique violation rolls back BOTH the coupon and the mail claim.
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	r.UserID = uid
	if r.Kind == d.Welcome {
		r.FirstOwner = &uid
	}
	r.IssuedAt = now
	r.ExpiresAt = d.RewardDeadline(now)
	r.MailState = "pending"
	if r.RetryAt.IsZero() {
		r.RetryAt = now
	}
	// Empty manual scope intentionally fails closed, including on an older binary.
	cp := d.Coupon{Code: d.RewardPrefix + hex.EncodeToString(random[:]), Type: constants.CouponTypeFixed,
		Value: moneyFromCents(r.Face()), MinAmount: moneyFromCents(r.Minimum), MaxDiscount: moneyFromCents(r.Face()),
		UsageLimit: 1, PerUserLimit: 1, DisabledWholesalePrice: true, PaymentRoles: jsonslice.Strings{constants.PaymentRoleMember},
		ScopeType: constants.ScopeTypeProduct, ScopeRefIDs: "[]", StartsAt: &r.IssuedAt, EndsAt: &r.ExpiresAt, IsActive: true}
	if err := s.db.Create(&cp).Error; err != nil {
		return err
	}
	r.CouponID = cp.ID
	return s.db.Create(&r).Error
}
func monthOf(t time.Time) time.Time {
	t = t.In(d.Beijing)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, d.Beijing)
}
func (s *Store) reconcile(uid uint, now time.Time) error {
	excluded, err := s.agent(uid)
	if err != nil {
		return err
	}
	st, err := s.history(uid, now)
	if err != nil {
		return err
	}
	x, err := s.xCustomer(uid)
	if err != nil {
		return err
	}
	var grants []d.Reward
	if err = s.db.Where("user_id = ?", uid).Find(&grants).Error; err != nil {
		return err
	}
	issued := map[string]bool{}
	welcomeSent := false
	for _, r := range grants {
		issued[r.Period] = true
		if r.Kind == d.Welcome {
			welcomeSent = true
		}
		if !r.Current(now) {
			continue
		}
		if !excluded && st.covers(r) {
			if x {
				continue
			} // Preserve the original expiry of existing X rewards.
			if err := s.extendLegacy(r, now); err != nil {
				return err
			}
			continue
		}
		if err = s.db.Model(&d.Reward{}).Where("id = ? AND revoked_at IS NULL", r.ID).Update("revoked_at", now).Error; err != nil {
			return err
		}
		if err = s.db.Model(&d.Coupon{}).Where("id = ?", r.CouponID).Update("is_active", false).Error; err != nil {
			return err
		}
	}
	if excluded || x {
		return nil
	}
	current := monthOf(now)
	for _, m := range []time.Time{current.AddDate(0, -1, 0), current} {
		key := m.Format("2006-01")
		if issued[key] || st.totals[key] == 0 {
			continue
		}
		r, ok := st.award(m)
		if !ok || r.Kind == d.Welcome && welcomeSent || r.Kind == d.Monthly && m.Equal(current) {
			continue
		}
		if err = s.issue(r, uid, now); err != nil {
			return err
		}
	}
	return nil
}

// SyncRewards is a catch-up scan, not a midnight-only timer. Historical months
// count only towards customer age or the running streak, never a second award.
func (s *Store) SyncRewards(ctx context.Context, now time.Time) error {
	if now.Before(d.RewardStart) {
		return nil
	}
	db := s.db.WithContext(ctx)
	since := monthOf(now).AddDate(0, -1, 0)
	if since.Before(d.RewardStart) {
		since = d.RewardStart
	}
	var ids []uint
	err := db.Raw(`SELECT DISTINCT u.id FROM users u JOIN (
 SELECT user_id FROM orders WHERE parent_id IS NULL AND reseller_id IS NULL AND deleted_at IS NULL AND paid_at>=? AND status IN ('delivered','completed','partially_refunded')
 UNION SELECT user_id FROM coupon_rewards WHERE expires_at>? AND revoked_at IS NULL
 ) a ON u.id=a.user_id WHERE u.status='active' AND u.deleted_at IS NULL AND u.id>0`, since.UTC().Add(-24*time.Hour), now.UTC()).Scan(&ids).Error
	if err != nil {
		return err
	}
	var last error
	for _, uid := range ids {
		if err = ctx.Err(); err != nil {
			return err
		}
		if e := db.Transaction(func(tx *gorm.DB) error { return New(tx).reconcile(uid, now.UTC()) }); e != nil {
			last = e
		}
	}
	return last
}

// AvailableRewards runs again on the order transaction, after reading the
// locked coupon. Never trust a code, the browser, or a cached quote.
func (s *Store) AvailableRewards(uid uint, now time.Time) ([]d.Coupon, error) {
	if uid == 0 {
		return nil, nil
	}
	var grants []d.Reward
	if err := s.db.Where("user_id=? AND revoked_at IS NULL AND expires_at>?", uid, now.UTC()).Find(&grants).Error; err != nil {
		return nil, err
	}
	if len(grants) == 0 {
		return nil, nil
	}
	if block, err := s.agent(uid); err != nil || block {
		return nil, err
	}
	st, err := s.history(uid, now)
	if err != nil {
		return nil, err
	}
	valid := map[uint]d.Reward{}
	ids := []uint{}
	for _, r := range grants {
		if r.Current(now) && st.covers(r) {
			ids = append(ids, r.CouponID)
			valid[r.CouponID] = r
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var cs []d.Coupon
	if err = s.db.Where("id IN ? AND is_active=? AND deleted_at IS NULL AND used_count=0", ids, true).Order("value DESC,ends_at ASC,id").Find(&cs).Error; err != nil {
		return nil, err
	}
	out := cs[:0]
	for _, c := range cs {
		r := valid[c.ID]
		if d.Reserved(c.Code) && c.UsageLimit == 1 && c.PerUserLimit == 1 && c.StartsAt != nil && c.EndsAt != nil && !now.Before(*c.StartsAt) && now.Before(*c.EndsAt) && c.Value.Decimal.Equal(decimal.New(r.Face(), -2)) && c.MinAmount.Decimal.Equal(decimal.New(r.Minimum, -2)) {
			out = append(out, c)
		}
	}
	return out, nil
}

// Return retry=true only for a definitive non-delivery before SMTP acceptance.
// Ambiguous sends stay for manual review. Sending outside the DB transaction
// avoids blocking checkout and never retries an accepted message after a crash.
type RewardSender func(to string, r d.Reward) (retry bool, err error)

func (s *Store) MailRewards(ctx context.Context, now time.Time, send RewardSender) error {
	db := s.db.WithContext(ctx)
	now = now.UTC()
	var batch []d.Reward
	if err := db.Where("mail_state=? AND retry_at<=? AND expires_at>? AND revoked_at IS NULL", "pending", now, now).
		Where("EXISTS (SELECT 1 FROM coupons c WHERE c.id=coupon_rewards.coupon_id AND c.is_active AND c.deleted_at IS NULL AND c.used_count=0)").
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id=coupon_rewards.user_id AND u.status='active' AND u.deleted_at IS NULL)").
		Order("id").Limit(20).Find(&batch).Error; err != nil {
		return err
	}
	var failed, giftSent bool
	for _, r := range batch {
		if r.IsGift() && giftSent {
			continue
		}
		var to string
		err := db.Transaction(func(tx *gorm.DB) error {
			var user struct{ Email string }
			if err := tx.Table("users").Select("email").Where("id=? AND status='active' AND deleted_at IS NULL", r.UserID).Take(&user).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			coupons, err := New(tx).AvailableRewards(r.UserID, now)
			if err != nil {
				return err
			}
			for _, cp := range coupons {
				if cp.ID != r.CouponID {
					continue
				}
				if user.Email == "" {
					return tx.Model(&d.Reward{}).Where("id=? AND mail_state='pending'", r.ID).Update("mail_state", "review").Error
				}
				claim := tx.Model(&d.Reward{}).Where("id=? AND mail_state='pending' AND revoked_at IS NULL AND attempts=? AND retry_at<=?", r.ID, r.Attempts, now).Updates(map[string]any{"mail_state": "sending", "attempts": r.Attempts + 1})
				if claim.Error != nil {
					return claim.Error
				}
				if claim.RowsAffected == 1 {
					to = user.Email
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if to == "" {
			continue
		}
		if r.IsGift() {
			giftSent = true
		}
		retry, e := send(to, r)
		if errors.Is(e, d.ErrMailQuota) {
			// The server explicitly refused this message. Back off the entire
			// reward outbox, preserving capacity for normal transactional mail.
			delay := now.Add(24 * time.Hour)
			err := db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(&d.Reward{}).Where("id=? AND mail_state='sending'", r.ID).Updates(map[string]any{"mail_state": "pending", "retry_at": delay}).Error; err != nil {
					return err
				}
				return tx.Model(&d.Reward{}).Where("mail_state='pending' AND revoked_at IS NULL AND expires_at>? AND retry_at<?", now, delay).Update("retry_at", delay).Error
			})
			if err != nil {
				return err
			}
			return d.ErrMailQuota
		}
		changes := map[string]any{"mail_state": "sent", "sent_at": now}
		if e != nil {
			failed = true
			changes = map[string]any{"mail_state": "review"}
			if retry && r.Attempts < 6 {
				changes["mail_state"] = "pending"
				changes["retry_at"] = now.Add(time.Minute << r.Attempts)
			}
		}
		result := db.Model(&d.Reward{}).Where("id=? AND mail_state='sending'", r.ID).Updates(changes)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("reward mail claim changed")
		}
	}
	if failed {
		return errors.New("some reward emails require retry or review")
	}
	return nil
}

func (st periodStats) giftSpend(kind string) int64 {
	switch kind {
	case d.DecemberGift:
		return st.giftNet
	case d.HistoryGift:
		return st.historyNet
	}
	return 0
}

func (s *Store) IssueDecemberGift(ctx context.Context, now time.Time, expected int) error {
	return s.issueGiftBatch(ctx, now, expected, d.DecemberGift, d.GiftCutoff, 10)
}
func (s *Store) IssueHistoryGift(ctx context.Context, now time.Time, expected int) error {
	return s.issueGiftBatch(ctx, now, expected, d.HistoryGift, d.HistoryCutoff, 16)
}

// Both waves share the same per-user period key, even for used or revoked grants.
// A replay cannot enlarge a completed batch.
func (s *Store) issueGiftBatch(ctx context.Context, now time.Time, expected int, kind string, cutoff time.Time, maxCount int) error {
	if now.Before(cutoff) || !now.Before(d.RewardStart.AddDate(0, 0, 1)) || expected < 1 || expected > maxCount {
		return errors.New("gift window or headcount mismatch")
	}
	now = now.UTC()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing int64
		if err := tx.Model(&d.Reward{}).Where("kind=?", kind).Count(&existing).Error; err != nil {
			return err
		}
		if existing != 0 {
			if int(existing) == expected {
				return nil
			}
			return errors.New("incomplete previous campaign")
		}
		var users []struct {
			ID              uint
			Email           string
			EmailVerifiedAt *time.Time
		}
		if err := tx.Table("users").Select("id,email,email_verified_at").
			Where("x_pricing = FALSE AND status='active' AND deleted_at IS NULL AND id>0 AND id IN (SELECT user_id FROM orders WHERE parent_id IS NULL AND reseller_id IS NULL AND deleted_at IS NULL AND paid_at IS NOT NULL AND currency='CNY' AND status IN ('delivered','completed','partially_refunded'))").
			Where("NOT EXISTS (SELECT 1 FROM coupon_rewards r LEFT JOIN users prior ON prior.id=r.user_id WHERE r.period=? AND (r.user_id=users.id OR lower(trim(prior.email))=lower(trim(users.email))))", d.GiftPeriod).
			Order("id").Scan(&users).Error; err != nil {
			return err
		}
		shop := New(tx)
		seen := make(map[string]bool)
		for _, u := range users {
			blocked, err := shop.agent(u.ID)
			if err != nil {
				return err
			}
			if blocked {
				continue
			}
			st, err := shop.history(u.ID, now)
			if err != nil {
				return err
			}
			spend := st.giftSpend(kind)
			if spend == 0 {
				continue
			}
			addr, err := mail.ParseAddress(u.Email)
			key := strings.ToLower(u.Email)
			if err != nil || addr.Address != u.Email || u.EmailVerifiedAt == nil || telegramidentity.IsPlaceholderEmail(u.Email) || seen[key] {
				return errors.New("gift audience email mismatch")
			}
			r := d.Reward{Kind: kind, Period: d.GiftPeriod, Spend: spend, Minimum: 10000, Base: 500, RetryAt: now.Add(time.Duration(len(seen)) * 10 * time.Second)}
			seen[key] = true
			if err = shop.issue(r, u.ID, now); err != nil {
				return err
			}
		}
		if len(seen) != expected {
			return errors.New("gift audience changed")
		}
		return nil
	})
}

// Called inside the same per-member transaction as reconciliation. A held
// coupon is reconsidered if checkout releases it while it is still valid.
func (s *Store) extendLegacy(r d.Reward, now time.Time) error {
	if !r.Current(now) || !r.ExpiresAt.Equal(r.IssuedAt.Add(31*24*time.Hour)) {
		return nil
	}
	var cp d.Coupon
	err := s.db.Where("id=? AND is_active=? AND deleted_at IS NULL AND used_count=0", r.CouponID, true).Take(&cp).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !d.Reserved(cp.Code) || cp.EndsAt == nil || !cp.EndsAt.Equal(r.ExpiresAt) || cp.StartsAt == nil || !cp.StartsAt.Equal(r.IssuedAt) || cp.UsageLimit != 1 || cp.PerUserLimit != 1 {
		return nil
	}
	until := d.RewardDeadline(r.IssuedAt)
	change := s.db.Model(&d.Coupon{}).Where("id=? AND used_count=0 AND deleted_at IS NULL AND is_active=?", cp.ID, true).UpdateColumn("ends_at", until)
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return errors.New("coupon changed during extension")
	}
	change = s.db.Model(&d.Reward{}).Where("id=? AND revoked_at IS NULL", r.ID).UpdateColumn("expires_at", until)
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return errors.New("reward changed during extension")
	}
	return nil
}

func (s *Store) RewardProgress(ctx context.Context, uid uint, now time.Time) (d.RewardProgress, error) {
	var p d.RewardProgress
	if uid == 0 || now.Before(d.RewardStart) {
		return p, nil
	}
	s = New(s.db.WithContext(ctx))
	ignored, err := s.agent(uid)
	if err != nil || ignored {
		return p, err
	}
	x, err := s.xCustomer(uid)
	if err != nil {
		return p, err
	}
	if x {
		p.Mode = "existing_only"
		return s.fillAvailable(p, uid, now)
	}
	st, err := s.history(uid, now)
	if err != nil {
		return p, err
	}
	m := monthOf(now)
	p.Period = m.Format("2006-01")
	p.Eligible = true
	p.Mode = "monthly"
	p.Spend = st.totals[p.Period]
	for t := m; st.totals[t.Format("2006-01")] > 0; t = t.AddDate(0, -1, 0) {
		p.Streak++
	}
	// A customer with no spend yet may continue the previous month's streak.
	projected := p.Streak
	if p.Spend == 0 {
		projected = 1
		for t := m.AddDate(0, -1, 0); st.totals[t.Format("2006-01")] > 0; t = t.AddDate(0, -1, 0) {
			projected++
		}
	}
	var grant d.Reward
	if err = s.db.Where("user_id=? AND period=?", uid, p.Period).Limit(1).Find(&grant).Error; err != nil {
		return p, err
	}
	switch {
	case grant.ID != 0:
		p.Mode = "issued"
		if grant.RevokedAt != nil || !st.covers(grant) {
			p.Mode = "revoked"
		} else {
			p.Offer = d.OfferFor(grant)
		}
	case !st.hasOrder:
		p.Mode = "first"
		p.Forecast(d.Welcome)
	default:
		reward, ok := st.award(m)
		if ok {
			p.Offer = d.OfferFor(reward)
		}
		if ok && reward.Kind == d.Welcome {
			p.Mode = "issuing"
		} else {
			actual := p.Streak
			p.Streak = projected
			p.Forecast(d.Monthly)
			p.Streak = actual
		}
	}
	return s.fillAvailable(p, uid, now)
}

func (s *Store) fillAvailable(p d.RewardProgress, uid uint, now time.Time) (d.RewardProgress, error) {
	cs, err := s.AvailableRewards(uid, now)
	if err != nil {
		return d.RewardProgress{}, err
	}
	p.Available = make([]d.WalletReward, 0, len(cs))
	for _, c := range cs {
		p.Available = append(p.Available, d.WalletReward{Minimum: c.MinAmount.Decimal.Shift(2).IntPart(), Face: c.Value.Decimal.Shift(2).IntPart(), Until: c.EndsAt.In(d.Beijing).Format("2006-01-02 15:04:05")})
	}
	return p, nil
}

// One reminder per scan. The original notice has priority. Claim before
// SMTP and never retry an ambiguous result or an interrupted send.
func (s *Store) MailRewardReminders(ctx context.Context, at time.Time, send RewardSender) error {
	now := at.UTC()
	day := at.In(d.Beijing)
	// Include coupons until the end of the seventh day, or sixth before 10am.
	n := 7
	if day.Hour() < 10 {
		n = 6
	}
	horizon := time.Date(day.Year(), day.Month(), day.Day()+n+1, 0, 0, 0, 0, d.Beijing).UTC()
	db := s.db.WithContext(ctx)
	var batch []d.Reward
	err := db.Table("coupon_rewards AS r").Select("r.*").
		Joins("JOIN coupons c ON c.id=r.coupon_id AND c.is_active=? AND c.used_count=0 AND c.deleted_at IS NULL", true).
		Joins("JOIN users u ON u.id=r.user_id AND u.status='active' AND u.deleted_at IS NULL AND u.email_verified_at IS NOT NULL").
		Joins("LEFT JOIN coupon_reward_reminders m ON m.reward_id=r.id").
		Where("r.revoked_at IS NULL AND r.expires_at>? AND r.expires_at<? AND (m.reward_id IS NULL OR (m.state='pending' AND m.retry_at<=?))", now, horizon, now).
		Where("NOT EXISTS (SELECT 1 FROM user_product_prices p WHERE p.user_id=r.user_id AND p.product_id IN (30,125) AND p.price_amount<120)").
		Order("r.expires_at,r.id").Limit(25).Find(&batch).Error
	if err != nil {
		return err
	}
	for _, r := range batch {
		if now.Before(d.ReminderFrom(r.ExpiresAt)) || !r.Current(now) {
			continue
		}
		var target string
		var job d.RewardReminder
		err = db.Transaction(func(tx *gorm.DB) error {
			var recipient struct{ Email string }
			if e := tx.Table("users").Select("email").Where("id=? AND email_verified_at IS NOT NULL AND deleted_at IS NULL AND status='active'", r.UserID).Limit(1).Find(&recipient).Error; e != nil {
				return e
			}
			if recipient.Email == "" {
				return nil
			}
			options, e := New(tx).AvailableRewards(r.UserID, now)
			if e != nil {
				return e
			}
			for _, c := range options {
				if c.ID != r.CouponID || !c.EndsAt.Equal(r.ExpiresAt) {
					continue
				}
				job = d.RewardReminder{RewardID: r.ID, State: "pending", RetryAt: now}
				if e = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job).Error; e != nil {
					return e
				}
				res := tx.Model(&d.RewardReminder{}).Where("reward_id=? AND state='pending' AND retry_at<=?", r.ID, now).Updates(map[string]any{"state": "sending", "attempts": gorm.Expr("attempts+1")})
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return nil
				}
				target = recipient.Email
				return tx.First(&job, "reward_id=?", r.ID).Error
			}
			return nil
		})
		if err != nil {
			return err
		}
		if target == "" {
			continue
		}
		retry, cause := send(target, r)
		updates := map[string]any{"state": "sent", "sent_at": now}
		if cause != nil {
			updates = map[string]any{"state": "review"}
			if errors.Is(cause, d.ErrMailQuota) {
				updates = map[string]any{"state": "pending", "retry_at": now.Add(24 * time.Hour)}
			} else if retry && job.Attempts <= 6 {
				updates = map[string]any{"state": "pending", "retry_at": now.Add(time.Minute << (job.Attempts - 1))}
			}
		}
		res := db.Model(&d.RewardReminder{}).Where("reward_id=? AND state='sending' AND attempts=?", r.ID, job.Attempts).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("reminder claim changed")
		}
		return cause
	}
	return nil
}
