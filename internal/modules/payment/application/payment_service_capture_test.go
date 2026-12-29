package application

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	fulfillmentstore "github.com/dujiao-next/internal/modules/fulfillment/infrastructure/gormstore"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/provider"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gormstore"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/testkit/paymenthttp"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// recordingCapturer 捕获传入 ValidateConfig 的第二参数,用于回归测试。
type recordingCapturer struct {
	receivedMode string
}

func (r *recordingCapturer) Type() string { return "test_capturer" }

func (r *recordingCapturer) ValidateConfig(_ jsonmap.JSON, mode string) error {
	r.receivedMode = mode
	return errors.New("stop-test")
}

func (r *recordingCapturer) CreatePayment(_ context.Context, _ jsonmap.JSON, _ paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	return nil, errors.New("not-implemented")
}

func (r *recordingCapturer) QueryPayment(_ context.Context, _ jsonmap.JSON, _ string) (*paymentcontract.GatewayQueryResult, error) {
	return nil, errors.New("not-implemented")
}

// 防止重新引入 stripe/wechat capture 全部失败的回归:
// captureViaRegistry 必须把 channel.InteractionMode(而非 channel.ChannelType)
// 传给 Capturer.ValidateConfig,否则 stripe/wechat adapter 会判定 mode 非法。
func TestCaptureViaRegistry_PassesInteractionModeNotChannelType(t *testing.T) {
	cap := &recordingCapturer{}
	reg := provider.NewRegistry()
	reg.Register("test_provider", "test_channel", cap)

	svc := &PaymentService{paymentProviderRegistry: reg}

	channel := &paymentdomain.PaymentChannel{
		ID:              1,
		ProviderType:    "test_provider",
		ChannelType:     "test_channel",
		InteractionMode: constants.PaymentInteractionQR,
	}
	payment := &paymentdomain.Payment{
		ID:          1,
		ChannelID:   1,
		ProviderRef: "ref-123",
	}

	_, _ = svc.captureViaRegistry(CapturePaymentInput{}, payment, channel)

	if cap.receivedMode != channel.InteractionMode {
		t.Fatalf("ValidateConfig received mode=%q, want %q (channel.InteractionMode)",
			cap.receivedMode, channel.InteractionMode)
	}
	if cap.receivedMode == channel.ChannelType {
		t.Fatalf("regression: ValidateConfig received channel.ChannelType=%q", cap.receivedMode)
	}
}

// Uses only an in-memory database and a local HTTP gateway; no real purchase or payment.
func TestAlipayQuerySettlesThroughExistingPaymentValidation(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, orderNo, amount, status string
		tamper                        bool
		wantErr                       error
		wantStatus                    string
	}{
		{"paid", "DJP-ALIPAY-1", "1160.00", "TRADE_SUCCESS", false, nil, constants.PaymentStatusSuccess},
		{"finished", "DJP-ALIPAY-1", "1160.00", "TRADE_FINISHED", false, nil, constants.PaymentStatusSuccess},
		{"pending", "DJP-ALIPAY-1", "1160.00", "WAIT_BUYER_PAY", false, nil, constants.PaymentStatusPending},
		{"wrong amount", "DJP-ALIPAY-1", "0.01", "TRADE_SUCCESS", false, ErrPaymentAmountMismatch, constants.PaymentStatusPending},
		{"wrong order", "DJP-OTHER", "1160.00", "TRADE_SUCCESS", false, ErrPaymentGatewayResponseInvalid, constants.PaymentStatusPending},
		{"tampered", "DJP-ALIPAY-1", "1160.00", "TRADE_SUCCESS", true, ErrPaymentGatewayResponseInvalid, constants.PaymentStatusPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := setupPaymentServiceWalletTest(t)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if err := r.ParseForm(); err != nil {
					t.Error(err)
					return
				}
				var biz map[string]string
				if json.Unmarshal([]byte(r.Form.Get("biz_content")), &biz) != nil || biz["out_trade_no"] != "DJP-ALIPAY-1" {
					t.Error("query used ProviderRef instead of stored GatewayOrderNo")
				}
				payload, _ := json.Marshal(map[string]string{
					"code": "10000", "out_trade_no": tc.orderNo, "trade_no": "ALIPAY-TRADE-1",
					"total_amount": tc.amount, "trade_status": tc.status, "send_pay_date": "2026-10-12 12:00:00",
				})
				sum := sha256.Sum256(payload)
				signature, signErr := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
				if signErr != nil {
					t.Error(signErr)
					return
				}
				if tc.tamper {
					signature[0] ^= 1
				}
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"alipay_trade_query_response": json.RawMessage(payload), "sign": base64.StdEncoding.EncodeToString(signature),
				})
			}))
			defer server.Close()
			channel := &paymentdomain.PaymentChannel{
				Name: "Alipay test", ProviderType: constants.PaymentProviderOfficial, ChannelType: constants.PaymentChannelTypeAlipay,
				InteractionMode: constants.PaymentInteractionPage,
				ConfigJSON: jsonmap.JSON{
					"app_id": "2026000000000000", "seller_id": "2088000000000000", "gateway_url": server.URL, "sign_type": "RSA2",
					"private_key":       string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})),
					"alipay_public_key": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})),
					"notify_url":        "https://example.com/api/v1/payments/callback", "return_url": "https://example.com/pay",
				},
			}
			if err := db.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
			order := &orderdomain.Order{OrderNo: "SHOP-ALIPAY-1", Status: constants.OrderStatusPendingPayment,
				Currency: "CNY", TotalAmount: money.FromDecimal(decimal.NewFromInt(1160))}
			if err := db.Create(order).Error; err != nil {
				t.Fatal(err)
			}
			payment := &paymentdomain.Payment{
				OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType, ChannelType: channel.ChannelType,
				InteractionMode: channel.InteractionMode, Amount: order.TotalAmount, Currency: "CNY", Status: constants.PaymentStatusPending,
				GatewayOrderNo: "DJP-ALIPAY-1", ProviderRef: "DIFFERENT-PROVIDER-REF",
			}
			if err := db.Create(payment).Error; err != nil {
				t.Fatal(err)
			}
			_, err = svc.CapturePayment(CapturePaymentInput{PaymentID: payment.ID, Context: context.Background()})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("capture error=%v, want %v", err, tc.wantErr)
			}
			if err := db.First(payment, payment.ID).Error; err != nil {
				t.Fatal(err)
			}
			if payment.Status != tc.wantStatus {
				t.Fatalf("payment status=%s, want %s", payment.Status, tc.wantStatus)
			}
			if err := db.First(order, order.ID).Error; err != nil {
				t.Fatal(err)
			}
			if tc.wantStatus != constants.PaymentStatusSuccess {
				if order.Status != constants.OrderStatusPendingPayment || order.PaidAt != nil {
					t.Fatal("unverified payment changed order")
				}
				return
			}
			if order.Status != constants.OrderStatusPaid || payment.ProviderRef != "ALIPAY-TRADE-1" {
				t.Fatal("verified payment did not settle")
			}
			if payment.PaidAt == nil || !payment.PaidAt.Equal(time.Date(2026, 10, 12, 4, 0, 0, 0, time.UTC)) {
				t.Fatal("Alipay payment timezone was lost")
			}
			paidAt := *order.PaidAt
			if _, err := svc.CapturePayment(CapturePaymentInput{PaymentID: payment.ID}); err != nil {
				t.Fatal(err)
			}
			if requests.Load() != 1 {
				t.Fatal("already paid order was queried again")
			}
			if err := db.First(order, order.ID).Error; err != nil || !order.PaidAt.Equal(paidAt) {
				t.Fatal("duplicate settlement changed order")
			}
		})
	}
}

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
	router := paymenthttp.Router(svc, svc.paymentRepo, gormstore.NewChannelStore(db))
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
	if !paymenthttp.VerifyOnRefresh(p, no) {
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
	view := paymenthttp.Delivery(o)
	if status == constants.OrderStatusCompleted {
		if view == nil || view.OrderNo != o.OrderNo || !strings.Contains(view.Payload, "TEST-ONLY-") {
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
	delivery := paymenthttp.Delivery(&parent.Children[0])
	if delivery == nil || delivery.Payload != "TEST-ONLY-CENT" {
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

func TestXRPayClassicVerifiedTrade(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.channel.ConfigJSON["xrpay_trade_dedup"] = true
	if err := f.db.Save(f.channel).Error; err != nil {
		t.Fatal(err)
	}
	a := f.checkout("ORDER-VERIFIED")
	for k, v := range map[string]any{"status": 0, "type": "wxpay", "pid": "1002", "money": "128.89", "trade_no": "WRONG", "out_trade_no": "WRONG"} {
		f.g.reply = map[string]any{"api_trade_no": nil, k: v}
		f.notify(a, "GET", "", "", "fail")
		f.check(a, constants.OrderStatusPendingPayment, 0)
	}
	f.g.reply = map[string]any{"api_trade_no": nil}
	f.notify(a, "GET", "", "", "success")
	f.notify(a, "POST", "", "", "success")
	f.check(a, constants.OrderStatusPaid, 1)
	worker := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(f.db)})
	if _, err := worker.CreateAuto(f.q.orders[0]); err != nil {
		t.Fatal(err)
	}
	f.check(a, constants.OrderStatusCompleted, 1)
}

func TestXRPayClassicGuardReadiness(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.channel.ConfigJSON["xrpay_trade_dedup"] = true
	if err := f.db.Save(f.channel).Error; err != nil {
		t.Fatal(err)
	}
	a := f.checkout("SIM-A")
	in := f.order("SIM-B")
	if _, err := f.svc.CreatePayment(in); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) || f.g.created != 1 {
		t.Fatalf("other payment issued: %v", err)
	}
	f.g.reply = map[string]any{"api_trade_no": nil}
	f.notify(a, "POST", "", "", "success")
	f.check(a, constants.OrderStatusPaid, 1)
	b := f.checkoutInput("SIM-B", in)
	f.notify(a, "GET", "", "", "success")
	f.check(b, constants.OrderStatusPendingPayment, 1)
	f.notify(b, "POST", "", "", "success")
	f.check(b, constants.OrderStatusPaid, 2)
	worker := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(f.db)})
	for _, id := range f.q.orders {
		if _, err := worker.CreateAuto(id); err != nil {
			t.Fatal(err)
		}
	}
	f.check(a, constants.OrderStatusCompleted, 2)
	f.check(b, constants.OrderStatusCompleted, 2)
	t.Log("A confirmed without api_trade_no, B blocked then retried, duplicated A callback ignored, A and B delivered once each")
}

func TestSaleFeeReserveUsesOrderChannelPolicy(t *testing.T) {
	channels := []paymentdomain.PaymentChannel{
		{ID: 1, IsActive: true, ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay, ConfigJSON: jsonmap.JSON{"customer_fee_enabled": false}, FeeRate: money.FromDecimal(decimal.RequireFromString("0.60"))},
		{ID: 2, IsActive: false},
		{ID: 3, IsActive: true, PaymentTypes: []string{"wallet_recharge"}},
		{ID: 4, IsActive: true, ProviderType: constants.PaymentProviderXorpay, ConfigJSON: jsonmap.JSON{"customer_fee_enabled": true}},
	}
	for _, policy := range []bool{false, true} {
		fees := OrderMerchantFees(channels, policy)
		if len(fees) != 1 || fees[0].ChannelID != 1 || fees[0].Rate.StringFixed(2) != "0.60" {
			t.Fatalf("wrong fee reserve for %v: %+v", policy, fees)
		}
	}
}

func TestXRPayCustomerFeePolicy(t *testing.T) {
	ch := &paymentdomain.PaymentChannel{ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay, FeeRate: money.FromDecimal(decimal.RequireFromString("0.60")), ConfigJSON: jsonmap.JSON{}}
	if paymentCustomerFeeEnabled(ch, false) {
		t.Fatal("unexpected default")
	}
	ch.ConfigJSON["customer_fee_enabled"] = true
	for _, pair := range [][2]string{{"0.01", "0.01"}, {"0.83", "0.83"}, {"0.84", "0.85"}, {"2.50", "2.52"}, {"99.99", "100.59"}, {"128.88", "129.65"}, {"1000", "1006.00"}} {
		due, _, _ := calculateChannelPaymentAmounts(decimal.RequireFromString(pair[0]), ch, false)
		if due.StringFixed(2) != pair[1] {
			t.Errorf("%s -> %s", pair[0], due)
		}
	}
	ch.ChannelType = "wxpay"
	if paymentCustomerFeeEnabled(ch, false) {
		t.Fatal("other channel opted in")
	}
	ch.ChannelType = constants.PaymentChannelTypeAlipay
	ch.ConfigJSON["customer_fee_enabled"] = false
	if paymentCustomerFeeEnabled(ch, true) {
		t.Fatal("explicit opt out ignored")
	}
}

func TestXRPayCustomerFeeToDelivery(t *testing.T) {
	for _, c := range []struct{ name, price, wallet, net, fee, gross string }{
		{"Guest", "1000.00", "0.00", "1000.00", "6.00", "1006.00"},
		{"MemberPrice", "888.88", "0.00", "888.88", "5.33", "894.21"},
		{"PartialWallet", "1000.00", "200.00", "800.00", "4.80", "804.80"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newXRPayFixture(t, constants.PaymentInteractionQR)
			f.svc.xrpayReviewKey = []byte("fixture-secret")
			f.channel.FeeRate = money.FromDecimal(decimal.RequireFromString("0.60"))
			f.channel.ConfigJSON["xrpay_trade_dedup"] = true
			f.channel.ConfigJSON["customer_fee_enabled"] = true
			if err := f.db.Save(f.channel).Error; err != nil {
				t.Fatal(err)
			}
			channels, e := f.svc.GetAvailableChannels(AvailablePaymentChannelFilter{PaymentType: constants.PaymentTypeOrder})
			if e != nil || len(channels) != 1 || channels[0]["fee_policy"] != constants.PaymentFeePolicyCustomerSurcharge || channels[0]["fee_rate"] == nil || channels[0]["config_json"] != nil {
				t.Fatal("fee not available for checkout", e)
			}
			f.g.amount = c.price
			in := f.order("FEE-" + c.name)
			in.Storefront = true
			if c.name != "Guest" {
				user := &userdomain.User{Email: "member@example.invalid", PasswordHash: "fixture", Status: constants.UserStatusActive}
				if err := f.db.Create(user).Error; err != nil {
					t.Fatal(err)
				}
				if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("user_id", user.ID).Error; err != nil {
					t.Fatal(err)
				}
				if c.wallet != "0.00" {
					in.UseBalance = true
					if err := f.db.Create(&walletdomain.Account{UserID: user.ID, Balance: money.FromDecimal(decimal.RequireFromString(c.wallet))}).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			f.g.amount, f.g.quote = c.gross, c.gross
			r, err := f.svc.CreatePayment(in)
			if err != nil || r == nil || r.XRPayReview == nil || r.Payment != nil || f.g.created != 0 {
				t.Fatal("review expected", err)
			}
			q := r.XRPayReview
			if q.FeeRate != "0.60" || q.BaseAmount != c.net || q.FeeAmount != c.fee || q.Amount != c.gross {
				t.Fatal("wrong fee quote")
			}
			in.XRPayToken = reviewedToken(t, f, q, in.OrderID, c.net)
			p := f.checkoutInput(q.OrderNo, in)
			if p.FeePolicy != constants.PaymentFeePolicyCustomerSurcharge || p.FeeAmount.Decimal.StringFixed(2) != c.fee || p.Amount.Decimal.StringFixed(2) != c.gross || f.g.created != 1 {
				t.Fatal("wrong payment snapshot")
			}
			if !paymenthttp.HasFeeRate(p, q.OrderNo, "0.60") {
				t.Fatal("missing rate on resume")
			}
			for _, bad := range []string{c.net, p.Amount.Decimal.Sub(decimal.New(1, -2)).StringFixed(2), p.Amount.Decimal.Add(decimal.New(1, -2)).StringFixed(2)} {
				f.notify(p, "POST", "money", bad, "fail")
				f.check(p, constants.OrderStatusPendingPayment, 0)
				f.g.reply = map[string]any{"api_trade_no": nil, "money": bad}
				f.notify(p, "GET", "", "", "fail")
				f.check(p, constants.OrderStatusPendingPayment, 0)
			}
			f.g.reply = map[string]any{"api_trade_no": nil}
			f.notify(p, "GET", "", "", "success")
			f.notify(p, "POST", "", "", "success")
			f.check(p, constants.OrderStatusPaid, 1)
			o, err := f.svc.orderRepo.GetByID(in.OrderID)
			if err != nil || o.TotalAmount.Decimal.StringFixed(2) != c.price || o.WalletPaidAmount.Decimal.StringFixed(2) != c.wallet || o.OnlinePaidAmount.Decimal.StringFixed(2) != c.net {
				t.Fatal("incorrect order ledger split", err)
			}
			worker := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(f.db)})
			if _, err := worker.CreateAuto(f.q.orders[0]); err != nil {
				t.Fatal(err)
			}
			f.check(p, constants.OrderStatusCompleted, 1)
		})
	}
}
