package gormstore

import (
	"errors"
	"fmt"
	"time"

	"github.com/dujiao-next/internal/modules/cardsecret/contract"
	"github.com/dujiao-next/internal/modules/cardsecret/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// StockTargets reads the same on-sale catalog for the picker, verification and insertion.
func (r *Store) StockTargets(codes []string, productID, skuID uint) ([]contract.StockTarget, error) {
	var rows []struct {
		ProductID    uint
		SKUID        uint   `gorm:"column:sku_id"`
		SKUCode      string `gorm:"column:sku_code"`
		ConnectionID uint
		Title        jsonmap.JSON `gorm:"column:title_json;serializer:json"`
		Specs        jsonmap.JSON `gorm:"column:spec_values_json;serializer:json"`
	}
	query := r.db.Table("product_skus AS sku").
		Select("p.id AS product_id, sku.id AS sku_id, sku.sku_code, p.title_json, sku.spec_values_json, pm.connection_id").
		Joins("JOIN products p ON p.id = sku.product_id AND p.deleted_at IS NULL").
		Joins("JOIN product_mappings pm ON pm.local_product_id=p.id AND pm.deleted_at IS NULL").
		Joins("JOIN sku_mappings sm ON sm.product_mapping_id=pm.id AND sm.local_sku_id=sku.id AND sm.deleted_at IS NULL").
		Where("sku.sku_code IN ? AND sku.deleted_at IS NULL AND sku.is_active=? AND p.is_active=? AND p.fulfillment_type=? AND pm.is_active=? AND pm.upstream_fulfillment_type=?", codes, true, true, "upstream", true, "auto")
	if productID != 0 || skuID != 0 {
		query = query.Where("p.id=? AND sku.id=?", productID, skuID)
	}
	if err := query.Order("p.id ASC, sku.id ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	targets := make([]contract.StockTarget, 0, len(rows))
	for _, row := range rows {
		var name string
		for _, lang := range []string{"zh-CN", "zh-TW", "en-US"} {
			name, _ = row.Title[lang].(string)
			if name != "" {
				break
			}
		}
		targets = append(targets, contract.StockTarget{ProductID: row.ProductID, SKUID: row.SKUID, SKUCode: row.SKUCode, ProductName: name, ConnectionID: row.ConnectionID, SpecValues: row.Specs})
	}
	return targets, nil
}

func (r *Store) HasMappedCard(id string) (bool, error) {
	var count int64
	err := r.db.Model(&domain.Secret{}).Where("mapped_card_id=?", id).Count(&count).Error
	return count > 0, err
}

func (r *Store) InsertMappedCard(target contract.StockTarget, cardID, masked, sourceSite, requestID string, actor uint) (bool, error) {
	created := false
	err := r.db.Transaction(func(tx *gorm.DB) error {
		current, err := New(tx).StockTargets([]string{target.SKUCode}, target.ProductID, target.SKUID)
		if err != nil {
			return err
		}
		if len(current) != 1 || current[0].ConnectionID != target.ConnectionID {
			return errors.New("stock target changed")
		}
		exists, err := New(tx).HasMappedCard(cardID)
		if err != nil || exists {
			return err
		}
		now := time.Now()
		batch := domain.Batch{ProductID: target.ProductID, SKUID: target.SKUID, BatchNo: fmt.Sprintf("MAP-%s-%d", requestID, target.SKUID), Source: "paiplus", CreatedBy: &actor, CreatedAt: now, UpdatedAt: now}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "batch_no"}}, DoNothing: true}).Create(&batch).Error; err != nil {
			return err
		}
		var storedBatch domain.Batch
		if err := tx.Where("batch_no=? AND product_id=? AND sku_id=? AND source=? AND created_by=?", batch.BatchNo, target.ProductID, target.SKUID, "paiplus", actor).First(&storedBatch).Error; err != nil {
			return err
		}
		status := domain.StatusSourceHold
		if sourceSite == domain.WudiStockSite {
			status = domain.StatusAvailable
		}
		row := domain.Secret{ProductID: target.ProductID, SKUID: target.SKUID, BatchID: &storedBatch.ID, MappedCardID: &cardID, SourceSite: sourceSite, Secret: masked, Status: status, CreatedAt: now, UpdatedAt: now}
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "mapped_card_id"}}, DoNothing: true}).Create(&row)
		if result.Error != nil {
			return result.Error
		}
		created = result.RowsAffected == 1
		if created {
			return tx.Model(&storedBatch).UpdateColumn("total_count", gorm.Expr("total_count + 1")).Error
		}
		return nil
	})
	return created, err
}

// Pin the exact reserved set before calling the remote issuer. Cancel/expiry only
// release ordinary reservations, so a lost remote response cannot resell a claimed card.
func (r *Store) ClaimPaidMappedStock(orderID, productID, skuID uint, qty int) ([]string, error) {
	var ids []string
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var order struct{ Status string }
		if err := tx.Table("orders").Clauses(clause.Locking{Strength: "UPDATE"}).Select("status").Where("id=? AND deleted_at IS NULL", orderID).Take(&order).Error; err != nil {
			return err
		}
		if order.Status != "paid" {
			return errors.New("expected paid order")
		}
		query := func() *gorm.DB {
			return tx.Model(&domain.Secret{}).Where("order_id=? AND product_id=? AND sku_id=? AND mapped_card_id IS NOT NULL AND deleted_at IS NULL", orderID, productID, skuID)
		}
		if err := query().Where("status=?", domain.StatusReserved).Update("status", domain.StatusIssuing).Error; err != nil {
			return err
		}
		if err := query().Where("status=?", domain.StatusIssuing).Order("id").Pluck("mapped_card_id", &ids).Error; err != nil {
			return err
		}
		if qty < 1 || len(ids) != qty {
			return errors.New("mapped reservations do not match the paid order")
		}
		return nil
	})
	return ids, err
}

func (r *Store) CountMappedAvailable(productID, skuID uint) (int, error) {
	var n int64
	err := r.db.Model(&domain.Secret{}).Where("product_id=? AND sku_id=? AND mapped_card_id IS NOT NULL AND source_site=? AND status=? AND deleted_at IS NULL", productID, skuID, domain.WudiStockSite, domain.StatusAvailable).Count(&n).Error
	return int(n), err
}

func (r *Store) ListMappedForUpdate(productID, skuID uint, quantity int) ([]domain.Secret, error) {
	var rows []domain.Secret
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("product_id=? AND sku_id=? AND mapped_card_id IS NOT NULL AND source_site=? AND status=? AND deleted_at IS NULL", productID, skuID, domain.WudiStockSite, domain.StatusAvailable).Order("id").Limit(quantity).Find(&rows).Error
	return rows, err
}
