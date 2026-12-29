package contract

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

type AccountListFilter struct {
	Page     int
	PageSize int
	UserID   uint
}

type TransactionListFilter struct {
	Page        int
	PageSize    int
	UserID      uint
	OrderID     uint
	Type        string
	Direction   string
	CreatedFrom *time.Time
	CreatedTo   *time.Time
}

type RechargeListFilter struct {
	Page         int
	PageSize     int
	RechargeNo   string
	UserID       uint
	UserKeyword  string
	PaymentID    uint
	ChannelID    uint
	ProviderType string
	ChannelType  string
	Status       string
	CreatedFrom  *time.Time
	CreatedTo    *time.Time
	PaidFrom     *time.Time
	PaidTo       *time.Time
}

type RechargeInput struct {
	UserID   uint
	Amount   money.Amount
	Currency string
	Remark   string
}

type AdjustBalanceInput struct {
	UserID          uint
	OperatorAdminID uint
	Delta           money.Amount
	Currency        string
	Remark          string
}

type CreditInput struct {
	RefundFunding *RefundFunding
	UserID        uint
	Amount        money.Amount
	Currency      string
	Type          string
	Reference     string
	Remark        string
	OrderID       *uint
}

type OrderBalanceInput struct {
	Actor            SpendActor
	OrderNo          string
	OrderID          uint
	UserID           uint
	TotalAmount      money.Amount
	WalletPaidAmount money.Amount
	Currency         string
	UseBalance       bool
}

type OrderReleaseInput struct {
	OrderID          uint
	UserID           uint
	WalletPaidAmount money.Amount
	TotalAmount      money.Amount
	Currency         string
	TransactionType  string
	Remark           string
}

// SpendActor is supplied by an authenticated transport, never by the order body.
type SpendActor struct {
	UserID             uint
	Session            string
	MerchantCredential uint
}
type spendActorKey struct{}

func WithSpendActor(ctx context.Context, actor SpendActor) context.Context {
	return context.WithValue(ctx, spendActorKey{}, actor)
}
func SpendActorFrom(ctx context.Context) SpendActor {
	if ctx == nil {
		return SpendActor{}
	}
	actor, _ := ctx.Value(spendActorKey{}).(SpendActor)
	return actor
}

type SpendScope struct {
	UserID   uint   `json:"user"`
	OrderID  uint   `json:"id"`
	OrderNo  string `json:"order_no"`
	Session  string `json:"session"`
	Total    string `json:"total"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type SpendConfirmationRequired struct {
	OrderNo  string `json:"order_no"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	Ticket   string `json:"ticket"`
}

func (*SpendConfirmationRequired) Error() string { return "这笔订单需要确认余额付款" }
