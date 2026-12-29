package application

import (
	"context"
	"testing"

	"github.com/dujiao-next/internal/constants"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orders "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestXAlipayFeesAcrossCheckoutAndWallet(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		isX, wallet               bool
		method, balance, due, fee string
	}{
		{"X order", true, false, constants.PaymentChannelTypeAlipay, "", "100.00", "0.00"},
		{"X partial balance", true, false, constants.PaymentChannelTypeAlipay, "35.40", "64.60", "0.00"},
		{"X recharge", true, true, constants.PaymentChannelTypeAlipay, "", "100.00", "0.00"},
		{"ordinary order", false, false, constants.PaymentChannelTypeAlipay, "", "102.50", "2.50"},
		{"ordinary recharge", false, true, constants.PaymentChannelTypeAlipay, "", "102.50", "2.50"},
		{"X wechat order", true, false, constants.PaymentChannelTypeWechat, "", "102.50", "2.50"},
		{"X wechat recharge", true, true, constants.PaymentChannelTypeWechat, "", "102.50", "2.50"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := setupPaymentServiceWalletTest(t)
			if _, err := settingsstore.New(db).Upsert(constants.SettingKeyPaymentConfig, jsonmap.JSON{constants.SettingFieldCustomerFeeEnabled: true}); err != nil {
				t.Fatal(err)
			}
			user := &userdomain.User{XPricing: tc.isX, Email: "payer@example.invalid", PasswordHash: "fixture", Status: constants.UserStatusActive}
			if err := db.Create(user).Error; err != nil {
				t.Fatal(err)
			}
			amount := money.FromDecimal(decimal.NewFromInt(100))
			channel := &paymentdomain.PaymentChannel{
				Name: "test", ProviderType: constants.PaymentProviderOfficial, ChannelType: tc.method, InteractionMode: constants.PaymentInteractionQR, IsActive: true,
				FeeRate: money.FromDecimal(decimal.NewFromInt(2)), FixedFee: money.FromDecimal(decimal.RequireFromString("0.50")), ConfigJSON: jsonmap.JSON{},
			}
			if err := db.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
			kind := constants.PaymentTypeOrder
			if tc.wallet {
				kind = constants.PaymentTypeWallet
			}
			checkRate := func(u *userdomain.User, wantRate, wantFixed string) {
				t.Helper()
				rows, err := svc.GetAvailableChannels(AvailablePaymentChannelFilter{PaymentType: kind, User: u, TargetAmount: &amount})
				if err != nil || len(rows) != 1 {
					t.Fatalf("channel list error %v: %v", err, rows)
				}
				rate, hasRate := rows[0]["fee_rate"].(money.Amount)
				fixed, hasFixed := rows[0]["fixed_fee"].(money.Amount)
				if !hasRate || !hasFixed || rate.StringFixed(2) != wantRate || fixed.StringFixed(2) != wantFixed {
					t.Fatalf("rate and fixed fee mismatch %v", rows)
				}
			}
			if tc.fee == "0.00" {
				checkRate(user, "0.00", "0.00")
			} else {
				checkRate(user, "2.00", "0.50")
			}
			checkRate(nil, "2.00", "0.50")
			var sent money.Amount
			registerTestGateway(t, svc, channel.ProviderType, channel.ChannelType, emptyProviderRefProvider{onCreate: func(in paymentcontract.GatewayCreateInput) { sent = in.Amount }})
			var p *paymentdomain.Payment
			if tc.wallet {
				out, err := svc.CreateWalletRechargePayment(CreateWalletRechargePaymentInput{UserID: user.ID, ChannelID: channel.ID, Amount: amount, Currency: "CNY", Context: context.Background()})
				if err != nil {
					t.Fatal(err)
				}
				p = out.Payment
				if out.Recharge.PayableAmount.StringFixed(2) != tc.due || out.Recharge.FeeAmount.StringFixed(2) != tc.fee || !out.Recharge.Amount.Decimal.Equal(amount.Decimal) {
					t.Fatal("recharge snapshot mismatch")
				}
				for i := 0; i < 2; i++ {
					if _, err := svc.HandleCallback(buildWalletRechargeCallbackInput(p, out.Recharge, constants.PaymentStatusSuccess, "wallet-paid")); err != nil {
						t.Fatal(err)
					}
				}
				assertWalletRechargeSuccessState(t, db, p.ID, out.Recharge.ID, user.ID, amount.Decimal)
			} else {
				order := &orders.Order{OrderNo: "TEST-X-ALIPAY", UserID: user.ID, Status: constants.OrderStatusPendingPayment, Currency: "CNY", OriginalAmount: amount, TotalAmount: amount, OnlinePaidAmount: amount}
				if err := db.Create(order).Error; err != nil {
					t.Fatal(err)
				}
				if tc.balance != "" {
					account := &walletdomain.Account{UserID: user.ID, Balance: money.FromDecimal(decimal.RequireFromString(tc.balance))}
					if err := db.Create(account).Error; err != nil {
						t.Fatal(err)
					}
				}
				out, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, UseBalance: tc.balance != "", Context: context.Background()})
				if err != nil {
					t.Fatal(err)
				}
				p = out.Payment
			}
			if p == nil || sent.StringFixed(2) != tc.due || p.Amount.StringFixed(2) != tc.due || p.FeeAmount.StringFixed(2) != tc.fee {
				t.Fatalf("expected due %s fee %s; sent %s", tc.due, tc.fee, sent.StringFixed(2))
			}
			if tc.fee == "0.00" && (!p.FixedFee.Decimal.IsZero() || !p.FeeRate.Decimal.IsZero() || p.FeePolicy != constants.PaymentFeePolicyNone) {
				t.Fatal("expected zero fee snapshot")
			}
			checkRate(&userdomain.User{ID: user.ID + 1}, "2.00", "0.50")
		})
	}
}

func TestXAlipayDoesNotChangeMerchantCosts(t *testing.T) {
	ch := paymentdomain.PaymentChannel{ChannelType: constants.PaymentChannelTypeAlipay, FeeRate: money.FromDecimal(decimal.NewFromInt(2))}
	if waiveXAlipayFee(&ch, true, false) || !ch.FeeRate.Decimal.Equal(decimal.NewFromInt(2)) {
		t.Fatal("merchant fee was changed")
	}
}
