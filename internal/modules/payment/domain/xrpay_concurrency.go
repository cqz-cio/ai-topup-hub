package domain

import "time"

// Only authenticated storefront requests can use an action. No client-supplied
// amount is ever used as the price. The echo signs off on a fresh server quote.
type XRPayAction struct {
	Action    string `json:"action" binding:"required,oneof=poll accept leave quote renew"`
	PaymentID uint   `json:"payment_id,omitempty"`
	Amount    string `json:"amount,omitempty" binding:"max=24"`
	Token     string `json:"token,omitempty" binding:"max=96"`
}

type XRPayState struct {
	State      string     `json:"state"`
	ChannelID  uint       `json:"channel_id"`
	UseBalance bool       `json:"use_balance"`
	Position   int        `json:"position,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
	PaymentID  uint       `json:"payment_id,omitempty"`
	Amount     string     `json:"amount,omitempty"`
	Step       int        `json:"step,omitempty"`
	Token      string     `json:"token,omitempty"`
}

// A checkout binding belongs to one exact cart, tenant and principal. Tokens
// are keyed digests. No form fields, customer credentials or IPs are persisted.
type XRPayCheckout struct {
	Key     string    `gorm:"primaryKey;size:64"`
	OrderID uint      `gorm:"index;not null"`
	Until   time.Time `gorm:"index;not null"`
}

func (XRPayCheckout) TableName() string { return "xrpay_checkouts" }

// Waiters hold no payment or wallet debit. The front of each overlapping
// amount range may claim a short offer, which cannot be extended by polling.
type XRPayWaiter struct {
	ID         uint   `gorm:"primarykey"`
	OrderID    uint   `gorm:"uniqueIndex;not null"`
	Actor      string `gorm:"size:64;uniqueIndex;not null"`
	Network    string `gorm:"size:64;not null"`
	Products   string
	ChannelID  uint
	UseBalance bool
	Base       int64 `gorm:"index;not null"`
	Floor      int64
	Offered    int64
	Until      time.Time `gorm:"index;not null"`
}

func (XRPayWaiter) TableName() string { return "xrpay_waiters" }
