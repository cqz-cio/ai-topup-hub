package gormstore

import (
	"errors"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"

	memberlevelcontract "github.com/dujiao-next/internal/modules/memberlevel/contract"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	"gorm.io/gorm"
)

type UserPriceStore struct{ db *gorm.DB }

func NewUserPriceStore(db *gorm.DB) *UserPriceStore { return &UserPriceStore{db: db} }

func (r *UserPriceStore) ListByUser(userID uint) ([]memberleveldomain.UserPrice, error) {
	var prices []memberleveldomain.UserPrice
	err := r.db.Where("user_id = ?", userID).
		Where("product_id IN (?)", r.db.Table("products").Select("id").Where("deleted_at IS NULL")).
		Where("sku_id = 0 OR sku_id IN (?)", r.db.Table("product_skus").Select("id").Where("deleted_at IS NULL")).
		Order("product_id, sku_id").Find(&prices).Error
	return prices, err
}

func (r *UserPriceStore) GetByUserProductSKU(userID, productID, skuID uint) (*memberleveldomain.UserPrice, error) {
	var price memberleveldomain.UserPrice
	err := r.db.Where("user_id = ? AND product_id = ? AND sku_id IN ?", userID, productID, []uint{skuID, 0}).Order("sku_id DESC").First(&price).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &price, nil
}

func (r *UserPriceStore) ReplaceByUser(userID uint, prices []memberleveldomain.UserPrice) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Table("users").Where("id = ? AND deleted_at IS NULL", userID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return memberlevelcontract.ErrUserNotFound
		}
		checked := make(map[uint]bool)
		for _, price := range prices {
			if price.UserID != userID {
				return memberlevelcontract.ErrPriceInvalid
			}
			if !checked[price.ProductID] {
				if err := tx.Table("products").Where("id = ? AND deleted_at IS NULL", price.ProductID).Count(&count).Error; err != nil {
					return err
				}
				if count != 1 {
					return memberlevelcontract.ErrPriceInvalid
				}
				checked[price.ProductID] = true
			}
			if price.SKUID > 0 {
				if err := tx.Table("product_skus").Where("id = ? AND product_id = ? AND deleted_at IS NULL", price.SKUID, price.ProductID).Count(&count).Error; err != nil {
					return err
				}
				if count != 1 {
					return memberlevelcontract.ErrPriceInvalid
				}
			}
		}
		if err := tx.Where("user_id = ?", userID).Delete(&memberleveldomain.UserPrice{}).Error; err != nil {
			return err
		}
		if len(prices) == 0 {
			return nil
		}
		rows := append([]memberleveldomain.UserPrice(nil), prices...)
		for i := range rows {
			rows[i].ID = 0
		}
		return tx.CreateInBatches(rows, 100).Error
	})
}

var _ memberlevelcontract.UserPriceRepository = (*UserPriceStore)(nil)

func (r *UserPriceStore) ListXPrices() ([]memberleveldomain.XPrice, error) {
	var rows []memberleveldomain.XPrice
	err := r.db.Order("product_id, sku_id").Find(&rows).Error
	return rows, err
}

// Resolve overrides and fallback in a single read. Never join to a domestic price.
// Only active SKUs on visible products can enter a catalog or a checkout.
func (r *UserPriceStore) ActiveXPrices(productID, skuID uint) ([]memberleveldomain.XPrice, error) {
	var rows []memberleveldomain.XPrice
	q := r.db.Table("product_skus AS s").
		Select("s.product_id, s.id AS sku_id, COALESCE(v.price_amount, d.price_amount) AS price_amount").
		Joins("JOIN products p ON p.id=s.product_id AND p.deleted_at IS NULL AND p.is_active=?", true).
		Joins("JOIN categories c ON c.id=p.category_id AND c.deleted_at IS NULL AND c.is_active=?", true).
		Joins("LEFT JOIN x_product_prices v ON v.product_id=s.product_id AND v.sku_id=s.id").
		Joins("LEFT JOIN x_product_prices d ON d.product_id=s.product_id AND d.sku_id=0").
		Where("s.deleted_at IS NULL AND s.is_active=? AND COALESCE(v.price_amount,d.price_amount)>0", true)
	if productID != 0 {
		q = q.Where("s.product_id=?", productID)
	}
	if skuID != 0 {
		q = q.Where("s.id=?", skuID)
	}
	err := q.Order("s.product_id, s.sort_order DESC, s.id").Scan(&rows).Error
	return rows, err
}

// A patch touches only changed cells. Optimistic comparisons prevent stale edits
// and a bad reference rolls back the whole request, including preceding deletes.
func (r *UserPriceStore) UpdateXPrices(changes []memberlevelcontract.XPriceChange) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		for _, change := range changes {
			var count int64
			q := tx.Table("products").Where("id=? AND deleted_at IS NULL", change.ProductID)
			if change.SKUID != 0 {
				q = q.Where("EXISTS (SELECT 1 FROM product_skus s WHERE s.product_id=products.id AND s.id=? AND s.deleted_at IS NULL)", change.SKUID)
			}
			if err := q.Count(&count).Error; err != nil {
				return err
			}
			if count != 1 {
				return memberlevelcontract.ErrPriceInvalid
			}
			var value money.Amount
			if change.After != "" {
				n, err := decimal.NewFromString(change.After)
				if err != nil {
					return memberlevelcontract.ErrPriceInvalid
				}
				value = money.FromDecimal(n)
			}
			var write *gorm.DB
			if change.Before == "" {
				write = tx.Create(&memberleveldomain.XPrice{ProductID: change.ProductID, SKUID: change.SKUID, PriceAmount: value})
			} else {
				before, err := decimal.NewFromString(change.Before)
				if err != nil {
					return memberlevelcontract.ErrPriceInvalid
				}
				match := tx.Model(&memberleveldomain.XPrice{}).Where("product_id=? AND sku_id=? AND price_amount=?", change.ProductID, change.SKUID, before)
				if change.After == "" {
					write = match.Delete(&memberleveldomain.XPrice{})
				} else {
					write = match.Update("price_amount", value)
				}
			}
			if errors.Is(write.Error, gorm.ErrDuplicatedKey) {
				return memberlevelcontract.ErrXPriceChanged
			}
			if write.Error != nil {
				return write.Error
			}
			if write.RowsAffected != 1 {
				return memberlevelcontract.ErrXPriceChanged
			}
		}
		return nil
	})
}
