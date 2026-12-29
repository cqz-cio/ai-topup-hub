package application

import (
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentstore "github.com/dujiao-next/internal/modules/fulfillment/infrastructure/gormstore"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/testkit/paymenthttp"
	"github.com/shopspring/decimal"
)

func TestSupportsBlindWebhookCandidateMatching(t *testing.T) {
	cases := []struct {
		channelType string
		want        bool
	}{
		{constants.PaymentChannelTypeWechat, true},
		{constants.PaymentChannelTypeStripe, true},
		{constants.PaymentChannelTypePaypal, false},
		{constants.PaymentChannelTypeAlipay, false},
		{"", false},
		{"  WECHAT  ", true},
	}
	for _, tc := range cases {
		if got := supportsBlindWebhookCandidateMatching(tc.channelType); got != tc.want {
			t.Fatalf("channelType=%q: got %v, want %v", tc.channelType, got, tc.want)
		}
	}
}

// TestHandleWechatWebhookFallbackNoCandidate 验证 channel_id 为 0 且没有任何 active wechat
// channel 时,wechat webhook 返回 ErrPaymentChannelNotFound(而非 ErrPaymentInvalid);
// 这是相对 67bbc47 重构后回归行为(硬性拒绝 channel_id==0)的关键修复。
func TestHandleWechatWebhookFallbackNoCandidate(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)

	_, _, err := svc.HandleWechatWebhook(WebhookCallbackInput{
		ChannelID: 0,
		Body:      []byte(`{"resource":{}}`),
		Headers:   map[string]string{},
	})
	if !errors.Is(err, ErrPaymentChannelNotFound) {
		t.Fatalf("expected ErrPaymentChannelNotFound for empty wechat candidate list, got: %v", err)
	}
}

// TestHandlePaypalWebhookRequiresChannelID 验证 paypal webhook 必须带 channel_id,
// 不具备盲匹配能力;channel_id==0 直接走 ErrPaymentInvalid。
func TestHandlePaypalWebhookRequiresChannelID(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)

	_, _, err := svc.HandlePaypalWebhook(WebhookCallbackInput{
		ChannelID: 0,
		Body:      []byte(`{}`),
		Headers:   map[string]string{},
	})
	if !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("expected ErrPaymentInvalid for paypal without channel_id, got: %v", err)
	}
}

type alipayProcurementSpy struct{ orders []uint }

func (s *alipayProcurementSpy) CreateForOrder(orderID uint) error {
	s.orders = append(s.orders, orderID)
	return nil
}

// Notifications use ephemeral test keys, an in-memory database and a procurement spy.
func TestAlipayNotificationValidatesPaymentBeforeSchedulingProcurement(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, appID, sellerID, orderNo, amount, status string
		tamper, reject, paid                           bool
	}{
		{"paid", "2026000000000000", "2088000000000000", "DJP-NOTIFY-1", "1160.00", "TRADE_SUCCESS", false, false, true},
		{"finished", "2026000000000000", "2088000000000000", "DJP-NOTIFY-1", "1160.00", "TRADE_FINISHED", false, false, true},
		{"unpaid", "2026000000000000", "2088000000000000", "DJP-NOTIFY-1", "1160.00", "WAIT_BUYER_PAY", false, false, false},
		{"wrong app", "2026999999999999", "2088000000000000", "DJP-NOTIFY-1", "1160.00", "TRADE_SUCCESS", false, true, false},
		{"wrong seller", "2026000000000000", "2088999999999999", "DJP-NOTIFY-1", "1160.00", "TRADE_SUCCESS", false, true, false},
		{"missing seller", "2026000000000000", "", "DJP-NOTIFY-1", "1160.00", "TRADE_SUCCESS", false, true, false},
		{"wrong amount", "2026000000000000", "2088000000000000", "DJP-NOTIFY-1", "0.01", "TRADE_SUCCESS", false, true, false},
		{"wrong order", "2026000000000000", "2088000000000000", "DJP-NOTIFY-OTHER", "1160.00", "TRADE_SUCCESS", false, true, false},
		{"tampered", "2026000000000000", "2088000000000000", "DJP-NOTIFY-1", "1160.00", "TRADE_SUCCESS", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := setupPaymentServiceWalletTest(t)
			procurement := &alipayProcurementSpy{}
			svc.SetProcurementService(procurement)
			channel := &paymentdomain.PaymentChannel{
				Name:            "Alipay callback test",
				ProviderType:    constants.PaymentProviderOfficial,
				ChannelType:     constants.PaymentChannelTypeAlipay,
				InteractionMode: constants.PaymentInteractionPage,
				ConfigJSON: jsonmap.JSON{
					"app_id": "2026000000000000", "seller_id": "2088000000000000",
					"alipay_public_key": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})),
					"sign_type":         "RSA2",
				},
			}
			if err := db.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
			order := &orderdomain.Order{
				OrderNo: "SHOP-NOTIFY-1", Status: constants.OrderStatusPendingPayment,
				Currency: "CNY", TotalAmount: money.FromDecimal(decimal.NewFromInt(1160)),
			}
			if err := db.Create(order).Error; err != nil {
				t.Fatal(err)
			}
			payment := &paymentdomain.Payment{
				OrderID: order.ID, ChannelID: channel.ID,
				ProviderType: channel.ProviderType, ChannelType: channel.ChannelType,
				InteractionMode: channel.InteractionMode, Amount: order.TotalAmount,
				Currency: "CNY", Status: constants.PaymentStatusPending,
				GatewayOrderNo: "DJP-NOTIFY-1",
			}
			if err := db.Create(payment).Error; err != nil {
				t.Fatal(err)
			}
			form := url.Values{
				"app_id": {tc.appID}, "seller_id": {tc.sellerID}, "out_trade_no": {tc.orderNo},
				"trade_no": {"ALIPAY-NOTIFY-TRADE-1"}, "trade_status": {tc.status},
				"total_amount": {tc.amount}, "gmt_payment": {"2026-10-12 12:00:00"},
				"notify_type": {"trade_status_sync"}, "notify_id": {"NOTIFY-1"}, "sign_type": {"RSA2"},
			}
			keys := make([]string, 0, len(form))
			for name := range form {
				if name != "sign_type" && form.Get(name) != "" {
					keys = append(keys, name)
				}
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, name := range keys {
				parts = append(parts, name+"="+form.Get(name))
			}
			digest := sha256.Sum256([]byte(strings.Join(parts, "&")))
			signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
			if err != nil {
				t.Fatal(err)
			}
			form.Set("sign", base64.StdEncoding.EncodeToString(signature))
			if tc.tamper {
				form.Set("total_amount", "0.02")
			}

			_, err = svc.HandleSyncCallback(channel, form, nil)
			if (err != nil) != tc.reject {
				t.Fatalf("callback rejected=%v, want %v; error=%v", err != nil, tc.reject, err)
			}
			if err := db.First(payment, payment.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(order, order.ID).Error; err != nil {
				t.Fatal(err)
			}
			if !tc.paid {
				if payment.Status != constants.PaymentStatusPending || order.Status != constants.OrderStatusPendingPayment || order.PaidAt != nil || len(procurement.orders) != 0 {
					t.Fatal("invalid or unpaid notification changed payment or scheduled procurement")
				}
				return
			}
			if payment.Status != constants.PaymentStatusSuccess || order.Status != constants.OrderStatusPaid || order.PaidAt == nil {
				t.Fatal("verified notification did not settle order")
			}
			if len(procurement.orders) != 1 || procurement.orders[0] != order.ID {
				t.Fatal("confirmed paid order did not schedule procurement exactly once")
			}
			paidAt := *order.PaidAt
			for attempt := 0; attempt < 3; attempt++ {
				if _, err := svc.HandleSyncCallback(channel, form, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.First(order, order.ID).Error; err != nil {
				t.Fatal(err)
			}
			if len(procurement.orders) != 1 || !order.PaidAt.Equal(paidAt) {
				t.Fatal("duplicate notifications repeated procurement or changed paid time")
			}
		})
	}
}

const xrpayTestKey = "offline-fixture-only"

// Keep the mock gateway independent of the production Epay V1 signer.
func xrpayTestSign(values url.Values) string {
	var pairs []string
	for key := range values {
		if key != "sign" && key != "sign_type" && values.Get(key) != "" {
			pairs = append(pairs, key)
		}
	}
	sort.Strings(pairs)
	for i, key := range pairs {
		pairs[i] = key + "=" + values.Get(key)
	}
	return fmt.Sprintf("%x", md5.Sum([]byte(strings.Join(pairs, "&")+xrpayTestKey)))
}

// TestXRPayAlipayOffline exercises both checkout modes and replays notifications
// through the same routes a merchant would expose. Only the loopback server,
// an in-memory database and a procurement spy are used.
func TestXRPayAlipayOffline(t *testing.T) {
	for _, mode := range []string{constants.PaymentInteractionRedirect, constants.PaymentInteractionQR} {
		t.Run(mode, func(t *testing.T) {
			const (
				notifyPath = "/api/v1/payments/callback"
				notifyURL  = "https://shop.example.invalid" + notifyPath
				qrURL      = "https://gateway.example.invalid/demo"
				merchant   = "1001"
			)
			svc, db := setupPaymentServiceWalletTest(t)
			spy := &alipayProcurementSpy{}
			svc.SetProcurementService(spy)
			posted := make(chan url.Values, 1)
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode != constants.PaymentInteractionQR || r.Method != http.MethodPost || r.URL.Path != "/xpay/epay/mapi.php" {
					t.Errorf("unexpected gateway request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if err := r.ParseForm(); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case posted <- r.PostForm:
				default:
					t.Error("duplicate checkout request")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"code":1,"trade_no":"UPSTREAM-DEMO","qrcode":%q,"money":"128.88"}`, qrURL)
			}))
			defer gateway.Close()

			order := &orderdomain.Order{
				OrderNo: "SHOP-XRPAY-TEST", Status: constants.OrderStatusPendingPayment,
				Currency: "CNY", TotalAmount: money.FromDecimal(decimal.New(12888, -2)),
			}
			channel := &paymentdomain.PaymentChannel{
				Name: "XRPay mock", ProviderType: constants.PaymentProviderEpay,
				ChannelType: constants.PaymentChannelTypeAlipay, InteractionMode: mode, IsActive: true,
				ConfigJSON: jsonmap.JSON{
					"gateway_url": gateway.URL + "/xpay/epay", "epay_version": "v1",
					"merchant_id": merchant, "merchant_key": xrpayTestKey,
					"notify_url": notifyURL, "return_url": "https://shop.example.invalid/pay",
				},
			}
			if err := db.Create(order).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
			p := &paymentdomain.Payment{
				OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType,
				ChannelType: channel.ChannelType, InteractionMode: mode, Amount: order.TotalAmount,
				Currency: order.Currency, Status: constants.PaymentStatusInitiated,
			}
			if err := db.Create(p).Error; err != nil {
				t.Fatal(err)
			}
			input := CreatePaymentInput{ClientIP: "127.0.0.1", Context: t.Context()}
			if err := svc.applyProviderPayment(input, order, channel, p); err != nil {
				t.Fatal(err)
			}

			var params url.Values
			if mode == constants.PaymentInteractionRedirect {
				u, err := url.Parse(p.PayURL)
				if err != nil || u.Scheme+"://"+u.Host+u.Path != gateway.URL+"/xpay/epay/submit.php" {
					t.Fatalf("unexpected redirect %q (%v)", p.PayURL, err)
				}
				params = u.Query()
			} else {
				select {
				case params = <-posted:
				default:
					t.Fatal("gateway received no QR order")
				}
				if p.QRCode != qrURL {
					t.Fatalf("unexpected QR payload %q", p.QRCode)
				}
			}
			if p.GatewayOrderNo == "" {
				t.Fatal("missing gateway order number")
			}
			for k, want := range map[string]string{
				"pid": merchant, "out_trade_no": p.GatewayOrderNo, "type": "alipay",
				"money": "128.88", "notify_url": notifyURL,
				"sign_type": "MD5", "sign": xrpayTestSign(params),
			} {
				if got := params.Get(k); got != want {
					t.Errorf("checkout %s = %q, want %q", k, got, want)
				}
			}

			router := paymenthttp.Router(svc, svc.paymentRepo, gormstore.NewChannelStore(db))
			// Reuse a single order so the final POST is a retry of the successful GET.
			for _, step := range []struct {
				name, method, field, value, ack string
				calls                           int
			}{
				{"bad signature", "POST", "sign", "invalid", "fail", 0},
				{"wrong merchant", "GET", "pid", "9999", "fail", 0},
				{"wrong order", "POST", "out_trade_no", "OTHER", "fail", 0},
				{"wrong amount", "GET", "money", "99.00", "fail", 0},
				{"unpaid", "POST", "trade_status", "WAIT_BUYER_PAY", "success", 0},
				{"paid", "GET", "", "", "success", 1},
				{"retry", "POST", "", "", "success", 1},
			} {
				form := url.Values{
					"pid": {merchant}, "out_trade_no": {p.GatewayOrderNo}, "trade_no": {"UPSTREAM-DEMO"},
					"money": {"128.88"}, "type": {"alipay"}, "name": {"测试订单"},
					"trade_status": {"TRADE_SUCCESS"}, "sign_type": {"MD5"},
				}
				if step.field != "" {
					form.Set(step.field, step.value)
				}
				if step.field != "sign" {
					form.Set("sign", xrpayTestSign(form))
				}
				path, body := notifyPath, form.Encode()
				if step.method == http.MethodGet {
					path, body = path+"?"+body, ""
				}
				req := httptest.NewRequest(step.method, path, strings.NewReader(body))
				if step.method == http.MethodPost {
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK || rec.Body.String() != step.ack {
					t.Fatalf("%s: response %d %q, want 200 %q", step.name, rec.Code, rec.Body.String(), step.ack)
				}
				var saved orderdomain.Order
				if err := db.First(&saved, order.ID).Error; err != nil {
					t.Fatal(err)
				}
				wantStatus := constants.OrderStatusPendingPayment
				if step.calls == 1 {
					wantStatus = constants.OrderStatusPaid
				}
				if saved.Status != wantStatus || (saved.PaidAt != nil) != (step.calls == 1) {
					t.Fatalf("%s: order status %s, paid at %v, want %s", step.name, saved.Status, saved.PaidAt, wantStatus)
				}
				if len(spy.orders) != step.calls || (step.calls == 1 && spy.orders[0] != order.ID) {
					t.Fatalf("%s: procurement for %v, want %d calls for order %d", step.name, spy.orders, step.calls, order.ID)
				}
			}
		})
	}
}

type safetyTest struct {
	*xrpayFixture
	worker   *XRPaySafety
	healthy  bool
	mails    []string
	mailFail bool
}

func newSafety(t *testing.T) *safetyTest {
	f := &safetyTest{xrpayFixture: newXRPayFixture(t, constants.PaymentInteractionQR), healthy: true}
	if err := f.db.AutoMigrate(&paymentdomain.XRPayCheck{}, &paymentdomain.XRPayHealth{}); err != nil {
		t.Fatal(err)
	}
	f.channel.ConfigJSON["xrpay_trade_dedup"] = true
	if err := f.db.Save(f.channel).Error; err != nil {
		t.Fatal(err)
	}
	f.restart()
	return f
}
func (f *safetyTest) restart() {
	x, err := f.svc.EnableXRPaySafety(func(time.Time) bool { return f.healthy }, func(subject, body string) error {
		f.mails = append(f.mails, subject+body)
		if f.mailFail {
			return errors.New("test mail unavailable")
		}
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.worker = x
}
func (f *safetyTest) run(now time.Time) {
	f.t.Helper()
	if err := f.worker.RunOnce(f.t.Context(), now); err != nil {
		f.t.Fatal(err)
	}
}
func (f *safetyTest) review(want string) {
	f.t.Helper()
	rows, total, err := f.svc.ListPayments(contract.ListFilter{XRPayReview: true, Page: 1, PageSize: 10})
	if err != nil {
		f.t.Fatal(err)
	}
	if want == "" {
		if total != 0 || len(rows) != 0 {
			f.t.Fatalf("expected empty review list got %d", total)
		}
		return
	}
	if total != 1 || len(rows) != 1 || rows[0].XRPayIssue != want {
		f.t.Fatalf("expected one %q review, got %d", want, total)
	}
}
func TestXRPaySafetyClosedTabAndDelivery(t *testing.T) {
	f := newSafety(t)
	now := time.Now()
	f.run(now)
	f.g.amount, f.g.quote = "0.01", "0.01"
	p := f.checkout("ALIPAY-CLOSED-TAB")
	f.restart()
	f.run(now.Add(20 * time.Second))
	f.check(p, constants.OrderStatusPaid, 1)
	f.notify(p, "POST", "", "", "success")
	f.check(p, constants.OrderStatusPaid, 1)
	f.review("")
	f.run(now.Add(75 * time.Second))
	f.review(paymentdomain.XRPayDeliveryLate)
	f.run(now.Add(90 * time.Second))
	if len(f.mails) != 1 || strings.Contains(f.mails[0], p.GatewayOrderNo) || strings.Contains(f.mails[0], "private-buyer") {
		t.Fatal("missing, repeated or sensitive alert")
	}
	worker := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: orderstore.New(f.db, "test-guest-credential-secret-with-32-bytes"), FulfillmentStore: fulfillmentstore.New(f.db)})
	if _, err := worker.CreateAuto(p.OrderID); err != nil {
		t.Fatal(err)
	}
	f.check(p, constants.OrderStatusCompleted, 1)
	f.run(now.Add(110 * time.Second))
	f.review("")
	if len(f.mails) != 2 || !strings.Contains(f.mails[1], "恢复") {
		t.Fatal("expected one delivery recovery")
	}
}

func TestXRPaySafetyChannelAndExistingOrder(t *testing.T) {
	f := newSafety(t)
	now := time.Now()
	input := f.order("GUARDED")
	if _, err := f.svc.CreatePayment(input); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatal("initial gate must be closed", err)
	}
	f.run(now)
	p := f.checkoutInput("GUARDED", input)
	f.healthy = false
	f.g.reply = map[string]any{"status": 0}
	f.run(now.Add(15 * time.Second))
	if _, err := f.svc.PrepareCheckoutGuard(f.channel.ID, false); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatal("checkout allowed with dead monitor", err)
	}
	f.g.reply = nil
	f.notify(p, "POST", "", "", "success")
	f.check(p, constants.OrderStatusPaid, 1)
	if _, err := f.svc.CreatePayment(f.order("DENY")); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) || f.g.created != 1 {
		t.Fatal("offline issued another QR", err)
	}
	f.healthy = true
	f.run(now.Add(30 * time.Second))
	if ok, e := f.worker.store.XRPayReady(now.Add(31 * time.Second)); !ok || e != nil || len(f.mails) != 2 {
		t.Fatal("gate not restored", e, f.mails)
	}
	if ok, _ := f.worker.store.XRPayReady(now.Add(125 * time.Second)); ok {
		t.Fatal("stale worker kept gate open")
	}
}

func TestXRPaySafetyOutageRecoversWithoutNewOrder(t *testing.T) {
	f := newSafety(t)
	// PaidAt uses the real clock. Keep the 104-second simulated outage
	// aligned so the recovered payment is still fresh on the final tick.
	now := time.Now().Add(-55 * time.Second)
	f.run(now)
	p := f.checkout("RETRY")
	if err := f.db.Model(p).Update("created_at", now).Error; err != nil {
		t.Fatal(err)
	}
	f.g.unavailable = true
	for _, seconds := range []int{20, 50, 80} {
		at := now.Add(time.Duration(seconds) * time.Second)
		f.run(at)
		f.run(at)
		if ok, err := f.worker.store.XRPayReady(at); err != nil || ok != (seconds < 80) {
			t.Fatal("bad gate threshold", seconds, ok, err)
		}
	}
	if f.g.queried.Load() != 3 || len(f.mails) != 1 {
		t.Fatal("overlapping rounds", f.g.queried.Load(), f.mails)
	}
	f.review(paymentdomain.XRPayLookupFailed)
	f.restart()
	f.g.unavailable = false
	f.g.reply = map[string]any{"status": 0}
	f.run(now.Add(92 * time.Second))
	if ready, _ := f.worker.store.XRPayReady(now.Add(93 * time.Second)); ready {
		t.Fatal("one good probe opened channel")
	}
	f.check(p, constants.OrderStatusPendingPayment, 0)
	f.g.reply = nil
	f.run(now.Add(104 * time.Second))
	if ready, _ := f.worker.store.XRPayReady(now.Add(105 * time.Second)); !ready {
		t.Fatal("two verified probes did not reopen channel")
	}
	f.check(p, constants.OrderStatusPaid, 1)
	f.review("")
}
func TestXRPaySafetyMismatchRetriesAlertAndDoesNotDeliver(t *testing.T) {
	f := newSafety(t)
	now := time.Now()
	f.run(now)
	p := f.checkout("MISMATCH")
	f.g.reply = map[string]any{"money": "128.87"}
	f.mailFail = true
	if err := f.worker.RunOnce(t.Context(), now.Add(20*time.Second)); err == nil {
		t.Fatal("missing send error")
	}
	f.review(paymentdomain.XRPayMismatch)
	f.mailFail = false
	f.run(now.Add(45 * time.Second))
	if len(f.mails) != 1 {
		t.Fatal("no backoff")
	}
	f.run(now.Add(85 * time.Second))
	if len(f.mails) != 2 {
		t.Fatal("no retry")
	}
	f.check(p, constants.OrderStatusPendingPayment, 0)
}
func TestXRPaySafetyReceiptReusedBySecondOrder(t *testing.T) {
	f := newSafety(t)
	now := time.Now()
	f.run(now)
	first := f.checkout("ORIGINAL")
	f.notify(first, "POST", "", "", "success")
	f.check(first, constants.OrderStatusPaid, 1)
	other := f.checkout("NEW")
	// Simulate an upstream platform incorrectly reusing its own trade ID.
	if err := f.db.Model(other).Update("provider_ref", first.ProviderRef).Error; err != nil {
		t.Fatal(err)
	}
	f.g.reply = map[string]any{"trade_no": first.ProviderRef, "api_trade_no": nil}
	f.run(now.Add(20 * time.Second))
	f.check(other, constants.OrderStatusPendingPayment, 1)
	f.review(paymentdomain.XRPayReceiptConflict)
	rows, total, err := f.svc.ListPayments(contract.ListFilter{XRPayReview: true, OrderID: first.OrderID, Page: 1, PageSize: 10})
	if err != nil || total != 0 || len(rows) != 0 {
		t.Fatal("review ignored order filter", err)
	}
}

func TestXRPaySafetyLatePayment(t *testing.T) {
	f := newSafety(t)
	now := time.Now()
	f.run(now)
	p := f.checkout("LATE")
	if err := f.db.Model(p).Update("expired_at", now.Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	f.run(now.Add(20 * time.Second))
	f.check(p, constants.OrderStatusPendingPayment, 0)
	f.review(constants.PaymentExceptionClosedOrderSucceeded)
}
func TestXRPaySafetyManualDeliveryNotLate(t *testing.T) {
	f := newSafety(t)
	now := time.Now()
	f.run(now)
	p := f.checkout("MANUAL")
	if err := f.db.Table("order_items").Where("order_id=?", p.OrderID).Update("fulfillment_type", constants.FulfillmentTypeManual).Error; err != nil {
		t.Fatal(err)
	}
	f.run(now.Add(20 * time.Second))
	f.run(now.Add(80 * time.Second))
	f.review("")
	if len(f.mails) > 0 {
		t.Fatal("manual order generated delay alert")
	}
}
