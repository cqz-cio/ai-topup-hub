package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

// Transaction 钱包流水明细。
type Transaction struct {
	SourceAmount       money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"source_amount"`
	FrozenAmount       money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"frozen_amount"`
	ID                 uint         `gorm:"primarykey" json:"id"`
	UserID             uint         `gorm:"index;not null" json:"user_id"`
	OperatorAdminID    *uint        `gorm:"index" json:"operator_admin_id,omitempty"`
	OrderID            *uint        `gorm:"index" json:"order_id,omitempty"`
	Type               string       `gorm:"type:varchar(40);index;not null" json:"type"`
	Direction          string       `gorm:"type:varchar(16);index;not null" json:"direction"`
	Amount             money.Amount `gorm:"type:decimal(20,2);not null" json:"amount"`
	WithdrawableAmount money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"withdrawable_amount"`
	DebtAmount         money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"debt_amount"`
	BalanceBefore      money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"balance_before"`
	BalanceAfter       money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"balance_after"`
	Currency           string       `gorm:"type:varchar(16);not null;default:'CNY'" json:"currency"`
	Reference          string       `gorm:"type:varchar(120);uniqueIndex" json:"reference"`
	Remark             string       `gorm:"type:varchar(255)" json:"remark"`
	CreatedAt          time.Time    `gorm:"index" json:"created_at"`
	UpdatedAt          time.Time    `gorm:"index" json:"updated_at"`
	DeletedAt          *time.Time   `gorm:"index" json:"-"`
}

func (Transaction) TableName() string {
	return "wallet_transactions"
}

// SpendConfirmation stores only digests for the challenge, factor and session.
type SpendConfirmation struct {
	ID         uint      `gorm:"primaryKey"`
	UserID     uint      `gorm:"index:idx_spend_customer_time,priority:1;not null"`
	Session    string    `gorm:"size:64;index;not null"`
	Scope      string    `gorm:"size:64;index;not null"`
	Method     string    `gorm:"size:12;not null"`
	Factor     string    `gorm:"size:64;not null"`
	Code       string    `json:"-"`
	Attempts   int       `gorm:"not null;default:0"`
	CreatedAt  time.Time `gorm:"index:idx_spend_customer_time,priority:2"`
	ExpiresAt  time.Time `gorm:"index;not null"`
	ApprovedAt *time.Time
	ConsumedAt *time.Time `gorm:"index"`
	TOTPAnchor string     `gorm:"size:64"`
	TOTPTag    string     `gorm:"size:64"`
}

func (SpendConfirmation) TableName() string { return "wallet_spend_confirmations" }
