package gormstore

import (
	"time"

	"github.com/dujiao-next/internal/constants"
	d "github.com/dujiao-next/internal/modules/payment/domain"
	"gorm.io/gorm/clause"
)

// Only called through the order-locked transaction. This short DB critical
// section also serializes overlapping price bands on different app instances.
// No gateway call or customer wait is allowed while holding the allocator row.
func (s *Store) LockXRPool(now time.Time) ([]d.XRPayAmountHold, []d.XRPayWaiter, error) {
	db := s.db
	lock := d.XRPayCheckout{Key: "~amounts", Until: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&lock).Error; err != nil {
		return nil, nil, err
	}
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&lock, "key = ?", lock.Key).Error; err != nil {
		return nil, nil, err
	}
	if err := db.Where("until <= ? AND order_id > 0", now).Delete(&d.XRPayCheckout{}).Error; err != nil {
		return nil, nil, err
	}
	if err := db.Where("until <= ? OR NOT EXISTS (SELECT 1 FROM orders o WHERE o.id=xrpay_waiters.order_id AND o.status=? AND o.deleted_at IS NULL AND (o.expires_at IS NULL OR o.expires_at>?))", now, constants.OrderStatusPendingPayment, now).Delete(&d.XRPayWaiter{}).Error; err != nil {
		return nil, nil, err
	}
	var holds []d.XRPayAmountHold
	err := db.Where("until > ?", now).Where("NOT EXISTS (SELECT 1 FROM payments p WHERE p.id=xrpay_amount_holds.payment_id AND p.status=? AND p.deleted_at IS NULL AND p.xr_pay_receipt_hash IS NOT NULL AND p.xr_pay_receipt_hash<>'' AND COALESCE(p.exception_code,'')='')", constants.PaymentStatusSuccess).Find(&holds).Error
	if err != nil {
		return nil, nil, err
	}
	var q []d.XRPayWaiter
	err = db.Order("id ASC").Find(&q).Error
	return holds, q, err
}
func (s *Store) SaveXRWaiter(w *d.XRPayWaiter) error {
	if w.ID == 0 {
		return s.db.Create(w).Error
	}
	return s.db.Model(w).Select("offered", "until").Updates(w).Error
}
func (s *Store) DropXRWaiter(order uint) error {
	return s.db.Where("order_id = ?", order).Delete(&d.XRPayWaiter{}).Error
}

// Exclude superseded payments, failed creations and verified receipts.
func (s *Store) XRTimeoutCooldown(actor string, now time.Time) (time.Time, error) {
	var expired []d.Payment
	err := s.db.Select("expired_at").Where("xr_pay_actor = ? AND superseded_at IS NULL AND expired_at > ? AND expired_at <= ? AND status IN ? AND (qr_code <> '' OR pay_url <> '')",
		actor, now.Add(-20*time.Minute), now, []string{constants.PaymentStatusPending, constants.PaymentStatusExpired}).
		Order("expired_at DESC").Limit(3).Find(&expired).Error
	if err != nil || len(expired) < 3 {
		return time.Time{}, err
	}
	// Honor the full advertised pause after the third expiry, even if the
	// first expiry moves outside the rolling window while the buyer waits.
	if !expired[0].ExpiredAt.Add(10*time.Minute).After(now) || expired[0].ExpiredAt.Sub(*expired[2].ExpiredAt) > 10*time.Minute {
		return time.Time{}, nil
	}
	var count int64
	err = s.db.Model(&d.Payment{}).Where("xr_pay_actor = ? AND status = ? AND paid_at >= ?", actor, constants.PaymentStatusSuccess, *expired[2].ExpiredAt).Count(&count).Error
	if err != nil || count > 0 {
		return time.Time{}, err
	}
	return expired[0].ExpiredAt.Add(10 * time.Minute), nil
}
