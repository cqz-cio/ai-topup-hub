package application

import (
	"time"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	promotioncontract "github.com/dujiao-next/internal/modules/promotion/contract"
	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"

	"github.com/shopspring/decimal"
)

// SelectMargin uses the same half-open interval for display and checkout.
func SelectMargin(rules []promotiondomain.Promotion, now time.Time) *promotiondomain.Promotion {
	for i := range rules {
		p := &rules[i]
		if promotiondomain.IsMarginType(p.Type) && p.IsActive && p.EndsAt != nil && now.Before(*p.EndsAt) && (p.StartsAt == nil || !now.Before(*p.StartsAt)) {
			return p
		}
	}
	return nil
}

// Use the SKU (never the product-level minimum). Keep the higher cost when
// an upstream bid and a separately maintained local cost are both present.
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

func QuoteMargin(p *promotiondomain.Promotion, product *productdomain.Product, sku *productdomain.ProductSKU, regular decimal.Decimal) (decimal.Decimal, error) {
	if p == nil || product == nil || sku == nil || !sku.IsActive || p.ScopeRefID != product.ID || !promotiondomain.IsMarginType(p.Type) {
		return decimal.Zero, promotioncontract.ErrInvalid
	}
	price, ok := p.MarginPrice(sku.PriceAmount.Decimal, UnitCost(sku), regular, productdomain.DecodePaymentChannelIDs(product.PaymentChannelIDs))
	if !ok {
		return decimal.Zero, promotioncontract.ErrMarginUnsafe
	}
	return price, nil
}
