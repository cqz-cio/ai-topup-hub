package application

import (
	"time"

	"github.com/dujiao-next/internal/constants"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/shopspring/decimal"
)

const (
	xrpayCheckoutHandoff = 90 * time.Second
	xrpayMinimumWindow   = 5 * time.Minute
	xrpayLateGrace       = 2 * time.Minute
)

func (s *PaymentService) usesXRPayAlipay(ch *paymentdomain.PaymentChannel) bool {
	if s == nil || ch == nil || ch.ProviderType != constants.PaymentProviderEpay || ch.ChannelType != constants.PaymentChannelTypeAlipay || s.paymentProviderRegistry == nil {
		return false
	}
	provider, ok := s.paymentProviderRegistry.Lookup(ch.ProviderType, ch.ChannelType)
	if !ok {
		return false
	}
	v, ok := provider.(paymentcontract.GatewayOrderVerifier)
	return ok && v.RequiresOrderVerification(ch.ConfigJSON, ch.ChannelType)
}

// PrepareCheckoutGuard reads settings outside the order transaction. The
// returned function uses the authoritative price after discounts, before
// reserving stock. A failed checkout rolls back its claim with the order.
func (s *PaymentService) PrepareCheckoutGuard(channelID uint, useBalance bool) (ordercontract.CheckoutGuard, error) {
	if channelID == 0 || s == nil || s.channelRepo == nil {
		return nil, nil
	}
	channel, err := s.channelRepo.GetByID(channelID)
	if err != nil {
		return nil, err
	}
	if !s.usesXRPayAlipay(channel) || !channel.IsActive {
		return nil, nil
	}
	fee := settingsapp.DefaultPaymentFeeConfig()
	if s.settingService != nil {
		fee = s.settingService.GetPaymentFeeConfig()
	}
	return func(tx ordercontract.Transaction, order *orderdomain.Order) error {
		amount := normalizeOrderAmount(order.TotalAmount.Decimal)
		if useBalance && order.UserID != 0 && s.walletSvc != nil {
			account, err := tx.Wallets().Wallets().GetAccountByUserIDForUpdate(order.UserID)
			if err != nil {
				return err
			}
			if account != nil && account.Balance.Decimal.IsPositive() {
				amount = normalizeOrderAmount(amount.Sub(account.Balance.Decimal.Round(2)))
			}
		}
		if !amount.IsPositive() {
			return nil
		}
		due, _, _ := calculateChannelPaymentAmounts(amount, channel, fee.CustomerFeeEnabled)
		now := time.Now()
		return tx.ClaimXRPayAmount(paymentdomain.XRPayAmountHold{
			AmountKey: xrpayAmountKey(due), OrderID: order.ID, Until: now.Add(xrpayCheckoutHandoff),
		}, now)
	}, nil
}

func xrpayAmountKey(amount decimal.Decimal) string {
	return "CNY:" + amount.StringFixed(2)
}

// The reservation survives process restarts and is made in the same
// transaction as the payment, before sending anything to the gateway.
func (s *PaymentService) claimXRPayPayment(tx paymentcontract.Transaction, p *paymentdomain.Payment) error {
	now := time.Now()
	if p.ExpiredAt == nil || !p.ExpiredAt.After(now) || !p.Amount.Decimal.IsPositive() || p.Currency != "CNY" {
		return ErrPaymentInvalid
	}
	until := *p.ExpiredAt
	if floor := now.Add(xrpayMinimumWindow); until.Before(floor) {
		until = floor
	}
	return tx.ClaimXRPayAmount(paymentdomain.XRPayAmountHold{
		AmountKey: xrpayAmountKey(p.Amount.Decimal), OrderID: p.OrderID, PaymentID: p.ID, Until: until.Add(xrpayLateGrace),
	}, now)
}
