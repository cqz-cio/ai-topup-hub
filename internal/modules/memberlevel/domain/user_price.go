package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

// UserPrice fixes a customer's unit price. SKU 0 applies to every SKU of a product.
type UserPrice struct {
	ID          uint         `gorm:"primarykey" json:"id"`
	UserID      uint         `gorm:"uniqueIndex:idx_user_product_price;not null" json:"user_id"`
	ProductID   uint         `gorm:"uniqueIndex:idx_user_product_price;not null" json:"product_id"`
	SKUID       uint         `gorm:"column:sku_id;uniqueIndex:idx_user_product_price;not null;default:0" json:"sku_id"`
	PriceAmount money.Amount `gorm:"type:decimal(20,2);not null" json:"price_amount"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

func (UserPrice) TableName() string { return "user_product_prices" }

// XPrice stores only explicit prices. SKU 0 is a product default, never retail.
type XPrice struct {
	ProductID   uint         `gorm:"primaryKey;autoIncrement:false" json:"product_id"`
	SKUID       uint         `gorm:"column:sku_id;primaryKey;autoIncrement:false" json:"sku_id"`
	PriceAmount money.Amount `gorm:"type:decimal(20,2);not null" json:"price_amount"`
}

func (XPrice) TableName() string { return "x_product_prices" }

// XCatalog is nil for ordinary customers. An empty non-nil catalog hides everything.
// Each product's active, priced SKUs are ordered just like storefront selectors.
type XCatalog map[uint][]XPrice

func (c XCatalog) Price(productID, skuID uint) (money.Amount, bool) {
	for _, row := range c[productID] {
		if row.SKUID == skuID {
			return row.PriceAmount, true
		}
	}
	return money.Amount{}, false
}
