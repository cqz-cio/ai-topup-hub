package gormstore

import (
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"gorm.io/gorm/clause"
)

// The insert serializes competing claims on SQLite. FOR UPDATE also protects
// the takeover of an existing key on databases with row-level locking.
func (tx transaction) ClaimXRPayAmount(next paymentdomain.XRPayAmountHold, now time.Time) error {
	if next.AmountKey == "" || (next.PaymentID == 0 && next.OrderID == 0) || !next.Until.After(now) {
		return paymentdomain.ErrXRPayAmountBusy
	}
	result := tx.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&next)
	if result.Error != nil {
		return result.Error
	}
	// Old checkout links may predate the reservation table. Never offer
	// another QR code while one of these could still accept payment.
	var open []paymentdomain.Payment
	if err := tx.db.Select("id", "provider_payload").
		Where("id <> ? AND provider_type = ? AND channel_type = ? AND currency = ? AND amount = ?",
			next.PaymentID, constants.PaymentProviderEpay, constants.PaymentChannelTypeAlipay, "CNY", strings.TrimPrefix(next.AmountKey, "CNY:")).
		Where("status IN ? AND (expired_at IS NULL OR expired_at > ?)", []string{constants.PaymentStatusPending, constants.PaymentStatusInitiated}, now).
		Find(&open).Error; err != nil {
		return err
	}
	for _, existing := range open {
		if existing.ProviderPayload["xrpay_alipay"] == true {
			return paymentdomain.ErrXRPayAmountBusy
		}
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var prior paymentdomain.XRPayAmountHold
	if err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("amount_key = ?", next.AmountKey).Take(&prior).Error; err != nil {
		return err
	}

	handoff := prior.PaymentID == 0 && next.PaymentID != 0 && next.OrderID != 0 && prior.OrderID == next.OrderID
	if !handoff && prior.Until.After(now) {
		if prior.PaymentID == 0 {
			return paymentdomain.ErrXRPayAmountBusy
		}
		// A paid receipt frees the amount for the next buyer. A timeout,
		// canceled URL, rejected request or late payment is not proof of closure.
		var confirmed int64
		err := tx.db.Model(&paymentdomain.Payment{}).
			Where("id = ? AND status = ? AND xr_pay_receipt_hash IS NOT NULL AND xr_pay_receipt_hash <> '' AND COALESCE(exception_code,'') = ''",
				prior.PaymentID, constants.PaymentStatusSuccess).Count(&confirmed).Error
		if err != nil {
			return err
		}
		if confirmed != 1 {
			return paymentdomain.ErrXRPayAmountBusy
		}
	}
	update := tx.db.Model(&paymentdomain.XRPayAmountHold{}).
		Where("amount_key = ? AND payment_id = ? AND order_id = ?", prior.AmountKey, prior.PaymentID, prior.OrderID).
		Select("order_id", "payment_id", "until").Updates(&next)
	if update.Error != nil {
		return update.Error
	}
	if update.RowsAffected != 1 {
		return paymentdomain.ErrXRPayAmountBusy
	}
	return nil
}

func (tx transaction) OwnsXRPayAmount(key string, paymentID uint, now time.Time) (bool, error) {
	var row paymentdomain.XRPayAmountHold
	res := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("amount_key = ?", key).Limit(1).Find(&row)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1 && paymentID != 0 && row.PaymentID == paymentID && row.Until.After(now), nil
}
