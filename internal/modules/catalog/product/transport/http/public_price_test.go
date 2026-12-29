package producthttp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	memberdomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

type marginPriceExample struct {
	ProductPromotionDecorator
	MemberLevelPricing
	end   time.Time
	kind  string
	value int64
}

func (s marginPriceExample) GetProductPromotions(id uint) ([]promotiondomain.Promotion, error) {
	return []promotiondomain.Promotion{{ID: 8, ScopeRefID: id, IsActive: true, Type: s.kind, Value: money.FromDecimal(decimal.NewFromInt(s.value)), EndsAt: &s.end}}, nil
}
func (s marginPriceExample) GetLevelPricesByProduct(id uint) ([]memberdomain.MemberLevelPrice, error) {
	return []memberdomain.MemberLevelPrice{
		{ProductID: id, MemberLevelID: 1, PriceAmount: money.FromDecimal(decimal.NewFromInt(500))},
		{ProductID: id, MemberLevelID: 1, SKUID: 2, PriceAmount: money.FromDecimal(decimal.NewFromInt(280))},
		{ProductID: id, MemberLevelID: 2, PriceAmount: money.FromDecimal(decimal.NewFromInt(222))},
	}, nil
}

func TestTimedPriceIsViewerAndSKUSpecific(t *testing.T) {
	s := marginPriceExample{end: time.Now().Add(time.Hour), kind: constants.PromotionTypeMarginPrice, value: 500}
	h := &PublicHandler{memberLevels: s}
	p := &productdomain.Product{ID: 1}
	for i := uint(1); i <= 3; i++ {
		p.SKUs = append(p.SKUs, productdomain.ProductSKU{ID: i, PriceAmount: money.FromDecimal(decimal.NewFromInt(1000)), CostPriceAmount: money.FromDecimal(decimal.NewFromInt(100)), IsActive: true})
	}
	p.SKUs[2].CostPriceAmount = money.Amount{}
	level := &memberdomain.MemberLevel{ID: 1, IsActive: true}
	for _, test := range []struct {
		kind                             string
		value                            int64
		level                            *memberdomain.MemberLevel
		personal                         bool
		audience, regular, price, second string
	}{
		{constants.PromotionTypeMarginPrice, 500, nil, false, "public", "1000.00", "500.00", "500.00"},
		{constants.PromotionTypeMarginFixed, 500, nil, false, "public", "1000.00", "500.00", "500.00"},
		{constants.PromotionTypeMarginFixed, 500, level, false, "member", "500.00", "277.77", "180.00"},
		{constants.PromotionTypeMarginFixed, 500, level, true, "personal", "280.00", "180.00", "180.00"},
		{constants.PromotionTypeMarginRate, 5, nil, false, "public", "1000.00", "550.00", "550.00"},
		{constants.PromotionTypeMarginRate, 5, level, false, "member", "500.00", "300.00", "190.00"},
		{constants.PromotionTypeMarginRate, 5, level, true, "personal", "280.00", "190.00", "190.00"},
	} {
		s.kind, s.value = test.kind, test.value
		var prices map[[2]uint]money.Amount
		if test.personal {
			prices = map[[2]uint]money.Amount{{1, 1}: money.FromDecimal(decimal.NewFromInt(280))}
		}
		item, err := h.decoratePrices(p, s, prices, test.level)
		if err != nil {
			t.Fatal(err)
		}
		if item.TimedOffer == nil || item.TimedOffer.Audience != test.audience || item.TimedOffer.Regular.StringFixed(2) != test.regular || item.EffectivePriceAmount.StringFixed(2) != test.price || item.SKUs[1].EffectivePriceAmount.StringFixed(2) != test.second ||
			!item.SKUs[2].PriceUnavailable || item.SKUs[2].TimedOffer != nil {
			t.Fatalf("wrong offer: %+v", item)
		}
		body, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"cost_price", "margin_costs", "supplier_unit", "222.00", "merchant_fees"} {
			if strings.Contains(string(body), private) {
				t.Errorf("private value %s exposed", private)
			}
		}
	}
}

type stubResellerDisplayPricer struct {
	result *reseller.DisplayPriceResult
	err    error
}

func (s stubResellerDisplayPricer) LoadDisplayPricingBatch(tenant reseller.TenantContext, products []productdomain.Product) (*reseller.DisplayPricingBatch, error) {
	return &reseller.DisplayPricingBatch{Tenant: tenant}, nil
}

func (s stubResellerDisplayPricer) ResolveDisplayPrices(tenant reseller.TenantContext, product *productdomain.Product, batch *reseller.DisplayPricingBatch) (*reseller.DisplayPriceResult, error) {
	return s.result, s.err
}

func TestDecoratePublicProductDisplayPricePrefersFirstActiveSKU(t *testing.T) {
	h := &PublicHandler{}
	product := &productdomain.Product{
		ID:          1,
		PriceAmount: money.FromDecimal(decimal.RequireFromString("59.90")),
		SKUs: []productdomain.ProductSKU{
			{
				ID:          11,
				IsActive:    true,
				SortOrder:   100,
				PriceAmount: money.FromDecimal(decimal.RequireFromString("89.90")),
			},
			{
				ID:          12,
				IsActive:    true,
				SortOrder:   10,
				PriceAmount: money.FromDecimal(decimal.RequireFromString("49.90")),
			},
		},
	}

	item, err := h.decoratePublicProduct(product, nil)
	if err != nil {
		t.Fatalf("decoratePublicProduct failed: %v", err)
	}
	expected := decimal.RequireFromString("89.90")
	if !item.PriceAmount.Decimal.Equal(expected) {
		t.Fatalf("expected display price %s, got: %s", expected.String(), item.PriceAmount.String())
	}
}

func TestDecoratePublicProductForTenantUsesResellerPricesAndHidesMainDiscounts(t *testing.T) {
	product := &productdomain.Product{
		ID:          1,
		Slug:        "reseller-display",
		PriceAmount: money.FromDecimal(decimal.NewFromInt(100)),
		WholesalePrices: productdomain.WholesalePriceTiers{
			{MinQuantity: 5, UnitPrice: money.FromDecimal(decimal.NewFromInt(80))},
		},
		SKUs: []productdomain.ProductSKU{
			{
				ID:          11,
				ProductID:   1,
				SKUCode:     "VISIBLE",
				IsActive:    true,
				SortOrder:   100,
				PriceAmount: money.FromDecimal(decimal.NewFromInt(100)),
			},
			{
				ID:          12,
				ProductID:   1,
				SKUCode:     "HIDDEN",
				IsActive:    true,
				SortOrder:   10,
				PriceAmount: money.FromDecimal(decimal.NewFromInt(90)),
			},
		},
	}
	h := &PublicHandler{pricer: stubResellerDisplayPricer{result: &reseller.DisplayPriceResult{
		Visible:      true,
		ProductID:    1,
		DisplaySKUID: 11,
		DisplayPrice: money.FromDecimal(decimal.NewFromInt(130)),
		SKUPrices: map[uint]money.Amount{
			11: money.FromDecimal(decimal.NewFromInt(130)),
		},
		HiddenSKUIDs: map[uint]bool{12: true},
	}}}
	tenant := reseller.ResellerTenantContext("shop.example.test", 10, 99, "shop.example.test")

	item, err := h.decoratePublicProductForTenant(product, nil, tenant, &reseller.DisplayPricingBatch{})
	if err != nil {
		t.Fatalf("decoratePublicProductForTenant failed: %v", err)
	}
	if !item.PriceAmount.Decimal.Equal(decimal.NewFromInt(130)) {
		t.Fatalf("expected reseller product price 130, got %s", item.PriceAmount.String())
	}
	if len(item.SKUs) != 1 || item.SKUs[0].ID != 11 {
		t.Fatalf("expected only visible sku 11, got %+v", item.SKUs)
	}
	if !item.SKUs[0].PriceAmount.Decimal.Equal(decimal.NewFromInt(130)) {
		t.Fatalf("expected reseller sku price 130, got %s", item.SKUs[0].PriceAmount.String())
	}
	if item.PromotionPriceAmount != nil || item.PromotionID != nil || len(item.PromotionRules) > 0 {
		t.Fatalf("reseller display must not expose main promotion fields: %+v", item)
	}
	if len(item.WholesalePrices) > 0 {
		t.Fatalf("reseller display must not expose main wholesale prices: %+v", item.WholesalePrices)
	}
}

func TestDecoratePublicProductForTenantHiddenProduct(t *testing.T) {
	h := &PublicHandler{pricer: stubResellerDisplayPricer{result: &reseller.DisplayPriceResult{Visible: false}}}
	tenant := reseller.ResellerTenantContext("shop.example.test", 10, 99, "shop.example.test")
	product := &productdomain.Product{
		ID:          1,
		PriceAmount: money.FromDecimal(decimal.NewFromInt(100)),
		SKUs: []productdomain.ProductSKU{
			{ID: 11, ProductID: 1, IsActive: true, PriceAmount: money.FromDecimal(decimal.NewFromInt(100))},
		},
	}

	_, err := h.decoratePublicProductForTenant(product, nil, tenant, &reseller.DisplayPricingBatch{})
	if !errors.Is(err, productcontract.ErrResellerProductNotListed) {
		t.Fatalf("expected ErrResellerProductNotListed, got %v", err)
	}
}

func TestDecoratePublicProductForTenantAllHiddenSKUsReturnsNotListed(t *testing.T) {
	h := &PublicHandler{pricer: stubResellerDisplayPricer{result: &reseller.DisplayPriceResult{
		Visible:      true,
		DisplayPrice: money.FromDecimal(decimal.NewFromInt(100)),
		HiddenSKUIDs: map[uint]bool{11: true, 12: true},
	}}}
	tenant := reseller.ResellerTenantContext("shop.example.test", 10, 99, "shop.example.test")
	product := &productdomain.Product{
		ID:          1,
		PriceAmount: money.FromDecimal(decimal.NewFromInt(100)),
		SKUs: []productdomain.ProductSKU{
			{ID: 11, ProductID: 1, IsActive: true, PriceAmount: money.FromDecimal(decimal.NewFromInt(100))},
			{ID: 12, ProductID: 1, IsActive: true, PriceAmount: money.FromDecimal(decimal.NewFromInt(120))},
		},
	}

	_, err := h.decoratePublicProductForTenant(product, nil, tenant, &reseller.DisplayPricingBatch{})
	if !errors.Is(err, productcontract.ErrResellerProductNotListed) {
		t.Fatalf("expected ErrResellerProductNotListed, got %v", err)
	}
}

func TestDecoratePublicProductForTenantInvalidDisplayPricingIsHidden(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "below base", err: reseller.ErrPriceBelowBase},
		{name: "markup exceeds max", err: reseller.ErrMarkupExceeded},
		{name: "unknown pricing mode", err: reseller.ErrPricingModeInvalid},
		{name: "already not listed", err: productcontract.ErrResellerProductNotListed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &PublicHandler{pricer: stubResellerDisplayPricer{err: tt.err}}
			tenant := reseller.ResellerTenantContext("shop.example.test", 10, 99, "shop.example.test")
			product := &productdomain.Product{
				ID:          1,
				PriceAmount: money.FromDecimal(decimal.NewFromInt(100)),
				SKUs: []productdomain.ProductSKU{
					{ID: 11, ProductID: 1, IsActive: true, PriceAmount: money.FromDecimal(decimal.NewFromInt(100))},
				},
			}
			_, err := h.decoratePublicProductForTenant(product, nil, tenant, &reseller.DisplayPricingBatch{})
			if !errors.Is(err, productcontract.ErrResellerProductNotListed) {
				t.Fatalf("expected ErrResellerProductNotListed, got %v", err)
			}
		})
	}
}
