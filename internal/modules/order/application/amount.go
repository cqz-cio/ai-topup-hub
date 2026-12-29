package application

import (
	"slices"
	"time"

	product "github.com/dujiao-next/internal/modules/catalog/product/domain"
	coupon "github.com/dujiao-next/internal/modules/coupon/domain"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	promo "github.com/dujiao-next/internal/modules/promotion/application"
	promotion "github.com/dujiao-next/internal/modules/promotion/domain"
	"github.com/shopspring/decimal"
)

func normalizeOrderAmount(amount decimal.Decimal) decimal.Decimal {
	normalized := amount.Round(2)
	if normalized.LessThan(decimal.Zero) {
		return decimal.Zero
	}
	return normalized
}

type rewardPolicy struct {
	enabled func() bool
	fees    func() ([]promotion.MerchantFee, error)
}
type rewardReader interface {
	AvailableRewards(uint, time.Time) ([]coupon.Coupon, error)
}

func (s *OrderService) SetRewardPolicy(enabled func() bool, fees func() ([]promotion.MerchantFee, error)) {
	s.rewards = &rewardPolicy{enabled, fees}
}

// Only discount eligible lines. Reserve merchant fees at the pre-coupon price
// and round costs upwards, even for split stock and mixed carts.
func rewardRoom(plan childOrderPlan, sku *product.ProductSKU, fees []promotion.MerchantFee) decimal.Decimal {
	if sku == nil || !sku.IsActive || plan.Product == nil || plan.Item.Quantity <= 0 || plan.Item.PromotionID != nil || plan.WholesaleDiscount.IsPositive() || plan.PromotionDiscount.IsPositive() || plan.MemberDiscount.IsPositive() {
		return decimal.Zero
	}
	cost := promo.UnitCost(sku)
	if !cost.IsPositive() {
		return decimal.Zero
	}
	channels := product.DecodePaymentChannelIDs(plan.Product.PaymentChannelIDs)
	charge := decimal.Zero
	for _, fee := range fees {
		if len(channels) > 0 && !slices.Contains(channels, fee.ChannelID) {
			continue
		}
		if fee.Rate.IsNegative() || fee.Fixed.IsNegative() {
			return decimal.Zero
		}
		charge = decimal.Max(charge, plan.Item.UnitPrice.Decimal.Mul(fee.Rate).Shift(-2).Add(fee.Fixed).RoundCeil(2))
	}
	reserve := cost.Add(charge).Add(decimal.New(1, -2)).Mul(decimal.NewFromInt(int64(plan.Item.Quantity)))
	return decimal.Max(decimal.Zero, plan.TotalAmount.Sub(reserve).Truncate(2))
}
func applyReward(plans []childOrderPlan, cs []coupon.Coupon, fees []promotion.MerchantFee) *coupon.Coupon {
	spend, room := decimal.Zero, decimal.Zero
	capacity := make([]decimal.Decimal, len(plans))
	for i, p := range plans {
		capacity[i] = rewardRoom(p, p.SKU, fees)
		if capacity[i].IsPositive() {
			spend = spend.Add(p.TotalAmount)
			room = room.Add(capacity[i])
		}
	}
	for i := range cs {
		cp := &cs[i]
		left := cp.Value.Decimal
		if !left.IsPositive() || spend.LessThan(cp.MinAmount.Decimal) || room.LessThan(left) {
			continue
		}
		// Divide by available margin instead of retail, keeping every line profitable.
		remaining := room
		for j, limit := range capacity {
			if limit.IsZero() || left.IsZero() {
				continue
			}
			portion, _ := left.Mul(limit).QuoRem(remaining, 2)
			plans[j].CouponDiscount = portion
			remaining = remaining.Sub(limit)
			left = left.Sub(portion)
		}
		return cp
	}
	return nil
}
func (s *OrderService) chooseReward(uid uint, plans []childOrderPlan, now time.Time) (*coupon.Coupon, error) {
	store, ok := s.couponRepo.(rewardReader)
	if !ok {
		return nil, nil
	}
	cs, err := store.AvailableRewards(uid, now)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	fees, err := s.rewards.fees()
	if err != nil {
		return nil, err
	}
	return applyReward(plans, cs, fees), nil
}
func (s *OrderService) validateReward(tx ordercontract.Transaction, uid uint, cp *coupon.Coupon, result *orderBuildResult) bool {
	if uid == 0 || s.rewards == nil || !s.rewards.enabled() || !cp.Value.Decimal.Equal(result.DiscountAmount) {
		return false
	}
	reader, ok := tx.Coupons().(rewardReader)
	if !ok {
		return false
	}
	cs, err := reader.AvailableRewards(uid, time.Now())
	if err != nil {
		return false
	}
	if !slices.ContainsFunc(cs, func(c coupon.Coupon) bool { return c.ID == cp.ID }) {
		return false
	}
	for _, p := range result.Plans {
		if !p.CouponDiscount.IsPositive() {
			continue
		}
		sku, err := tx.ProductSKUs().GetByID(p.Item.SKUID)
		if err != nil || sku == nil || !sku.IsActive || !promo.UnitCost(sku).Equal(promo.UnitCost(p.SKU)) {
			return false
		}
	}
	return true
}
