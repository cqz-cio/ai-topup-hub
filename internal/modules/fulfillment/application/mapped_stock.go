package application

import (
	"context"
	"github.com/dujiao-next/internal/modules/cardsecret/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"time"
)

type StockClaims interface {
	ClaimPaidMappedStock(orderID, productID, skuID uint, qty int) ([]string, error)
}

func (s *Service) SetMappedStock(claims StockClaims, issuer contract.StockIssuer) {
	s.stockClaims = claims
	s.stockIssuer = issuer
}

func (s *Service) mappedDelivery(order *orderdomain.Order) (string, error) {
	if len(order.Items) == 0 {
		return "", ErrFulfillmentInvalid
	}
	item := order.Items[0]
	if !item.MappedStock {
		return "", nil
	}
	if len(order.Items) != 1 || s.stockClaims == nil || s.stockIssuer == nil {
		return "", ErrFulfillmentInvalid
	}
	ids, err := s.stockClaims.ClaimPaidMappedStock(order.ID, item.ProductID, item.SKUID, item.Quantity)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return s.stockIssuer.DeliverStock(ctx, order.ID, order.OrderNo, item.ProductID, item.SKUID, ids)
}
