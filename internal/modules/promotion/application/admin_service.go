package application

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	promotioncontract "github.com/dujiao-next/internal/modules/promotion/contract"
	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// AdminService 活动价管理服务。
type AdminService struct {
	repo     promotioncontract.Repository
	products interface {
		GetByID(string) (*productdomain.Product, error)
	}
	fees     func() ([]promotiondomain.MerchantFee, error)
	regulars func(uint, []uint) (map[uint][]decimal.Decimal, error)
}

func (s *AdminService) WithMarginPricing(products interface {
	GetByID(string) (*productdomain.Product, error)
}, fees func() ([]promotiondomain.MerchantFee, error), regulars func(uint, []uint) (map[uint][]decimal.Decimal, error)) *AdminService {
	s.regulars = regulars
	s.products, s.fees = products, fees
	return s
}

func (s *AdminService) validateMargin(p *promotiondomain.Promotion) error {
	if !promotiondomain.IsMarginType(p.Type) {
		return nil
	}
	if !promotiondomain.ValidMarginValue(p.Type, p.Value.Decimal) || !p.MinAmount.Decimal.IsZero() {
		return promotioncontract.ErrInvalid
	}
	if !p.IsActive {
		return nil
	}
	now := time.Now()
	if p.StartsAt == nil {
		p.StartsAt = &now
	}
	if p.EndsAt == nil || !p.EndsAt.After(*p.StartsAt) || !p.EndsAt.After(now) || s.products == nil || s.fees == nil || s.regulars == nil {
		return promotioncontract.ErrInvalid
	}
	product, err := s.products.GetByID(strconv.FormatUint(uint64(p.ScopeRefID), 10))
	if err != nil {
		return err
	}
	if product == nil || len(product.SKUs) == 0 {
		return promotioncontract.ErrInvalid
	}
	p.MerchantFees, err = s.fees()
	if err != nil {
		return err
	}
	ids := make([]uint, 0, len(product.SKUs))
	for _, sku := range product.SKUs {
		if sku.IsActive {
			ids = append(ids, sku.ID)
		}
	}
	if len(ids) == 0 {
		return promotioncontract.ErrInvalid
	}
	rates, err := s.regulars(product.ID, ids)
	if err != nil {
		return err
	}
	for i := range product.SKUs {
		sku := &product.SKUs[i]
		if !sku.IsActive {
			continue
		}
		for _, regular := range rates[sku.ID] {
			if _, err := QuoteMargin(p, product, sku, regular); err != nil {
				return err
			}
		}
		if _, err := QuoteMargin(p, product, sku, sku.PriceAmount.Decimal); err != nil {
			return err
		}
	}
	return nil
}

// NewAdminService 创建活动价管理服务。
func NewAdminService(repo promotioncontract.Repository) *AdminService {
	return &AdminService{repo: repo}
}

// CreatePromotionInput 创建活动价输入
type CreatePromotionInput struct {
	Name       string
	Type       string
	ScopeRefID uint
	Value      money.Amount
	MinAmount  money.Amount
	StartsAt   *time.Time
	EndsAt     *time.Time
	IsActive   *bool
}

// UpdatePromotionInput 更新活动价输入
type UpdatePromotionInput struct {
	Name       string
	Type       string
	ScopeRefID uint
	Value      money.Amount
	MinAmount  money.Amount
	StartsAt   *time.Time
	EndsAt     *time.Time
	IsActive   *bool
}

// Create 创建活动价
func (s *AdminService) Create(input CreatePromotionInput) (*promotiondomain.Promotion, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, promotioncontract.ErrInvalid
	}
	if input.ScopeRefID == 0 {
		return nil, promotioncontract.ErrInvalid
	}
	promotionType := strings.ToLower(strings.TrimSpace(input.Type))
	if promotionType != constants.PromotionTypeFixed && promotionType != constants.PromotionTypePercent && promotionType != constants.PromotionTypeSpecialPrice && !promotiondomain.IsMarginType(promotionType) {
		return nil, promotioncontract.ErrInvalid
	}
	if input.Value.Decimal.LessThanOrEqual(decimal.Zero) {
		return nil, promotioncontract.ErrInvalid
	}
	if promotionType == constants.PromotionTypePercent && input.Value.Decimal.GreaterThan(decimal.NewFromInt(100)) {
		return nil, promotioncontract.ErrInvalid
	}
	if input.StartsAt != nil && input.EndsAt != nil && input.EndsAt.Before(*input.StartsAt) {
		return nil, promotioncontract.ErrInvalid
	}

	isActive := true
	if input.IsActive != nil {
		isActive = *input.IsActive
	}

	promotion := &promotiondomain.Promotion{
		Name:       name,
		ScopeType:  constants.ScopeTypeProduct,
		ScopeRefID: input.ScopeRefID,
		Type:       promotionType,
		Value:      input.Value,
		MinAmount:  input.MinAmount,
		StartsAt:   input.StartsAt,
		EndsAt:     input.EndsAt,
		IsActive:   isActive,
	}

	if err := s.validateMargin(promotion); err != nil {
		return nil, err
	}
	if err := s.repo.Create(promotion); err != nil {
		return nil, err
	}
	return promotion, nil
}

// Update 更新活动价
func (s *AdminService) Update(id uint, input UpdatePromotionInput) (*promotiondomain.Promotion, error) {
	if id == 0 {
		return nil, promotioncontract.ErrInvalid
	}
	existing, err := s.repo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, promotioncontract.ErrNotFound
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, promotioncontract.ErrInvalid
	}
	if input.ScopeRefID == 0 {
		return nil, promotioncontract.ErrInvalid
	}
	promotionType := strings.ToLower(strings.TrimSpace(input.Type))
	if promotionType != constants.PromotionTypeFixed && promotionType != constants.PromotionTypePercent && promotionType != constants.PromotionTypeSpecialPrice && !promotiondomain.IsMarginType(promotionType) {
		return nil, promotioncontract.ErrInvalid
	}
	if input.Value.Decimal.LessThanOrEqual(decimal.Zero) {
		return nil, promotioncontract.ErrInvalid
	}
	if promotionType == constants.PromotionTypePercent && input.Value.Decimal.GreaterThan(decimal.NewFromInt(100)) {
		return nil, promotioncontract.ErrInvalid
	}
	if input.StartsAt != nil && input.EndsAt != nil && input.EndsAt.Before(*input.StartsAt) {
		return nil, promotioncontract.ErrInvalid
	}

	if promotiondomain.IsMarginType(existing.Type) != promotiondomain.IsMarginType(promotionType) ||
		(promotiondomain.IsMarginType(existing.Type) && input.ScopeRefID != existing.ScopeRefID) {
		return nil, promotioncontract.ErrInvalid
	}
	isActive := existing.IsActive
	if input.IsActive != nil {
		isActive = *input.IsActive
	}

	existing.Name = name
	existing.ScopeType = constants.ScopeTypeProduct
	existing.ScopeRefID = input.ScopeRefID
	existing.Type = promotionType
	existing.Value = input.Value
	existing.MinAmount = input.MinAmount
	existing.StartsAt = input.StartsAt
	existing.EndsAt = input.EndsAt
	existing.IsActive = isActive

	if err := s.validateMargin(existing); err != nil {
		return nil, err
	}
	if err := s.repo.Update(existing); err != nil {
		if errors.Is(err, promotioncontract.ErrOverlap) {
			return nil, err
		}
		return nil, promotioncontract.ErrUpdateFailed
	}
	return existing, nil
}

// Delete 删除活动价
func (s *AdminService) Delete(id uint) error {
	if id == 0 {
		return promotioncontract.ErrInvalid
	}
	existing, err := s.repo.GetByID(id)
	if err != nil {
		return err
	}
	if existing == nil {
		return promotioncontract.ErrNotFound
	}
	if err := s.repo.Delete(id); err != nil {
		return promotioncontract.ErrDeleteFailed
	}
	return nil
}

// List 获取活动价列表
func (s *AdminService) List(filter promotioncontract.ListFilter) ([]promotiondomain.Promotion, int64, error) {
	return s.repo.List(filter)
}
