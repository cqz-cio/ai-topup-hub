package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/dujiao-next/internal/constants"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	fulfillmentstore "github.com/dujiao-next/internal/modules/fulfillment/infrastructure/gormstore"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	orderpresenter "github.com/dujiao-next/internal/modules/order/transport/presenter"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gormstore"
	callback "github.com/dujiao-next/internal/modules/payment/transport/http/callback"
	paymentpresenter "github.com/dujiao-next/internal/modules/payment/transport/presenter"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

const xrpayNotifyPath = "/api/v1/payments/callback"

type xrpayDeliveryQueue struct {
	paymentcontract.Queue
	orders []uint
}

func (q *xrpayDeliveryQueue) Enabled() bool                         { return true }
func (q *xrpayDeliveryQueue) EnqueueStatusEmail(uint, string) error { return nil }
func (q *xrpayDeliveryQueue) EnqueueOrderAutoFulfill(id uint) error {
	q.orders = append(q.orders, id)
	return nil
}

// All requests terminate here. There is no passthrough to the real provider.
type xrpayOfflineGateway struct {
	host        string
	channelID   string
	created     int
	queried     atomic.Int32
	amount      string
	reply       map[string]any
	quote       string
	unavailable bool
}

func (g *xrpayOfflineGateway) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.Host != g.host {
		return nil, fmt.Errorf("unexpected origin")
	}
	w := httptest.NewRecorder()
	switch r.Method + " " + r.URL.Path {
	case "POST /xpay/epay/mapi.php":
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		p := r.PostForm
		if p.Get("money") != g.amount || p.Get("sign") != xrpayTestSign(p) || p.Get("pid") != "1001" ||
			p.Get("type") != "alipay" || p.Get("channel_id") != g.channelID || p.Get("out_trade_no") == "" ||
			p.Get("notify_url") != "https://shop.example.invalid"+xrpayNotifyPath {
			return nil, fmt.Errorf("unexpected order form")
		}
		g.created++
		fmt.Fprintf(w, `{"code":1,"trade_no":"XR-%s","qrcode":"https://example.invalid/test","money":%q}`, p.Get("out_trade_no"), g.quote)
	case "GET /xpay/epay/api.php":
		p := r.URL.Query()
		if p.Get("key") != xrpayTestKey || p.Get("act") != "order" || p.Get("pid") != "1001" || p.Get("out_trade_no") == "" {
			return nil, fmt.Errorf("unexpected query")
		}
		g.queried.Add(1)
		if g.unavailable {
			w.WriteHeader(http.StatusServiceUnavailable)
			break
		}
		no := p.Get("out_trade_no")
		response := map[string]any{"code": 1, "status": 1, "type": "alipay", "pid": 1001, "money": g.amount,
			"out_trade_no": no, "trade_no": "XR-" + no, "api_trade_no": "ALIPAY-" + no, "buyer": "private-buyer"}
		for k, v := range g.reply {
			response[k] = v
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unexpected offline request")
	}
	return w.Result(), nil
}

type xrpayFixture struct {
	t       *testing.T
	svc     *PaymentService
	db      *gorm.DB
	channel *paymentdomain.PaymentChannel
	q       *xrpayDeliveryQueue
	g       *xrpayOfflineGateway
	router  http.Handler
}

func newXRPayFixture(t *testing.T, mode string) *xrpayFixture {
	t.Helper()
	svc, db := setupPaymentServiceWalletTest(t)
	if err := db.AutoMigrate(&cardsecretdomain.Secret{}, &cardsecretdomain.Batch{}, &paymentdomain.XRPayAmountHold{}); err != nil {
		t.Fatal(err)
	}
	channel := &paymentdomain.PaymentChannel{
		Name: "XRPay offline", ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay,
		InteractionMode: mode, IsActive: true,
		ConfigJSON: jsonmap.JSON{"gateway_url": "https://xrpay.xymzf.cn/xpay/epay/", "epay_version": "v1",
			"merchant_id": "1001", "merchant_key": xrpayTestKey, "notify_url": "https://shop.example.invalid" + xrpayNotifyPath,
			"return_url": "https://shop.example.invalid/pay", "xrpay_channel_id": "4297"},
	}
	g := &xrpayOfflineGateway{host: "xrpay.xymzf.cn", channelID: "4297", quote: "128.88", amount: "128.88"}
	if mode == constants.PaymentInteractionQR {
		g.host, g.channelID = "xrapi1.xymzf.cn", ""
		channel.ConfigJSON["gateway_url"] = "https://" + g.host + "/xpay/epay"
		delete(channel.ConfigJSON, "xrpay_channel_id")
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	http.DefaultTransport = g
	t.Cleanup(func() { http.DefaultTransport = old })
	q := &xrpayDeliveryQueue{}
	svc.queue = q
	router := gin.New()
	callback.RegisterRoutes(router.Group("/api/v1"), callback.NewHandler(xrpayTestService{svc}, svc.paymentRepo, gormstore.NewChannelStore(db), nil))
	return &xrpayFixture{t, svc, db, channel, q, g, router}
}

func (f *xrpayFixture) order(no string) CreatePaymentInput {
	f.t.Helper()
	amount := money.FromDecimal(decimal.RequireFromString(f.g.amount))
	o := &orderdomain.Order{OrderNo: no, Status: constants.OrderStatusPendingPayment, Currency: "CNY", TotalAmount: amount, OriginalAmount: amount}
	if err := f.db.Create(o).Error; err != nil {
		f.t.Fatal(err)
	}
	item := &orderdomain.OrderItem{OrderID: o.ID, ProductID: 100, SKUID: 1001, TitleJSON: jsonmap.JSON{"zh-CN": "虚构商品"},
		UnitPrice: amount, TotalPrice: amount, Quantity: 1, FulfillmentType: constants.FulfillmentTypeAuto}
	if err := f.db.Create(item).Error; err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.Create(&cardsecretdomain.Secret{ProductID: 100, SKUID: 1001, Secret: "TEST-ONLY-" + no, Status: cardsecretdomain.StatusAvailable}).Error; err != nil {
		f.t.Fatal(err)
	}
	return CreatePaymentInput{OrderID: o.ID, ChannelID: f.channel.ID, Context: f.t.Context(), ClientIP: "127.0.0.1"}
}

func (f *xrpayFixture) checkout(no string) *paymentdomain.Payment {
	f.t.Helper()
	return f.checkoutInput(no, f.order(no))
}

func (f *xrpayFixture) checkoutInput(no string, in CreatePaymentInput) *paymentdomain.Payment {
	f.t.Helper()
	result, err := f.svc.CreatePayment(in)
	if err != nil {
		f.t.Fatal(err)
	}
	p := result.Payment
	if p.GatewayOrderNo == "" || p.Status != constants.PaymentStatusPending || p.ProviderPayload["xrpay_alipay"] != true {
		f.t.Fatal("no pending XRPay checkout")
	}
	if !paymentpresenter.NewCreatePaymentResp(&paymentpresenter.CreatePaymentResultView{Payment: p}).VerifyOnRefresh ||
		!paymentpresenter.NewLatestPaymentResp(p, no).VerifyOnRefresh {
		f.t.Fatal("checkout or resumed payment cannot recover missed notifications")
	}
	if p.InteractionMode == constants.PaymentInteractionRedirect {
		u, err := url.Parse(p.PayURL)
		if err != nil || u.Path != "/xpay/epay/submit.php" || u.Query().Get("channel_id") != "4297" || u.Query().Get("sign") != xrpayTestSign(u.Query()) {
			f.t.Fatal("incorrect signed redirect")
		}
	} else if p.QRCode == "" || p.ProviderRef != "XR-"+p.GatewayOrderNo {
		f.t.Fatal("missing QR checkout")
	}
	again, err := f.svc.CreatePayment(in)
	if err != nil || again.Payment.ID != p.ID {
		f.t.Fatalf("pending payment not reused: %v", err)
	}
	return p
}
func (f *xrpayFixture) notify(p *paymentdomain.Payment, method, key, value, want string) {
	f.t.Helper()
	form := url.Values{"pid": {"1001"}, "type": {"alipay"}, "out_trade_no": {p.GatewayOrderNo}, "trade_no": {"XR-" + p.GatewayOrderNo},
		"money": {f.g.amount}, "trade_status": {"TRADE_SUCCESS"}, "sign_type": {"MD5"}}
	if key != "" {
		form.Set(key, value)
	}
	if key != "sign" {
		form.Set("sign", xrpayTestSign(form))
	}
	if key == "duplicate" {
		form.Add("money", "0.01")
	}
	path, body := xrpayNotifyPath, form.Encode()
	if method == "GET" {
		path += "?" + body
		body = ""
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != want {
		f.t.Fatalf("%s %q = %q -> HTTP %d %q want %q", method, key, value, rec.Code, rec.Body.String(), want)
	}
}
func (f *xrpayFixture) check(p *paymentdomain.Payment, status string, queueSize int) {
	f.t.Helper()
	o, err := f.svc.orderRepo.GetByID(p.OrderID)
	if err != nil || o == nil {
		f.t.Fatalf("order lookup failed: %v", err)
	}
	view := orderpresenter.NewOrderDelivery(o)
	if status == constants.OrderStatusCompleted {
		if view == nil || view.OrderNo != o.OrderNo || !strings.Contains(view.Fulfillment.Payload, "TEST-ONLY-") {
			f.t.Fatal("customer cannot retrieve delivered secret")
		}
	} else if view != nil {
		f.t.Fatal("customer can see an undelivered secret")
	}
	if o.Status != status || (o.PaidAt != nil) != (status != constants.OrderStatusPendingPayment) || len(f.q.orders) != queueSize {
		f.t.Fatalf("order %d got %s queue %v, want %s and %d tasks", o.ID, o.Status, f.q.orders, status, queueSize)
	}
}

func TestXRPayPaymentToDelivery(t *testing.T) {
	for _, mode := range []string{constants.PaymentInteractionQR, constants.PaymentInteractionRedirect} {
		t.Run(mode, func(t *testing.T) {
			f := newXRPayFixture(t, mode)
			a := f.checkout("ORDER-A")
			waiting := f.order("ORDER-B")
			if _, err := f.svc.CreatePayment(waiting); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
				t.Fatalf("same amount was not held: %v", err)
			}
			if _, err := f.svc.HandleCallback(PaymentCallbackInput{
				PaymentID: a.ID, OrderNo: a.GatewayOrderNo, ChannelID: a.ChannelID, ProviderRef: "XR-" + a.GatewayOrderNo,
				Status: constants.PaymentStatusSuccess, Currency: "CNY", Amount: a.Amount, Payload: jsonmap.JSON{"xrpay_verified": true},
			}); err == nil {
				t.Fatal("unverified success was accepted")
			}
			if mode == constants.PaymentInteractionQR && f.g.created != 1 {
				t.Fatal("busy order reached the gateway")
			}
			for _, bad := range [][2]string{{"sign", "invalid"}, {"pid", "7777"}, {"type", "wxpay"}, {"money", "128.87"}, {"money", "128.89"},
				{"money", "128.881"}, {"money", "0"}, {"money", "1.2888e2"}, {"trade_status", "TRADE_FINISHED"}, {"trade_status", "WAIT_BUYER_PAY"},
				{"out_trade_no", "OTHER"}, {"duplicate", "yes"}} {
				f.notify(a, "POST", bad[0], bad[1], "fail")
			}
			if f.g.queried.Load() != 0 {
				t.Fatal("invalid callback reached query API")
			}
			f.notify(a, "POST", "trade_no", "XR-OTHER", "fail")
			f.check(a, constants.OrderStatusPendingPayment, 0)
			f.g.unavailable = true
			f.notify(a, "POST", "", "", "fail")
			f.g.unavailable = false
			for k, v := range map[string]any{"status": 0, "code": -1, "pid": 1002, "money": "128.87", "type": "wxpay", "trade_no": "WRONG", "out_trade_no": "OTHER", "api_trade_no": ""} {
				f.g.reply = map[string]any{k: v}
				f.notify(a, "GET", "", "", "fail")
				f.check(a, constants.OrderStatusPendingPayment, 0)
			}
			f.g.reply = nil
			f.notify(a, "GET", "", "", "success")
			f.check(a, constants.OrderStatusPaid, 1)
			b := f.checkoutInput("ORDER-B", waiting)
			if a.GatewayOrderNo == b.GatewayOrderNo || (mode == constants.PaymentInteractionQR && f.g.created != 2) {
				t.Fatal("confirmed A must free the amount for a distinct B transaction")
			}
			f.check(b, constants.OrderStatusPendingPayment, 1)
			if f.q.orders[0] != a.OrderID {
				t.Fatal("wrong order queued")
			}
			worker := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(f.db)})
			delivery, err := worker.CreateAuto(f.q.orders[0])
			if err != nil || delivery == nil || !strings.Contains(delivery.Payload, "TEST-ONLY-") || delivery.Status != constants.FulfillmentStatusDelivered {
				t.Fatalf("auto delivery failed: %v", err)
			}
			f.notify(a, "POST", "", "", "success")
			f.notify(a, "POST", "trade_no", "different", "fail")
			f.check(a, constants.OrderStatusCompleted, 1)
			f.g.reply = map[string]any{"api_trade_no": "ALIPAY-" + a.GatewayOrderNo}
			f.notify(b, "GET", "", "", "fail")
			f.check(b, constants.OrderStatusPendingPayment, 1)
			var used, deliveries int64
			if err := f.db.Model(&cardsecretdomain.Secret{}).Where("status = ?", cardsecretdomain.StatusUsed).Count(&used).Error; err != nil {
				t.Fatal(err)
			}
			if err := f.db.Model(&fulfillmentdomain.Fulfillment{}).Count(&deliveries).Error; err != nil {
				t.Fatal(err)
			}
			if used != 1 || deliveries != 1 {
				t.Fatalf("used %d secrets and created %d deliveries", used, deliveries)
			}
			saved, err := f.svc.paymentRepo.GetByID(a.ID)
			if err != nil || saved.XRPayReceiptHash == nil || saved.ProviderPayload["xrpay_verified"] != true || saved.ProviderPayload["buyer"] != nil {
				t.Fatal("receipt missing or buyer data persisted")
			}
			f.g.reply = map[string]any{"status": "0"}
			in := CapturePaymentInput{PaymentID: b.ID, Context: t.Context()}
			if _, err := f.svc.CapturePayment(in); err != nil {
				t.Fatal(err)
			}
			f.check(b, constants.OrderStatusPendingPayment, 1)
			f.g.reply = nil
			if _, err := f.svc.CapturePayment(in); err != nil {
				t.Fatal(err)
			}
			f.notify(b, "POST", "", "", "success")
			f.check(b, constants.OrderStatusPaid, 2)
			if f.q.orders[1] != b.OrderID {
				t.Fatal("missed notification recovery queued the wrong order")
			}
			second, err := worker.CreateAuto(f.q.orders[1])
			if err != nil || second == nil || delivery.Payload == second.Payload {
				t.Fatalf("recovered order delivery failed: %v", err)
			}
			f.check(b, constants.OrderStatusCompleted, 2)
			f.check(a, constants.OrderStatusCompleted, 2)
		})
	}
}

func TestXRPayCentSplitOrderConcurrentRecovery(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.g.amount, f.g.quote = "0.01", "0.01"
	in := f.order("CENT")
	db, err := f.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// Match the shop's serialized SQLite write transactions.
	db.SetMaxOpenConns(1)
	cent := money.FromDecimal(decimal.New(1, -2))
	child := &orderdomain.Order{ParentID: &in.OrderID, OrderNo: "CENT-CHILD", Status: constants.OrderStatusPendingPayment,
		Currency: "CNY", TotalAmount: cent, OriginalAmount: cent}
	if err := f.db.Create(child).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&orderdomain.OrderItem{}).Where("order_id = ?", in.OrderID).Update("order_id", child.ID).Error; err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.CreatePayment(in)
	if err != nil {
		t.Fatal(err)
	}
	p := res.Payment
	const n = 6
	done := make(chan error, n)
	for range n {
		go func() {
			_, err := f.svc.CapturePayment(CapturePaymentInput{PaymentID: p.ID, Context: t.Context()})
			done <- err
		}()
	}
	for range n {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent capture blocked")
		}
	}
	f.notify(p, "POST", "", "", "success")
	if len(f.q.orders) != 1 || f.q.orders[0] != child.ID {
		t.Fatalf("wrong split delivery queue: %v", f.q.orders)
	}
	worker := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(f.db), OrderQueue: f.q})
	if _, err := worker.CreateAuto(child.ID); err != nil {
		t.Fatal(err)
	}
	parent, err := f.svc.orderRepo.GetByID(in.OrderID)
	if err != nil || parent == nil || parent.Status != constants.OrderStatusCompleted || len(parent.Children) != 1 {
		t.Fatalf("parent status after delivery: %v", err)
	}
	delivery := orderpresenter.NewOrderDelivery(&parent.Children[0])
	if delivery == nil || delivery.Fulfillment.Payload != "TEST-ONLY-CENT" {
		t.Fatal("customer cannot retrieve the child delivery")
	}
}

func TestXRPayCurrentOrderAmountChanged(t *testing.T) {
	for _, amount := range []string{"128.87", "128.89"} {
		t.Run(amount, func(t *testing.T) {
			f := newXRPayFixture(t, constants.PaymentInteractionQR)
			p := f.checkout("CHANGED")
			if err := f.db.Model(&orderdomain.Order{}).Where("id = ?", p.OrderID).Update("total_amount", amount).Error; err != nil {
				t.Fatal(err)
			}
			f.notify(p, "POST", "", "", "fail")
			f.check(p, constants.OrderStatusPendingPayment, 0)
		})
	}
}

func TestXRPayExpiredOrderAndInvalidQuote(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.g.quote = "128.89"
	if _, err := f.svc.CreatePayment(f.order("BAD-QUOTE")); err == nil {
		t.Fatal("changed checkout amount accepted")
	}
	if _, err := f.svc.CreatePayment(f.order("AFTER-BAD-QUOTE")); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatalf("ambiguous provider failure not quarantined: %v", err)
	}
	f = newXRPayFixture(t, constants.PaymentInteractionQR)
	p := f.checkout("LATE")
	if err := f.db.Model(&orderdomain.Order{}).Where("id = ?", p.OrderID).Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	f.notify(p, "POST", "", "", "success")
	f.check(p, constants.OrderStatusPendingPayment, 0)
	saved, err := f.svc.paymentRepo.GetByID(p.ID)
	if err != nil || saved.ExceptionCode != constants.PaymentExceptionClosedOrderSucceeded {
		t.Fatal("late payment not flagged for review")
	}
}
