package contract

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/modules/payment/domain"
)

// XRPayGate is also implemented by the payment store bound to the checkout transaction.
type XRPayGate interface{ XRPayReady(time.Time) (bool, error) }

type XRPaySafetyStore interface {
	XRPayGate
	LeaseXRPay(context.Context, time.Time) (*domain.XRPayHealth, error)
	SaveXRPay(context.Context, *domain.XRPayHealth, time.Time) error
	DueXRPay(context.Context, time.Time, int) ([]uint, error)
	ScheduleXRPay(uint, time.Time, bool) error
	ReviewXRPay(uint, string, time.Time) error
	ReceiptOwnerXRPay(string, uint) (bool, error)
	CollectXRPay(context.Context, time.Time) error
	AlertsXRPay(context.Context, time.Time) ([]domain.XRPayCheck, error)
	SentXRPay(context.Context, domain.XRPayCheck) error
}
