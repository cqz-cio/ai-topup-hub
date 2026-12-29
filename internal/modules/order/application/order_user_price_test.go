package application

import (
	"errors"
	cartapp "github.com/dujiao-next/internal/modules/cart/application"
	cartcontract "github.com/dujiao-next/internal/modules/cart/contract"
	cartdomain "github.com/dujiao-next/internal/modules/cart/domain"
	cartstore "github.com/dujiao-next/internal/modules/cart/infrastructure/gormstore"
	productstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	store "github.com/dujiao-next/internal/modules/coupon/infrastructure/gormstore"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	memberlevelcontract "github.com/dujiao-next/internal/modules/memberlevel/contract"
	order "github.com/dujiao-next/internal/modules/order/domain"
	orders "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	promo "github.com/dujiao-next/internal/modules/promotion/domain"
	"gorm.io/gorm"
	"testing"
	"time"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	memberlevelapp "github.com/dujiao-next/internal/modules/memberlevel/application"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	memberlevelgormstore "github.com/dujiao-next/internal/modules/memberlevel/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestOrderUsesExactUserPriceInsteadOfPromotionWholesaleAndLevelDiscount(t *testing.T) {
	rate, promotion := decimal.NewFromInt(80), decimal.NewFromInt(50)
	f := setupWholesaleOrderFixture(t, "personal-order-price", productdomain.WholesalePriceTiers{{MinQuantity: 1, UnitPrice: money.FromDecimal(decimal.NewFromInt(40))}}, &promotion, &rate)
	if err := f.db.AutoMigrate(&memberleveldomain.UserPrice{}); err != nil {
		t.Fatal(err)
	}
	prices := memberlevelgormstore.NewUserPriceStore(f.db)
	memberService := memberlevelapp.NewService(memberlevelgormstore.NewLevelStore(f.db), memberlevelgormstore.NewPriceStore(f.db), memberlevelgormstore.NewUserStore(f.db), prices)
	f.svc.memberLevelService = memberService
	for _, unit := range []string{"92.33", "140.01"} {
		if err := memberService.ReplaceUserPrices(f.user.ID, []memberleveldomain.UserPrice{{UserID: f.user.ID, ProductID: f.product.ID, PriceAmount: money.FromDecimal(decimal.RequireFromString(unit))}}); err != nil {
			t.Fatal(err)
		}
		for _, quantity := range []int{1, 3} {
			result, err := f.svc.buildOrderResult(orderCreateParams{UserID: f.user.ID, Items: []CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: quantity}}})
			if err != nil {
				t.Fatal(err)
			}
			want := decimal.RequireFromString(unit).Mul(decimal.NewFromInt(int64(quantity)))
			if !result.TotalAmount.Equal(want) || !result.OriginalAmount.Equal(want) || result.OrderItems[0].UnitPrice.StringFixed(2) != unit {
				t.Fatalf("wrong exact price: %+v", result)
			}
			if !result.MemberDiscountAmount.IsZero() || !result.PromotionDiscountAmount.IsZero() || !result.WholesaleDiscountAmount.IsZero() {
				t.Fatal("fixed price stacked discounts")
			}
			if !result.OrderItems[0].CostPrice.Decimal.Equal(f.sku.CostPriceAmount.Decimal) {
				t.Fatal("customer price changed procurement cost")
			}
		}
	}
	if err := memberService.ReplaceUserPrices(f.user.ID, nil); err != nil {
		t.Fatal(err)
	}
	result, err := f.svc.buildOrderResult(orderCreateParams{UserID: f.user.ID, Items: []CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 3}}})
	if err != nil || !result.TotalAmount.Equal(decimal.NewFromInt(120)) {
		t.Fatalf("cleared price failed to restore ordinary pricing: %v, %+v", err, result)
	}
}

type unavailableUserPriceService struct{}

func (unavailableUserPriceService) ResolveMemberPrice(_, _, _ uint, base decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	return base, decimal.Zero
}
func (unavailableUserPriceService) OnOrderPaid(uint, decimal.Decimal) error { return nil }
func (unavailableUserPriceService) ResolveUserPrice(uint, uint, uint) (*money.Amount, error) {
	return nil, errors.New("price database unavailable")
}

func TestOrderRejectsUnavailableUserPriceInsteadOfChargingRetail(t *testing.T) {
	rate := decimal.NewFromInt(100)
	f := setupWholesaleOrderFixture(t, "personal-order-read-error", nil, nil, &rate)
	f.svc.memberLevelService = unavailableUserPriceService{}
	_, err := f.svc.buildOrderResult(orderCreateParams{UserID: f.user.ID, Items: []CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 1}}})
	if err == nil || err.Error() != "price database unavailable" {
		t.Fatalf("should fail closed: %v", err)
	}
}

func TestXCartAndOrderRepriceAndFailClosed(t *testing.T) {
	promotion, rate := decimal.NewFromInt(50), decimal.NewFromInt(80)
	f := setupWholesaleOrderFixture(t, "x-customer", productdomain.WholesalePriceTiers{{MinQuantity: 1, UnitPrice: money.FromDecimal(decimal.NewFromInt(40))}}, &promotion, &rate)
	if err := f.db.AutoMigrate(&memberleveldomain.UserPrice{}, &memberleveldomain.XPrice{}, &cartdomain.Item{}); err != nil {
		t.Fatal(err)
	}
	x := userdomain.User{Email: "x-price@example.com", XPricing: true, MemberLevelID: f.user.MemberLevelID}
	if err := f.db.Create(&x).Error; err != nil {
		t.Fatal(err)
	}
	prices := memberlevelapp.NewService(memberlevelgormstore.NewLevelStore(f.db), memberlevelgormstore.NewPriceStore(f.db), memberlevelgormstore.NewUserStore(f.db), memberlevelgormstore.NewUserPriceStore(f.db))
	f.svc.memberLevelService = prices
	if err := prices.ReplaceUserPrices(x.ID, []memberleveldomain.UserPrice{{UserID: x.ID, ProductID: f.product.ID, PriceAmount: money.FromDecimal(decimal.NewFromInt(1))}}); err != nil {
		t.Fatal(err)
	}
	cart := cartapp.NewService(cartstore.New(f.db), productstore.NewProductStore(f.db), productstore.NewSKUStore(f.db), nil, nil, prices)
	item := cartapp.UpsertItemInput{UserID: x.ID, ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 2}
	input := orderCreateParams{UserID: x.ID, Items: []CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 2}}}
	reject := func() {
		t.Helper()
		if err := cart.UpsertItem(item); !errors.Is(err, cartcontract.ErrProductUnavailable) {
			t.Fatal("unpriced cart accepted", err)
		}
		if _, err := f.svc.buildOrderResult(input); !errors.Is(err, ErrProductNotAvailable) {
			t.Fatal("unpriced order accepted", err)
		}
		if items, err := cart.ListByUser(x.ID); err != nil || len(items) != 0 {
			t.Fatal("unpriced item visible", err)
		}
	}
	reject()
	before := ""
	for _, amount := range []string{"149.50", "29.01", ""} {
		if err := prices.UpdateXPrices([]memberlevelcontract.XPriceChange{{ProductID: f.product.ID, Before: before, After: amount}}); err != nil {
			t.Fatal(err)
		}
		if amount == "" {
			reject()
			break
		}
		if before == "" {
			if err := cart.UpsertItem(item); err != nil {
				t.Fatal(err)
			}
		}
		before = amount
		items, err := cart.ListByUser(x.ID)
		if err != nil || len(items) != 1 || items[0].OriginalPrice.StringFixed(2) != amount || items[0].UnitPrice.StringFixed(2) != amount || items[0].Product.PriceAmount.StringFixed(2) != amount {
			t.Fatal("stale cart amount", items, err)
		}
		result, err := f.svc.buildOrderResult(input)
		if err != nil {
			t.Fatal(err)
		}
		want := decimal.RequireFromString(amount).Mul(decimal.NewFromInt(2))
		if !result.OriginalAmount.Equal(want) || !result.TotalAmount.Equal(want) || result.OrderItems[0].OriginalUnitPrice.StringFixed(2) != amount {
			t.Fatal("X price changed")
		}
		if result.OrderItems[0].UnitPrice.StringFixed(2) != amount || !result.OrderItems[0].CostPrice.Decimal.Equal(f.sku.CostPriceAmount.Decimal) {
			t.Fatal("incorrect order snapshot")
		}
		input.CouponCode = "unknown-test-code"
		if _, err := f.svc.buildOrderResult(input); err == nil {
			t.Fatal("unknown code accepted")
		}
		input.CouponCode = ""
	}
}

func amtReward(x string) money.Amount { return money.FromDecimal(decimal.RequireFromString(x)) }
func TestRewardRoom(t *testing.T) {
	p := childOrderPlan{Product: &productdomain.Product{}, SKU: &productdomain.ProductSKU{IsActive: true, CostPriceAmount: amtReward("95")}, TotalAmount: decimal.NewFromInt(100)}
	p.Item.UnitPrice = amtReward("100")
	p.Item.Quantity = 1
	list := []d.Coupon{{Value: amtReward("5"), MinAmount: amtReward("100")}, {Value: amtReward("3"), MinAmount: amtReward("100")}}
	if cp := applyReward([]childOrderPlan{p}, list, nil); cp == nil || cp.Value.StringFixed(2) != "3.00" {
		t.Fatal(cp)
	}
	if cp := applyReward([]childOrderPlan{p}, list, []promo.MerchantFee{{Fixed: decimal.NewFromInt(2)}}); cp != nil {
		t.Fatal("merchant fee ignored")
	}
	p.SKU.CostPriceAmount = amtReward("0")
	if cp := applyReward([]childOrderPlan{p}, list, nil); cp != nil {
		t.Fatal("no cost")
	}
	p.SKU.CostPriceAmount = amtReward("95")
	b := p
	b.WholesaleDiscount = decimal.NewFromInt(1)
	if cp := applyReward([]childOrderPlan{b}, list, nil); cp != nil {
		t.Fatal("wholesale")
	}
	plans := []childOrderPlan{p, b, p}
	cp := applyReward(plans, list, nil)
	if cp == nil || !plans[1].CouponDiscount.IsZero() || !plans[0].CouponDiscount.Add(plans[2].CouponDiscount).Equal(cp.Value.Decimal) {
		t.Fatal("split")
	}
}
func TestRewardCheckout(t *testing.T) {
	level := decimal.NewFromInt(100)
	f := setupWholesaleOrderFixture(t, "reward-checkout", nil, nil, &level)
	db := f.db
	if err := db.AutoMigrate(&d.Reward{}, &memberleveldomain.UserPrice{}, &order.Order{}, &order.OrderRefundRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&f.sku).Update("cost_price_amount", 89).Error; err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Add(-time.Minute)
	if t0.Before(d.RewardStart) {
		t.Skip("outside campaign")
	}
	prior := order.Order{OrderNo: "fixture", UserID: f.user.ID, PaidAt: &t0, Status: "delivered", TotalAmount: amtReward("100"), Currency: "CNY"}
	if err := db.Create(&prior).Error; err != nil {
		t.Fatal(err)
	}
	s := store.New(db)
	if err := s.SyncRewards(t.Context(), t0); err != nil {
		t.Fatal(err)
	}
	f.svc.SetRewardPolicy(func() bool { return true }, func() ([]promo.MerchantFee, error) { return nil, nil })
	params := orderCreateParams{UserID: f.user.ID, Items: []CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 1}}}
	built, err := f.svc.buildOrderResult(params)
	if err != nil || built.AppliedCoupon == nil {
		t.Fatal("missing checkout reward", err)
	}
	if err := db.Transaction(func(db *gorm.DB) error {
		tx := orders.UseTransaction(db, "test-guest-credential-secret-with-32-bytes")
		cp, e := tx.Coupons().GetByIDForUpdate(built.AppliedCoupon.ID)
		if e != nil {
			return e
		}
		valid := func(id uint) bool { return f.svc.validateReward(tx, id, cp, built) }
		if !valid(f.user.ID) || valid(f.user.ID+1) {
			t.Fatal("wrong owner or locked price")
		}
		if err := db.Model(&f.sku).Update("cost_price_amount", 99).Error; err != nil {
			return err
		}
		if valid(f.user.ID) {
			t.Fatal("stale cost")
		}
		if err := db.Model(&f.sku).Update("cost_price_amount", 89).Error; err != nil {
			return err
		}
		if err := tx.Coupons().IncrementUsedCount(cp.ID, 1); err != nil {
			return err
		}
		if valid(f.user.ID) {
			t.Fatal("coupon reused")
		}
		return tx.Coupons().DecrementUsedCount(cp.ID, 1)
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{5, 0, 5} {
		got, err := f.svc.previewOrder(params)
		if err != nil {
			t.Fatal(err)
		}
		if !got.DiscountAmount.Decimal.Equal(decimal.NewFromInt(want)) || !got.TotalAmount.Decimal.Equal(decimal.NewFromInt(100-want)) || !got.Items[0].CouponDiscount.Decimal.Equal(got.DiscountAmount.Decimal) {
			t.Fatal(got)
		}
		var cp d.Coupon
		if err = db.First(&cp).Error; err != nil {
			t.Fatal(err)
		}
		if want > 0 {
			err = s.IncrementUsedCount(cp.ID, 1)
		} else {
			err = s.DecrementUsedCount(cp.ID, 1)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
