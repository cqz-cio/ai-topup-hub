package application

import (
	"errors"
	"regexp"

	memberlevelcontract "github.com/dujiao-next/internal/modules/memberlevel/contract"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func (s *Service) GetUserPrices(userID uint) ([]memberleveldomain.UserPrice, error) {
	if s.userPriceRepo == nil || userID == 0 {
		return nil, nil
	}
	return s.userPriceRepo.ListByUser(userID)
}

// ReplaceUserPrices saves the entire customer's price list in one transaction.
func (s *Service) ReplaceUserPrices(userID uint, prices []memberleveldomain.UserPrice) error {
	if s.userPriceRepo == nil {
		return errors.New("user pricing repository unavailable")
	}
	if userID == 0 || len(prices) > 5000 {
		return memberlevelcontract.ErrPriceInvalid
	}
	seen := make(map[[2]uint]bool, len(prices))
	for _, price := range prices {
		key := [2]uint{price.ProductID, price.SKUID}
		amount := price.PriceAmount.Decimal
		if price.UserID != userID || price.ProductID == 0 || seen[key] ||
			!amount.GreaterThan(decimal.Zero) || amount.GreaterThanOrEqual(decimal.NewFromInt(10000000000)) ||
			!amount.Equal(amount.Round(2)) {
			return memberlevelcontract.ErrPriceInvalid
		}
		seen[key] = true
	}
	return s.userPriceRepo.ReplaceByUser(userID, prices)
}

// ResolveUserPrice is independent of member level, promotion and quantity pricing.
// Read errors must reach checkout instead of silently charging a fallback price.
func (s *Service) ResolveUserPrice(userID, productID, skuID uint) (*money.Amount, error) {
	if s.userPriceRepo == nil || userID == 0 {
		return nil, nil
	}
	x, err := s.UsesXPricing(userID)
	if err != nil {
		return nil, err
	}
	if x {
		if skuID == 0 || productID == 0 {
			return nil, memberlevelcontract.ErrXPriceMissing
		}
		rows, err := s.userPriceRepo.ActiveXPrices(productID, skuID)
		if err != nil {
			return nil, err
		}
		if len(rows) != 1 || !rows[0].PriceAmount.Decimal.IsPositive() {
			return nil, memberlevelcontract.ErrXPriceMissing
		}
		return &rows[0].PriceAmount, nil
	}
	price, err := s.userPriceRepo.GetByUserProductSKU(userID, productID, skuID)
	if err != nil {
		return nil, err
	}
	if price == nil {
		return nil, nil
	}
	amount := price.PriceAmount.Decimal
	if !amount.GreaterThan(decimal.Zero) || !amount.Equal(amount.Round(2)) {
		return nil, memberlevelcontract.ErrPriceInvalid
	}
	return &price.PriceAmount, nil
}

var xAmountPattern = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)

func (s *Service) ListXPrices() ([]memberleveldomain.XPrice, error) {
	if s.userPriceRepo == nil {
		return nil, errors.New("X pricing unavailable")
	}
	return s.userPriceRepo.ListXPrices()
}

func (s *Service) UpdateXPrices(changes []memberlevelcontract.XPriceChange) error {
	if s.userPriceRepo == nil || len(changes) == 0 || len(changes) > 5000 {
		return memberlevelcontract.ErrPriceInvalid
	}
	seen := make(map[[2]uint]bool, len(changes))
	for _, change := range changes {
		key := [2]uint{change.ProductID, change.SKUID}
		if change.ProductID == 0 || seen[key] || change.Before == change.After {
			return memberlevelcontract.ErrPriceInvalid
		}
		seen[key] = true
		for _, raw := range []string{change.Before, change.After} {
			if raw == "" {
				continue
			}
			if !xAmountPattern.MatchString(raw) {
				return memberlevelcontract.ErrPriceInvalid
			}
			amount, err := decimal.NewFromString(raw)
			if err != nil || !amount.IsPositive() {
				return memberlevelcontract.ErrPriceInvalid
			}
		}
	}
	return s.userPriceRepo.UpdateXPrices(changes)
}

func (s *Service) UsesXPricing(userID uint) (bool, error) {
	if userID == 0 {
		return false, nil
	}
	if s.userRepo == nil {
		return false, memberlevelcontract.ErrUserNotFound
	}
	u, err := s.userRepo.GetByID(userID)
	if err != nil {
		return false, err
	}
	if u == nil {
		return false, memberlevelcontract.ErrUserNotFound
	}
	return u.XPricing, nil
}

func (s *Service) XCatalogForUser(userID uint) (memberleveldomain.XCatalog, error) {
	x, err := s.UsesXPricing(userID)
	if err != nil || !x {
		return nil, err
	}
	if s.userPriceRepo == nil {
		return nil, memberlevelcontract.ErrXPriceMissing
	}
	rows, err := s.userPriceRepo.ActiveXPrices(0, 0)
	if err != nil {
		return nil, err
	}
	catalog := make(memberleveldomain.XCatalog)
	for _, row := range rows {
		catalog[row.ProductID] = append(catalog[row.ProductID], row)
	}
	return catalog, nil
}
