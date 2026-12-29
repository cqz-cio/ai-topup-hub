package domain

import "time"

// XRPayHealth is a singleton shared by the worker and checkout processes.
// Never change the operator's channel settings to pause order creation.
type XRPayHealth struct {
	ID         uint `gorm:"primaryKey;autoIncrement:false"`
	CheckedAt  time.Time
	LeaseUntil time.Time
	Reason     string `gorm:"size:48"`
	BadRounds  int
	GoodRounds int
	ProbeID    uint
}

func (XRPayHealth) TableName() string { return "xrpay_health" }

// XRPayCheck contains no credentials, receipt, payer or order contents.
// Key zero tracks the single channel-wide alarm. All other keys are payments.
type XRPayCheck struct {
	PaymentID uint       `gorm:"primaryKey;autoIncrement:false"`
	NextCheck *time.Time `gorm:"index"`
	Failures  int
	Issue     string `gorm:"size:64;not null;default:'';index"`
	IssueAt   *time.Time
	Notified  string `gorm:"size:64;not null;default:''"`
	RetryAt   *time.Time
}

func (XRPayCheck) TableName() string { return "xrpay_checks" }

const (
	XRPayMonitorDown     = "monitor_unavailable"
	XRPayLookupDown      = "lookup_unavailable"
	XRPayLookupFailed    = "lookup_failed"
	XRPayDeliveryLate    = "delivery_delayed"
	XRPayMismatch        = "payment_mismatch"
	XRPayReceiptConflict = "receipt_conflict"
	XRPayWriteFailed     = "confirmation_failed"
)
