package gormstore

import (
	"errors"
	"time"

	"github.com/dujiao-next/internal/constants"
	fulfillmentcontract "github.com/dujiao-next/internal/modules/fulfillment/contract"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Store 是交付记录端口的 GORM 实现。
type Store struct{ db *gorm.DB }

var _ fulfillmentcontract.Store = (*Store)(nil)

func New(db *gorm.DB) *Store { return &Store{db: db} }

// Called on the order transaction, after the local order has been locked.
// Competes with the worker's submission claim. Keep the original supplier
// reference, receipt, cost and error for reconciliation, even on a failed order.
func (r *Store) StopProcurementForDelivery(orderID uint, mark *fulfillmentdomain.ManualMark, now time.Time) (bool, error) {
	var purchase struct {
		ID     uint
		Status string
	}
	err := r.db.Table("procurement_orders").Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "status").Where("local_order_id = ? AND deleted_at IS NULL", orderID).Take(&purchase).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	switch purchase.Status {
	case constants.ProcurementStatusPending, constants.ProcurementStatusFailed, constants.ProcurementStatusRejected,
		constants.ProcurementStatusCanceled, constants.ProcurementStatusAccepted:
	default:
		// Never hide an in-flight debit, an unresolved balance purchase or a refund.
		return false, nil
	}
	mark.ProcurementID, mark.ProcurementStatus = purchase.ID, purchase.Status
	result := r.db.Table("procurement_orders").
		Where("id = ? AND status = ? AND deleted_at IS NULL AND delivery_claim_until <= ?", purchase.ID, purchase.Status, now.UnixMilli()).
		Updates(map[string]any{"status": constants.ProcurementStatusManualDelivered, "next_retry_at": nil, "updated_at": now})
	return result.RowsAffected == 1, result.Error
}

// Create 创建交付记录
func (r *Store) Create(fulfillment *fulfillmentdomain.Fulfillment) error {
	return r.db.Create(fulfillment).Error
}

// GetByOrderID 根据订单 ID 获取交付记录(不存在返回 nil, nil),不加锁。
func (r *Store) GetByOrderID(orderID uint) (*fulfillmentdomain.Fulfillment, error) {
	var existing fulfillmentdomain.Fulfillment
	if err := r.db.Where("deleted_at IS NULL AND order_id = ?", orderID).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &existing, nil
}

// FindByOrderIDForUpdate 用于事务内的存在性检查,加 SELECT ... FOR UPDATE 行锁防止并发双重交付。
// 返回 (record, found, err)。
func (r *Store) FindByOrderIDForUpdate(orderID uint) (*fulfillmentdomain.Fulfillment, bool, error) {
	var existing fulfillmentdomain.Fulfillment
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("deleted_at IS NULL AND order_id = ?", orderID).
		First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &existing, true, nil
}
