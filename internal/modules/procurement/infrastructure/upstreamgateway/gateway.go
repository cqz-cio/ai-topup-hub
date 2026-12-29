package upstreamgateway

import (
	"context"
	"errors"

	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/upstream"
)

type Provider interface {
	GetByID(id uint) (*siteconnectiondomain.Connection, error)
	GetAdapter(connection *siteconnectiondomain.Connection) (upstream.Adapter, error)
}

type Gateway struct {
	provider Provider
}

var _ procurementcontract.ConnectionProvider = (*Gateway)(nil)

func New(provider Provider) *Gateway {
	if provider == nil {
		panic("procurement upstream gateway: provider is nil")
	}
	return &Gateway{provider: provider}
}

func (g *Gateway) Open(connectionID uint) (procurementcontract.UpstreamConnection, error) {
	connection, err := g.provider.GetByID(connectionID)
	if err != nil || connection == nil {
		return nil, err
	}
	adapter, err := g.provider.GetAdapter(connection)
	if err != nil {
		return nil, err
	}
	return &session{connection: connection, adapter: adapter}, nil
}

type session struct {
	connection *siteconnectiondomain.Connection
	adapter    upstream.Adapter
}

var _ procurementcontract.UpstreamConnection = (*session)(nil)

func (s *session) CallbackURL() string    { return s.connection.CallbackURL }
func (s *session) RetryMax() int          { return s.connection.RetryMax }
func (s *session) RetryIntervals() string { return s.connection.RetryIntervals }

func (s *session) RequiresSingleSubmission() bool {
	adapter, ok := s.adapter.(upstream.SingleSubmissionAdapter)
	return ok && adapter.RequiresSingleSubmission()
}

func (s *session) CreateOrder(ctx context.Context, request procurementcontract.CreateOrderRequest) (*procurementcontract.CreateOrderResult, error) {
	result, err := s.adapter.CreateOrder(ctx, upstream.CreateUpstreamOrderReq{
		SKUID: request.SKUID, Quantity: request.Quantity, ManualFormData: request.ManualFormData,
		DownstreamOrderNo: request.DownstreamOrderNo, TraceID: request.TraceID, CallbackURL: request.CallbackURL,
		MaxAmount: request.MaxAmount, MaxAmountCurrency: request.MaxAmountCurrency, Currency: request.Currency,
	})
	if err != nil {
		return nil, err
	}
	response := &procurementcontract.CreateOrderResult{
		OK: result.OK, OrderID: result.OrderID, OrderNo: result.OrderNo,
		Status: result.Status, Amount: result.Amount, Currency: result.Currency, CNYRate: result.CNYRate,
		ErrorCode: result.ErrorCode, ErrorMessage: result.ErrorMessage,
	}
	if result.Fulfillment != nil {
		response.Fulfillment = fromUpstreamFulfillment(result.Fulfillment)
	}
	return response, nil
}

func (s *session) GetOrderByReference(ctx context.Context, orderID uint, orderNo string) (*procurementcontract.UpstreamOrder, error) {
	adapter, ok := s.adapter.(upstream.ReferenceOrderAdapter)
	if !ok {
		return s.GetOrder(ctx, orderID)
	}
	detail, err := adapter.GetOrderByReference(ctx, orderNo)
	if err != nil {
		return nil, err
	}
	result := &procurementcontract.UpstreamOrder{OrderID: detail.OrderID, OrderNo: detail.OrderNo, Status: detail.Status, Amount: detail.Amount, Currency: detail.Currency}
	if detail.Fulfillment != nil {
		result.Fulfillment = fromUpstreamFulfillment(detail.Fulfillment)
	}
	return result, nil
}

func (s *session) GetOrder(ctx context.Context, orderID uint) (*procurementcontract.UpstreamOrder, error) {
	detail, err := s.adapter.GetOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	result := &procurementcontract.UpstreamOrder{
		OrderID: detail.OrderID, OrderNo: detail.OrderNo, Status: detail.Status,
		Amount: detail.Amount, RefundedAmount: detail.RefundedAmount,
		Currency: detail.Currency, RefundRecords: detail.RefundRecords,
	}
	if detail.Fulfillment != nil {
		result.Fulfillment = fromUpstreamFulfillment(detail.Fulfillment)
	}
	return result, nil
}

func (s *session) CancelOrder(ctx context.Context, orderID uint) error {
	return s.adapter.CancelOrder(ctx, orderID)
}

func fromUpstreamFulfillment(value *upstream.UpstreamFulfillment) *procurementcontract.Fulfillment {
	if value == nil {
		return nil
	}
	return &procurementcontract.Fulfillment{
		Type: value.Type, Status: value.Status, Payload: value.Payload,
		DeliveryData: value.DeliveryData, DeliveredAt: value.DeliveredAt,
	}
}

// ReadBalance only calls the supplier account query; never the trade endpoint.
func (s *session) ReadBalance(ctx context.Context) (string, string, error) {
	result, err := s.adapter.Ping(ctx)
	if err != nil {
		return "", "", err
	}
	if result == nil {
		return "", "", errors.New("empty supplier balance")
	}
	return result.Balance, result.Currency, nil
}
