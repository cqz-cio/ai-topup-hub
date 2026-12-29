package contract

import "errors"

var (
	ErrDeliverySiteMissing      = errors.New("delivery is missing the source redemption site")
	ErrAlreadyDeliveredManually = errors.New("local order already delivered manually")
	ErrNotFound                 = errors.New("procurement order not found")
	ErrExists                   = errors.New("procurement order already exists")
	ErrStatusInvalid            = errors.New("procurement order status invalid")
	ErrOrderNotFound            = errors.New("order not found")
	ErrConnectionNotFound       = errors.New("site connection not found")
	ErrOutsidePurchaseWindow    = errors.New("historical orders cannot be retried for upstream purchase")
)
