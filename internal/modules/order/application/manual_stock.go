package application

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dujiao-next/internal/constants"
	cardcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

type manualStockSummary struct {
	BySKU           map[uint]int
	ByProductAll    map[uint]int
	ByLegacyProduct map[uint]int
}

func summarizeManualStockItems(items []orderdomain.OrderItem) manualStockSummary {
	result := manualStockSummary{
		BySKU:           make(map[uint]int),
		ByProductAll:    make(map[uint]int),
		ByLegacyProduct: make(map[uint]int),
	}
	for _, item := range items {
		if strings.TrimSpace(item.FulfillmentType) != constants.FulfillmentTypeManual {
			continue
		}
		if item.ProductID == 0 || item.Quantity <= 0 {
			continue
		}
		result.ByProductAll[item.ProductID] += item.Quantity
		if item.SKUID > 0 {
			result.BySKU[item.SKUID] += item.Quantity
			continue
		}
		result.ByLegacyProduct[item.ProductID] += item.Quantity
	}
	return result
}

func releaseManualStockByItems(productRepo productcontract.Repository, productSKURepo productcontract.SKURepository, items []orderdomain.OrderItem) error {
	var skuOp func(uint, int) (int64, error)
	if productSKURepo != nil {
		skuOp = productSKURepo.ReleaseManualStock
	}
	var productOp func(uint, int) (int64, error)
	if productRepo != nil {
		productOp = productRepo.ReleaseManualStock
	}
	return applyManualStockByItems(productRepo, productSKURepo, items, skuOp, productOp, false)
}

func ConsumeManualStockByItems(productRepo productcontract.Repository, productSKURepo productcontract.SKURepository, items []orderdomain.OrderItem) error {
	var skuOp func(uint, int) (int64, error)
	if productSKURepo != nil {
		skuOp = productSKURepo.ConsumeManualStock
	}
	var productOp func(uint, int) (int64, error)
	if productRepo != nil {
		productOp = productRepo.ConsumeManualStock
	}
	return applyManualStockByItems(productRepo, productSKURepo, items, skuOp, productOp, true)
}

func applyManualStockByItems(
	productRepo productcontract.Repository,
	productSKURepo productcontract.SKURepository,
	items []orderdomain.OrderItem,
	updateSKU func(uint, int) (int64, error),
	updateProduct func(uint, int) (int64, error),
	requireAffected bool,
) error {
	summary := summarizeManualStockItems(items)
	if productSKURepo != nil && updateSKU != nil {
		for skuID, quantity := range summary.BySKU {
			sku, err := productSKURepo.GetByID(skuID)
			if err != nil {
				return err
			}
			if sku == nil || sku.ManualStockTotal == constants.ManualStockUnlimited {
				continue
			}
			affected, err := updateSKU(skuID, quantity)
			if err != nil {
				return err
			}
			if requireAffected && affected != 1 {
				return ErrManualStockInsufficient
			}
		}
	}

	productSummary := summary.ByLegacyProduct
	if productSKURepo == nil {
		productSummary = summary.ByProductAll
	}
	if productRepo == nil || updateProduct == nil {
		return nil
	}
	for productID, quantity := range productSummary {
		product, err := productRepo.GetByID(strconv.FormatUint(uint64(productID), 10))
		if err != nil {
			return err
		}
		if product == nil || product.ManualStockTotal == constants.ManualStockUnlimited {
			continue
		}
		affected, err := updateProduct(productID, quantity)
		if err != nil {
			return err
		}
		if requireAffected && affected != 1 {
			return ErrManualStockInsufficient
		}
	}
	return nil
}

var errMappedStockChanged = fmt.Errorf("mapped stock reservation changed: %w", ErrCardSecretInsufficient)

type MappedStockCounter interface {
	CountMappedAvailable(productID, skuID uint) (int, error)
}

func (s *OrderService) SetMappedStock(stock MappedStockCounter) { s.mappedStock = stock }

// Price tiers use the entire requested quantity. Split the already priced line before
// coupon allocation and reseller snapshots, so each child has a single delivery route.
func splitStockPlan(plan childOrderPlan, stocked int) []childOrderPlan {
	var plans []childOrderPlan
	for stocked > 0 {
		n := min(stocked, 100)
		part := plan
		part.Item.Quantity = n
		part.Item.FulfillmentType = constants.FulfillmentTypeAuto
		part.Item.MappedStock = true
		fraction := func(remaining *decimal.Decimal) decimal.Decimal {
			total := *remaining
			value := total.Mul(decimal.NewFromInt(int64(n))).Div(decimal.NewFromInt(int64(plan.Item.Quantity))).Round(2)
			*remaining = total.Sub(value)
			return value
		}
		part.TotalAmount = fraction(&plan.TotalAmount)
		part.MemberDiscount = fraction(&plan.MemberDiscount)
		part.PromotionDiscount = fraction(&plan.PromotionDiscount)
		part.WholesaleDiscount = fraction(&plan.WholesaleDiscount)
		part.Item.OriginalTotalPrice = money.FromDecimal(fraction(&plan.Item.OriginalTotalPrice.Decimal))
		part.Item.TotalPrice = money.FromDecimal(part.TotalAmount)
		if plan.Item.CostTotal != nil {
			remainder := plan.Item.CostTotal.Decimal
			v := money.FromDecimal(fraction(&remainder))
			rest := money.FromDecimal(remainder)
			part.Item.CostTotal = &v
			plan.Item.CostTotal = &rest
		}
		plans = append(plans, part)
		plan.Item.Quantity -= n
		stocked -= n
	}
	if plan.Item.Quantity > 0 {
		plan.Item.TotalPrice = money.FromDecimal(plan.TotalAmount)
		plans = append(plans, plan)
	}
	return plans
}

func selectOrderCards(store cardcontract.Repository, plan childOrderPlan) ([]carddomain.Secret, error) {
	if !plan.Item.MappedStock {
		return store.ListAvailableByProductForUpdate(plan.Item.ProductID, plan.Item.SKUID, plan.Item.Quantity)
	}
	stock, ok := store.(interface {
		ListMappedForUpdate(uint, uint, int) ([]carddomain.Secret, error)
	})
	if !ok {
		return nil, ErrCardSecretInsufficient
	}
	return stock.ListMappedForUpdate(plan.Item.ProductID, plan.Item.SKUID, plan.Item.Quantity)
}
