package application

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/constants"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
)

const xrpayScanLimit = 10

// ReconcileXRPay recovers lost notifications after a customer closes the page.
// A keyset cursor prevents a slow or permanently pending row starving later orders.
// There is no second settlement path: the authenticated lookup and transaction
// guards are identical to a customer refresh, including for wallet top-ups.
func (s *PaymentService) ReconcileXRPay(ctx context.Context, afterID uint) (uint, error) {
	store, ok := s.paymentRepo.(paymentcontract.XRPayPendingStore)
	if !ok || s.paymentProviderRegistry == nil || s.channelRepo == nil {
		return afterID, ErrPaymentInvalid
	}
	rows, err := store.ListXRPayPending(ctx, afterID, time.Now(), xrpayScanLimit)
	if err != nil {
		return afterID, err
	}
	var passErr error
	for i := range rows {
		if ctx.Err() != nil {
			return afterID, ctx.Err()
		}
		p := &rows[i]
		afterID = p.ID
		if p.ProviderPayload["xrpay_alipay"] != true || p.ExpiredAt == nil || !p.ExpiredAt.After(time.Now()) {
			continue
		}
		channel, err := s.channelRepo.GetByID(p.ChannelID)
		if err != nil {
			passErr = ErrPaymentUpdateFailed
			continue
		}
		if channel == nil || !channel.IsActive || channel.ProviderType != constants.PaymentProviderEpay || channel.ChannelType != constants.PaymentChannelTypeAlipay {
			continue
		}
		provider, ok := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
		v, canVerify := provider.(paymentcontract.GatewayOrderVerifier)
		if !ok || !canVerify || !v.RequiresOrderVerification(channel.ConfigJSON, channel.ChannelType) {
			passErr = ErrPaymentChannelConfigInvalid
			continue
		}
		if _, err := s.verifyXRPayPayment(ctx, v, channel, p, nil); err != nil {
			// Do not log the upstream response, credential-bearing URL or buyer data.
			paymentLogger("payment_id", p.ID).Warnw("xrpay_reconciliation_unverified")
			passErr = err
		}
	}
	if len(rows) < xrpayScanLimit {
		afterID = 0
	}
	return afterID, passErr
}
