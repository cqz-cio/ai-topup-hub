package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	"github.com/dujiao-next/internal/modules/procurement/domain"
)

// HandleUpstreamCallback 处理上游回调通知
func (s *Service) HandleUpstreamCallback(procurementOrderID uint, upstreamStatus string, fulfillment *procurementcontract.Fulfillment) error {
	procOrder, err := s.procRepo.GetByID(procurementOrderID)
	if err != nil {
		return fmt.Errorf("load procurement order: %w", err)
	}
	if procOrder == nil {
		return procurementcontract.ErrNotFound
	}

	now := time.Now()
	upstreamStatus = strings.ToLower(strings.TrimSpace(upstreamStatus))

	// 状态机守卫：已进入终态的采购单不再接受交付 / 取消回调
	if !isUpstreamTransitionAllowed(procOrder.Status, upstreamStatus) {
		logger.Warnw("procurement_callback_transition_rejected",
			"procurement_order_id", procOrder.ID,
			"current_status", procOrder.Status,
			"upstream_status", upstreamStatus,
		)
		return nil
	}

	switch upstreamStatus {
	case "delivered", "completed", "fulfilled":
		bindingRequired := procOrder.ErrorCode == "paiplus_binding_pending" || procOrder.ErrorCode == "paiplus_format_review"
		if bindingRequired && s.deliveryRewriter == nil {
			return fmt.Errorf("store card binding is required for this order; issuer is disabled")
		}
		if fulfillment == nil || (strings.TrimSpace(fulfillment.Payload) == "" && len(fulfillment.DeliveryData) == 0) || s.orderLifecycle == nil {
			return fmt.Errorf("supplier delivery has no card or delivery data; keep awaiting fulfillment")
		}
		// 先创建交付记录（幂等），再推进采购单状态；写入失败时采购单保持非终态以便上游重试
		if fulfillment != nil && s.orderLifecycle != nil {
			delivery := fulfillment
			if s.deliveryRewriter != nil {
				order, loadErr := s.orderRepo.GetByID(procOrder.LocalOrderID)
				if loadErr != nil {
					return fmt.Errorf("load order for redemption delivery: %w", loadErr)
				}
				if order == nil {
					return procurementcontract.ErrOrderNotFound
				}
				selected := s.deliveryRewriter.RequiresRewrite(order, procOrder.ConnectionID)
				if bindingRequired && !selected {
					return fmt.Errorf("pending store card binding no longer matches configured scope; restore original scope")
				}
				bindingRequired = bindingRequired || selected
				if bindingRequired {
					recorder, ok := s.procRepo.(procurementcontract.DeliveryRecorder)
					if !ok {
						return fmt.Errorf("redemption requires durable supplier delivery storage")
					}
					state := "paiplus_format_review"
					if fulfillment.Type == "auto" && len(fulfillment.DeliveryData) == 0 && strings.TrimSpace(fulfillment.Payload) != "" {
						state = "paiplus_binding_pending"
					}
					claim, storeErr := recorder.PreserveDelivery(procOrder.ID, procOrder.Status, fulfillment.Payload, state)
					if storeErr != nil {
						return fmt.Errorf("preserve supplier delivery: %w", storeErr)
					}
					if claim == 0 {
						return fmt.Errorf("supplier delivery changed, busy or already closed; review original delivery")
					}
					defer func() {
						if err := recorder.ReleaseDeliveryClaim(procOrder.ID, claim); err != nil {
							logger.Warnw("procurement_release_delivery_claim_failed", "procurement_order_id", procOrder.ID, "error", err)
						}
					}()
				}
				var rewriteErr error
				delivery, rewriteErr = s.rewriteWithOrderSource(order, procOrder, fulfillment)
				if rewriteErr != nil {
					return rewriteErr
				}
				if bindingRequired && (delivery == nil || delivery.InstructionsOverride == nil) {
					return fmt.Errorf("store card binding returned no private customer instructions")
				}
				if delivery == nil || strings.TrimSpace(delivery.Payload) == "" {
					return fmt.Errorf("redemption delivery returned no payload; keep awaiting fulfillment")
				}
			}
			if err := s.createUpstreamFulfillment(procOrder.LocalOrderID, delivery, now); err != nil {
				if errors.Is(err, procurementcontract.ErrAlreadyDeliveredManually) {
					return nil
				}
				logger.Warnw("procurement_create_fulfillment_failed",
					"procurement_order_id", procOrder.ID,
					"local_order_id", procOrder.LocalOrderID,
					"error", err,
				)
				return err
			}
		}

		// 更新采购单状态
		updates := map[string]interface{}{
			"updated_at": now,
		}
		if bindingRequired {
			updates["error_code"] = ""
			updates["error_message"] = ""
		}
		if fulfillment != nil {
			updates["upstream_payload"] = fulfillment.Payload
		}
		// 更新本地订单状态
		if err := s.orderRepo.UpdateStatus(procOrder.LocalOrderID, constants.OrderStatusDelivered, map[string]interface{}{
			"updated_at": now,
		}); err != nil {
			return fmt.Errorf("update delivered local order: %w", err)
		}

		// 如果有父订单，同步父订单状态
		localOrder, err := s.orderRepo.GetByID(procOrder.LocalOrderID)
		if err != nil {
			return fmt.Errorf("load delivered order for parent synchronization: %w", err)
		}
		if localOrder == nil {
			return procurementcontract.ErrOrderNotFound
		}
		if localOrder != nil && localOrder.ParentID != nil && s.orderLifecycle != nil {
			if status, syncErr := s.orderLifecycle.SyncParentStatus(*localOrder.ParentID, now); syncErr != nil {
				logger.Warnw("procurement_sync_parent_status_failed",
					"procurement_order_id", procOrder.ID,
					"parent_order_id", *localOrder.ParentID,
					"error", syncErr,
				)
				return syncErr
			} else {
				if status == "" {
					status = constants.OrderStatusDelivered
				}
				if status != constants.OrderStatusCanceled {
					_, _ = s.orderLifecycle.EnqueueStatusEmail(*localOrder.ParentID, status)
				}
			}
		} else if localOrder != nil && s.orderLifecycle != nil {
			_, _ = s.orderLifecycle.EnqueueStatusEmail(localOrder.ID, constants.OrderStatusDelivered)
		}
		if err := s.procRepo.UpdateStatus(procOrder.ID, "fulfilled", updates); err != nil {
			return fmt.Errorf("update procurement status: %w", err)
		}

		// 触发下游回调（多级连跳：本站作为中间节点，通知下游交付完成）
		if s.downstreamCallback != nil {
			s.downstreamCallback.EnqueueCallback(procOrder.LocalOrderID)
			// 如果有父订单，也通知父订单的下游
			if localOrder != nil && localOrder.ParentID != nil {
				s.downstreamCallback.EnqueueCallback(*localOrder.ParentID)
			}
		}

		// 通知 Bot 订单已交付
		if s.botNotifier != nil && localOrder != nil {
			notifyOrderID := localOrder.ID
			if localOrder.ParentID != nil {
				notifyOrderID = *localOrder.ParentID
			}
			go s.botNotifier.NotifyBotOrderFulfilled(localOrder.UserID, notifyOrderID)
		}

		logger.Infow("procurement_order_fulfilled",
			"procurement_order_id", procOrder.ID,
			"local_order_id", procOrder.LocalOrderID,
		)

	case "canceled":
		updates := map[string]interface{}{
			"updated_at": now,
		}
		changed, err := s.procRepo.UpdateStatusIfCurrent(procOrder.ID, procOrder.Status, "canceled", updates)
		if err != nil {
			return fmt.Errorf("update procurement status: %w", err)
		}
		if !changed {
			return nil
		}

		// 回退本地订单状态并通知管理员
		s.rollbackLocalOrderOnProcurementFailure(procOrder, "upstream canceled order")

		logger.Infow("procurement_order_canceled_by_upstream",
			"procurement_order_id", procOrder.ID,
			"local_order_id", procOrder.LocalOrderID,
		)
	case "refunded", "partially_refunded":
		updates := map[string]interface{}{
			"updated_at": now,
		}
		if fulfillment != nil && procOrder.Status != constants.ProcurementStatusManualDelivered {
			updates["upstream_payload"] = fulfillment.Payload
		}
		targetStatus := constants.ProcurementStatusPartiallyRefunded
		if upstreamStatus == "refunded" {
			targetStatus = constants.ProcurementStatusRefunded
		}
		if err := s.procRepo.UpdateStatus(procOrder.ID, targetStatus, updates); err != nil {
			return fmt.Errorf("update procurement status: %w", err)
		}
		logger.Infow("procurement_order_refunded",
			"procurement_order_id", procOrder.ID,
			"local_order_id", procOrder.LocalOrderID,
			"upstream_status", upstreamStatus,
			"local_status", targetStatus,
		)

	default:
		logger.Warnw("procurement_unknown_upstream_status",
			"procurement_order_id", procOrder.ID,
			"upstream_status", upstreamStatus,
		)
	}

	return nil
}

// createUpstreamFulfillment 在本地订单上创建上游交付记录
func (s *Service) createUpstreamFulfillment(orderID uint, uf *procurementcontract.Fulfillment, now time.Time) error {
	return s.orderLifecycle.CreateUpstreamFulfillment(orderID, uf, now)
}

// isUpstreamTransitionAllowed 上游回调允许的采购单状态转换：
// 已交付、已全额退款、已取消的采购单不再接受 delivered / canceled；
// 退款类回调不受限（部分退款可能先于交付到达）。
func isUpstreamTransitionAllowed(current, upstreamStatus string) bool {
	switch upstreamStatus {
	case "delivered", "completed", "fulfilled", "canceled":
		switch current {
		case constants.ProcurementStatusFulfilled, constants.ProcurementStatusCompleted, constants.ProcurementStatusManualDelivered,
			constants.ProcurementStatusRefunded, constants.ProcurementStatusCanceled:
			return false
		}
	}
	return true
}

func (s *Service) rewriteWithOrderSource(order *domain.LocalOrder, purchase *domain.Order, original *procurementcontract.Fulfillment) (*procurementcontract.Fulfillment, error) {
	delivery, err := s.deliveryRewriter.Rewrite(order, purchase.ConnectionID, original)
	if !errors.Is(err, procurementcontract.ErrDeliverySiteMissing) {
		return delivery, err
	}
	if s.connections == nil || (purchase.UpstreamOrderID == 0 && purchase.UpstreamOrderNo == "") {
		return nil, err
	}
	connection, lookupErr := s.connections.Open(purchase.ConnectionID)
	if lookupErr != nil || connection == nil {
		return nil, procurementcontract.ErrDeliverySiteMissing
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	detail, lookupErr := readSupplierOrder(ctx, connection, purchase)
	if lookupErr != nil || !sameSupplierOrder(detail, purchase) || mapProcurementUpstreamStatus(detail.Status) != "delivered" {
		return nil, procurementcontract.ErrDeliverySiteMissing
	}
	f := detail.Fulfillment
	if f == nil || f.Type != "auto" || len(f.DeliveryData) != 0 || strings.TrimSpace(f.Payload) == "" || len(f.Payload) > 200000 || f.Payload == original.Payload {
		return nil, procurementcontract.ErrDeliverySiteMissing
	}
	// The issuer reconciles exact card codes. The original receipt remains the
	// idempotency key and the only source of customer delivery contents.
	supplemented := *original
	supplemented.SourceOrderPayload = f.Payload
	return s.deliveryRewriter.Rewrite(order, purchase.ConnectionID, &supplemented)
}

func sameSupplierOrder(detail *procurementcontract.UpstreamOrder, purchase *domain.Order) bool {
	if detail == nil {
		return false
	}
	matchID := purchase.UpstreamOrderID != 0 && detail.OrderID != 0
	matchNumber := purchase.UpstreamOrderNo != "" && detail.OrderNo != ""
	return (matchID || matchNumber) && (!matchID || purchase.UpstreamOrderID == detail.OrderID) &&
		(!matchNumber || purchase.UpstreamOrderNo == detail.OrderNo)
}
