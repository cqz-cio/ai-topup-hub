package gormstore

import (
	"context"
	"errors"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/payment/contract"
	"github.com/dujiao-next/internal/modules/payment/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var _ contract.XRPaySafetyStore = (*Store)(nil)

// A dead worker must not leave an indefinitely green gate.
func (s *Store) XRPayReady(now time.Time) (bool, error) {
	var n int64
	err := s.db.Model(&domain.XRPayHealth{}).Where("id = 1 AND reason = '' AND checked_at BETWEEN ? AND ?", now.Add(-90*time.Second), now.Add(5*time.Second)).Count(&n).Error
	return n == 1, err
}

func (s *Store) LeaseXRPay(ctx context.Context, now time.Time) (*domain.XRPayHealth, error) {
	db := s.db.WithContext(ctx)
	var row domain.XRPayHealth
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&domain.XRPayHealth{ID: 1}).Error; err != nil {
			return err
		}
		r := tx.Model(&domain.XRPayHealth{}).Where("id = 1 AND lease_until <= ?", now).Update("lease_until", now.Add(45*time.Second))
		if r.Error != nil || r.RowsAffected == 0 {
			return r.Error
		}
		return tx.First(&row, 1).Error
	})
	if row.ID == 0 || err != nil {
		return nil, err
	}
	return &row, nil
}

// Publish the alarm and the gate in one commit. A slow worker may not
// override a newer decision after its lease is lost.
func (s *Store) SaveXRPay(ctx context.Context, h *domain.XRPayHealth, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&domain.XRPayHealth{}).Where("id = 1 AND lease_until = ?", h.LeaseUntil).
			Updates(map[string]any{"checked_at": now, "reason": h.Reason, "bad_rounds": h.BadRounds, "good_rounds": h.GoodRounds, "probe_id": h.ProbeID, "lease_until": now.Add(9 * time.Second)})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return errors.New("XRPay worker lease lost")
		}
		return review(tx, 0, h.Reason, now)
	})
}

// A delayed callback can still arrive after the payment link has been
// replaced. Continue checking for 15 minutes but never extend the right
// to deliver. That decision belongs to the locked order transaction.
func (s *Store) DueXRPay(ctx context.Context, now time.Time, limit int) ([]uint, error) {
	var ids []uint
	// Filter by the marker written by our gateway, including superseded
	// links whose amount has since been assigned to another buyer.
	marker := "json_extract(p.provider_payload, '$.xrpay_alipay') = true"
	switch s.db.Dialector.Name() {
	case "postgres":
		marker = "p.provider_payload->>'xrpay_alipay' = 'true'"
	case "sqlite":
		marker = "CASE WHEN json_valid(p.provider_payload) THEN json_extract(p.provider_payload, '$.xrpay_alipay') END = 1"
	}
	err := s.db.WithContext(ctx).Table("payments AS p").Where(marker).
		Joins("LEFT JOIN xrpay_checks AS x ON x.payment_id = p.id").
		Where("p.deleted_at IS NULL AND p.provider_type = ? AND p.channel_type = ? AND p.currency = 'CNY' AND p.order_id > 0", constants.PaymentProviderEpay, constants.PaymentChannelTypeAlipay).
		Where("p.status IN ? AND p.gateway_order_no <> '' AND p.expired_at > ? AND p.created_at <= ?", []string{constants.PaymentStatusPending, constants.PaymentStatusExpired, constants.PaymentStatusFailed}, now.Add(-15*time.Minute), now.Add(-10*time.Second)).
		Where("x.next_check IS NULL OR x.next_check <= ?", now).
		Order("COALESCE(x.next_check,p.created_at),p.id").Limit(limit).Pluck("p.id", &ids).Error
	return ids, err
}

func (s *Store) ScheduleXRPay(id uint, next time.Time, failed bool) error {
	check := domain.XRPayCheck{PaymentID: id, NextCheck: &next}
	var failures any = 0
	if failed {
		check.Failures = 1
		failures = gorm.Expr("xrpay_checks.failures + 1")
	}
	return s.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "payment_id"}},
		DoUpdates: clause.Assignments(map[string]any{"next_check": next, "failures": failures})}).Create(&check).Error
}

func (s *Store) ReceiptOwnerXRPay(hash string, id uint) (bool, error) {
	var n int64
	err := s.db.Model(&domain.Payment{}).Where("xr_pay_receipt_hash = ? AND id <> ?", hash, id).Count(&n).Error
	return n > 0, err
}

func (s *Store) ReviewXRPay(id uint, reason string, now time.Time) error {
	return review(s.db, id, reason, now)
}
func review(db *gorm.DB, id uint, reason string, now time.Time) error {
	if reason != "" {
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&domain.XRPayCheck{PaymentID: id, Issue: reason, IssueAt: &now}).Error; err != nil {
			return err
		}
	}
	return db.Model(&domain.XRPayCheck{}).Where("payment_id = ? AND issue <> ?", id, reason).
		Updates(map[string]any{"issue": reason, "issue_at": now, "retry_at": nil}).Error
}

// Detect missing delivery after a restart as well as live. Only automatic
// items on unfinished orders count. A manual child must not keep a delivered
// automatic child in the queue.
func (s *Store) CollectXRPay(ctx context.Context, now time.Time) error {
	db := s.db.WithContext(ctx)
	var changes []struct {
		PaymentID uint
		Reason    string
	}
	err := db.Raw(`
 SELECT payment_id,reason FROM (
 SELECT p.id AS payment_id,COALESCE(x.issue,'') AS current_issue,
 CASE
 WHEN COALESCE(p.exception_code,'') <> '' AND p.xr_pay_receipt_hash IS NOT NULL THEN p.exception_code
 WHEN p.status = ? AND p.xr_pay_receipt_hash IS NOT NULL AND p.paid_at <= ?
 AND o.status IN ? AND EXISTS (
    SELECT 1 FROM orders AS child JOIN order_items AS i ON i.order_id=child.id AND i.deleted_at IS NULL
    WHERE (child.id=o.id OR child.parent_id=o.id) AND child.deleted_at IS NULL
    AND child.status IN ? AND i.fulfillment_type IN ?
 ) THEN ?
 WHEN p.status = ? AND p.xr_pay_receipt_hash IS NOT NULL THEN ''
 WHEN x.issue IN ? THEN x.issue
 WHEN x.failures >= 3 THEN ?
 ELSE '' END AS reason
 FROM payments AS p JOIN orders AS o ON o.id=p.order_id
 LEFT JOIN xrpay_checks AS x ON x.payment_id=p.id
 WHERE p.deleted_at IS NULL AND p.provider_type=? AND p.channel_type=? AND
 (x.failures>0 OR x.issue<>'' OR (p.xr_pay_receipt_hash IS NOT NULL AND
 (COALESCE(p.exception_code,'')<>'' OR o.status IN ?)))
 ) AS observed WHERE current_issue<>reason ORDER BY payment_id LIMIT 100`,
		constants.PaymentStatusSuccess, now.Add(-60*time.Second), awaitingDelivery, awaitingDelivery,
		[]string{constants.FulfillmentTypeAuto, constants.FulfillmentTypeUpstream}, domain.XRPayDeliveryLate,
		constants.PaymentStatusSuccess, []string{domain.XRPayMismatch, domain.XRPayReceiptConflict, domain.XRPayWriteFailed},
		domain.XRPayLookupFailed, constants.PaymentProviderEpay, constants.PaymentChannelTypeAlipay, awaitingDelivery).Scan(&changes).Error
	if err != nil {
		return err
	}
	for _, row := range changes {
		if err := review(db, row.PaymentID, row.Reason, now); err != nil {
			return err
		}
	}
	return nil
}

var awaitingDelivery = []string{constants.OrderStatusPaid, constants.OrderStatusFulfilling, constants.OrderStatusPartiallyDelivered}

func (s *Store) AlertsXRPay(ctx context.Context, now time.Time) ([]domain.XRPayCheck, error) {
	var alerts []domain.XRPayCheck
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []domain.XRPayCheck
		if e := tx.Where("issue <> notified AND (retry_at IS NULL OR retry_at <= ?)", now).
			Order("CASE WHEN payment_id=0 THEN 0 ELSE 1 END, issue_at, payment_id").Limit(30).Find(&rows).Error; e != nil {
			return e
		}
		for _, a := range rows {
			r := tx.Model(&domain.XRPayCheck{}).Where("payment_id=? AND issue=? AND notified=? AND (retry_at IS NULL OR retry_at <= ?)", a.PaymentID, a.Issue, a.Notified, now).Update("retry_at", now.Add(time.Minute))
			if r.Error != nil {
				return r.Error
			}
			if r.RowsAffected == 1 {
				alerts = append(alerts, a)
			}
		}
		return nil
	})
	return alerts, err
}

func (s *Store) SentXRPay(ctx context.Context, row domain.XRPayCheck) error {
	fields := map[string]any{"notified": row.Issue, "retry_at": nil}
	return s.db.WithContext(ctx).Model(&domain.XRPayCheck{}).Where("payment_id=? AND issue=? AND notified=?", row.PaymentID, row.Issue, row.Notified).Updates(fields).Error
}
