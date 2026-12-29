package fulfillmenthttp

import (
	"errors"
	"strings"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	"github.com/dujiao-next/internal/logger"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"github.com/gin-gonic/gin"
)

var (
	ErrFulfillmentExists     = errors.New("fulfillment exists")
	ErrManualDeliveryBlocked = errors.New("manual delivery blocked")
	ErrFulfillmentInvalid    = errors.New("fulfillment invalid")
	ErrOrderStatusInvalid    = errors.New("order status invalid")
	ErrOrderNotFound         = errors.New("order not found")
)

// CreateManualInput 创建人工交付输入。
type CreateManualInput struct {
	OrderID      uint
	AdminID      uint
	Payload      string
	DeliveryData jsonmap.JSON
}

// ManualCreator 管理端录入交付端口。
type ManualCreator interface {
	CreateManual(input CreateManualInput) (*fulfillmentdomain.Fulfillment, error)
	MarkDelivered(orderID, adminID uint, req MarkDeliveredRequest) error
}

// AdminOrderReader 管理端订单读取端口（下载交付用）。
type AdminOrderReader interface {
	GetOrderForAdmin(orderID uint) (*orderdomain.Order, error)
}

// AdminHandler 处理后台交付相关 HTTP 请求。
type AdminHandler struct {
	creator ManualCreator
	orders  AdminOrderReader
}

func NewAdminHandler(creator ManualCreator, orders AdminOrderReader) *AdminHandler {
	if creator == nil {
		panic("fulfillment admin handler: creator is nil")
	}
	if orders == nil {
		panic("fulfillment admin handler: orders is nil")
	}
	return &AdminHandler{creator: creator, orders: orders}
}

// AdminCreateFulfillmentRequest 管理端录入交付请求。
type AdminCreateFulfillmentRequest struct {
	OrderID      uint         `json:"order_id" binding:"required"`
	Payload      string       `json:"payload"`
	DeliveryData jsonmap.JSON `json:"delivery_data"`
}

// AdminCreateFulfillment 管理端录入交付内容。
func (h *AdminHandler) AdminCreateFulfillment(c *gin.Context) {
	ginutil.PrivateNoStore(c)
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}

	var req AdminCreateFulfillmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}

	fulfillment, err := h.creator.CreateManual(CreateManualInput{
		OrderID:      req.OrderID,
		AdminID:      adminID,
		Payload:      req.Payload,
		DeliveryData: req.DeliveryData,
	})
	if err != nil {
		respondDeliveryError(c, err)
		return
	}

	response.Success(c, fulfillment)
}

type MarkDeliveredRequest struct {
	OrderNo        string `json:"order_no" binding:"required,max=100"`
	ParentID       uint   `json:"parent_id"`
	ExpectedStatus string `json:"expected_status" binding:"required,oneof=paid fulfilling"`
	Payload        string `json:"payload" binding:"max=10000"`
	Remark         string `json:"remark" binding:"required,max=500"`
	Confirmed      bool   `json:"confirmed" binding:"required"`
	StockUnused    bool   `json:"stock_unused"`
}

func (h *AdminHandler) AdminMarkDelivered(c *gin.Context) {
	ginutil.PrivateNoStore(c)
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	id, err := ginutil.ParseParamUint(c, "id")
	var req MarkDeliveredRequest
	if err != nil || id == 0 || c.ShouldBindJSON(&req) != nil {
		respondDeliveryError(c, ErrFulfillmentInvalid)
		return
	}
	if err := h.creator.MarkDelivered(id, adminID, req); err != nil {
		respondDeliveryError(c, err)
		return
	}
	response.Success(c, gin.H{"order_id": id, "status": "delivered"})
}

func respondDeliveryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrFulfillmentExists):
		ginutil.RespondError(c, response.CodeBadRequest, "error.fulfillment_exists", nil)
	case errors.Is(err, ErrManualDeliveryBlocked):
		ginutil.RespondError(c, response.CodeBadRequest, "error.manual_delivery_blocked", nil)
	case errors.Is(err, ErrFulfillmentInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.fulfillment_invalid", nil)
	case errors.Is(err, ErrOrderStatusInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.order_status_invalid", nil)
	case errors.Is(err, ErrOrderNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.order_not_found", nil)
	default:
		ginutil.RespondError(c, response.CodeInternal, "error.fulfillment_create_failed", err)
	}
}

// AdminDownloadFulfillment 管理端下载订单交付内容。
func (h *AdminHandler) AdminDownloadFulfillment(c *gin.Context) {
	ginutil.PrivateNoStore(c)
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	orderID, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.order_item_invalid", nil)
		return
	}
	order, err := h.orders.GetOrderForAdmin(orderID)
	if err != nil || order == nil {
		ginutil.RespondError(c, response.CodeNotFound, "error.order_not_found", nil)
		return
	}
	payload := collectAdminFulfillmentPayload(order)
	if payload == "" {
		ginutil.RespondError(c, response.CodeNotFound, "error.fulfillment_not_found", nil)
		return
	}
	filename := "fulfillment-" + order.OrderNo + ".txt"
	logger.Infow("admin_order_delivery_access", "admin_id", adminID, "order_id", orderID, "action", "download")
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=\""+filename+"\"")
	c.Data(200, "text/plain; charset=utf-8", []byte(payload))
}

func collectAdminFulfillmentPayload(order *orderdomain.Order) string {
	if order == nil || order.PaidAt == nil {
		return ""
	}
	if order.Fulfillment != nil && order.Fulfillment.Status == "delivered" && order.Fulfillment.Payload != "" {
		return order.Fulfillment.Payload
	}
	var parts []string
	for _, child := range order.Children {
		if child.PaidAt != nil && child.Fulfillment != nil && child.Fulfillment.Status == "delivered" && child.Fulfillment.Payload != "" {
			parts = append(parts, child.Fulfillment.Payload)
		}
	}
	return strings.Join(parts, "\n")
}
