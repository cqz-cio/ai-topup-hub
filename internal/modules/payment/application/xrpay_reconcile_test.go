package application

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
)

func (f *xrpayFixture) agePayment(p *paymentdomain.Payment) {
	f.t.Helper()
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id = ?", p.ID).Update("created_at", time.Now().Add(-time.Minute)).Error; err != nil {
		f.t.Fatal(err)
	}
}

func TestXRPayReconcileMissedCallback(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.channel.ConfigJSON["xrpay_trade_dedup"] = true
	if err := f.db.Save(f.channel).Error; err != nil {
		t.Fatal(err)
	}
	p := f.checkout("CLOSED-BROWSER")
	if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err != nil || f.g.queried.Load() != 0 {
		t.Fatal("polled immediately")
	}
	f.agePayment(p)
	f.g.unavailable = true
	if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err == nil {
		t.Fatal("unreported lookup failure")
	}
	f.g.unavailable = false
	missing := []string{"", "0", "0000", "null", "undefined", p.GatewayOrderNo, p.ProviderRef}
	for _, receipt := range missing {
		f.g.reply = map[string]any{"api_trade_no": receipt}
		if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err == nil {
			t.Fatal("accepted gateway ID without receipt")
		}
	}
	f.g.reply = map[string]any{"status": "0"}
	if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	f.check(p, constants.OrderStatusPendingPayment, 0)
	f.g.reply = nil
	if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	f.check(p, constants.OrderStatusPaid, 1)
	f.notify(p, "GET", "", "", "success")
	if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err != nil || int(f.g.queried.Load()) != len(missing)+3 {
		t.Fatal("settled payment requeried")
	}
	f.check(p, constants.OrderStatusPaid, 1)
}

func TestXRPayReconcileSkipsUnsafeRows(t *testing.T) {
	for _, tc := range []string{"expired", "disabled", "replaced", "lost", "conflict", "unmarked"} {
		t.Run(tc, func(t *testing.T) {
			f := newXRPayFixture(t, constants.PaymentInteractionQR)
			p := f.checkout("SKIP")
			f.agePayment(p)
			var err error
			switch tc {
			case "expired":
				err = f.db.Model(p).Update("expired_at", time.Now().Add(-time.Second)).Error
			case "disabled":
				err = f.db.Model(f.channel).Update("is_active", false).Error
			case "replaced":
				err = f.db.Model(p).Update("superseded_at", time.Now()).Error
			case "lost":
				err = f.db.Where("payment_id = ?", p.ID).Delete(&paymentdomain.XRPayAmountHold{}).Error
			case "conflict":
				err = f.db.Model(p).Update("exception_code", constants.PaymentExceptionXRPayReceiptMismatch).Error
			case "unmarked":
				err = f.db.Model(p).Update("provider_payload", "{}").Error
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.ReconcileXRPay(t.Context(), 0); err != nil || f.g.queried.Load() != 0 {
				t.Fatalf("unexpected lookup: %v", err)
			}
			f.check(p, constants.OrderStatusPendingPayment, 0)
		})
	}
}

func TestXRPayReconcileWalletAndNotifyOnce(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	r := f.recharge()
	pool, err := f.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	f.agePayment(r.Payment)
	done := make(chan error, 2)
	go func() { _, err := f.svc.ReconcileXRPay(t.Context(), 0); done <- err }()
	go func() {
		_, err := f.svc.CapturePayment(CapturePaymentInput{PaymentID: r.Payment.ID, Context: t.Context()})
		done <- err
	}()
	f.notify(r.Payment, "POST", "", "", "success")
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	f.notify(r.Payment, "GET", "", "", "success")
	var account walletdomain.Account
	if err := f.db.Where("user_id = ?", r.Recharge.UserID).First(&account).Error; err != nil || !account.Balance.Decimal.Equal(r.Recharge.Amount.Decimal) {
		t.Fatalf("wrong wallet balance, err=%v", err)
	}
	var n int64
	if err := f.db.Model(&walletdomain.Transaction{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("ledger writes=%d err=%v", n, err)
	}
}

func TestXRPayProviderTradeIsUnique(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionRedirect)
	a := f.checkout("FIRST")
	f.notify(a, "POST", "", "", "success")
	b := f.checkout("SECOND")
	f.g.reply = map[string]any{"trade_no": "XR-" + a.GatewayOrderNo}
	f.notify(b, "POST", "trade_no", "XR-"+a.GatewayOrderNo, "fail")
	f.check(a, constants.OrderStatusPaid, 1)
	f.check(b, constants.OrderStatusPendingPayment, 1)
}

func TestXRPayReconcileBoundedCursor(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	for i := 0; i <= xrpayScanLimit; i++ {
		f.g.amount = fmt.Sprintf("12.%02d", i)
		f.g.quote = f.g.amount
		f.agePayment(f.checkout(fmt.Sprintf("BATCH-%d", i)))
	}
	f.g.unavailable = true
	cursor, err := f.svc.ReconcileXRPay(t.Context(), 0)
	if err == nil || cursor == 0 || f.g.queried.Load() != xrpayScanLimit {
		t.Fatal("unbounded scan or halted on first failure")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if next, err := f.svc.ReconcileXRPay(ctx, cursor); err == nil || next != cursor || f.g.queried.Load() != xrpayScanLimit {
		t.Fatal("cancellation ignored")
	}
	f.g.unavailable = false
	if next, err := f.svc.ReconcileXRPay(t.Context(), cursor); err != nil || next != 0 || len(f.q.orders) != 1 {
		t.Fatalf("last order starved: %v", err)
	}
}
