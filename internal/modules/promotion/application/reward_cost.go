package application

import (
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	"github.com/shopspring/decimal"
)

// UnitCost returns the higher known cost. Missing conversion data disables the discount.
func UnitCost(sku *productdomain.ProductSKU) decimal.Decimal {
	if sku == nil {
		return decimal.Zero
	}
	cost := sku.CostPriceAmount.Decimal
	if sku.SupplierCurrency != "" || !sku.SupplierUnitCost.Decimal.IsZero() {
		if sku.SupplierCurrency == "" || !sku.SupplierCNYRate.IsPositive() || !sku.SupplierUnitCost.Decimal.IsPositive() {
			return decimal.Zero
		}
		bid := sku.SupplierUnitCost.Decimal.Mul(sku.SupplierCNYRate).RoundCeil(2)
		cost = decimal.Max(cost, bid)
	}
	return cost.RoundCeil(2)
}
