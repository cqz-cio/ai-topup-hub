package application

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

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
		payment.ChannelID != channel.ID || payment.GatewayOrderNo == "" || payment.Currency != "CNY" ||
		payment.ExceptionCode == constants.PaymentExceptionXRPayReceiptMismatch {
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
			if notice.ReceiptHash != "" && notice.ReceiptHash != *payment.XRPayReceiptHash {
				return nil, ErrPaymentInvalid
			}
			return payment, nil
		}
	}

	result, err := v.QueryPaymentByOrderNo(ctx, channel.ConfigJSON, payment.GatewayOrderNo)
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
	if notice != nil && notice.ReceiptHash != "" && notice.ReceiptHash != result.ReceiptHash {
		return nil, s.flagXRPayReceiptMismatch(payment.ID)
	}
	return s.HandleCallback(PaymentCallbackInput{
		PaymentID: payment.ID, ChannelID: channel.ID, Status: result.Status,
		OrderNo: result.OrderNo, ProviderRef: result.ProviderRef,
		Amount: result.Amount, Currency: result.Currency, Payload: result.Payload,
		xrpayReceiptHash: result.ReceiptHash,
	})
}

// A later refresh must not erase a conflict between two authenticated sources.
// Never change an already settled payment or persist raw receipt numbers.
func (s *PaymentService) flagXRPayReceiptMismatch(paymentID uint) error {
	err := s.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
		p, err := tx.Payments().GetByIDForUpdate(paymentID)
		if err != nil || p == nil {
			return ErrPaymentUpdateFailed
		}
		if p.Status == constants.PaymentStatusSuccess || p.ExceptionCode != "" {
			return nil
		}
		now := time.Now()
		p.ExceptionCode = constants.PaymentExceptionXRPayReceiptMismatch
		p.CallbackAt, p.UpdatedAt = &now, now
		return tx.Payments().Update(p)
	})
	if err != nil {
		return ErrPaymentUpdateFailed
	}
	return ErrPaymentGatewayResponseInvalid
}

// The deployed channel used xrpay_trade_dedup. Keep both independent uniqueness
// checks for every verified XRPay payment, even when a config flag is absent.
func bindXRPayReceipt(p *paymentdomain.Payment, input PaymentCallbackInput) {
	tradeHash := fmt.Sprintf("%x", sha256.Sum256([]byte(input.ProviderRef)))
	p.XRPayTradeHash = &tradeHash
	p.XRPayReceiptHash = &input.xrpayReceiptHash
}

func xrpayTradeMatches(payment *paymentdomain.Payment, tradeNo string) bool {
	// Redirect checkout assigns the provider's trade number on the first verified lookup.
	return tradeNo != "" && (payment.ProviderRef == tradeNo ||
		(payment.InteractionMode == constants.PaymentInteractionRedirect && payment.ProviderRef == payment.GatewayOrderNo))
}
