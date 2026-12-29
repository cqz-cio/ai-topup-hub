package gormstore

import (
	"errors"
	"time"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/modules/procurement/infrastructure/orderreader"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct {
	db *gorm.DB
}

var _ procurementcontract.Repository = (*Store)(nil)
var _ procurementcontract.RecoveryReader = (*Store)(nil)

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) GetByID(id uint) (*procurementdomain.Order, error) {
	var order procurementdomain.Order
	if err := preloadProcurement(s.active()).First(&order, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err := s.attachLocalOrder(&order); err != nil {
		return nil, err
	}
	return &order, nil
}

func (s *Store) GetByLocalOrderID(localOrderID uint) (*procurementdomain.Order, error) {
	return s.first("local_order_id = ?", localOrderID)
}

func (s *Store) GetByLocalOrderNo(localOrderNo string) (*procurementdomain.Order, error) {
	return s.first("local_order_no = ?", localOrderNo)
}

func (s *Store) first(query string, argument any) (*procurementdomain.Order, error) {
	var order procurementdomain.Order
	if err := preloadProcurement(s.active().Where(query, argument)).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err := s.attachLocalOrder(&order); err != nil {
		return nil, err
	}
	return &order, nil
}

func (s *Store) Create(order *procurementdomain.Order) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		// Serialize late queue recovery with an operator marking an order
		// that has not yet acquired a procurement row.
		var local orderdomain.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status", "refunded_amount").
			Where("id = ? AND deleted_at IS NULL", order.LocalOrderID).Take(&local).Error; err != nil {
			return err
		}
		if (local.Status != constants.OrderStatusPaid && local.Status != constants.OrderStatusFulfilling) || local.RefundedAmount.IsPositive() {
			return procurementcontract.ErrStatusInvalid
		}
		return tx.Omit(clause.Associations).Create(order).Error
	})
}

// The fulfillment outlives the procurement status, which may later reflect a refund.
const hasManualDelivery = "EXISTS (SELECT 1 FROM fulfillments f WHERE f.order_id = procurement_orders.local_order_id AND f.type = ? AND f.deleted_at IS NULL)"

func (s *Store) UpdateStatus(id uint, status string, updates map[string]interface{}) error {
	if updates == nil {
		updates = map[string]interface{}{}
	}
	updates["status"] = status
	if cost, ok := updates["cost_cny"].(money.Amount); ok && status == "accepted" {
		return s.recordAcceptedCost(id, cost, updates)
	}
	query := s.db.Model(&procurementdomain.Order{}).Where("id = ? AND deleted_at IS NULL", id)
	if status != constants.ProcurementStatusRefunded && status != constants.ProcurementStatusPartiallyRefunded {
		query = query.Where("status <> ?", constants.ProcurementStatusManualDelivered)
	} else if payload, ok := updates["upstream_payload"]; ok {
		// Refund notices can arrive more than once, or race the manual handoff.
		updates["upstream_payload"] = gorm.Expr("CASE WHEN "+hasManualDelivery+" THEN upstream_payload ELSE ? END", constants.FulfillmentTypeManual, payload)
	}
	return query.Updates(updates).Error
}

// Store the receipt and the reporting cost together. The raw bid stays on the
// order item so a later currency change cannot enlarge its purchase limit.
func (s *Store) recordAcceptedCost(id uint, cost money.Amount, updates map[string]interface{}) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var p procurementdomain.Order
		if err := tx.Select("id", "local_order_id").Where("deleted_at IS NULL").First(&p, id).Error; err != nil {
			return err
		}
		var items []orderdomain.OrderItem
		if err := tx.Select("id", "quantity").Where("order_id = ? AND deleted_at IS NULL", p.LocalOrderID).Limit(2).Find(&items).Error; err != nil {
			return err
		}
		if len(items) != 1 || items[0].Quantity < 1 {
			return errors.New("cannot assign supplier receipt to one order item")
		}
		saved := tx.Model(&p).Where("status = ? AND cost_cny IS NULL", "submitting").Updates(updates)
		if saved.Error != nil {
			return saved.Error
		}
		if saved.RowsAffected != 1 {
			return errors.New("supplier acceptance no longer awaiting a receipt")
		}
		unit := cost.Decimal.DivRound(decimal.NewFromInt(int64(items[0].Quantity)), 2)
		return tx.Model(&items[0]).UpdateColumns(map[string]interface{}{"cost_price": unit, "cost_total": cost}).Error
	})
}

func (s *Store) UpdateStatusIfCurrent(id uint, current, status string, updates map[string]interface{}) (bool, error) {
	if updates == nil {
		updates = map[string]interface{}{}
	}
	updates["status"] = status
	query := s.db.Model(&procurementdomain.Order{}).
		Where("id = ? AND deleted_at IS NULL AND status = ?", id, current)
	if status == constants.ProcurementStatusCanceled && current == constants.ProcurementStatusPartiallyRefunded {
		query = query.Where("NOT "+hasManualDelivery, constants.FulfillmentTypeManual)
	}
	result := query.Updates(updates)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) ClaimSubmission(id uint) (bool, error) {
	result := s.db.Model(&procurementdomain.Order{}).
		Where("id = ? AND deleted_at IS NULL AND status IN ?", id, []string{"pending", "failed"}).
		Where("EXISTS (SELECT 1 FROM orders o WHERE o.id = procurement_orders.local_order_id AND o.deleted_at IS NULL AND o.status IN ('paid', 'fulfilling') AND COALESCE(o.refunded_amount, 0) = 0)").
		Updates(map[string]interface{}{"status": "submitting", "updated_at": time.Now(), "error_message": ""})
	return result.RowsAffected == 1, result.Error
}

func (s *Store) PreserveDelivery(id uint, current, payload, bindingState string) (int64, error) {
	if bindingState != "paiplus_binding_pending" && bindingState != "paiplus_format_review" {
		return 0, errors.New("invalid binding state")
	}
	// Two 20s issuer requests and one 15s receipt lookup are possible. Allow
	// recovery after a worker crash without holding a transaction across HTTP.
	now := time.Now()
	claim := now.Add(90 * time.Second).UnixMilli()
	result := s.db.Model(&procurementdomain.Order{}).
		Where("id = ? AND deleted_at IS NULL AND status = ? AND (upstream_payload IS NULL OR upstream_payload = '' OR upstream_payload = ?)", id, current, payload).
		Where("delivery_claim_until <= ?", now.UnixMilli()).
		Where("NOT "+hasManualDelivery, constants.FulfillmentTypeManual).
		Updates(map[string]interface{}{"upstream_payload": payload, "error_code": bindingState, "error_message": "store card binding pending; source preserved", "updated_at": now, "delivery_claim_until": claim})
	if result.Error != nil || result.RowsAffected != 1 {
		return 0, result.Error
	}
	return claim, nil
}

func (s *Store) ReleaseDeliveryClaim(id uint, claim int64) error {
	return s.db.Model(&procurementdomain.Order{}).Where("id = ? AND delivery_claim_until = ?", id, claim).
		UpdateColumn("delivery_claim_until", 0).Error
}

func (s *Store) FindPaidOrdersMissingProcurement(limit int, window *procurementdomain.PurchaseWindow) ([]uint, error) {
	var ids []uint
	err := s.ordersWithinPurchaseWindow(s.db.Table("orders AS o").Select("o.id"), window, true).
		Where("o.deleted_at IS NULL AND o.status IN ?", []string{"paid", "fulfilling"}).
		Where("NOT EXISTS (SELECT 1 FROM orders child WHERE child.parent_id=o.id AND child.deleted_at IS NULL)").
		Where("EXISTS (SELECT 1 FROM order_items i WHERE i.order_id=o.id AND i.deleted_at IS NULL AND i.fulfillment_type='upstream')").
		Where("NOT EXISTS (SELECT 1 FROM procurement_orders p WHERE p.local_order_id=o.id)").
		Order("o.id ASC").Limit(limit).Scan(&ids).Error
	return ids, err
}

func (s *Store) ListRecoverable(before time.Time, limit int, window *procurementdomain.PurchaseWindow) ([]procurementdomain.Order, error) {
	var orders []procurementdomain.Order
	query := s.active()
	if window != nil {
		query = query.Where(s.timeAfterSQL("created_at"), window.PaidAfter).
			Where("local_order_id IN (?)", s.ordersWithinPurchaseWindow(s.db.Table("orders AS o").Select("o.id"), window, false)).
			Where("status = 'accepted' OR local_order_id IN (?)", s.ordersWithinPurchaseWindow(s.db.Table("orders AS o").Select("o.id"), window, true))
	}
	err := query.Where("status IN ? AND updated_at <= ?", []string{"pending", "failed", "accepted", "submitting"}, before).
		Where("next_retry_at IS NULL OR next_retry_at <= ?", time.Now()).
		Order("updated_at ASC").Limit(limit).Find(&orders).Error
	return orders, err
}

func (s *Store) List(filter procurementcontract.ListFilter) ([]procurementdomain.Order, int64, error) {
	query := applyFilter(s.active().Model(&procurementdomain.Order{}), filter)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if filter.Status == constants.ProcurementStatusManualReview {
		// The guarded transition into manual review sets updated_at. Polling and
		// retry do not update orders while they are waiting for verification.
		oldest := "updated_at ASC, id ASC"
		if s.db.Dialector.Name() == "sqlite" {
			oldest = "julianday(updated_at) ASC, id ASC"
		}
		query = query.Order(oldest)
	} else {
		query = query.Order("created_at DESC")
	}
	query = preloadProcurement(query)
	if filter.Page > 0 && filter.PageSize > 0 {
		query = query.Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize)
	}
	var orders []procurementdomain.Order
	if err := query.Find(&orders).Error; err != nil {
		return nil, 0, err
	}
	if err := s.attachLocalOrders(orders); err != nil {
		return nil, 0, err
	}
	return orders, total, nil
}

func (s *Store) StatsByStatus(filter procurementcontract.ListFilter) (procurementcontract.StatusStats, error) {
	filter.Status = ""
	type row struct {
		Status           string
		Count            int64
		OldestReviewUnix *int64
	}
	var rows []row
	query := applyFilter(s.active().Model(&procurementdomain.Order{}), filter)
	// Normalize timezone offsets before comparing. Return counts and age from
	// the same snapshot, without loading orders or fetching supplier details.
	epoch := "CAST(FLOOR(EXTRACT(EPOCH FROM updated_at)) AS BIGINT)"
	if s.db.Dialector.Name() == "sqlite" {
		epoch = "CAST(strftime('%s', updated_at) AS INTEGER)"
	}
	if err := query.Select("status, COUNT(*) AS count, MIN(CASE WHEN status = ? THEN "+epoch+" END) AS oldest_review_unix", constants.ProcurementStatusManualReview).Group("status").Scan(&rows).Error; err != nil {
		return procurementcontract.StatusStats{}, err
	}
	result := procurementcontract.StatusStats{ByStatus: make(map[string]int64, len(rows))}
	for _, item := range rows {
		result.ByStatus[item.Status] = item.Count
		result.Total += item.Count
		if item.OldestReviewUnix != nil {
			oldest := time.Unix(*item.OldestReviewUnix, 0).UTC()
			result.OldestManualReviewAt = &oldest
		}
	}
	return result, nil
}

func (s *Store) ListByConnectionAndTimeRange(connectionID uint, start, end time.Time) ([]procurementdomain.Order, error) {
	var orders []procurementdomain.Order
	query := preloadProcurement(s.active().Where(
		"connection_id = ? AND created_at >= ? AND created_at <= ?",
		connectionID, start, end,
	))
	if err := query.Find(&orders).Error; err != nil {
		return nil, err
	}
	if err := s.attachLocalOrders(orders); err != nil {
		return nil, err
	}
	return orders, nil
}

func (s *Store) active() *gorm.DB {
	return s.db.Where("procurement_orders.deleted_at IS NULL")
}

func preloadProcurement(query *gorm.DB) *gorm.DB {
	return query.Preload("Connection", "deleted_at IS NULL")
}

func applyFilter(query *gorm.DB, filter procurementcontract.ListFilter) *gorm.DB {
	if filter.ConnectionID > 0 {
		query = query.Where("connection_id = ?", filter.ConnectionID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.LocalOrderNo != "" {
		query = query.Where("local_order_no = ?", filter.LocalOrderNo)
	}
	if filter.UpstreamOrderNo != "" {
		query = query.Where("upstream_order_no = ?", filter.UpstreamOrderNo)
	}
	if filter.CreatedFrom != nil {
		query = query.Where("created_at >= ?", *filter.CreatedFrom)
	}
	if filter.CreatedTo != nil {
		query = query.Where("created_at <= ?", *filter.CreatedTo)
	}
	return query
}

func (s *Store) attachLocalOrder(order *procurementdomain.Order) error {
	if order == nil || order.LocalOrderID == 0 {
		return nil
	}
	var local orderdomain.Order
	if err := s.db.
		Where("orders.deleted_at IS NULL").
		Preload("Items", "deleted_at IS NULL").
		First(&local, order.LocalOrderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	snapshot := orderreader.MapOrder(local)
	order.LocalOrder = &snapshot
	return nil
}

func (s *Store) attachLocalOrders(orders []procurementdomain.Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(orders))
	for i := range orders {
		if orders[i].LocalOrderID > 0 {
			ids = append(ids, orders[i].LocalOrderID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var locals []orderdomain.Order
	if err := s.db.
		Where("orders.deleted_at IS NULL AND id IN ?", ids).
		Preload("Items", "deleted_at IS NULL").
		Find(&locals).Error; err != nil {
		return err
	}
	byID := make(map[uint]procurementdomain.LocalOrder, len(locals))
	for i := range locals {
		byID[locals[i].ID] = orderreader.MapOrder(locals[i])
	}
	for i := range orders {
		if snapshot, ok := byID[orders[i].LocalOrderID]; ok {
			snapshot := snapshot
			orders[i].LocalOrder = &snapshot
		}
	}
	return nil
}
