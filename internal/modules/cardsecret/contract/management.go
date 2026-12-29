package contract

import (
	"context"
	"encoding/json"

	"github.com/dujiao-next/internal/shared/jsonmap"
)

// Management keeps delivered PAIPLUS cards in their authoritative encrypted
// registry. They must not become available inventory that can be sold twice.
type Management interface {
	Call(context.Context, string, ManagementInput, uint) (json.RawMessage, error)
}

type ManagementInput struct {
	Provider      string `json:"provider,omitempty"`
	SourceCode    string `json:"source_code,omitempty"`
	Ticket        string `json:"ticket,omitempty"`
	SKUCode       string `json:"sku_code,omitempty"`
	SKUID         uint   `json:"sku_id,omitempty"`
	Label         string `json:"label,omitempty"`
	CardID        string `json:"card_id,omitempty"`
	Query         string `json:"query,omitempty"`
	Status        string `json:"status,omitempty"`
	Page          int    `json:"page,omitempty"`
	PageSize      int    `json:"page_size,omitempty"`
	OrderID       uint   `json:"order_id,omitempty"`
	ProductID     uint   `json:"product_id,omitempty"`
	RequestID     string `json:"request_id,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Confirmed     bool   `json:"confirmed,omitempty"`
	ExpectedState string `json:"expected_state,omitempty"`
}

type ManagementError struct {
	Code    string
	Message string
}

func (e *ManagementError) Error() string { return e.Message }

type StockTarget struct {
	ProductID    uint         `json:"product_id"`
	SKUID        uint         `json:"sku_id"`
	SKUCode      string       `json:"sku_code"`
	ProductName  string       `json:"product_name"`
	ConnectionID uint         `json:"-"`
	SpecValues   jsonmap.JSON `json:"spec_values,omitempty"`
}

type MappedInventory interface {
	StockTargets(codes []string, productID, skuID uint) ([]StockTarget, error)
	HasMappedCard(string) (bool, error)
	InsertMappedCard(target StockTarget, cardID, masked, sourceSite, requestID string, actor uint) (bool, error)
}

type StockIssuer interface {
	AllowsStock(productID, connectionID uint) bool
	DeliverStock(ctx context.Context, orderID uint, orderNo string, productID, skuID uint, ids []string) (string, error)
}
