package application

import (
	"errors"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestXRPayWatchBlocksCheckoutButNotSettlement(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	healthy := true
	f.svc.SetXRPayWatch(func() bool { return healthy })
	p := f.checkout("IN-FLIGHT")
	if latest, err := f.svc.GetLatestPendingByOrder(p.OrderID, time.Now()); err != nil || latest == nil || latest.ID != p.ID {
		t.Fatalf("cannot resume: %v", err)
	}
	healthy = false
	if latest, err := f.svc.GetLatestPendingByOrder(p.OrderID, time.Now()); err != nil || latest != nil {
		t.Fatal("displayed QR during outage")
	}
	f.g.amount, f.g.quote = "129.88", "129.88"
	next := f.order("DURING-OUTAGE")
	if _, err := f.svc.CreatePayment(next); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) || f.g.created != 1 {
		t.Fatalf("QR issued during outage: %v", err)
	}
	f.g.amount, f.g.quote = "128.88", "128.88"
	f.notify(p, "POST", "", "", "success")
	f.check(p, constants.OrderStatusPaid, 1)
	healthy = true
	f.g.amount, f.g.quote = "129.88", "129.88"
	p2 := f.checkoutInput("DURING-OUTAGE", next)
	if err := f.db.Where("payment_id=?", p2.ID).Delete(&paymentdomain.XRPayAmountHold{}).Error; err != nil {
		t.Fatal(err)
	}
	if latest, err := f.svc.GetLatestPendingByOrder(p2.OrderID, time.Now()); err != nil || latest != nil {
		t.Fatal("displayed unowned QR")
	}
}

func TestXRPayDeployedConfigCannotDowngradeToGenericEpay(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.channel.ConfigJSON["xrpay_trade_dedup"] = true
	f.channel.ConfigJSON["gateway_url"] = "https://other.example.invalid/xpay/epay"
	if err := f.db.Save(f.channel).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePayment(f.order("WRONG-HOST")); !errors.Is(err, ErrPaymentChannelConfigInvalid) {
		t.Fatalf("unexpected config result: %v", err)
	}
}

func TestXRPaySignedReceiptMismatch(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	p := f.checkout("WRONG-RECEIPT")
	f.notify(p, "GET", "api_trade_no", "OTHER-RECEIPT", "fail")
	f.check(p, constants.OrderStatusPendingPayment, 0)
	if _, err := f.svc.CapturePayment(CapturePaymentInput{PaymentID: p.ID, Context: t.Context()}); err == nil {
		t.Fatal("refresh ignored receipt conflict")
	}
	f.notify(p, "POST", "api_trade_no", "ALIPAY-"+p.GatewayOrderNo, "fail")
	f.check(p, constants.OrderStatusPendingPayment, 0)
	saved, err := f.svc.paymentRepo.GetByID(p.ID)
	if err != nil || saved.ExceptionCode != constants.PaymentExceptionXRPayReceiptMismatch {
		t.Fatal("conflict not held for review")
	}
	f.g.amount, f.g.quote = "128.89", "128.89"
	clean := f.checkout("RIGHT-RECEIPT")
	f.notify(clean, "POST", "api_trade_no", "ALIPAY-"+clean.GatewayOrderNo, "success")
	f.notify(clean, "GET", "api_trade_no", "OTHER-RECEIPT", "fail")
	f.check(clean, constants.OrderStatusPaid, 1)
}

func TestXRPayOldUnderpaymentNeverCreditsWallet(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	p := f.checkout("OLD-MIXED")
	user := &userdomain.User{Email: "test@example.invalid", PasswordHash: "offline", Status: constants.UserStatusActive}
	if err := f.db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", p.OrderID).Updates(map[string]any{"user_id": user.ID, "total_amount": "148.88"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.paymentRepo.SupersedePendingByOrderID(p.OrderID, 999, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.notify(p, "POST", "", "", "success")
	f.check(p, constants.OrderStatusPendingPayment, 0)
	var count int64
	if err := f.db.Model(&walletdomain.Account{}).Where("user_id=? AND balance>0", user.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("stale checkout credited a wallet, count=%d err=%v", count, err)
	}
	saved, err := f.svc.paymentRepo.GetByID(p.ID)
	if err != nil || saved.ExceptionCode != constants.PaymentExceptionSupersededSucceeded || saved.XRPayReceiptHash == nil {
		t.Fatal("missing review record")
	}
}

func (f *xrpayFixture) recharge() *CreateWalletRechargePaymentResult {
	f.t.Helper()
	f.svc.queue = nil
	user := &userdomain.User{Email: "wallet@example.invalid", PasswordHash: "offline", Status: constants.UserStatusActive}
	if err := f.db.Create(user).Error; err != nil {
		f.t.Fatal(err)
	}
	result, err := f.svc.CreateWalletRechargePayment(CreateWalletRechargePaymentInput{
		UserID: user.ID, ChannelID: f.channel.ID, Amount: money.FromDecimal(decimal.RequireFromString(f.g.amount)),
		Currency: "CNY", ClientIP: "127.0.0.1", Context: f.t.Context()})
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func TestXRPayRechargeRechecksWalletOrder(t *testing.T) {
	for _, tc := range []struct {
		field string
		value any
	}{
		{"amount", "999.99"}, {"payable_amount", "0.01"}, {"currency", "USD"}, {"channel_id", 999}, {"status", constants.WalletRechargeStatusExpired},
	} {
		t.Run(tc.field, func(t *testing.T) {
			f := newXRPayFixture(t, constants.PaymentInteractionQR)
			r := f.recharge()
			if err := f.db.Model(r.Recharge).Update(tc.field, tc.value).Error; err != nil {
				t.Fatal(err)
			}
			f.notify(r.Payment, "POST", "", "", "fail")
			var count int64
			if err := f.db.Model(&walletdomain.Account{}).Where("balance>0").Count(&count).Error; err != nil || count != 0 {
				t.Fatal("unexpected wallet credit")
			}
		})
	}
}
