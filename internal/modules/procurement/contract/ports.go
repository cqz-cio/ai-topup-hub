package contract

import (
	"time"

	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
)

type Repository interface {
	GetByID(id uint) (*procurementdomain.Order, error)
	GetByLocalOrderID(localOrderID uint) (*procurementdomain.Order, error)
	GetByLocalOrderNo(localOrderNo string) (*procurementdomain.Order, error)
	Create(order *procurementdomain.Order) error
	UpdateStatus(id uint, status string, updates map[string]interface{}) error
	// UpdateStatusIfCurrent prevents stale workers from reopening a claimed purchase.
	UpdateStatusIfCurrent(id uint, current, status string, updates map[string]interface{}) (bool, error)
	List(filter ListFilter) ([]procurementdomain.Order, int64, error)
	StatsByStatus(filter ListFilter) (StatusStats, error)
	ListByConnectionAndTimeRange(connectionID uint, start, end time.Time) ([]procurementdomain.Order, error)
}

// SubmissionClaimer atomically persists intent before sending a balance purchase.
type SubmissionClaimer interface {
	ClaimSubmission(id uint) (bool, error)
}

// DeliveryRecorder saves the first supplier response and claims issuance before
// contacting the issuer. A positive claim must be released by the same caller.
type DeliveryRecorder interface {
	PreserveDelivery(id uint, current, payload, bindingState string) (int64, error)
	ReleaseDeliveryClaim(id uint, claim int64) error
}

// RecoveryReader locates durable paid orders and work lost during queue outages.
type RecoveryReader interface {
	FindPaidOrdersMissingProcurement(limit int, window *procurementdomain.PurchaseWindow) ([]uint, error)
	ListRecoverable(before time.Time, limit int, window *procurementdomain.PurchaseWindow) ([]procurementdomain.Order, error)
}

type OrderRepository interface {
	GetByID(id uint) (*procurementdomain.LocalOrder, error)
	GetByIDs(ids []uint) ([]procurementdomain.LocalOrder, error)
	UpdateStatus(id uint, status string, updates map[string]interface{}) error
}

type ProductMappingReader interface {
	FindConnectionID(productID uint) (connectionID uint, found bool, err error)
}

type SKUMappingReader interface {
	FindUpstreamSKUID(skuID uint) (upstreamSKUID uint, found bool, err error)
}

type ConnectionProvider interface {
	Open(connectionID uint) (UpstreamConnection, error)
}

type Enqueuer interface {
	EnqueueSubmit(procurementOrderID uint, delay time.Duration) error
	EnqueuePoll(procurementOrderID uint, delay time.Duration) error
}

type OrderLifecycle interface {
	CreateUpstreamFulfillment(orderID uint, fulfillment *Fulfillment, now time.Time) error
	SyncParentStatus(parentID uint, now time.Time) (string, error)
	EnqueueStatusEmail(orderID uint, status string) (skipped bool, err error)
}

// DeliveryRewriter optionally exchanges supplier codes for store-owned codes.
// The original supplier payload remains on the procurement record for recovery.
type DeliveryRewriter interface {
	RequiresRewrite(order *procurementdomain.LocalOrder, connectionID uint) bool
	Rewrite(order *procurementdomain.LocalOrder, connectionID uint, fulfillment *Fulfillment) (*Fulfillment, error)
}

type DownstreamCallbackEnqueuer interface {
	EnqueueCallback(orderID uint)
}

type BotFulfillmentNotifier interface {
	NotifyBotOrderFulfilled(userID, orderID uint)
}

type FailureNotifier interface {
	NotifyFailure(order *procurementdomain.Order, message string) error
}
