package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// CapturePaymentInput 捕获支付输入。
type CapturePaymentInput struct {
	PaymentID uint
	Context   context.Context
}

func (s *PaymentService) CapturePayment(input CapturePaymentInput) (*paymentdomain.Payment, error) {
	if input.PaymentID == 0 {
		return nil, ErrPaymentInvalid
	}
	payment, err := s.paymentRepo.GetByID(input.PaymentID)
	if err != nil {
		return nil, ErrPaymentUpdateFailed
	}
	if payment == nil {
		return nil, ErrPaymentNotFound
	}
	if payment.Status == constants.PaymentStatusSuccess {
		return payment, nil
	}

	channel, err := s.channelRepo.GetByID(payment.ChannelID)
	if err != nil {
		return nil, ErrPaymentUpdateFailed
	}
	if channel == nil {
		return nil, ErrPaymentChannelNotFound
	}

	providerType := strings.ToLower(strings.TrimSpace(channel.ProviderType))
	if providerType == constants.PaymentProviderEpay && s.paymentProviderRegistry != nil {
		p, _ := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
		if v, ok := p.(paymentcontract.GatewayOrderVerifier); ok && v.RequiresOrderVerification(channel.ConfigJSON, channel.ChannelType) {
			return s.verifyXRPayPayment(input.Context, v, channel, payment, nil)
		}
	}
	if providerType != constants.PaymentProviderOfficial {
		return nil, ErrPaymentProviderNotSupported
	}
	// 统一通过 Registry 路由。Registry.Lookup 会返回 channel 对应的 adapter,
	// 按网关能力选择第三方流水号或商户订单号查询。
	// 因此无需在此显式检查 channel 是否支持 capture。
	return s.captureViaRegistry(input, payment, channel)
}

// captureViaRegistry 通过 PaymentProviderRegistry 路由调用 QueryPayment。
// Alipay uses GatewayOrderQuerier so a provider trade number is never mistaken
// for the merchant order number after a callback updates ProviderRef.
func (s *PaymentService) captureViaRegistry(input CapturePaymentInput, payment *paymentdomain.Payment, channel *paymentdomain.PaymentChannel) (*paymentdomain.Payment, error) {
	logger.Infow("payment_capture_via_registry",
		"payment_id", payment.ID,
		"provider_type", channel.ProviderType,
		"channel_type", channel.ChannelType,
	)
	if s.paymentProviderRegistry == nil {
		return nil, ErrPaymentProviderNotSupported
	}
	p, ok := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
	if !ok {
		return nil, ErrPaymentProviderNotSupported
	}
	capturer, canCapture := p.(paymentcontract.GatewayCapturer)
	orderQuerier, canQueryOrder := p.(paymentcontract.GatewayOrderQuerier)
	if !canCapture && !canQueryOrder {
		logger.Warnw("payment_provider_capture_not_implemented",
			"provider_type", channel.ProviderType,
			"channel_type", channel.ChannelType,
		)
		return nil, ErrPaymentProviderNotSupported
	}

	// 第二参数是 interactionMode,不是 channelType。stripe/wechat adapter
	// 会拒绝任何非法 mode,传 channelType 会导致  一律 ErrConfigInvalid。
	if err := p.ValidateConfig(channel.ConfigJSON, channel.InteractionMode); err != nil {
		return nil, mapProviderErrorToService(err)
	}

	ctx, cancel := detachOutboundRequestContext(input.Context)
	defer cancel()

	var queryResult *paymentcontract.GatewayQueryResult
	var err error
	if canQueryOrder {
		if strings.TrimSpace(payment.GatewayOrderNo) == "" {
			return nil, ErrPaymentInvalid
		}
		queryResult, err = orderQuerier.QueryPaymentByOrderNo(ctx, channel.ConfigJSON, payment.GatewayOrderNo)
	} else {
		if strings.TrimSpace(payment.ProviderRef) == "" {
			return nil, ErrPaymentInvalid
		}
		queryResult, err = capturer.QueryPayment(ctx, channel.ConfigJSON, payment.ProviderRef)
	}
	if err != nil {
		return nil, mapProviderErrorToService(err)
	}
	if queryResult == nil || (canQueryOrder && queryResult.OrderNo != payment.GatewayOrderNo) {
		return nil, ErrPaymentGatewayResponseInvalid
	}

	payload := jsonmap.JSON{}
	if queryResult.Payload != nil {
		payload = queryResult.Payload
	}
	status := strings.TrimSpace(queryResult.Status)
	if status == "" {
		status = constants.PaymentStatusPending
	}

	callbackInput := PaymentCallbackInput{
		PaymentID:   payment.ID,
		OrderNo:     queryResult.OrderNo,
		ChannelID:   channel.ID,
		Status:      status,
		ProviderRef: pickFirstNonEmpty(queryResult.ProviderRef, payment.ProviderRef),
		Amount:      queryResult.Amount,
		Currency:    strings.ToUpper(strings.TrimSpace(queryResult.Currency)),
		PaidAt:      queryResult.PaidAt,
		Payload:     payload,
	}
	return s.HandleCallback(callbackInput)
}

// mapProviderErrorToService 把 provider.ErrXxx 转换为 service 层的 ErrPaymentXxx。
func mapProviderErrorToService(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, paymentcontract.ErrGatewayConfigInvalid):
		return fmt.Errorf("%w: %v", ErrPaymentChannelConfigInvalid, err)
	case errors.Is(err, paymentcontract.ErrGatewayRequestFailed), errors.Is(err, paymentcontract.ErrGatewayAuthFailed):
		return fmt.Errorf("%w: %v", ErrPaymentGatewayRequestFailed, err)
	case errors.Is(err, paymentcontract.ErrGatewayResponseInvalid), errors.Is(err, paymentcontract.ErrGatewaySignatureInvalid):
		return fmt.Errorf("%w: %v", ErrPaymentGatewayResponseInvalid, err)
	case errors.Is(err, paymentcontract.ErrGatewayUnsupportedChannel), errors.Is(err, paymentcontract.ErrGatewayProviderNotFound):
		return ErrPaymentProviderNotSupported
	default:
		return fmt.Errorf("%w: %v", ErrPaymentGatewayRequestFailed, err)
	}
}

// Notifications and customer-initiated refreshes consult the same trusted order
// endpoint. A browser redirect or a matching amount alone cannot confirm payment.
func (s *PaymentService) verifyXRPayPayment(ctx context.Context, v paymentcontract.GatewayOrderVerifier,
	channel *paymentdomain.PaymentChannel, payment *paymentdomain.Payment, notice *paymentcontract.GatewayCallbackResult,
) (_ *paymentdomain.Payment, verifyErr error) {
	var receipt string
	defer func() { s.xrpaySafety.recordFailure(payment.ID, receipt, verifyErr) }()
	if payment.ProviderType != constants.PaymentProviderEpay || payment.ChannelType != constants.PaymentChannelTypeAlipay ||
		payment.ChannelID != channel.ID || payment.GatewayOrderNo == "" || payment.Currency != "CNY" {
		return nil, ErrPaymentInvalid
	}
	if notice != nil {
		if notice.Status != constants.PaymentStatusSuccess || notice.Payload["type"] != constants.PaymentChannelTypeAlipay ||
			notice.Currency != "CNY" || notice.OrderNo != payment.GatewayOrderNo || !xrpayTradeMatches(payment, notice.ProviderRef) {
			return nil, ErrPaymentInvalid
		}
		if !notice.Amount.Decimal.Equal(payment.Amount.Decimal) {
			return nil, ErrPaymentAmountMismatch
		}
		if payment.Status == constants.PaymentStatusSuccess && payment.XRPayReceiptHash != nil {
			return payment, nil
		}
	}

	queryCtx, cancel := detachOutboundRequestContext(ctx)
	defer cancel()
	result, err := v.QueryPaymentByOrderNo(queryCtx, channel.ConfigJSON, payment.GatewayOrderNo)
	if err != nil {
		return nil, mapProviderErrorToService(err)
	}
	if result == nil || result.OrderNo != payment.GatewayOrderNo || result.Currency != "CNY" ||
		!xrpayTradeMatches(payment, result.ProviderRef) || (notice != nil && notice.ProviderRef != result.ProviderRef) {
		return nil, ErrPaymentGatewayResponseInvalid
	}
	if !result.Amount.Decimal.Equal(payment.Amount.Decimal) {
		return nil, ErrPaymentAmountMismatch
	}
	if result.Status == constants.PaymentStatusPending && notice == nil {
		return payment, nil
	}
	if result.Status != constants.PaymentStatusSuccess || result.ReceiptHash == "" {
		// Return fail to the gateway so it retries if its own read replica lags.
		return nil, ErrPaymentGatewayResponseInvalid
	}
	receipt = result.ReceiptHash
	return s.HandleCallback(PaymentCallbackInput{
		PaymentID: payment.ID, ChannelID: channel.ID, Status: result.Status,
		OrderNo: result.OrderNo, ProviderRef: result.ProviderRef,
		Amount: result.Amount, Currency: result.Currency, Payload: result.Payload,
		xrpayReceiptHash: result.ReceiptHash,
	})
}

func xrpayTradeMatches(payment *paymentdomain.Payment, tradeNo string) bool {
	// Redirect checkout assigns the provider's trade number on the first verified lookup.
	return tradeNo != "" && (payment.ProviderRef == tradeNo ||
		(payment.InteractionMode == constants.PaymentInteractionRedirect && payment.ProviderRef == payment.GatewayOrderNo))
}
