package domain

import (
	"slices"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// Promotion 活动价/折扣规则
type Promotion struct {
	MerchantFees []MerchantFee `gorm:"-" json:"-"`
	ID           uint          `gorm:"primarykey" json:"id"`                                    // 主键
	Name         string        `gorm:"not null" json:"name"`                                    // 名称
	ScopeType    string        `gorm:"not null" json:"scope_type"`                              // 适用范围（product）
	ScopeRefID   uint          `gorm:"index;not null" json:"scope_ref_id"`                      // 关联商品ID
	Type         string        `gorm:"not null" json:"type"`                                    // 活动类型，决定 Value 的含义
	Value        money.Amount  `gorm:"type:decimal(20,2);not null" json:"value"`                // 数值（固定金额/百分比/活动价）
	MinAmount    money.Amount  `gorm:"type:decimal(20,2);not null;default:0" json:"min_amount"` // 使用门槛
	StartsAt     *time.Time    `gorm:"index" json:"starts_at"`                                  // 生效时间
	EndsAt       *time.Time    `gorm:"index" json:"ends_at"`                                    // 失效时间
	IsActive     bool          `gorm:"not null;default:true" json:"is_active"`                  // 是否启用
	CreatedAt    time.Time     `gorm:"index" json:"created_at"`                                 // 创建时间
	UpdatedAt    time.Time     `gorm:"index" json:"updated_at"`                                 // 更新时间
	DeletedAt    *time.Time    `gorm:"index" json:"-"`                                          // 软删除时间
}

// TableName 指定表名
func (Promotion) TableName() string {
	return "promotions"
}

// MerchantFee contains only fees borne by the store. Never expose costs or
// fee reservations in a public product response.
type MerchantFee struct {
	ChannelID   uint
	Rate, Fixed decimal.Decimal
}

var oneCent = decimal.New(1, -2)

// All three rules share the same exclusivity, time window and fee checks.
func MarginTypes() []string {
	return []string{constants.PromotionTypeMarginPrice, constants.PromotionTypeMarginRate, constants.PromotionTypeMarginFixed}
}

func IsMarginType(kind string) bool { return slices.Contains(MarginTypes(), kind) }

func ValidMarginValue(kind string, value decimal.Decimal) bool {
	return IsMarginType(kind) && value.IsPositive() && value.Equal(value.Truncate(2)) &&
		value.LessThan(decimal.NewFromInt(10_000_000_000)) &&
		(kind != constants.PromotionTypeMarginRate || value.LessThan(decimal.NewFromInt(10)))
}

// Express the customer's retained margin as an exact fraction. Rate mode
// never derives a new coefficient from a truncated public display price.
func (p Promotion) marginRatio(retail, cost decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	gross := retail.Sub(cost)
	switch p.Type {
	case constants.PromotionTypeMarginRate:
		return p.Value.Decimal, decimal.NewFromInt(10)
	case constants.PromotionTypeMarginFixed:
		return gross.Sub(p.Value.Decimal), gross
	default: // Existing margin_price rules pin the public selling price.
		return p.Value.Decimal.Sub(cost), gross
	}
}

// MarginPrice keeps the same fraction of the customer's regular gross profit.
// Divide integer cents only once. Rounding a recurring ratio before multiplying
// changes real prices by a cent.
func (p Promotion) MarginPrice(retail, cost, regular decimal.Decimal, channels []uint) (decimal.Decimal, bool) {
	if !ValidMarginValue(p.Type, p.Value.Decimal) || !cost.IsPositive() || !retail.GreaterThan(cost) || !regular.GreaterThan(cost) ||
		!retail.Equal(retail.Truncate(2)) || !cost.Equal(cost.Truncate(2)) || !regular.Equal(regular.Truncate(2)) {
		return decimal.Zero, false
	}
	numerator, denominator := p.marginRatio(retail, cost)
	if !numerator.IsPositive() || !numerator.LessThan(denominator) {
		return decimal.Zero, false
	}
	quote := func(original decimal.Decimal) decimal.Decimal {
		retained, _ := original.Sub(cost).Mul(numerator).QuoRem(denominator, 2)
		return cost.Add(decimal.Max(oneCent, retained))
	}
	sale, price := quote(retail), quote(regular)
	if !sale.LessThan(retail) || price.GreaterThan(regular) {
		return decimal.Zero, false
	}
	for _, f := range p.MerchantFees {
		if len(channels) > 0 && !slices.Contains(channels, f.ChannelID) {
			continue
		}
		if f.Rate.IsNegative() || f.Fixed.IsNegative() {
			return decimal.Zero, false
		}
		// Reserve the entire fixed fee even for a one-unit checkout. Never
		// silently charge a different, higher price to make a sale profitable.
		for _, amount := range []decimal.Decimal{sale, price} {
			fee := amount.Mul(f.Rate).Shift(-2).Add(f.Fixed).RoundCeil(2)
			if amount.Sub(cost).Sub(fee).LessThan(oneCent) {
				return decimal.Zero, false
			}
		}
	}
	return price, true
}
