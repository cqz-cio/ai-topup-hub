package application

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
)

type MarkDeliveredInput struct {
	OrderID, ParentID, AdminID uint
	OrderNo, ExpectedStatus    string
	Payload, Remark            string
	Confirmed, StockUnused     bool
}

func paidForDelivery(order *orderdomain.Order) bool {
	return order != nil && order.PaidAt != nil && order.CanceledAt == nil &&
		order.RefundedAmount.Decimal.IsZero() &&
		(order.Status == constants.OrderStatusPaid || order.Status == constants.OrderStatusFulfilling ||
			order.Status == constants.OrderStatusPartiallyDelivered)
}

// MarkDelivered records an existing external handoff. It never issues a code,
// contacts a supplier, charges the buyer or enqueues another delivery message.
func (s *Service) MarkDelivered(in MarkDeliveredInput) error {
	payload, remark := strings.TrimSpace(in.Payload), strings.TrimSpace(in.Remark)
	if in.OrderID == 0 || in.AdminID == 0 || in.OrderID == in.ParentID || in.OrderNo == "" ||
		!in.Confirmed || remark == "" || utf8.RuneCountInString(remark) > 500 ||
		utf8.RuneCountInString(payload) > 10000 {
		return ErrFulfillmentInvalid
	}
	if payload == "" {
		payload = "已通过其他方式交付，如有疑问请联系客服。"
	}
	now := time.Now()
	mark := &fulfillmentdomain.ManualMark{Remark: remark, PreviousStatus: in.ExpectedStatus}
	err := s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		orders := tx.Orders()
		// Lock parent before child, in the same order as the refund flow.
		if in.ParentID != 0 {
			parent, err := orders.GetByIDForUpdate(in.ParentID)
			if err != nil {
				return err
			}
			if !paidForDelivery(parent) || parent.ParentID != nil {
				return ErrOrderStatusInvalid
			}
		}
		order, err := orders.GetByIDForUpdateWithChildren(in.OrderID)
		if err != nil {
			return err
		}
		if order == nil {
			return ErrOrderNotFound
		}
		if order.OrderNo != in.OrderNo || order.Status != in.ExpectedStatus ||
			(order.ParentID == nil && in.ParentID != 0) || (order.ParentID != nil && *order.ParentID != in.ParentID) ||
			!paidForDelivery(order) || order.Status == constants.OrderStatusPartiallyDelivered ||
			len(order.Children) != 0 || len(order.Items) == 0 {
			return ErrOrderStatusInvalid
		}
		if _, found, err := tx.Fulfillments().FindByOrderIDForUpdate(order.ID); err != nil {
			return err
		} else if found {
			return ErrFulfillmentExists
		}
		route := order.Items[0].FulfillmentType
		for _, item := range order.Items {
			if item.FulfillmentType != route || item.Quantity < 1 {
				return ErrFulfillmentInvalid
			}
		}
		switch route {
		case constants.FulfillmentTypeUpstream:
			stopped, err := tx.Fulfillments().StopProcurementForDelivery(order.ID, mark, now)
			if err != nil {
				return err
			}
			if !stopped {
				return ErrManualDeliveryBlocked
			}
		case constants.FulfillmentTypeAuto:
			// Only unused reservations may return to stock. A mapped card in
			// "issuing" may have been claimed remotely even after a timeout.
			if !in.StockUnused {
				return ErrManualDeliveryBlocked
			}
			cards, err := tx.CardSecrets().ListByOrderAndStatus(order.ID, "")
			if err != nil {
				return err
			}
			for _, card := range cards {
				if card.Status != carddomain.StatusReserved ||
					(card.Secret != "" && strings.Contains(payload, card.Secret)) {
					return ErrManualDeliveryBlocked
				}
			}
			mark.ReleasedStock, err = tx.CardSecrets().ReleaseByOrder(order.ID)
			if err != nil {
				return err
			}
			if mark.ReleasedStock != int64(len(cards)) {
				return ErrManualDeliveryBlocked
			}
		default:
			return ErrFulfillmentInvalid
		}
		if err := tx.Fulfillments().Create(&fulfillmentdomain.Fulfillment{
			OrderID: order.ID, Type: constants.FulfillmentTypeManual, Status: constants.FulfillmentStatusDelivered,
			Payload: payload, DeliveredBy: &in.AdminID, DeliveredAt: &now, CreatedAt: now, UpdatedAt: now, ManualMark: mark,
		}); err != nil {
			return ErrFulfillmentCreateFailed
		}
		if err := orders.UpdateStatus(order.ID, constants.OrderStatusDelivered, map[string]any{"updated_at": now}); err != nil {
			return ErrOrderUpdateFailed
		}
		if in.ParentID != 0 {
			if _, err := orderapp.SyncParentStatus(orders, in.ParentID, now); err != nil {
				return ErrOrderUpdateFailed
			}
		}
		return nil
	})
	if err == nil {
		logger.Infow("admin_order_mark_delivered", "order_id", in.OrderID, "parent_order_id", in.ParentID,
			"admin_id", in.AdminID, "previous_status", in.ExpectedStatus, "procurement_id", mark.ProcurementID)
	}
	return err
}
