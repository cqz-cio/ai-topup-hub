package application

import (
	"github.com/dujiao-next/internal/constants"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// waiveXAlipayFee is only called on a private channel copy. Keep any merchant
// cost when customers already pay no surcharge. Never infer X status from a URL.
func waiveXAlipayFee(ch *paymentdomain.PaymentChannel, xPricing, customerFeeEnabled bool) bool {
	if !xPricing || ch.ChannelType != constants.PaymentChannelTypeAlipay || !paymentCustomerFeeEnabled(ch, customerFeeEnabled) {
		return false
	}
	ch.FeeRate = money.FromDecimal(decimal.Zero)
	ch.FixedFee = money.FromDecimal(decimal.Zero)
	return true
}
