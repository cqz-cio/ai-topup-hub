package gormstore

import (
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	affiliatecontract "github.com/dujiao-next/internal/modules/affiliate/contract"
	affiliategormstore "github.com/dujiao-next/internal/modules/affiliate/infrastructure/gormstore"
	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretgormstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productgormstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	couponcontract "github.com/dujiao-next/internal/modules/coupon/contract"
	coupongormstore "github.com/dujiao-next/internal/modules/coupon/infrastructure/gormstore"
	fulfillmentcontract "github.com/dujiao-next/internal/modules/fulfillment/contract"
	fulfillmentgormstore "github.com/dujiao-next/internal/modules/fulfillment/infrastructure/gormstore"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	resellergormstore "github.com/dujiao-next/internal/modules/reseller/infrastructure/gormstore"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletgormstore "github.com/dujiao-next/internal/modules/wallet/infrastructure/gormstore"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type transaction struct {
	db                    *gorm.DB
	guestCredentialSecret []byte
}

var _ ordercontract.Transaction = transaction{}

// UseTransaction 把调用方已打开的数据库事务适配为订单工作单元。
// 跨领域工作流通过该入口保持同库原子性，同时不把 GORM 暴露给订单应用层。
func UseTransaction(tx *gorm.DB, guestCredentialSecret string) ordercontract.Transaction {
	if tx == nil {
		return nil
	}
	secret := []byte(strings.TrimSpace(guestCredentialSecret))
	if len(secret) == 0 {
		panic("order transaction: guest credential secret is required")
	}
	return useTransaction(tx, secret)
}

func useTransaction(tx *gorm.DB, guestCredentialSecret []byte) ordercontract.Transaction {
	if tx == nil {
		return nil
	}
	return transaction{db: tx, guestCredentialSecret: guestCredentialSecret}
}

func (tx transaction) Orders() ordercontract.Store {
	return &Store{db: tx.db, guestCredentialSecret: tx.guestCredentialSecret}
}

func (tx transaction) Products() productcontract.Repository {
	return productgormstore.NewProductStore(tx.db)
}

func (tx transaction) ProductSKUs() productcontract.SKURepository {
	return productgormstore.NewSKUStore(tx.db)
}

func (tx transaction) CardSecrets() cardsecretcontract.Repository {
	return cardsecretgormstore.New(tx.db)
}

func (tx transaction) Coupons() couponcontract.Repository {
	return coupongormstore.New(tx.db)
}

func (tx transaction) CouponUsages() couponcontract.UsageRepository {
	return coupongormstore.NewUsageStore(tx.db)
}

func (tx transaction) Fulfillments() fulfillmentcontract.Store {
	return fulfillmentgormstore.New(tx.db)
}

func (tx transaction) Wallets() walletcontract.Transaction {
	return walletgormstore.UseTransaction(tx.db)
}

func (tx transaction) Affiliates() affiliatecontract.Store {
	return affiliategormstore.New(tx.db)
}

func (tx transaction) ResellerOrders() ordercontract.ResellerOrderStore {
	return resellergormstore.New(tx.db)
}

func (tx transaction) ResellerAccounting() resellercontract.AccountingLedgerStore {
	return resellergormstore.New(tx.db)
}

func (tx transaction) ExpirePendingPaymentsByOrderIDs(orderIDs []uint, expiredAt time.Time) (int64, error) {
	if len(orderIDs) == 0 {
		return 0, nil
	}
	result := tx.db.Model(&paymentdomain.Payment{}).
		Where("deleted_at IS NULL AND order_id IN ? AND status IN ?", orderIDs, []string{constants.PaymentStatusInitiated, constants.PaymentStatusPending}).
		Updates(map[string]interface{}{
			"status":     constants.PaymentStatusExpired,
			"expired_at": expiredAt,
			"updated_at": expiredAt,
		})
	return result.RowsAffected, result.Error
}

func (s *Store) WithinTransaction(fn func(ordercontract.Transaction) error) error {
	if fn == nil {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		return fn(useTransaction(tx, s.guestCredentialSecret))
	})
}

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
		Select("order_id", "payment_id", "until", "actor", "network", "products", "base_cents").Updates(&next)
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

// Lock and bind run inside the same transaction as order and inventory writes.
func (s *Store) XRCheckoutOrder(key string, lock bool, now time.Time) (uint, error) {
	db := s.db
	if lock {
		row := paymentdomain.XRPayCheckout{Key: key, Until: now}
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return 0, err
		}
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var row paymentdomain.XRPayCheckout
	err := db.Where("key = ?", key).Limit(1).Find(&row).Error
	if err != nil || !row.Until.After(now) {
		return 0, err
	}
	return row.OrderID, nil
}

func (s *Store) BindXRCheckout(key string, id uint, until time.Time) error {
	return s.db.Model(&paymentdomain.XRPayCheckout{}).Where("key = ?", key).Updates(map[string]any{"order_id": id, "until": until}).Error
}
