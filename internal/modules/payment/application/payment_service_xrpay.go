package application

import (
	"context"

	"github.com/dujiao-next/internal/constants"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
)

// Notifications and customer-initiated refreshes consult the same trusted order
// endpoint. A browser redirect or a matching amount alone cannot confirm payment.
func (s *PaymentService) verifyXRPayPayment(ctx context.Context, v paymentcontract.GatewayOrderVerifier,
	channel *paymentdomain.PaymentChannel, payment *paymentdomain.Payment, notice *paymentcontract.GatewayCallbackResult,
) (*paymentdomain.Payment, error) {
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
