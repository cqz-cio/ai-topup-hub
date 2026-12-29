package application_test

import (
	card "github.com/dujiao-next/internal/modules/cardsecret/domain"
	"testing"
	"time"

	d "github.com/dujiao-next/internal/modules/coupon/domain"
	coupons "github.com/dujiao-next/internal/modules/coupon/infrastructure/gormstore"
	pricing "github.com/dujiao-next/internal/modules/memberlevel/domain"
	order "github.com/dujiao-next/internal/modules/order/domain"
	payment "github.com/dujiao-next/internal/modules/payment/domain"
	promo "github.com/dujiao-next/internal/modules/promotion/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestRewardCreateAndCancel(t *testing.T) {
	f := newCouponLimitRaceFixture(t, "reward-transaction", 1, 1)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.db.AutoMigrate(&d.Reward{}, &pricing.UserPrice{}, &order.OrderRefundRecord{}, &payment.Payment{}, &card.Secret{}))
	must(f.db.Model(&f.sku).Update("cost_price_amount", 80).Error)
	svc := f.service(f.couponRepo, f.usageRepo)
	svc.SetRewardPolicy(func() bool { return true }, func() ([]promo.MerchantFee, error) { return nil, nil })
	input := f.input(f.users[0].ID)
	input.CouponCode = ""
	first, err := svc.CreateOrder(input)
	must(err)
	if !first.DiscountAmount.IsZero() {
		t.Fatal("first order should be full price")
	}
	now := time.Now().UTC()
	if now.Before(d.RewardStart) {
		t.Skip("outside campaign")
	}
	must(f.db.Model(first).Updates(map[string]any{"status": "delivered", "paid_at": now, "total_amount": money.FromDecimal(decimal.NewFromInt(100))}).Error)
	s := coupons.New(f.db)
	must(s.SyncRewards(t.Context(), now))
	checkPreview := func(want int64) {
		q, e := svc.PreviewOrder(input)
		must(e)
		if !q.DiscountAmount.Decimal.Equal(decimal.NewFromInt(want)) {
			t.Fatalf("expected %d discount got %s", want, q.DiscountAmount.String())
		}
	}
	checkPreview(5)
	second, err := svc.CreateOrder(input)
	must(err)
	if !second.TotalAmount.Decimal.Equal(decimal.NewFromInt(95)) || second.CouponID == nil {
		t.Fatal("automatic discount missing")
	}
	checkPreview(0)
	_, err = svc.CancelOrder(second.ID, input.UserID)
	must(err)
	checkPreview(5)
	third, err := svc.CreateOrder(input)
	must(err)
	if third.CouponID == nil || *third.CouponID != *second.CouponID {
		t.Fatal("coupon not restored after cancellation")
	}
	checkPreview(0)
}
