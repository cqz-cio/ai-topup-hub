package application

import (
	"errors"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	store "github.com/dujiao-next/internal/modules/coupon/infrastructure/gormstore"
	memberlevelapp "github.com/dujiao-next/internal/modules/memberlevel/application"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	memberlevelgormstore "github.com/dujiao-next/internal/modules/memberlevel/infrastructure/gormstore"
	order "github.com/dujiao-next/internal/modules/order/domain"
	orders "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	promoapp "github.com/dujiao-next/internal/modules/promotion/application"
	contract "github.com/dujiao-next/internal/modules/promotion/contract"
	promotion "github.com/dujiao-next/internal/modules/promotion/domain"
	promostore "github.com/dujiao-next/internal/modules/promotion/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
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

func TestSellingCostUsesHigherConvertedBid(t *testing.T) {
	d := decimal.RequireFromString
	sku := productdomain.ProductSKU{CostPriceAmount: money.FromDecimal(d("100"))}
	sku.SupplierCurrency = "USD"
	sku.SupplierUnitCost = money.FromDecimal(d("15.01"))
	sku.SupplierCNYRate = d("6.67")
	if v := promoapp.UnitCost(&sku); v.StringFixed(2) != "100.12" {
		t.Fatalf("understated upstream cost: %s", v)
	}
	sku.SupplierCNYRate = d("6")
	if !promoapp.UnitCost(&sku).Equal(d("100")) {
		t.Fatal("lower bid replaced maintained cost")
	}
	sku.SupplierCNYRate = decimal.Zero
	if !promoapp.UnitCost(&sku).IsZero() {
		t.Fatal("missing exchange rate must block sale")
	}
}

func TestMarginSaleLifecycle(t *testing.T) {
	amt := func(s string) money.Amount { return money.FromDecimal(decimal.RequireFromString(s)) }
	rate := decimal.NewFromInt(100)
	f := setupWholesaleOrderFixture(t, "margin-sale", productdomain.WholesalePriceTiers{{MinQuantity: 2, UnitPrice: amt("110")}}, nil, &rate)
	db := f.db
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.AutoMigrate(&memberleveldomain.UserPrice{}))
	must(db.Model(&f.product).Updates(map[string]any{"price_amount": 1000, "purchase_type": "guest"}).Error)
	must(db.Model(&f.sku).Updates(map[string]any{"price_amount": 1000, "cost_price_amount": 100}).Error)
	m := memberlevelapp.NewService(memberlevelgormstore.NewLevelStore(db), memberlevelgormstore.NewPriceStore(db), memberlevelgormstore.NewUserStore(db), memberlevelgormstore.NewUserPriceStore(db))
	f.svc.memberLevelService = m
	repo := promostore.New(db)
	repo.LoadMerchantFees = func() ([]promotion.MerchantFee, error) {
		return []promotion.MerchantFee{{ChannelID: 1, Rate: decimal.NewFromInt(1)}}, nil
	}
	f.svc.promotionRepo = repo
	admin := promoapp.NewAdminService(repo).WithMarginPricing(productstore.NewProductStore(db), repo.LoadMerchantFees, repo.MarginRegulars)
	level := memberleveldomain.MemberLevelPrice{ProductID: f.product.ID, MemberLevelID: f.user.MemberLevelID, PriceAmount: amt("500")}
	must(db.Create(&level).Error)
	personal := func(price string) {
		var prices []memberleveldomain.UserPrice
		if price != "" {
			prices = []memberleveldomain.UserPrice{{ProductID: f.product.ID, UserID: f.user.ID, PriceAmount: amt(price)}}
		}
		must(m.ReplaceUserPrices(f.user.ID, prices))
	}
	otherZone := time.FixedZone("different admin timezone", -7*3600)
	start, end := time.Now().Add(-time.Hour).In(otherZone), time.Now().Add(time.Hour).In(otherZone)
	rule := promoapp.CreatePromotionInput{Name: "会员参与", ScopeRefID: f.product.ID, Type: constants.PromotionTypeMarginPrice, Value: amt("500"), StartsAt: &start, EndsAt: &end}
	draft := rule
	inactive := false
	draft.IsActive = &inactive
	draftRow, err := admin.Create(draft)
	must(err)
	draftRow, err = repo.GetByID(draftRow.ID)
	must(err)
	if draftRow.IsActive {
		t.Fatal("draft was activated")
	}
	personal("101")
	if _, err := admin.Create(rule); !errors.Is(err, contract.ErrMarginUnsafe) {
		t.Fatalf("unsafe personal price not blocked: %v", err)
	}
	personal("")
	sale, err := admin.Create(rule)
	must(err)
	if _, err := admin.Create(rule); !errors.Is(err, contract.ErrOverlap) {
		t.Fatalf("overlap: %v", err)
	}
	legacy := rule
	legacy.Type = constants.PromotionTypeFixed
	if _, err := admin.Create(legacy); !errors.Is(err, contract.ErrOverlap) {
		t.Fatalf("legacy overlap: %v", err)
	}
	rows, err := repo.GetAllActiveByProduct(f.product.ID, end.Local())
	must(err)
	if len(rows) != 0 {
		t.Fatal("promotion must end precisely at ends_at")
	}
	if promoapp.SelectMargin([]promotion.Promotion{*sale}, start) == nil || promoapp.SelectMargin([]promotion.Promotion{*sale}, start.Add(-time.Second)) != nil {
		t.Fatal("start boundary")
	}
	item := CreateOrderItem{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 3}
	order := orderCreateParams{UserID: f.user.ID, Items: []CreateOrderItem{item}}
	guest := orderCreateParams{IsGuest: true, GuestEmail: "guest@example.com", GuestPassword: "demo-order-2026", Items: []CreateOrderItem{item}}
	check := func(params orderCreateParams, unit, discount string) {
		t.Helper()
		result, err := f.svc.buildOrderResult(params)
		must(err)
		if result.OrderItems[0].UnitPrice.StringFixed(2) != unit || result.PromotionDiscountAmount.StringFixed(2) != discount ||
			!result.TotalAmount.Equal(amt(unit).Decimal.Mul(decimal.NewFromInt(3))) ||
			!result.OriginalAmount.Equal(result.TotalAmount.Add(result.PromotionDiscountAmount).Add(result.MemberDiscountAmount).Add(result.WholesaleDiscountAmount)) {
			t.Fatalf("want %s, discount %s; got %+v", unit, discount, result)
		}
	}
	check(guest, "500.00", "1500.00")
	check(order, "277.77", "666.69")

	// Editing a legacy target into either rule must immediately affect checkout,
	// not the original retail, membership or personal price records.
	rule.Type = constants.PromotionTypeMarginRate
	rule.Value = amt("5")
	_, err = admin.Update(sale.ID, promoapp.UpdatePromotionInput(rule))
	must(err)
	check(guest, "550.00", "1350.00")
	check(order, "300.00", "600.00")
	personal("280")
	check(order, "190.00", "270.00")
	if _, err = admin.Create(legacy); !errors.Is(err, contract.ErrOverlap) {
		t.Fatalf("overlapping discount was accepted: %v", err)
	}
	rules, count, err := admin.List(contract.ListFilter{Type: "margin", Page: 1, PageSize: 10})
	must(err)
	if count != 2 || len(rules) != 2 {
		t.Fatalf("missing legacy or rate rule: %+v", rules)
	}
	rule.Type = constants.PromotionTypeMarginFixed
	rule.Value = amt("900")
	if _, err = admin.Update(sale.ID, promoapp.UpdatePromotionInput(rule)); !errors.Is(err, contract.ErrMarginUnsafe) {
		t.Fatalf("loss accepted: %v", err)
	}
	check(order, "190.00", "270.00")
	rule.Value = amt("500")
	_, err = admin.Update(sale.ID, promoapp.UpdatePromotionInput(rule))
	must(err)
	active, err := repo.GetActiveByProduct(f.product.ID, time.Now())
	must(err)
	if active == nil || active.Type != constants.PromotionTypeMarginFixed || len(active.MerchantFees) != 1 {
		t.Fatalf("saved fixed rule: %+v", active)
	}
	order.Items[0].ExpectedUnitPrice = "190.00"
	if _, err = f.svc.buildOrderResult(order); !errors.Is(err, contract.ErrPriceChanged) {
		t.Fatalf("changed promotion: %v", err)
	}
	order.Items[0].ExpectedUnitPrice = ""
	personal("")
	check(order, "277.77", "666.69")
	personal("280")
	check(order, "180.00", "300.00")
	check(guest, "500.00", "1500.00")
	order.CouponCode = "STACK10"
	if _, err := f.svc.buildOrderResult(order); !errors.Is(err, contract.ErrMarginCoupon) {
		t.Fatalf("coupon: %v", err)
	}
	order.CouponCode = ""
	order.Items[0].ExpectedUnitPrice = "180.00"
	must(db.Model(&f.sku).Update("cost_price_amount", 279).Error)
	if _, err := f.svc.buildOrderResult(order); !errors.Is(err, contract.ErrMarginUnsafe) {
		t.Fatalf("cost increase: %v", err)
	}
	must(db.Model(&f.sku).Update("cost_price_amount", 100).Error)
	off := false
	rule.IsActive = &off
	_, err = admin.Update(sale.ID, promoapp.UpdatePromotionInput(rule))
	must(err)
	if _, err := f.svc.buildOrderResult(order); !errors.Is(err, contract.ErrPriceChanged) {
		t.Fatalf("stale checkout: %v", err)
	}
	order.Items[0].ExpectedUnitPrice = ""
	check(order, "280.00", "0.00")
	personal("")
	order.Items[0].Quantity = 1
	result, err := f.svc.buildOrderResult(order)
	must(err)
	if result.TotalAmount.StringFixed(2) != "500.00" {
		t.Fatal("regular member price not restored")
	}
}

type unavailableUserPriceService struct{}

func (unavailableUserPriceService) ResolveMemberPriceChecked(_, _, _ uint, base decimal.Decimal) (decimal.Decimal, error) {
	return base, nil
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

func amtReward(x string) money.Amount { return money.FromDecimal(decimal.RequireFromString(x)) }
func TestRewardRoom(t *testing.T) {
	p := childOrderPlan{Product: &productdomain.Product{}, SKU: &productdomain.ProductSKU{IsActive: true, CostPriceAmount: amtReward("95")}, TotalAmount: decimal.NewFromInt(100)}
	p.Item.UnitPrice = amtReward("100")
	p.Item.Quantity = 1
	list := []d.Coupon{{Value: amtReward("5"), MinAmount: amtReward("100")}, {Value: amtReward("3"), MinAmount: amtReward("100")}}
	if cp := applyReward([]childOrderPlan{p}, list, nil); cp == nil || cp.Value.StringFixed(2) != "3.00" {
		t.Fatal(cp)
	}
	if cp := applyReward([]childOrderPlan{p}, list, []promotion.MerchantFee{{Fixed: decimal.NewFromInt(2)}}); cp != nil {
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
	f.svc.SetRewardPolicy(func() bool { return true }, func() ([]promotion.MerchantFee, error) { return nil, nil })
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
