package application

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// calculatePaymentAmounts 按创建时配置计算用户实付金额、渠道手续费及不可变策略快照。
func calculatePaymentAmounts(baseAmount, feeRate, fixedFee decimal.Decimal, customerFeeEnabled bool) (paymentAmount, feeAmount decimal.Decimal, feePolicy string) {
	baseAmount = baseAmount.Round(2)
	feeAmount = fixedFee.Round(2)
	if feeRate.GreaterThan(decimal.Zero) {
		feeAmount = feeAmount.Add(baseAmount.Mul(feeRate).Div(decimal.NewFromInt(100))).Round(2)
	}
	if feeAmount.IsZero() {
		return baseAmount, feeAmount, constants.PaymentFeePolicyNone
	}
	if customerFeeEnabled {
		return baseAmount.Add(feeAmount).Round(2), feeAmount, constants.PaymentFeePolicyCustomerSurcharge
	}
	return baseAmount, feeAmount, constants.PaymentFeePolicyMerchantAbsorbed
}

// Only channels supporting a per-channel override can opt out of the global fee policy.
func paymentCustomerFeeEnabled(channel *paymentdomain.PaymentChannel, fallback bool) bool {
	if channel.ProviderType == constants.PaymentProviderXorpay ||
		(channel.ProviderType == constants.PaymentProviderEpay && channel.ChannelType == constants.PaymentChannelTypeAlipay) {
		if enabled, ok := channel.ConfigJSON["customer_fee_enabled"].(bool); ok {
			return enabled
		}
	}
	return fallback
}

// The caller supplies a private copy of an order channel, never a recharge channel.
func usePersonalAlipayRate(ch *paymentdomain.PaymentChannel, fallback bool) bool {
	return ch.ChannelType == constants.PaymentChannelTypeAlipay && paymentCustomerFeeEnabled(ch, fallback)
}

func applyPersonalAlipayRate(ch *paymentdomain.PaymentChannel, bp *int) error {
	if bp == nil {
		return nil
	}
	if *bp < 0 || *bp > 10000 {
		return ErrPaymentChannelConfigInvalid
	}
	ch.FeeRate = money.FromDecimal(decimal.New(int64(*bp), -2))
	if *bp == 0 {
		ch.FixedFee = money.FromDecimal(decimal.Zero)
	}
	return nil
}

// OrderMerchantFees reuses the actual channel policy and omits surcharges
// that are paid by the customer. Channel secrets must not cross this boundary.
func OrderMerchantFees(channels []paymentdomain.PaymentChannel, fallback bool) []promotiondomain.MerchantFee {
	var fees []promotiondomain.MerchantFee
	for _, ch := range channels {
		if !ch.IsActive || !matchesChannelPaymentType(ch, constants.PaymentTypeOrder) || paymentCustomerFeeEnabled(&ch, fallback) {
			continue
		}
		fees = append(fees, promotiondomain.MerchantFee{ChannelID: ch.ID, Rate: ch.FeeRate.Decimal, Fixed: ch.FixedFee.Decimal})
	}
	return fees
}

func calculateChannelPaymentAmounts(baseAmount decimal.Decimal, channel *paymentdomain.PaymentChannel, fallback bool) (decimal.Decimal, decimal.Decimal, string) {
	enabled := paymentCustomerFeeEnabled(channel, fallback)
	rate, fixed := channel.FeeRate.Decimal.Round(2), channel.FixedFee.Decimal.Round(2)
	if channel.ProviderType != constants.PaymentProviderXorpay {
		return calculatePaymentAmounts(baseAmount, rate, fixed, enabled)
	}
	baseAmount = baseAmount.Round(2)
	fee := baseAmount.Mul(rate).Div(decimal.NewFromInt(100)).Add(fixed).RoundCeil(2)
	if fee.IsZero() {
		return baseAmount, fee, constants.PaymentFeePolicyNone
	}
	if enabled {
		return baseAmount.Add(fee), fee, constants.PaymentFeePolicyCustomerSurcharge
	}
	return baseAmount, fee, constants.PaymentFeePolicyMerchantAbsorbed
}

// paymentExchangeRate 读取创建支付时存下的渠道换汇汇率快照
// （ProviderPayload["exchange_rate"]）。存在即说明这笔支付发生过法币换汇（渠道配置了
// target_currency + exchange_rate，见各 adapter 的 cfg.NeedsCurrencyConversion 分支），
// applyProviderPayment 回写后 payment.Amount/Currency 已经不是订单原始币种。返回零值
// 和 false 表示未换汇或快照缺失/无效。
func paymentExchangeRate(payment *paymentdomain.Payment) (decimal.Decimal, bool) {
	if payment == nil || payment.ProviderPayload == nil {
		return decimal.Zero, false
	}
	rateRaw, ok := payment.ProviderPayload["exchange_rate"]
	if !ok {
		return decimal.Zero, false
	}
	rateStr := strings.TrimSpace(fmt.Sprint(rateRaw))
	if rateStr == "" {
		return decimal.Zero, false
	}
	rate, err := decimal.NewFromString(rateStr)
	if err != nil || !rate.IsPositive() {
		return decimal.Zero, false
	}
	return rate, true
}

// paymentCoveredOrderAmount 推算一笔支付回调实际覆盖的订单在线应付额（订单币种口径）。
//
// callbackAmount 是本次回调携带的实际到账金额，仅在发生换汇的场景下使用（见下）。
// Amount / FeeAmount / FeePolicy 均为创建时快照：用户承担手续费的策略下 Amount 含
// 加收部分，必须扣除后才是订单侧的抵扣基数；商家承担或无手续费时 Amount 即基数。
// 升级前未写入策略快照（FeePolicy 为空）且带正数手续费的历史记录，与 CreatePayment
// 的 legacy 判定保持一致，按用户承担解释。
//
// 只有发生换汇的支付需要特殊处理：渠道按配置的汇率把订单原始币种（一般是 CNY）金额
// 换算成结算币种（USD/GBP 等）下单（如 Stripe 配置 target_currency+exchange_rate），
// applyProviderPayment 回写后 payment.Amount/Currency 变为结算币种；网关 webhook/回调
// 本身直接返回结算币种数值，不会换算回订单币种。若直接用 payment.Amount 与订单原始
// 币种总额比较，两个不同币种的数值硬比必然判定为金额不足。正确做法是用本次回调的
// 实际到账金额（callbackAmount，结算币种）除以创建支付时存下的渠道汇率快照
// ProviderPayload["exchange_rate"]，换算回订单币种。未发生换汇的渠道，回调金额本来
// 就是订单币种，继续使用 payment.Amount 原值。
func paymentCoveredOrderAmount(payment *paymentdomain.Payment, callbackAmount decimal.Decimal) decimal.Decimal {
	if payment == nil {
		return decimal.Zero
	}
	covered := payment.Amount.Decimal
	if rate, ok := paymentExchangeRate(payment); ok {
		source := callbackAmount
		if source.IsZero() {
			source = payment.Amount.Decimal
		}
		covered = source.Div(rate)
	} else if payment.ProviderPayload != nil {
		if raw, ok := payment.ProviderPayload["original_amount"]; ok {
			// 缺少汇率快照（历史数据遗漏字段）时退回订单原价，保底不误判欠付，
			// 但无法侦测网关实际少到账的情况。
			if s := strings.TrimSpace(fmt.Sprint(raw)); s != "" {
				if original, err := decimal.NewFromString(s); err == nil {
					covered = original
				}
			}
		}
	}
	fee := payment.FeeAmount.Decimal
	switch payment.FeePolicy {
	case constants.PaymentFeePolicyCustomerSurcharge, constants.PaymentFeePolicyLegacyCustomerSurcharge:
		covered = covered.Sub(fee)
	case "":
		if fee.IsPositive() {
			covered = covered.Sub(fee)
		}
	}
	return normalizeOrderAmount(covered)
}

// normalizeOrderAmount 归一化金额精度与下限。
func normalizeOrderAmount(amount decimal.Decimal) decimal.Decimal {
	normalized := amount.Round(2)
	if normalized.LessThan(decimal.Zero) {
		return decimal.Zero
	}
	return normalized
}

func pickFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func shouldMarkFulfilling(order *orderdomain.Order) bool {
	if order == nil {
		return false
	}
	if len(order.Items) == 0 {
		return false
	}
	for _, item := range order.Items {
		fulfillmentType := strings.TrimSpace(item.FulfillmentType)
		if fulfillmentType == "" || fulfillmentType == constants.FulfillmentTypeManual || fulfillmentType == constants.FulfillmentTypeUpstream {
			return true
		}
	}
	return false
}

func shouldUseCNYPaymentCurrency(channel *paymentdomain.PaymentChannel) bool {
	if channel == nil {
		return false
	}
	providerType := strings.ToLower(strings.TrimSpace(channel.ProviderType))
	if providerType == constants.PaymentProviderXorpay {
		return true
	}
	if providerType != constants.PaymentProviderOfficial {
		return false
	}
	channelType := strings.ToLower(strings.TrimSpace(channel.ChannelType))
	return channelType == constants.PaymentChannelTypeWechat || channelType == constants.PaymentChannelTypeAlipay
}

func validatePaymentAmountForChannel(amount decimal.Decimal, channel *paymentdomain.PaymentChannel) error {
	if channel == nil {
		return nil
	}
	amountOverflow20_2 := decimal.NewFromInt(1000000000000000000)
	if amount.GreaterThanOrEqual(amountOverflow20_2) {
		return ErrPaymentAmountTooLarge
	}
	minAmount := channel.MinAmount.Decimal
	maxAmount := channel.MaxAmount.Decimal
	if minAmount.GreaterThan(decimal.Zero) && amount.LessThan(minAmount) {
		return ErrPaymentAmountTooSmall
	}
	if maxAmount.GreaterThan(decimal.Zero) && amount.GreaterThan(maxAmount) {
		return ErrPaymentAmountTooLarge
	}
	return nil
}

func validatePaymentCurrencyForChannel(currency string, channel *paymentdomain.PaymentChannel) error {
	normalized := strings.ToUpper(strings.TrimSpace(currency))
	if !settingsapp.IsCurrencyCode(normalized) {
		return ErrPaymentCurrencyMismatch
	}
	if shouldUseCNYPaymentCurrency(channel) && normalized != constants.SiteCurrencyDefault {
		return ErrPaymentCurrencyMismatch
	}
	return nil
}

func (s *PaymentService) resolveExpireMinutes() int {
	return orderapp.ResolvePaymentExpireMinutes(s.settingService, s.expireMinutes)
}

func normalizePaymentStatus(status string) string {
	return strings.ToLower(strings.TrimSpace(status))
}

func isPaymentStatusValid(status string) bool {
	switch status {
	case constants.PaymentStatusInitiated, constants.PaymentStatusPending, constants.PaymentStatusSuccess, constants.PaymentStatusFailed, constants.PaymentStatusExpired:
		return true
	default:
		return false
	}
}

func shouldAutoFulfill(order *orderdomain.Order) bool {
	if order == nil || len(order.Items) == 0 {
		return false
	}
	for _, item := range order.Items {
		if strings.TrimSpace(item.FulfillmentType) != constants.FulfillmentTypeAuto {
			return false
		}
	}
	return true
}

// isOrderFullyAutoFulfill 判断订单是否完全为自动交付。
// 父订单：所有子订单均满足 shouldAutoFulfill；单订单：自身满足 shouldAutoFulfill。
// 用于支付成功时跳过"已支付"邮件——自动交付会紧接着发送含卡密内容的"已完成"邮件，避免重复打扰。
func isOrderFullyAutoFulfill(order *orderdomain.Order) bool {
	if order == nil {
		return false
	}
	if len(order.Children) > 0 {
		for i := range order.Children {
			if !shouldAutoFulfill(&order.Children[i]) {
				return false
			}
		}
		return true
	}
	return shouldAutoFulfill(order)
}

func buildOrderSubject(order *orderdomain.Order) string {
	if order == nil {
		return ""
	}
	return strings.TrimSpace(order.OrderNo)
}

// Domain separate from all other uses of the shop secret. A quote is bound to
// the exact order, payment split and channel. No merchant credentials leave Go.
func (s *PaymentService) signXRPayReview(order *orderdomain.Order, q paymentdomain.XRPayReview, net decimal.Decimal, ms int64) string {
	mac := hmac.New(sha256.New, s.xrpayReviewKey)
	fmt.Fprintf(mac, "shop/xrpay/review/1\n%d\n%d\n%s\n%d\n%t\n%s\n%s\n%s\n%d", order.ID, order.UserID, q.OrderNo, q.ChannelID, q.UseBalance, order.TotalAmount.Decimal.StringFixed(2), net.StringFixed(2), q.Amount, ms)
	return strconv.FormatInt(ms, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Read the wallet using the payment transaction before authorization or debit.
// ApplyWalletBalance and the actual amount are checked again before issuing.
func (s *PaymentService) reviewXRPay(tx paymentcontract.Transaction, order *orderdomain.Order, ch *paymentdomain.PaymentChannel, input CreatePaymentInput, customerFee bool, now time.Time) (*paymentdomain.XRPayReview, decimal.Decimal, error) {
	total := order.TotalAmount.Decimal.Round(2)
	net := total
	if input.UseBalance && order.UserID != 0 && s.walletSvc != nil {
		reserved := order.WalletPaidAmount.Decimal.Round(2)
		if reserved.IsPositive() {
			net = total.Sub(reserved)
		} else {
			account, err := tx.Wallets().Wallets().GetAccountByUserIDForUpdate(order.UserID)
			if err != nil {
				return nil, decimal.Zero, err
			}
			if account != nil && account.Balance.Decimal.IsPositive() {
				net = total.Sub(account.Balance.Decimal.Round(2))
			}
		}
	}
	net = normalizeOrderAmount(net)
	if !net.IsPositive() {
		// A newly sufficient balance must not silently convert an Alipay
		// confirmation into a full wallet purchase.
		if input.XRPayToken != "" {
			return nil, decimal.Zero, ErrPaymentAmountMismatch
		}
		return nil, decimal.Zero, nil
	}
	if err := validatePaymentCurrencyForChannel(order.Currency, ch); err != nil {
		return nil, decimal.Zero, err
	}
	if err := validatePaymentAmountForChannel(net, ch); err != nil {
		return nil, decimal.Zero, err
	}
	due, fee, _ := calculateChannelPaymentAmounts(net, ch, customerFee)
	if !due.IsPositive() || len(s.xrpayReviewKey) == 0 {
		return nil, decimal.Zero, ErrPaymentChannelConfigInvalid
	}
	q := paymentdomain.XRPayReview{OrderNo: order.OrderNo, ChannelID: ch.ID, UseBalance: input.UseBalance, Amount: due.StringFixed(2)}
	if paymentCustomerFeeEnabled(ch, customerFee) && (ch.FeeRate.Decimal.IsPositive() || fee.IsPositive()) {
		q.BaseAmount = net.StringFixed(2)
		q.FeeRate = ch.FeeRate.Decimal.StringFixed(2)
		q.FeeAmount = fee.StringFixed(2)
	}
	if stamp, _, ok := strings.Cut(input.XRPayToken, "."); ok && len(input.XRPayToken) <= 96 {
		ms, err := strconv.ParseInt(stamp, 10, 64)
		issued := time.UnixMilli(ms)
		if err == nil && !issued.After(now.Add(-3*time.Second)) && issued.After(now.Add(-15*time.Minute)) &&
			hmac.Equal([]byte(input.XRPayToken), []byte(s.signXRPayReview(order, q, net, ms))) {
			return nil, due, nil
		}
	}
	q.Token = s.signXRPayReview(order, q, net, now.UnixMilli())
	return &q, due, nil
}
