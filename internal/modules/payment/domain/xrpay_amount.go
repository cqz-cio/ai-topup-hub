package domain

import (
	"errors"
	"time"
)

var ErrXRPayAmountBusy = errors.New("XRPay amount already in use")

// XRPayAmountHold is the single writer for one payable CNY amount. All current
// XRPay channel rows can route to the same receiving account. Never partition
// by product, user, order, checkout mode or storefront channel ID.
type XRPayAmountHold struct {
	Actor     string `gorm:"size:64;index"`
	Network   string `gorm:"size:64;index"`
	Products  string
	BaseCents int64
	AmountKey string    `gorm:"primaryKey;size:48"`
	OrderID   uint      `gorm:"not null"`
	PaymentID uint      `gorm:"not null"` // zero only between order creation and payment initiation
	Until     time.Time `gorm:"not null;index"`
}

func (XRPayAmountHold) TableName() string { return "xrpay_amount_holds" }
