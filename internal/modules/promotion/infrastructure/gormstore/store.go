package gormstore

import (
	"errors"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	promotioncontract "github.com/dujiao-next/internal/modules/promotion/contract"
	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Store 是 Promotion 领域的 GORM 存储实现。
type Store struct {
	db               *gorm.DB
	LoadMerchantFees func() ([]promotiondomain.MerchantFee, error)
}

// New 创建 GORM 存储。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// WithTx 返回绑定到指定事务的存储。
func (r *Store) WithTx(tx *gorm.DB) *Store {
	if tx == nil {
		return r
	}
	return &Store{db: tx, LoadMerchantFees: r.LoadMerchantFees}
}

// MarginRegulars resolves SKU overrides before product defaults. Keep IDs
// inside the repository and return only the unique amounts to be checked.
func (r *Store) MarginRegulars(productID uint, skuIDs []uint) (map[uint][]decimal.Decimal, error) {
	type rate struct {
		Owner uint
		SKU   uint
		Price decimal.Decimal
	}
	var levels, personal []rate
	if err := r.db.Table("member_level_prices AS p").Select("p.member_level_id AS owner, p.sku_id AS sku, p.price_amount AS price").
		Joins("JOIN member_levels AS l ON l.id = p.member_level_id AND l.deleted_at IS NULL AND l.is_active = ?", true).
		Where("p.product_id = ? AND p.deleted_at IS NULL", productID).Scan(&levels).Error; err != nil {
		return nil, err
	}
	if err := r.db.Table("user_product_prices").Select("user_id AS owner, sku_id AS sku, price_amount AS price").
		Where("product_id = ?", productID).Scan(&personal).Error; err != nil {
		return nil, err
	}
	out := make(map[uint][]decimal.Decimal)
	seen := make(map[uint]map[string]bool)
	for _, group := range [][]rate{levels, personal} {
		prices := make(map[uint]map[uint]decimal.Decimal)
		for _, row := range group {
			if prices[row.Owner] == nil {
				prices[row.Owner] = make(map[uint]decimal.Decimal)
			}
			prices[row.Owner][row.SKU] = row.Price
		}
		for _, skuID := range skuIDs {
			if seen[skuID] == nil {
				seen[skuID] = make(map[string]bool)
			}
			for _, bySKU := range prices {
				price, ok := bySKU[skuID]
				if !ok {
					price, ok = bySKU[0]
				}
				if !ok || seen[skuID][price.String()] {
					continue
				}
				seen[skuID][price.String()] = true
				out[skuID] = append(out[skuID], price)
			}
		}
	}
	return out, nil
}

// GetByID 根据ID获取活动价
func (r *Store) GetByID(id uint) (*promotiondomain.Promotion, error) {
	var promotion promotiondomain.Promotion
	if err := r.db.Where("deleted_at IS NULL").First(&promotion, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &promotion, nil
}

// GetActiveByProduct 获取商品有效活动价
func (r *Store) GetActiveByProduct(productID uint, now time.Time) (*promotiondomain.Promotion, error) {
	var promotion promotiondomain.Promotion
	query := r.db.Where("deleted_at IS NULL AND scope_type = ? AND scope_ref_id = ? AND is_active = ?", constants.ScopeTypeProduct, productID, true)
	query = query.Where("(starts_at IS NULL OR starts_at <= ?)", now)
	query = query.Where("(ends_at IS NULL OR ends_at > ? OR (ends_at = ? AND type NOT IN ?))", now, now, promotiondomain.MarginTypes())
	if err := query.Order("id desc").First(&promotion).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err := r.loadFees(&promotion); err != nil {
		return nil, err
	}
	return &promotion, nil
}

// An incomplete fee lookup must never turn into a zero-fee offer.
func (r *Store) loadFees(p *promotiondomain.Promotion) error {
	if !promotiondomain.IsMarginType(p.Type) {
		return nil
	}
	if r.LoadMerchantFees == nil {
		return promotioncontract.ErrMarginUnsafe
	}
	fees, err := r.LoadMerchantFees()
	if err != nil {
		return err
	}
	p.MerchantFees = fees
	return nil
}

// GetAllActiveByProduct 获取商品所有有效活动价（按 MinAmount 升序）
func (r *Store) GetAllActiveByProduct(productID uint, now time.Time) ([]promotiondomain.Promotion, error) {
	var promotions []promotiondomain.Promotion
	query := r.db.Where("deleted_at IS NULL AND scope_type = ? AND scope_ref_id = ? AND is_active = ?", constants.ScopeTypeProduct, productID, true)
	query = query.Where("(starts_at IS NULL OR starts_at <= ?)", now)
	query = query.Where("(ends_at IS NULL OR ends_at > ? OR (ends_at = ? AND type NOT IN ?))", now, now, promotiondomain.MarginTypes())
	if err := query.Order("min_amount asc").Find(&promotions).Error; err != nil {
		return nil, err
	}
	for i := range promotions {
		if err := r.loadFees(&promotions[i]); err != nil {
			return nil, err
		}
	}
	return promotions, nil
}

// Create 创建活动价
func (r *Store) Create(promotion *promotiondomain.Promotion) error {
	return r.save(promotion, true)
}

// Update 更新活动价
func (r *Store) Update(promotion *promotiondomain.Promotion) error {
	return r.save(promotion, false)
}

// A timed margin sale is exclusive. A later legacy rule must not bypass that
// constraint either. Serialize writers on Postgres; SQLite serializes writes.
func (r *Store) save(p *promotiondomain.Promotion, create bool) error {
	// SQLite compares stored timestamps as text. Persist the same zone used
	// by the active-window queries for both legacy and margin offers.
	if p.StartsAt != nil {
		start := p.StartsAt.Local()
		p.StartsAt = &start
	}
	if p.EndsAt != nil {
		end := p.EndsAt.Local()
		p.EndsAt = &end
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if p.IsActive {
			if tx.Dialector.Name() == "postgres" {
				if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(p.ScopeRefID)).Error; err != nil {
					return err
				}
			}
			q := tx.Model(&promotiondomain.Promotion{}).Where("scope_ref_id = ? AND id <> ? AND is_active = ? AND deleted_at IS NULL", p.ScopeRefID, p.ID, true)
			if !promotiondomain.IsMarginType(p.Type) {
				q = q.Where("type IN ?", promotiondomain.MarginTypes())
			}
			// Old rows can carry arbitrary UTC offsets. Compare instants after
			// decoding instead of comparing the historical database strings.
			var others []promotiondomain.Promotion
			if err := q.Select("starts_at", "ends_at").Find(&others).Error; err != nil {
				return err
			}
			for _, other := range others {
				if p.StartsAt != nil && other.EndsAt != nil && !other.EndsAt.After(*p.StartsAt) {
					continue
				}
				if p.EndsAt != nil && other.StartsAt != nil && !other.StartsAt.Before(*p.EndsAt) {
					continue
				}
				return promotioncontract.ErrOverlap
			}
		}
		if create {
			// GORM applies default:true to a zero bool even when the request
			// explicitly creates an inactive rule. Do not publish a draft.
			active := p.IsActive
			if err := tx.Create(p).Error; err != nil {
				return err
			}
			if !active {
				p.IsActive = false
				return tx.Model(p).UpdateColumn("is_active", false).Error
			}
			return nil
		}
		result := tx.Model(&promotiondomain.Promotion{}).Where("id = ? AND deleted_at IS NULL", p.ID).Select("Name", "ScopeType", "ScopeRefID", "Type", "Value", "MinAmount", "StartsAt", "EndsAt", "IsActive", "UpdatedAt").Updates(p)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return promotioncontract.ErrNotFound
		}
		return nil
	})
}

// Delete 删除活动价
func (r *Store) Delete(id uint) error {
	return r.db.Model(&promotiondomain.Promotion{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Update("deleted_at", time.Now()).Error
}

// List 获取活动价列表
func (r *Store) List(filter promotioncontract.ListFilter) ([]promotiondomain.Promotion, int64, error) {
	var promotions []promotiondomain.Promotion
	query := r.db.Model(&promotiondomain.Promotion{}).Where("deleted_at IS NULL")

	if filter.Type == "margin" {
		query = query.Where("type IN ?", promotiondomain.MarginTypes())
	} else if filter.Type != "" {
		query = query.Where("type = ?", filter.Type)
	}
	if filter.ID != 0 {
		query = query.Where("id = ?", filter.ID)
	}
	if name := strings.TrimSpace(filter.Name); name != "" {
		// LOWER(...) LIKE LOWER(?) 保证 SQLite 与 PostgreSQL 大小写不敏感行为一致
		query = query.Where("LOWER(name) LIKE LOWER(?)", "%"+name+"%")
	}
	if filter.ScopeRefID != 0 {
		query = query.Where("scope_ref_id = ?", filter.ScopeRefID)
	}
	if filter.IsActive != nil {
		query = query.Where("is_active = ?", *filter.IsActive)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query = applyPagination(query, filter.Page, filter.PageSize)

	if err := query.Order("id desc").Find(&promotions).Error; err != nil {
		return nil, 0, err
	}
	return promotions, total, nil
}

var _ promotioncontract.Repository = (*Store)(nil)
