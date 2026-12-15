package application

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestXRPayConcurrentSameAmount(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	pool, err := f.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	const n = 16
	start := make(chan struct{})
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		in := f.order(fmt.Sprintf("SIM-%d", i))
		go func() {
			<-start
			_, err := f.svc.CreatePayment(in)
			results <- err
		}()
	}
	close(start)
	winner, busy := 0, 0
	for i := 0; i < n; i++ {
		select {
		case err := <-results:
			if err == nil {
				winner++
			} else if errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
				busy++
			} else {
				t.Errorf("unexpected: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("checkout blocked")
		}
	}
	var rows int64
	if err := f.db.Model(&paymentdomain.Payment{}).Count(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if winner != 1 || busy != n-1 || rows != 1 || f.g.created != 1 {
		t.Fatalf("winners=%d busy=%d payments=%d gateway=%d", winner, busy, rows, f.g.created)
	}
	t.Logf("concurrent=%d created=%d busy=%d gateway=%d", n, winner, busy, f.g.created)
}

func TestXRPayExistingAmountAndLostReservation(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	a := f.checkout("PRE-UPGRADE")
	if err := f.db.Where("payment_id = ?", a.ID).Delete(&paymentdomain.XRPayAmountHold{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePayment(f.order("NEW")); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("legacy order bypass: %v", err)
	}
	f.notify(a, "POST", "", "", "success")
	f.check(a, constants.OrderStatusPendingPayment, 0)
	if f.g.created != 1 {
		t.Fatal("an additional QR code was issued")
	}
}

func TestXRPayPartialWalletChecksNetAmountAndRollsBack(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.checkout("DUE-128")
	user := &userdomain.User{Email: "balance@example.invalid", PasswordHash: "fixture", Status: constants.UserStatusActive}
	if err := f.db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	credit := money.FromDecimal(decimal.RequireFromString("20.00"))
	if err := f.db.Create(&walletdomain.Account{UserID: user.ID, Balance: credit}).Error; err != nil {
		t.Fatal(err)
	}
	f.g.amount, f.g.quote = "148.88", "148.88"
	in := f.order("MIXED")
	in.UseBalance = true
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("user_id", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	guard, err := f.svc.PrepareCheckoutGuard(f.channel.ID, true)
	if err != nil || guard == nil {
		t.Fatal(err)
	}
	order, err := f.svc.orderRepo.GetByID(in.OrderID)
	if err != nil {
		t.Fatal(err)
	}
	err = f.svc.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error { return guard(tx, order) })
	if !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("checkout did not check net price: %v", err)
	}
	if _, err = f.svc.CreatePayment(in); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("payment did not check net price: %v", err)
	}
	var saved walletdomain.Account
	if err := f.db.Where("user_id=?", user.ID).First(&saved).Error; err != nil || !saved.Balance.Decimal.Equal(credit.Decimal) {
		t.Fatalf("wallet not rolled back: %v", err)
	}
	if f.g.created != 1 {
		t.Fatal("posted a second payment")
	}
}

func TestXRPayCheckoutRollbackAndHandoff(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	guard, err := f.svc.PrepareCheckoutGuard(f.channel.ID, false)
	if err != nil || guard == nil {
		t.Fatal(err)
	}
	if g, e := f.svc.PrepareCheckoutGuard(0, false); e != nil || g != nil {
		t.Fatal("wallet-only blocked")
	}
	makeOrder := func(no string) (*orderdomain.Order, error) {
		total := money.FromDecimal(decimal.RequireFromString("128.88"))
		o := &orderdomain.Order{OrderNo: no, Status: constants.OrderStatusPendingPayment, Currency: "CNY", TotalAmount: total, OriginalAmount: total}
		err := f.svc.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
			if err := tx.Orders().Create(o, nil); err != nil {
				return err
			}
			return guard(tx, o)
		})
		return o, err
	}
	a, err := makeOrder("FIRST")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := makeOrder("SECOND"); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("no checkout protection %v", err)
	}
	var count int64
	if err := f.db.Model(&orderdomain.Order{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("busy order persisted %d", count)
	}
	p, err := f.svc.CreatePayment(CreatePaymentInput{OrderID: a.ID, ChannelID: f.channel.ID, Context: t.Context(), ClientIP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := makeOrder("THIRD"); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("handoff gap: %v", err)
	}
	f.notify(p.Payment, "POST", "", "", "success")
	if _, err := makeOrder("AFTER"); err != nil {
		t.Fatalf("terminal hold not freed: %v", err)
	}
}

func TestXRPayOldLinkCannotClaimNewCustomer(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	a := f.checkout("LINK-A")
	in := f.order("LINK-B")
	if _, err := f.svc.paymentRepo.SupersedePendingByOrderID(a.OrderID, 999, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePayment(in); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("canceled QR immediately recycled: %v", err)
	}
	if err := f.db.Model(&paymentdomain.XRPayAmountHold{}).Where("payment_id = ?", a.ID).Update("until", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	b := f.checkoutInput("LINK-B", in)
	f.notify(a, "POST", "", "", "success")
	f.check(a, constants.OrderStatusPendingPayment, 0)
	f.check(b, constants.OrderStatusPendingPayment, 0)
	if _, err := f.svc.CreatePayment(f.order("LINK-C")); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatal("old callback freed newer hold")
	}
	f.notify(b, "POST", "", "", "success")
	f.check(b, constants.OrderStatusPaid, 1)
}

func TestXRPaySharedAcrossProductsChannelsAndRecharge(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	a := f.checkout("PRODUCT-A")
	other := *f.channel
	other.ID = 0
	other.Name = "same receiver"
	other.InteractionMode = constants.PaymentInteractionRedirect
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	in := f.order("PRODUCT-B")
	in.ChannelID = other.ID
	if err := f.db.Model(&orderdomain.OrderItem{}).Where("order_id=?", in.OrderID).Updates(map[string]any{"product_id": 777, "sku_id": 777}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePayment(in); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("different SKU or channel bypass: %v", err)
	}
	user := &userdomain.User{Email: "fixture@example.invalid", PasswordHash: "fixture", Status: constants.UserStatusActive}
	if err := f.db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateWalletRechargePayment(CreateWalletRechargePaymentInput{UserID: user.ID, ChannelID: f.channel.ID, Amount: a.Amount, Currency: "CNY", Context: t.Context()}); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("recharge bypass %v", err)
	}
	var n int64
	if err := f.db.Model(&walletdomain.RechargeOrder{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("recharge committed")
	}
	f.g.amount, f.g.quote = "128.89", "128.89"
	f.checkout("ONE-CENT-DIFFERENT")
	if f.g.created != 2 {
		t.Fatal("wrong gateway count")
	}
}
