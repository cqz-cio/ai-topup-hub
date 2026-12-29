package application_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
	cardapp "github.com/dujiao-next/internal/modules/cardsecret/application"
	cardcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	cardstore "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/gormstore"
	management "github.com/dujiao-next/internal/modules/cardsecret/infrastructure/managementclient"
	mapping "github.com/dujiao-next/internal/modules/catalog/mapping/domain"
	fulfill "github.com/dujiao-next/internal/modules/fulfillment/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	paydomain "github.com/dujiao-next/internal/modules/payment/domain"
	purchase "github.com/dujiao-next/internal/modules/procurement/application"
	proc "github.com/dujiao-next/internal/modules/procurement/contract"
	procdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	procstore "github.com/dujiao-next/internal/modules/procurement/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/procurement/infrastructure/orderreader"
	issuer "github.com/dujiao-next/internal/modules/procurement/infrastructure/redemptionclient"
)

const purchasedSource = "SIMULATED-REPLENISH-1234"

type stockSupplier struct {
	proc.UpstreamConnection
	checks       []int
	balanceReads int
	buys         []proc.CreateOrderRequest
}

func (s *stockSupplier) EnsureUpstreamStockForOrder(_ uint, n int) error {
	s.checks = append(s.checks, n)
	return nil
}
func (s *stockSupplier) FindConnectionID(uint) (uint, bool, error)  { return 1, true, nil }
func (s *stockSupplier) FindUpstreamSKUID(uint) (uint, bool, error) { return 5, true, nil }
func (s *stockSupplier) Open(uint) (proc.UpstreamConnection, error) { return s, nil }
func (s *stockSupplier) CallbackURL() string                        { return "" }
func (s *stockSupplier) ReadBalance(context.Context) (string, string, error) {
	s.balanceReads++
	return "10.00", "CNY", nil
}
func (s *stockSupplier) CreateOrder(_ context.Context, r proc.CreateOrderRequest) (*proc.CreateOrderResult, error) {
	s.buys = append(s.buys, r)
	return &proc.CreateOrderResult{OK: true, OrderID: 5, OrderNo: "fixture-5", Status: "delivered", Amount: "10.00", Currency: "CNY", Fulfillment: &proc.Fulfillment{Type: "auto", Payload: purchasedSource}}, nil
}

type simulateLostResponse struct {
	cardcontract.StockIssuer
	first    bool
	original string
}

func (s *simulateLostResponse) DeliverStock(ctx context.Context, order uint, no string, product, sku uint, ids []string) (string, error) {
	payload, err := s.StockIssuer.DeliverStock(ctx, order, no, product, sku, ids)
	if err == nil && s.first {
		s.first = false
		s.original = payload
		return "", errors.New("simulated lost delivery response")
	}
	return payload, err
}

func TestMappedStockCheckoutToDelivery(t *testing.T) {
	node := os.Getenv("PAIPLUS_TEST_NODE")
	if node == "" {
		t.Skip("set PAIPLUS_TEST_NODE to run the Go and Node stock integration")
	}
	sources := []string{"SIMULATED-PREPAID-1234", "SIMULATED-PREPAID-5678", purchasedSource}
	encoded, _ := json.Marshal(sources)
	dir := t.TempDir()
	script, err := filepath.Abs("../../../../../redemption-center/tests/shop-fixture.mjs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, script)
	cmd.Env = append(os.Environ(), "PAIPLUS_FIXTURE_WUDI_STOCK=1", "PAIPLUS_FIXTURE_DB="+filepath.Join(dir, "issuer.db"), "PAIPLUS_FIXTURE_STATS="+filepath.Join(dir, "stats.json"), "PAIPLUS_FIXTURE_ORIGIN=https://demo.invalid", "PAIPLUS_FIXTURE_SOURCES="+string(encoded))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		t.Fatal("issuer fixture did not start")
	}
	origin := scanner.Text()
	f := newCouponLimitRaceFixture(t, "mapped-stock", 5, 5)
	for _, model := range []any{&carddomain.Batch{}, &carddomain.Secret{}, &mapping.Mapping{}, &mapping.SKUMapping{}, &paydomain.Payment{}, &procdomain.Order{}} {
		if err := f.db.AutoMigrate(model); err != nil {
			t.Fatal(err)
		}
	}
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	require(f.db.Model(&f.product).Update("fulfillment_type", "upstream").Error)
	require(f.db.Model(&f.sku).Updates(map[string]any{"sku_code": "QZWEB-5", "cost_price_amount": "10.00"}).Error)
	require(f.db.Exec("UPDATE product_skus SET spec_values_json = ? WHERE id = ?", `{"套餐":"月付"}`, f.sku.ID).Error)
	mp := mapping.Mapping{ConnectionID: 1, LocalProductID: f.product.ID, UpstreamProductID: 5, UpstreamFulfillmentType: "auto", IsActive: true}
	require(f.db.Create(&mp).Error)
	sm := mapping.SKUMapping{ProductMappingID: mp.ID, LocalSKUID: f.sku.ID, UpstreamSKUID: 5}
	require(f.db.Create(&sm).Error)
	stock := cardstore.New(f.db)
	admin, err := management.New(origin, "fixture-management-token-not-a-production-secret")
	require(err)
	client, err := issuer.New(origin, "fixture-integration-token-not-a-production-secret", []uint{f.product.ID}, 1, 1, time.Now().Add(-time.Hour))
	require(err)
	cards := cardapp.NewService(cardapp.ServiceOptions{})
	cards.ConfigureMappedStock(stock, admin, client)
	targets, err := cards.MappedStockTargets(ctx, 7)
	require(err)
	if len(targets) != 1 || targets[0].ProductID != f.product.ID || targets[0].SKUID != f.sku.ID {
		t.Fatal("on-sale target missing")
	}
	if targets[0].ProductName != f.product.TitleJSON["zh-CN"] || targets[0].SpecValues["套餐"] != "月付" {
		t.Fatal("stock picker lost product or SKU labels")
	}
	selected := cardapp.MappedStockRequest{Provider: "wudi", SKUCode: targets[0].SKUCode, ProductID: f.product.ID, SKUID: f.sku.ID}
	for i, source := range sources[:2] {
		check := selected
		if i == 0 {
			check = cardapp.MappedStockRequest{Provider: "wudi"}
		}
		check.Source = source
		preview, err := cards.MappedStock(ctx, false, check, 7)
		require(err)
		if preview.State != "ready" || preview.Target == nil || preview.Target.SKUID != f.sku.ID {
			t.Fatalf("unexpected preview state %q", preview.State)
		}
		req := cardapp.MappedStockRequest{Ticket: preview.Ticket, SKUCode: "QZWEB-5", ProductID: f.product.ID, SKUID: f.sku.ID, RequestID: "mock-inventory-batch-001", Confirmed: true}
		if i == 1 {
			require(f.db.Model(&f.product).Update("is_active", false).Error)
			removed, err := cards.MappedStockTargets(ctx, 7)
			require(err)
			if len(removed) != 0 {
				t.Fatal("delisted product was offered")
			}
			if _, err = cards.MappedStock(ctx, true, req, 7); err == nil {
				t.Fatal("imported to delisted product")
			}
			require(f.db.Model(&f.product).Update("is_active", true).Error)
		}
		res, err := cards.MappedStock(ctx, true, req, 7)
		require(err)
		if res.State != "imported" {
			t.Fatal(res.State)
		}
		var stored carddomain.Secret
		require(f.db.Where("product_id = ?", f.product.ID).Last(&stored).Error)
		if stored.SourceSite != "wudi.cdk.bar" || stored.Status != carddomain.StatusAvailable {
			t.Fatal("missing inventory redemption domain", stored.SourceSite)
		}
		res, err = cards.MappedStock(ctx, true, req, 7)
		require(err)
		if res.State != "duplicate" {
			t.Fatal(res.State)
		}
	}
	supplier := &stockSupplier{}
	orders := f.service(f.couponRepo, f.usageRepo)
	orders.SetMappedStock(stock)
	orders.SetProductMappingService(supplier)
	store := orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes")
	procRepo := procstore.New(f.db)
	procure := purchase.NewService(purchase.Options{Repository: procRepo, Orders: orderreader.New(store), ProductMappings: supplier, SKUMappings: supplier, Connections: supplier, DeliveryRewriter: client, OrderLifecycle: procRepo.NewLifecycle(nil, nil, config.EmailConfig{})})
	input := f.input(f.users[0].ID)
	input.Items[0].Quantity = 2
	first, err := orders.CreateOrder(input)
	require(err)
	if len(first.Children) != 1 || !first.Children[0].Items[0].MappedStock {
		t.Fatal("fully stocked checkout selected supplier")
	}
	require(procure.CheckPaymentBalance(ctx, first.ID))
	if supplier.balanceReads != 0 || len(supplier.checks) != 0 {
		t.Fatal("fully stocked checkout contacted supplier")
	}
	_, err = orders.CancelOrder(first.ID, f.users[0].ID)
	require(err)
	n, err := stock.CountMappedAvailable(f.product.ID, f.sku.ID)
	require(err)
	if n != 2 {
		t.Fatal("cancel failed to release stock", n)
	}
	// The default SKU and its explicit ID refer to the same two inventory cards.
	extra := input.Items[0]
	extra.SKUID = 0
	extra.Quantity = 1
	aliasInput := input
	aliasInput.Items = append(slices.Clone(input.Items), extra)
	_, err = orders.PreviewOrder(aliasInput)
	require(err)
	if len(supplier.checks) != 1 || supplier.checks[0] != 1 {
		t.Fatal("default SKU double-counted mapped stock")
	}
	supplier.checks = nil
	input.Items[0].Quantity = 3
	order, err := orders.CreateOrder(input)
	require(err)
	if len(order.Children) != 2 || order.TotalAmount.StringFixed(2) != "290.00" {
		t.Fatalf("wrong mixed checkout %d / %v", len(order.Children), order.TotalAmount)
	}
	var local, remote uint
	for _, child := range order.Children {
		if child.Items[0].MappedStock {
			local = child.ID
			if child.Items[0].Quantity != 2 {
				t.Fatal("stock quantity")
			}
		} else {
			remote = child.ID
			if child.Items[0].Quantity != 1 {
				t.Fatal("supplier quantity")
			}
		}
	}
	if local == 0 || remote == 0 || len(supplier.checks) != 1 || supplier.checks[0] != 1 {
		t.Fatal("wrong stock allocation")
	}
	require(procure.CheckPaymentBalance(ctx, order.ID))
	if supplier.balanceReads != 1 {
		t.Fatal("expected one balance read")
	}
	require(f.db.Model(&orderdomain.Order{}).Where("id IN ?", []uint{order.ID, local, remote}).Updates(map[string]any{"status": "paid", "paid_at": time.Now()}).Error)
	require(procure.CreateForOrder(order.ID))
	pr, err := procRepo.GetByLocalOrderID(remote)
	require(err)
	if pr == nil {
		t.Fatal("missing procurement")
	}
	require(procure.SubmitToUpstream(pr.ID))
	require(procure.SubmitToUpstream(pr.ID))
	if len(supplier.buys) != 1 || supplier.buys[0].Quantity != 1 || supplier.buys[0].MaxAmount != "10.00" {
		t.Fatal("wrong supplier purchase")
	}
	failOnce := &simulateLostResponse{StockIssuer: client, first: true}
	fulfillment := fulfill.New(fulfill.Options{OrderStore: store})
	fulfillment.SetMappedStock(stock, failOnce)
	if _, err = fulfillment.CreateAuto(local); err == nil {
		t.Fatal("expected simulated failure")
	}
	released, err := stock.ReleaseByOrder(local)
	require(err)
	if released != 0 {
		t.Fatal("claimed stock could be resold")
	}
	delivered, err := fulfillment.CreateAuto(local)
	require(err)
	if delivered.Payload != failOnce.original || strings.Count(delivered.Payload, "PAIPLUS-") != 2 || strings.Contains(delivered.Payload, "SIMULATED-") {
		t.Fatal("retry did not return only the original store codes")
	}
	var count int64
	require(f.db.Model(&carddomain.Secret{}).Where("order_id=? AND status='used'", local).Count(&count).Error)
	if count != 2 {
		t.Fatal(count)
	}
	require(f.db.Model(&procdomain.Order{}).Count(&count).Error)
	if count != 1 {
		t.Fatal("unexpected extra procurement")
	}
}
