package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/jsonslice"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func TestValidateOrderChannelEligibilityUsesPersistedOrderIdentity(t *testing.T) {
	levelID := uint(2)
	channel := paymentdomain.PaymentChannel{
		PaymentRoles: jsonslice.Strings{constants.PaymentRoleMember},
		MemberLevels: jsonslice.Uints{levelID},
		PaymentTypes: jsonslice.Strings{constants.PaymentTypeOrder},
	}
	memberOrder := &orderdomain.Order{UserID: 10, MemberLevelID: &levelID}
	if err := validateOrderChannelEligibility(channel, memberOrder); err != nil {
		t.Fatalf("eligible persisted member order rejected: %v", err)
	}
	if err := validateOrderChannelEligibility(channel, &orderdomain.Order{}); err != ErrPaymentChannelNotAllowedForProduct {
		t.Fatalf("guest bypass error = %v, want channel rejection", err)
	}
	wrongLevel := uint(3)
	if err := validateOrderChannelEligibility(channel, &orderdomain.Order{UserID: 10, MemberLevelID: &wrongLevel}); err != ErrPaymentChannelNotAllowedForProduct {
		t.Fatalf("member-level bypass error = %v, want channel rejection", err)
	}
}

func TestValidateWalletChannelEligibilityRejectsOrderOnlyChannel(t *testing.T) {
	channel := paymentdomain.PaymentChannel{
		PaymentRoles: jsonslice.Strings{constants.PaymentRoleMember},
		PaymentTypes: jsonslice.Strings{constants.PaymentTypeOrder},
	}
	user := &userdomain.User{ID: 10}
	if err := validateWalletChannelEligibility(channel, user); err != ErrPaymentChannelNotAllowedForRecharge {
		t.Fatalf("wallet payment-type bypass error = %v, want recharge rejection", err)
	}
}

func TestBuildOrderSubject(t *testing.T) {
	tests := []struct {
		name  string
		order *orderdomain.Order
		want  string
	}{
		{
			name: "nil order",
			want: "",
		},
		{
			name: "always uses order number regardless of item titles",
			order: &orderdomain.Order{
				OrderNo: "DJ-LEGACY-1",
				Items: []orderdomain.OrderItem{
					{TitleJSON: jsonmap.JSON{"zh-CN": "父订单商品"}},
				},
			},
			want: "DJ-LEGACY-1",
		},
		{
			name: "trims order number",
			order: &orderdomain.Order{
				OrderNo: " DJ-FALLBACK-1 ",
			},
			want: "DJ-FALLBACK-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildOrderSubject(tt.order); got != tt.want {
				t.Fatalf("buildOrderSubject() = %q, want %q", got, tt.want)
			}
		})
	}
}

type emptyProviderRefProvider struct {
	onCreate           func(paymentcontract.GatewayCreateInput)
	displayChannelType string
	createErr          error
}

func registerTestGateway(t *testing.T, svc *PaymentService, providerType, channelType string, gateway paymentcontract.GatewayProvider) {
	t.Helper()
	registry, ok := svc.paymentProviderRegistry.(interface {
		Register(string, string, paymentcontract.GatewayProvider)
	})
	if !ok {
		t.Fatal("payment provider registry does not support test registration")
	}
	registry.Register(providerType, channelType, gateway)
}

func (p emptyProviderRefProvider) Type() string {
	return constants.PaymentProviderOfficial + ":" + constants.PaymentChannelTypeWechat
}

func (p emptyProviderRefProvider) ValidateConfig(jsonmap.JSON, string) error {
	return nil
}

func (p emptyProviderRefProvider) CreatePayment(_ context.Context, _ jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	if p.onCreate != nil {
		p.onCreate(input)
	}
	if p.createErr != nil {
		return nil, p.createErr
	}
	return &paymentcontract.GatewayCreateResult{
		QRCodeURL:          "weixin://wxpay/bizpayurl?pr=test",
		DisplayChannelType: p.displayChannelType,
	}, nil
}

type fakeGatewaySecurityTester struct {
	emptyProviderRefProvider
	result *paymentcontract.GatewaySecurityTestResult
	err    error
}

func (p fakeGatewaySecurityTester) TestSecurity(context.Context, jsonmap.JSON) (*paymentcontract.GatewaySecurityTestResult, error) {
	return p.result, p.err
}

func TestChannelSecurityUsesSavedWechatPayChannel(t *testing.T) {
	service, db := setupPaymentServiceWalletTest(t)
	channel := &paymentdomain.PaymentChannel{
		Name:            "WeChat Pay",
		ProviderType:    constants.PaymentProviderOfficial,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionQR,
		ConfigJSON: jsonmap.JSON{
			"verification_mode": "combined",
		},
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}
	expected := &paymentcontract.GatewaySecurityTestResult{
		VerificationMode:         "wechatpay_public_key",
		ResponseSerial:           "PUB_KEY_ID_3000000001",
		RequestSignatureAccepted: true,
		ResponseSignatureValid:   true,
		EchoMessageMatched:       true,
	}
	registerTestGateway(t, service, constants.PaymentProviderOfficial, constants.PaymentChannelTypeWechat, fakeGatewaySecurityTester{
		result: expected,
	})

	result, err := service.TestChannelSecurity(context.Background(), channel.ID)
	if err != nil {
		t.Fatalf("test channel security: %v", err)
	}
	if result != expected {
		t.Fatalf("security result = %+v, want %+v", result, expected)
	}
}

func TestChannelSecurityMapsSignatureFailure(t *testing.T) {
	service, db := setupPaymentServiceWalletTest(t)
	channel := &paymentdomain.PaymentChannel{
		Name:            "WeChat Pay",
		ProviderType:    constants.PaymentProviderOfficial,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionQR,
		ConfigJSON:      jsonmap.JSON{},
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}
	registerTestGateway(t, service, constants.PaymentProviderOfficial, constants.PaymentChannelTypeWechat, fakeGatewaySecurityTester{
		err: paymentcontract.ErrGatewaySignatureInvalid,
	})

	_, err := service.TestChannelSecurity(context.Background(), channel.ID)
	if !errors.Is(err, ErrPaymentGatewayResponseInvalid) {
		t.Fatalf("signature failure = %v, want ErrPaymentGatewayResponseInvalid", err)
	}
}

func TestShouldUseGatewayOrderNo(t *testing.T) {
	tests := []struct {
		name    string
		channel *paymentdomain.PaymentChannel
		want    bool
	}{
		{
			name: "epay",
			channel: &paymentdomain.PaymentChannel{
				ProviderType: constants.PaymentProviderEpay,
			},
			want: true,
		},
		{
			name: "epusdt",
			channel: &paymentdomain.PaymentChannel{
				ProviderType: constants.PaymentProviderBepusdt,
			},
			want: true,
		},
		{
			name: "okpay",
			channel: &paymentdomain.PaymentChannel{
				ProviderType: constants.PaymentProviderOkpay,
			},
			want: true,
		},
		{
			name: "tokenpay",
			channel: &paymentdomain.PaymentChannel{
				ProviderType: constants.PaymentProviderTokenpay,
			},
			want: true,
		},
		{
			name: "official wechat",
			channel: &paymentdomain.PaymentChannel{
				ProviderType: constants.PaymentProviderOfficial,
				ChannelType:  constants.PaymentChannelTypeWechat,
			},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldUseGatewayOrderNo(tc.channel); got != tc.want {
				t.Fatalf("shouldUseGatewayOrderNo() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolveGatewayOrderNo(t *testing.T) {
	channel := &paymentdomain.PaymentChannel{ProviderType: constants.PaymentProviderBepusdt}
	payment := &paymentdomain.Payment{ID: 123}

	gotFirst := resolveGatewayOrderNo(channel, payment)
	if gotFirst == "" {
		t.Fatalf("resolveGatewayOrderNo() should generate gateway order no")
	}
	if gotFirst == "DJP123" {
		t.Fatalf("resolveGatewayOrderNo() should not leak payment id, got %s", gotFirst)
	}
	if !strings.HasPrefix(gotFirst, "DJP") {
		t.Fatalf("resolveGatewayOrderNo() should keep DJP prefix, got %s", gotFirst)
	}

	payment.GatewayOrderNo = "CUSTOM-1"
	if got := resolveGatewayOrderNo(channel, payment); got != "CUSTOM-1" {
		t.Fatalf("resolveGatewayOrderNo() should reuse stored value, got %s", got)
	}
	payment.GatewayOrderNo = ""

	gotFallback := resolveGatewayOrderNo(channel, payment)
	if gotFallback == "" {
		t.Fatalf("resolveGatewayOrderNo() fallback should not be empty")
	}
	if gotFallback == "DJP123" {
		t.Fatalf("resolveGatewayOrderNo() fallback should not leak payment id, got %s", gotFallback)
	}
	if !strings.HasPrefix(gotFallback, "DJP") {
		t.Fatalf("resolveGatewayOrderNo() fallback should keep DJP prefix, got %s", gotFallback)
	}
	if gotFallback == gotFirst {
		t.Fatalf("resolveGatewayOrderNo() should generate new gateway order no for a new payment attempt")
	}

	official := &paymentdomain.PaymentChannel{ProviderType: constants.PaymentProviderOfficial}
	if got := resolveGatewayOrderNo(official, payment); got == "" {
		t.Fatalf("official provider should also use gateway order no")
	}
}

func TestApplyProviderPaymentFallsBackToWechatGatewayOrderNoWhenProviderRefEmpty(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTWECHAT001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(1)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(1)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(1)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderOfficial,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionQR,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"notify_url": "https://api.example.com/api/v1/payments/callback",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       channel.ID,
		ProviderType:    channel.ProviderType,
		ChannelType:     channel.ChannelType,
		InteractionMode: channel.InteractionMode,
		Amount:          money.FromDecimal(decimal.RequireFromString("1.00")),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusInitiated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	var providerInputOrderNo string
	registerTestGateway(t, svc, constants.PaymentProviderOfficial, constants.PaymentChannelTypeWechat, emptyProviderRefProvider{
		onCreate: func(input paymentcontract.GatewayCreateInput) {
			providerInputOrderNo = strings.TrimSpace(input.OrderNo)
		},
	})

	if err := svc.applyProviderPayment(CreatePaymentInput{
		ClientIP: "127.0.0.1",
		Context:  context.Background(),
	}, order, channel, payment); err != nil {
		t.Fatalf("applyProviderPayment failed: %v", err)
	}

	if payment.GatewayOrderNo == "" {
		t.Fatalf("payment gateway order no should not be empty")
	}
	if !strings.HasPrefix(payment.GatewayOrderNo, "DJP") {
		t.Fatalf("payment gateway order no should keep DJP prefix, got %s", payment.GatewayOrderNo)
	}
	if providerInputOrderNo != payment.GatewayOrderNo {
		t.Fatalf("wechat create order no = %s, want %s", providerInputOrderNo, payment.GatewayOrderNo)
	}
	if payment.ProviderRef != payment.GatewayOrderNo {
		t.Fatalf("provider ref fallback = %s, want gateway order no %s", payment.ProviderRef, payment.GatewayOrderNo)
	}
	if payment.ProviderRef == order.OrderNo {
		t.Fatalf("provider ref should not fall back to business order no")
	}
}

func TestApplyProviderPaymentStoresDisplayChannelType(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTDISPLAY001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(10)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(10)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(10)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderOfficial,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionQR,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"notify_url": "https://api.example.com/api/v1/payments/callback",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       channel.ID,
		ProviderType:    channel.ProviderType,
		ChannelType:     channel.ChannelType,
		InteractionMode: channel.InteractionMode,
		Amount:          money.FromDecimal(decimal.RequireFromString("10.00")),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusInitiated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	registerTestGateway(t, svc, constants.PaymentProviderOfficial, constants.PaymentChannelTypeWechat, emptyProviderRefProvider{
		displayChannelType: "usdt.arbitrum",
	})

	if err := svc.applyProviderPayment(CreatePaymentInput{
		ClientIP: "127.0.0.1",
		Context:  context.Background(),
	}, order, channel, payment); err != nil {
		t.Fatalf("applyProviderPayment failed: %v", err)
	}

	if payment.ProviderPayload == nil {
		t.Fatalf("provider payload should be recorded")
	}
	if got := payment.ProviderPayload["display_channel_type"]; got != "usdt.arbitrum" {
		t.Fatalf("display_channel_type = %v, want usdt.arbitrum", got)
	}
}

func TestPaymentDisplayChannelTypeLifecycle(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTDISPLAYLIFECYCLE001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(10)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(10)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(10)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	channel := &paymentdomain.PaymentChannel{
		Name:            "BEpusdt Arbitrum",
		ProviderType:    constants.PaymentProviderBepusdt,
		ChannelType:     constants.PaymentProviderBepusdt,
		InteractionMode: constants.PaymentInteractionRedirect,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"notify_url": "https://api.example.com/api/v1/payments/callback",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       channel.ID,
		ProviderType:    channel.ProviderType,
		ChannelType:     channel.ChannelType,
		InteractionMode: channel.InteractionMode,
		Amount:          money.FromDecimal(decimal.NewFromInt(10)),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusInitiated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	registerTestGateway(t, svc, constants.PaymentProviderBepusdt, "", emptyProviderRefProvider{
		displayChannelType: "usdt.arbitrum",
	})
	if err := svc.applyProviderPayment(CreatePaymentInput{
		ClientIP: "127.0.0.1",
		Context:  context.Background(),
	}, order, channel, payment); err != nil {
		t.Fatalf("create provider payment failed: %v", err)
	}
	if got := notificationPayloadString(payment.ProviderPayload, "display_channel_type"); got != "usdt.arbitrum" {
		t.Fatalf("display_channel_type after create = %q, want usdt.arbitrum", got)
	}

	paidAt := time.Now()
	if _, err := svc.HandleCallback(PaymentCallbackInput{
		PaymentID:   payment.ID,
		OrderNo:     payment.GatewayOrderNo,
		ChannelID:   channel.ID,
		Status:      constants.PaymentStatusSuccess,
		ProviderRef: "BEP-CALLBACK-1",
		Amount:      payment.Amount,
		Currency:    payment.Currency,
		PaidAt:      &paidAt,
		Payload: jsonmap.JSON{
			"trade_id": "BEP-CALLBACK-1",
			"status":   float64(2),
		},
	}); err != nil {
		t.Fatalf("handle callback failed: %v", err)
	}

	storedPayment, err := svc.GetPayment(payment.ID)
	if err != nil {
		t.Fatalf("reload payment failed: %v", err)
	}
	if got := notificationPayloadString(storedPayment.ProviderPayload, "display_channel_type"); got != "usdt.arbitrum" {
		t.Fatalf("display_channel_type after callback reload = %q, want usdt.arbitrum", got)
	}
	if got := notificationPayloadString(storedPayment.ProviderPayload, "trade_id"); got != "BEP-CALLBACK-1" {
		t.Fatalf("callback trade_id after reload = %q, want BEP-CALLBACK-1", got)
	}

	notificationPayload := svc.buildOrderNotificationPayload(order, storedPayment)
	if got := notificationPayloadString(notificationPayload, "payment_channel"); got != "bepusdt/usdt.arbitrum" {
		t.Fatalf("notification payment_channel = %q, want bepusdt/usdt.arbitrum", got)
	}

	adminPayments, _, err := svc.ListPayments(paymentcontract.ListFilter{
		Page:        1,
		PageSize:    10,
		OrderID:     order.ID,
		Lightweight: true,
	})
	if err != nil {
		t.Fatalf("list admin payments failed: %v", err)
	}
	if len(adminPayments) != 1 {
		t.Fatalf("admin payment count = %d, want 1", len(adminPayments))
	}
	if got := adminPayments[0].DisplayChannelType; got != "usdt.arbitrum" {
		t.Fatalf("admin display_channel_type = %q, want usdt.arbitrum", got)
	}
}

func TestApplyProviderPaymentUsesGatewayOrderNoForBepusdt(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTGATEWAY001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(50)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(50)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(50)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	var gotOrderID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		var payload map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		gotOrderID = strings.TrimSpace(payload["order_id"].(string))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status_code":200,"message":"ok","data":{"trade_id":"TRX-1001","order_id":"` + gotOrderID + `","amount":"50.00","actual_amount":"7.00","token":"USDT","expiration_time":1800,"payment_url":"https://pay.example.com/checkout"}}`))
	}))
	defer server.Close()

	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderBepusdt,
		ChannelType:     constants.PaymentChannelTypeUsdtTrc20,
		InteractionMode: constants.PaymentInteractionRedirect,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"gateway_url": server.URL,
			"auth_token":  "token-001",
			"trade_type":  "usdt.trc20",
			"fiat":        "CNY",
			"notify_url":  "https://example.com/callback",
			"return_url":  "https://example.com/pay-return",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       channel.ID,
		ProviderType:    channel.ProviderType,
		ChannelType:     channel.ChannelType,
		InteractionMode: channel.InteractionMode,
		Amount:          money.FromDecimal(decimal.RequireFromString("50.00")),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusInitiated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	if err := svc.applyProviderPayment(CreatePaymentInput{
		ClientIP: "127.0.0.1",
		Context:  context.Background(),
	}, order, channel, payment); err != nil {
		t.Fatalf("applyProviderPayment failed: %v", err)
	}

	if payment.GatewayOrderNo == "" {
		t.Fatalf("payment gateway order no should not be empty")
	}
	if payment.GatewayOrderNo == order.OrderNo {
		t.Fatalf("payment gateway order no should differ from business order no, got %s", payment.GatewayOrderNo)
	}
	if !strings.HasPrefix(payment.GatewayOrderNo, "DJP") {
		t.Fatalf("payment gateway order no should keep DJP prefix, got %s", payment.GatewayOrderNo)
	}
	if gotOrderID != payment.GatewayOrderNo {
		t.Fatalf("epusdt order_id = %s, want %s", gotOrderID, payment.GatewayOrderNo)
	}
	if payment.ProviderRef != "TRX-1001" {
		t.Fatalf("provider ref = %s, want TRX-1001", payment.ProviderRef)
	}
}

func TestApplyProviderPaymentUsesGatewayOrderNoForOkpay(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTOKPAY001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(88)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(88)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(88)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	var gotUniqueID string
	var gotAmount string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form failed: %v", err)
		}
		gotUniqueID = strings.TrimSpace(r.PostForm.Get("unique_id"))
		gotAmount = strings.TrimSpace(r.PostForm.Get("amount"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","code":200,"data":{"order_id":"OKPAY-ORDER-1001","pay_url":"https://pay.example.com/okpay"}}`))
	}))
	defer server.Close()

	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderOkpay,
		ChannelType:     constants.PaymentChannelTypeUsdt,
		InteractionMode: constants.PaymentInteractionQR,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"gateway_url":    server.URL,
			"merchant_id":    "shop-1001",
			"merchant_token": "token-1001",
			"return_url":     "https://example.com/pay",
			"callback_url":   "https://api.example.com/api/v1/payments/callback",
			"exchange_rate":  "7",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       channel.ID,
		ProviderType:    channel.ProviderType,
		ChannelType:     channel.ChannelType,
		InteractionMode: channel.InteractionMode,
		Amount:          money.FromDecimal(decimal.RequireFromString("88.00")),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusInitiated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	if err := svc.applyProviderPayment(CreatePaymentInput{
		ClientIP: "127.0.0.1",
		Context:  context.Background(),
	}, order, channel, payment); err != nil {
		t.Fatalf("applyProviderPayment failed: %v", err)
	}

	if payment.GatewayOrderNo == "" {
		t.Fatalf("payment gateway order no should not be empty")
	}
	if gotUniqueID != payment.GatewayOrderNo {
		t.Fatalf("okpay unique_id = %s, want %s", gotUniqueID, payment.GatewayOrderNo)
	}
	if gotAmount != "616.00000000" {
		t.Fatalf("okpay amount = %s, want 616.00000000", gotAmount)
	}
	if payment.ProviderRef != "OKPAY-ORDER-1001" {
		t.Fatalf("provider ref = %s, want OKPAY-ORDER-1001", payment.ProviderRef)
	}
	if payment.PayURL != "https://pay.example.com/okpay" {
		t.Fatalf("unexpected pay url: %s", payment.PayURL)
	}
	if payment.QRCode != "https://pay.example.com/okpay" {
		t.Fatalf("unexpected qr code: %s", payment.QRCode)
	}
}

func TestApplyProviderPaymentBuildsRedirectURLForEpay(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTEPAYREDIRECT001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(20)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(20)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(20)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderEpay,
		ChannelType:     constants.PaymentChannelTypeAlipay,
		InteractionMode: constants.PaymentInteractionRedirect,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"gateway_url":  "https://gateway.example.com",
			"epay_version": "v1",
			"merchant_id":  "1001",
			"merchant_key": "key-001",
			"notify_url":   "https://api.example.com/api/v1/payments/callback",
			"return_url":   "https://shop.example.com/pay",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create channel failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       channel.ID,
		ProviderType:    channel.ProviderType,
		ChannelType:     channel.ChannelType,
		InteractionMode: channel.InteractionMode,
		Amount:          money.FromDecimal(decimal.RequireFromString("20.00")),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusInitiated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	if err := svc.applyProviderPayment(CreatePaymentInput{
		ClientIP: "127.0.0.1",
		Context:  context.Background(),
	}, order, channel, payment); err != nil {
		t.Fatalf("applyProviderPayment redirect failed: %v", err)
	}

	if payment.PayURL == "" {
		t.Fatalf("pay url should not be empty")
	}
	if !strings.HasPrefix(payment.PayURL, "https://gateway.example.com/submit.php?") {
		t.Fatalf("unexpected pay url: %s", payment.PayURL)
	}
	if payment.QRCode != "" {
		t.Fatalf("qr code should stay empty in redirect mode")
	}
	if payment.ProviderPayload == nil {
		t.Fatalf("provider payload should be recorded")
	}
}

func TestValidateChannelRejectsInvalidEpayInteractionMode(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)
	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderEpay,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionPage,
		ConfigJSON: jsonmap.JSON{
			"gateway_url":  "https://gateway.example.com",
			"epay_version": "v1",
			"merchant_id":  "1001",
			"merchant_key": "key-001",
			"notify_url":   "https://api.example.com/api/v1/payments/callback",
			"return_url":   "https://shop.example.com/pay",
		},
	}
	if err := svc.ValidateChannel(channel); err == nil {
		t.Fatalf("ValidateChannel should reject invalid epay interaction mode")
	}
}

func TestValidateChannelRejectsBepusdtCashierQR(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)
	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderBepusdt,
		ChannelType:     constants.PaymentProviderBepusdt,
		InteractionMode: constants.PaymentInteractionQR,
		ConfigJSON: jsonmap.JSON{
			"gateway_url": "https://bepusdt.example.com",
			"auth_token":  "token-001",
			"order_mode":  constants.PaymentBepusdtOrderModeCashier,
			"notify_url":  "https://api.example.com/api/v1/payments/callback",
			"return_url":  "https://shop.example.com/pay",
		},
	}
	if err := svc.ValidateChannel(channel); err == nil {
		t.Fatal("ValidateChannel should reject bepusdt cashier + qr")
	}
}

func TestValidateChannelAllowsUnlimitedMaxAmount(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)
	channel := &paymentdomain.PaymentChannel{
		ProviderType:    constants.PaymentProviderEpay,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionRedirect,
		MinAmount:       money.FromDecimal(decimal.RequireFromString("10.00")),
		MaxAmount:       money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"gateway_url":  "https://gateway.example.com",
			"epay_version": "v1",
			"merchant_id":  "1001",
			"merchant_key": "key-001",
			"notify_url":   "https://api.example.com/api/v1/payments/callback",
			"return_url":   "https://shop.example.com/pay",
		},
	}

	if err := svc.ValidateChannel(channel); err != nil {
		t.Fatalf("ValidateChannel should allow max_amount=0 (unlimited): %v", err)
	}
}

func TestHandleCallbackAcceptsGatewayOrderNoForOrderPayment(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()

	order := &orderdomain.Order{
		OrderNo:                 "DJTESTCALLBACK001",
		UserID:                  1,
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(88)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(88)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(88)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	payment := &paymentdomain.Payment{
		OrderID:         order.ID,
		ChannelID:       1,
		ProviderType:    constants.PaymentProviderBepusdt,
		ChannelType:     constants.PaymentChannelTypeUsdtTrc20,
		InteractionMode: constants.PaymentInteractionRedirect,
		Amount:          money.FromDecimal(decimal.NewFromInt(88)),
		FeeRate:         money.FromDecimal(decimal.Zero),
		FeeAmount:       money.FromDecimal(decimal.Zero),
		Currency:        "CNY",
		Status:          constants.PaymentStatusPending,
		GatewayOrderNo:  "DJP501",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create payment failed: %v", err)
	}

	updated, err := svc.HandleCallback(PaymentCallbackInput{
		PaymentID:   payment.ID,
		OrderNo:     payment.GatewayOrderNo,
		ChannelID:   payment.ChannelID,
		Status:      constants.PaymentStatusPending,
		ProviderRef: "TRX-PENDING-1",
		Amount:      payment.Amount,
		Currency:    payment.Currency,
		PaidAt:      ptrTime(time.Now()),
	})
	if err != nil {
		t.Fatalf("HandleCallback should accept gateway order no, got: %v", err)
	}
	if updated == nil || updated.ID != payment.ID {
		t.Fatalf("expected updated payment")
	}
}

func TestHandleCallbackAcceptsGatewayOrderNoForWalletRecharge(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	payment, recharge := createWalletRechargeFixture(t, db, constants.PaymentStatusPending, constants.WalletRechargeStatusPending)

	payment.GatewayOrderNo = "DJP8801"
	if err := db.Save(payment).Error; err != nil {
		t.Fatalf("save payment gateway order no failed: %v", err)
	}

	input := buildWalletRechargeCallbackInput(payment, recharge, constants.PaymentStatusPending, "CALLBACK-PENDING-GATEWAY")
	input.OrderNo = payment.GatewayOrderNo

	updated, err := svc.HandleCallback(input)
	if err != nil {
		t.Fatalf("HandleCallback should accept recharge gateway order no, got: %v", err)
	}
	if updated == nil || updated.ID != payment.ID {
		t.Fatalf("expected updated payment")
	}
}

func TestCalculatePaymentAmountsKeepsChannelFeeOutOfUserPayment(t *testing.T) {
	tests := []struct {
		name        string
		baseAmount  string
		feeRate     string
		fixedFee    string
		customerFee bool
		wantPayment string
		wantFee     string
		wantPolicy  string
	}{
		{
			name:        "percentage and fixed fee",
			baseAmount:  "100.00",
			feeRate:     "2.00",
			fixedFee:    "1.00",
			wantPayment: "100.00",
			wantFee:     "3.00",
			wantPolicy:  constants.PaymentFeePolicyMerchantAbsorbed,
		},
		{
			name:        "rounds payment and fee independently",
			baseAmount:  "12.345",
			feeRate:     "1.50",
			fixedFee:    "0.10",
			wantPayment: "12.35",
			wantFee:     "0.29",
			wantPolicy:  constants.PaymentFeePolicyMerchantAbsorbed,
		},
		{
			name:        "customer surcharge compatibility mode",
			baseAmount:  "100.00",
			feeRate:     "2.00",
			fixedFee:    "1.00",
			customerFee: true,
			wantPayment: "103.00",
			wantFee:     "3.00",
			wantPolicy:  constants.PaymentFeePolicyCustomerSurcharge,
		},
		{
			name:        "zero fee",
			baseAmount:  "88.00",
			feeRate:     "0",
			fixedFee:    "0",
			wantPayment: "88.00",
			wantFee:     "0.00",
			wantPolicy:  constants.PaymentFeePolicyNone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paymentAmount, feeAmount, feePolicy := calculatePaymentAmounts(
				decimal.RequireFromString(tt.baseAmount),
				decimal.RequireFromString(tt.feeRate),
				decimal.RequireFromString(tt.fixedFee),
				tt.customerFee,
			)
			if got := paymentAmount.StringFixed(2); got != tt.wantPayment {
				t.Fatalf("payment amount want %s got %s", tt.wantPayment, got)
			}
			if got := feeAmount.StringFixed(2); got != tt.wantFee {
				t.Fatalf("fee amount want %s got %s", tt.wantFee, got)
			}
			if feePolicy != tt.wantPolicy {
				t.Fatalf("fee policy want %s got %s", tt.wantPolicy, feePolicy)
			}
		})
	}
}

func TestCreateOrderPaymentSendsBaseAmountToGatewayAndStoresMerchantFee(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()
	channel := &paymentdomain.PaymentChannel{
		Name:            "Merchant Fee Gateway",
		ProviderType:    constants.PaymentProviderOfficial,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionQR,
		FeeRate:         money.FromDecimal(decimal.RequireFromString("2.00")),
		FixedFee:        money.FromDecimal(decimal.RequireFromString("1.00")),
		ConfigJSON:      jsonmap.JSON{},
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create payment channel failed: %v", err)
	}
	order := &orderdomain.Order{
		OrderNo:                 "DJ-MERCHANT-FEE-ORDER",
		Status:                  constants.OrderStatusPendingPayment,
		Currency:                "CNY",
		OriginalAmount:          money.FromDecimal(decimal.NewFromInt(100)),
		DiscountAmount:          money.FromDecimal(decimal.Zero),
		PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		TotalAmount:             money.FromDecimal(decimal.NewFromInt(100)),
		WalletPaidAmount:        money.FromDecimal(decimal.Zero),
		OnlinePaidAmount:        money.FromDecimal(decimal.NewFromInt(100)),
		RefundedAmount:          money.FromDecimal(decimal.Zero),
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	var gatewayAmount money.Amount
	registerTestGateway(t, svc, channel.ProviderType, channel.ChannelType, emptyProviderRefProvider{
		onCreate: func(input paymentcontract.GatewayCreateInput) {
			gatewayAmount = input.Amount
		},
	})

	result, err := svc.CreatePayment(CreatePaymentInput{
		OrderID:   order.ID,
		ChannelID: channel.ID,
		Context:   context.Background(),
	})
	if err != nil {
		t.Fatalf("create payment failed: %v", err)
	}
	if result.Payment == nil {
		t.Fatal("expected payment result")
	}
	if got := gatewayAmount.StringFixed(2); got != "100.00" {
		t.Fatalf("gateway amount want 100.00 got %s", got)
	}
	if got := result.Payment.Amount.StringFixed(2); got != "100.00" {
		t.Fatalf("payment amount want 100.00 got %s", got)
	}
	if got := result.Payment.FeeAmount.StringFixed(2); got != "3.00" {
		t.Fatalf("merchant fee want 3.00 got %s", got)
	}
	if result.Payment.FeePolicy != constants.PaymentFeePolicyMerchantAbsorbed {
		t.Fatalf("fee policy want %s got %s", constants.PaymentFeePolicyMerchantAbsorbed, result.Payment.FeePolicy)
	}
}

func TestCreateWalletRechargeSendsRechargeAmountToGatewayAndStoresMerchantFee(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	now := time.Now()
	user := &userdomain.User{
		Email:        "merchant-fee-recharge@example.com",
		PasswordHash: "hash",
		Status:       constants.UserStatusActive,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}
	channel := &paymentdomain.PaymentChannel{
		Name:            "Merchant Fee Recharge Gateway",
		ProviderType:    constants.PaymentProviderOfficial,
		ChannelType:     constants.PaymentChannelTypeWechat,
		InteractionMode: constants.PaymentInteractionQR,
		FeeRate:         money.FromDecimal(decimal.RequireFromString("2.00")),
		FixedFee:        money.FromDecimal(decimal.RequireFromString("1.00")),
		ConfigJSON:      jsonmap.JSON{},
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create payment channel failed: %v", err)
	}

	var gatewayAmount money.Amount
	registerTestGateway(t, svc, channel.ProviderType, channel.ChannelType, emptyProviderRefProvider{
		onCreate: func(input paymentcontract.GatewayCreateInput) {
			gatewayAmount = input.Amount
		},
	})

	result, err := svc.CreateWalletRechargePayment(CreateWalletRechargePaymentInput{
		UserID:    user.ID,
		ChannelID: channel.ID,
		Amount:    money.FromDecimal(decimal.NewFromInt(100)),
		Currency:  "CNY",
		Context:   context.Background(),
	})
	if err != nil {
		t.Fatalf("create wallet recharge failed: %v", err)
	}
	if got := gatewayAmount.StringFixed(2); got != "100.00" {
		t.Fatalf("gateway amount want 100.00 got %s", got)
	}
	if got := result.Payment.Amount.StringFixed(2); got != "100.00" {
		t.Fatalf("payment amount want 100.00 got %s", got)
	}
	if got := result.Payment.FeeAmount.StringFixed(2); got != "3.00" {
		t.Fatalf("merchant fee want 3.00 got %s", got)
	}
	if result.Payment.FeePolicy != constants.PaymentFeePolicyMerchantAbsorbed {
		t.Fatalf("fee policy want %s got %s", constants.PaymentFeePolicyMerchantAbsorbed, result.Payment.FeePolicy)
	}
	if got := result.Recharge.Amount.StringFixed(2); got != "100.00" {
		t.Fatalf("recharge amount want 100.00 got %s", got)
	}
	if got := result.Recharge.PayableAmount.StringFixed(2); got != "100.00" {
		t.Fatalf("recharge payable amount want 100.00 got %s", got)
	}
}

func createFeePolicyOrderFixture(t *testing.T, db *gorm.DB, channelName, orderNo string) (*paymentdomain.PaymentChannel, *orderdomain.Order) {
	t.Helper()
	now := time.Now()
	channel := &paymentdomain.PaymentChannel{
		Name: channelName, ProviderType: constants.PaymentProviderOfficial,
		ChannelType: constants.PaymentChannelTypeWechat, InteractionMode: constants.PaymentInteractionQR,
		FeeRate: money.FromDecimal(decimal.RequireFromString("2.00")), FixedFee: money.FromDecimal(decimal.RequireFromString("1.00")),
		ConfigJSON: jsonmap.JSON{}, IsActive: true, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("create payment channel failed: %v", err)
	}
	order := &orderdomain.Order{
		OrderNo: orderNo, Status: constants.OrderStatusPendingPayment, Currency: "CNY",
		OriginalAmount: money.FromDecimal(decimal.NewFromInt(100)), TotalAmount: money.FromDecimal(decimal.NewFromInt(100)),
		DiscountAmount: money.FromDecimal(decimal.Zero), PromotionDiscountAmount: money.FromDecimal(decimal.Zero),
		WalletPaidAmount: money.FromDecimal(decimal.Zero), OnlinePaidAmount: money.FromDecimal(decimal.NewFromInt(100)),
		RefundedAmount: money.FromDecimal(decimal.Zero), CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}
	return channel, order
}

func TestCreateOrderPaymentSnapshotsCustomerSurchargeCompatibilityMode(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	if _, err := svc.settingService.Update(constants.SettingKeyPaymentConfig, map[string]interface{}{
		constants.SettingFieldCustomerFeeEnabled: true,
	}); err != nil {
		t.Fatalf("enable customer fee compatibility mode: %v", err)
	}
	channel, order := createFeePolicyOrderFixture(t, db, "Customer Fee Gateway", "DJ-CUSTOMER-FEE")

	var gatewayAmount money.Amount
	registerTestGateway(t, svc, channel.ProviderType, channel.ChannelType, emptyProviderRefProvider{onCreate: func(input paymentcontract.GatewayCreateInput) {
		gatewayAmount = input.Amount
	}})
	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil {
		t.Fatalf("create customer fee payment failed: %v", err)
	}
	if got := gatewayAmount.StringFixed(2); got != "103.00" {
		t.Fatalf("gateway amount want 103.00 got %s", got)
	}
	if result.Payment.FeePolicy != constants.PaymentFeePolicyCustomerSurcharge {
		t.Fatalf("fee policy want %s got %s", constants.PaymentFeePolicyCustomerSurcharge, result.Payment.FeePolicy)
	}
}

func TestCreateOrderPaymentSupersedesLegacyFeeLinkByDefault(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	channel, order := createFeePolicyOrderFixture(t, db, "Legacy Replacement Gateway", "DJ-LEGACY-REPLACE")
	now := time.Now()
	legacy := &paymentdomain.Payment{
		OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType,
		ChannelType: channel.ChannelType, InteractionMode: channel.InteractionMode,
		Amount: money.FromDecimal(decimal.NewFromInt(103)), FeeRate: channel.FeeRate, FixedFee: channel.FixedFee,
		FeeAmount: money.FromDecimal(decimal.NewFromInt(3)), FeePolicy: constants.PaymentFeePolicyLegacyCustomerSurcharge,
		Currency: "CNY", Status: constants.PaymentStatusPending, QRCode: "legacy-fee-link", CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(legacy).Error; err != nil {
		t.Fatalf("create legacy payment failed: %v", err)
	}
	registerTestGateway(t, svc, channel.ProviderType, channel.ChannelType, emptyProviderRefProvider{})

	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil {
		t.Fatalf("replace legacy payment failed: %v", err)
	}
	if result.Payment.ID == legacy.ID {
		t.Fatal("legacy fee payment should be replaced")
	}
	if result.Payment.FeePolicy != constants.PaymentFeePolicyMerchantAbsorbed || result.Payment.Amount.StringFixed(2) != "100.00" {
		t.Fatalf("unexpected replacement payment: %+v", result.Payment)
	}
	var storedLegacy paymentdomain.Payment
	if err := db.First(&storedLegacy, legacy.ID).Error; err != nil {
		t.Fatalf("reload legacy payment failed: %v", err)
	}
	if storedLegacy.Status != constants.PaymentStatusExpired || storedLegacy.SupersededAt == nil || storedLegacy.SupersededByPaymentID == nil || *storedLegacy.SupersededByPaymentID != result.Payment.ID {
		t.Fatalf("legacy payment was not superseded correctly: %+v", storedLegacy)
	}
}

func TestCreateOrderPaymentKeepsLegacyFeeLinkWhenReplacementGatewayFails(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	channel, order := createFeePolicyOrderFixture(t, db, "Failed Legacy Replacement Gateway", "DJ-LEGACY-REPLACE-FAIL")
	now := time.Now()
	legacy := &paymentdomain.Payment{
		OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType,
		ChannelType: channel.ChannelType, InteractionMode: channel.InteractionMode,
		Amount: money.FromDecimal(decimal.NewFromInt(103)), FeeRate: channel.FeeRate, FixedFee: channel.FixedFee,
		FeeAmount: money.FromDecimal(decimal.NewFromInt(3)), FeePolicy: constants.PaymentFeePolicyLegacyCustomerSurcharge,
		Currency: "CNY", Status: constants.PaymentStatusPending, QRCode: "legacy-fee-link", CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(legacy).Error; err != nil {
		t.Fatalf("create legacy payment failed: %v", err)
	}
	registerTestGateway(t, svc, channel.ProviderType, channel.ChannelType, emptyProviderRefProvider{createErr: errors.New("gateway unavailable")})

	if _, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()}); err == nil {
		t.Fatal("expected replacement gateway failure")
	}
	var storedLegacy paymentdomain.Payment
	if err := db.First(&storedLegacy, legacy.ID).Error; err != nil {
		t.Fatalf("reload legacy payment failed: %v", err)
	}
	if storedLegacy.Status != constants.PaymentStatusPending || storedLegacy.SupersededAt != nil || storedLegacy.SupersededByPaymentID != nil {
		t.Fatalf("failed replacement must leave legacy payment usable: %+v", storedLegacy)
	}
}

func TestCreateOrderPaymentCanReuseLegacyFeeLinkUntilExpiry(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	if _, err := svc.settingService.Update(constants.SettingKeyPaymentConfig, map[string]interface{}{
		constants.SettingFieldReuseLegacyOrderFeePayment: true,
	}); err != nil {
		t.Fatalf("enable legacy payment reuse: %v", err)
	}
	channel, order := createFeePolicyOrderFixture(t, db, "Legacy Reuse Gateway", "DJ-LEGACY-REUSE")
	now := time.Now()
	legacy := &paymentdomain.Payment{
		OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType,
		ChannelType: channel.ChannelType, InteractionMode: channel.InteractionMode,
		Amount: money.FromDecimal(decimal.NewFromInt(103)), FeeRate: channel.FeeRate, FixedFee: channel.FixedFee,
		FeeAmount: money.FromDecimal(decimal.NewFromInt(3)), FeePolicy: constants.PaymentFeePolicyLegacyCustomerSurcharge,
		Currency: "CNY", Status: constants.PaymentStatusPending, QRCode: "legacy-fee-link", CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(legacy).Error; err != nil {
		t.Fatalf("create legacy payment failed: %v", err)
	}

	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil {
		t.Fatalf("reuse legacy payment failed: %v", err)
	}
	if result.Payment.ID != legacy.ID || result.Payment.FeePolicy != constants.PaymentFeePolicyLegacyCustomerSurcharge {
		t.Fatalf("legacy payment was not reused: %+v", result.Payment)
	}
}

func TestSupersededPaymentLateSuccessIsRecordedWithoutDuplicateFulfillment(t *testing.T) {
	svc, db := setupPaymentServiceWalletTest(t)
	channel, order := createFeePolicyOrderFixture(t, db, "Late Callback Gateway", "DJ-LATE-CALLBACK")
	now := time.Now()
	replacement := &paymentdomain.Payment{
		OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType, ChannelType: channel.ChannelType,
		InteractionMode: channel.InteractionMode, Amount: money.FromDecimal(decimal.NewFromInt(100)),
		FeeAmount: money.FromDecimal(decimal.NewFromInt(3)), FeePolicy: constants.PaymentFeePolicyMerchantAbsorbed,
		Currency: "CNY", Status: constants.PaymentStatusPending, QRCode: "replacement-link", CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(replacement).Error; err != nil {
		t.Fatalf("create replacement payment failed: %v", err)
	}
	supersededAt := now.Add(-time.Minute)
	superseded := &paymentdomain.Payment{
		OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType, ChannelType: channel.ChannelType,
		InteractionMode: channel.InteractionMode, Amount: money.FromDecimal(decimal.NewFromInt(103)),
		FeeAmount: money.FromDecimal(decimal.NewFromInt(3)), FeePolicy: constants.PaymentFeePolicyLegacyCustomerSurcharge,
		Currency: "CNY", Status: constants.PaymentStatusExpired, QRCode: "legacy-link", ExpiredAt: &supersededAt,
		SupersededAt: &supersededAt, SupersededByPaymentID: &replacement.ID, CreatedAt: now.Add(-time.Hour), UpdatedAt: supersededAt,
	}
	if err := db.Create(superseded).Error; err != nil {
		t.Fatalf("create superseded payment failed: %v", err)
	}

	oldSuccess, err := svc.HandleCallback(PaymentCallbackInput{
		PaymentID: superseded.ID, OrderNo: order.OrderNo, ChannelID: channel.ID,
		Status: constants.PaymentStatusSuccess, Amount: superseded.Amount, Currency: "CNY", ProviderRef: "late-old-success",
	})
	if err != nil {
		t.Fatalf("handle superseded success failed: %v", err)
	}
	if oldSuccess.ExceptionCode != constants.PaymentExceptionSupersededSucceeded {
		t.Fatalf("superseded success exception = %q", oldSuccess.ExceptionCode)
	}
	var storedOrder orderdomain.Order
	if err := db.First(&storedOrder, order.ID).Error; err != nil {
		t.Fatalf("reload paid order failed: %v", err)
	}
	if storedOrder.Status != constants.OrderStatusPaid || storedOrder.PaidAt == nil {
		t.Fatalf("superseded payment did not fulfill pending order: %+v", storedOrder)
	}
	var expiredReplacement paymentdomain.Payment
	if err := db.First(&expiredReplacement, replacement.ID).Error; err != nil {
		t.Fatalf("reload replacement payment failed: %v", err)
	}
	if expiredReplacement.Status != constants.PaymentStatusExpired {
		t.Fatalf("replacement link should expire after old success: %+v", expiredReplacement)
	}

	duplicate, err := svc.HandleCallback(PaymentCallbackInput{
		PaymentID: replacement.ID, OrderNo: order.OrderNo, ChannelID: channel.ID,
		Status: constants.PaymentStatusSuccess, Amount: replacement.Amount, Currency: "CNY", ProviderRef: "late-replacement-success",
	})
	if err != nil {
		t.Fatalf("handle duplicate success failed: %v", err)
	}
	if duplicate.Status != constants.PaymentStatusSuccess || duplicate.ExceptionCode != constants.PaymentExceptionDuplicateSucceeded {
		t.Fatalf("duplicate payment was not flagged: %+v", duplicate)
	}
}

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
	f.svc.xrpayReviewKey = []byte("fixture-secret")
	in.Storefront = true
	if g, err := f.svc.PrepareCheckoutGuard(f.channel.ID, true); err != nil || g != nil {
		t.Fatal("review must not preclaim", err)
	}
	q, err := f.svc.CreatePayment(in)
	if err != nil || q.XRPayReview == nil || q.XRPayReview.Amount != "128.88" {
		t.Fatal("wrong review amount", err)
	}
	var before walletdomain.Account
	if err = f.db.Where("user_id = ?", user.ID).First(&before).Error; err != nil || !before.Balance.Decimal.Equal(credit.Decimal) {
		t.Fatal("review debited wallet")
	}
	in.XRPayToken = reviewedToken(t, f, q.XRPayReview, in.OrderID, "128.88")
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

func reviewedToken(t *testing.T, f *xrpayFixture, q *paymentdomain.XRPayReview, id uint, net string) string {
	t.Helper()
	o, err := f.svc.orderRepo.GetByID(id)
	if err != nil || o == nil {
		t.Fatal(err)
	}
	return f.svc.signXRPayReview(o, *q, decimal.RequireFromString(net), time.Now().Add(-4*time.Second).UnixMilli())
}

func TestXRPayCheckoutClaimsOnlyAfterConfirmation(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.svc.xrpayReviewKey = []byte("fixture-secret")
	if g, e := f.svc.PrepareCheckoutGuard(f.channel.ID, false); e != nil || g != nil {
		t.Fatal("premature amount claim", e)
	}
	if g, e := f.svc.PrepareCheckoutGuard(0, false); e != nil || g != nil {
		t.Fatal("unexpected guard", e)
	}
	a, b := f.order("FIRST"), f.order("SECOND")
	a.Storefront, b.Storefront = true, true
	quote := func(in CreatePaymentInput) *paymentdomain.XRPayReview {
		r, e := f.svc.CreatePayment(in)
		if e != nil || r == nil || r.XRPayReview == nil || r.Payment != nil || r.OrderPaid || r.XRPayReview.OrderNo == "" || r.XRPayReview.Amount != "128.88" {
			t.Fatal("expected an unreserved quote", e)
		}
		return r.XRPayReview
	}
	qa, qb := quote(a), quote(b)
	a.XRPayToken = qa.Token
	quote(a) // too early
	a.XRPayToken = reviewedToken(t, f, qb, b.OrderID, "128.88")
	quote(a) // another order
	a.XRPayToken += "x"
	quote(a) // modified
	for _, row := range []any{&paymentdomain.XRPayAmountHold{}, &paymentdomain.Payment{}} {
		var n int64
		if e := f.db.Model(row).Count(&n).Error; e != nil || n != 0 || f.g.created != 0 {
			t.Fatal("quote leaked payment or hold", e, n)
		}
	}
	a.XRPayToken = reviewedToken(t, f, qa, a.OrderID, "128.88")
	b.XRPayToken = reviewedToken(t, f, qb, b.OrderID, "128.88")
	p := f.checkoutInput("FIRST", a)
	if _, err := f.svc.CreatePayment(b); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatal("second payer was not blocked", err)
	}
	if next := f.checkoutInput("FIRST", a); next.ID != p.ID || f.g.created != 1 {
		t.Fatal("duplicate confirmation")
	}
	f.notify(p, "POST", "", "", "success")
	f.checkoutInput("SECOND", b)
	if f.g.created != 2 {
		t.Fatal("retry after payment failed")
	}
}

func TestXRPayReviewRejectsStaleAmountOrExpiredOrder(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.svc.xrpayReviewKey = []byte("fixture-secret")
	in := f.order("REVIEW")
	in.Storefront = true
	quote, err := f.svc.CreatePayment(in)
	if err != nil || quote == nil || quote.XRPayReview == nil {
		t.Fatal("missing quote", err)
	}
	order, err := f.svc.orderRepo.GetByID(in.OrderID)
	if err != nil || order == nil {
		t.Fatal(err)
	}
	in.XRPayToken = f.svc.signXRPayReview(order, *quote.XRPayReview, order.TotalAmount.Decimal, time.Now().Add(-16*time.Minute).UnixMilli())
	if r, e := f.svc.CreatePayment(in); e != nil || r == nil || r.XRPayReview == nil || r.Payment != nil || f.g.created != 0 {
		t.Fatal("stale quote must restart the review", e)
	}
	in.XRPayToken = reviewedToken(t, f, quote.XRPayReview, in.OrderID, "128.88")
	if err = f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("total_amount", "128.89").Error; err != nil {
		t.Fatal(err)
	}
	updated, err := f.svc.CreatePayment(in)
	if err != nil || updated == nil || updated.XRPayReview == nil || updated.XRPayReview.Amount != "128.89" || updated.Payment != nil || f.g.created != 0 {
		t.Fatal("a changed amount must be confirmed again", err)
	}
	in.XRPayToken = reviewedToken(t, f, updated.XRPayReview, in.OrderID, "128.89")
	if err = f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("expires_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.CreatePayment(in); err == nil || f.g.created != 0 {
		t.Fatal("expired order issued a code")
	}
	var holds int64
	if err = f.db.Model(&paymentdomain.XRPayAmountHold{}).Count(&holds).Error; err != nil || holds != 0 {
		t.Fatal("unconfirmed amounts must remain free", err)
	}
}

func TestXRPayAmountDeadlineAfterReview(t *testing.T) {
	for _, remaining := range []time.Duration{9 * time.Minute, 2 * time.Minute} {
		t.Run(remaining.String(), func(t *testing.T) {
			f := newXRPayFixture(t, constants.PaymentInteractionQR)
			f.svc.xrpayReviewKey = []byte("fixture-secret")
			in := f.order("HOLD")
			in.Storefront = true
			deadline := time.Now().Truncate(time.Second).Add(remaining)
			if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("expires_at", deadline).Error; err != nil {
				t.Fatal(err)
			}
			quote, err := f.svc.CreatePayment(in)
			if err != nil || quote == nil || quote.XRPayReview == nil {
				t.Fatal("missing quote", err)
			}
			in.XRPayToken = reviewedToken(t, f, quote.XRPayReview, in.OrderID, "128.88")
			before := time.Now()
			payment := f.checkoutInput("HOLD", in)
			after := time.Now()
			var hold paymentdomain.XRPayAmountHold
			if err = f.db.Where("payment_id = ?", payment.ID).First(&hold).Error; err != nil {
				t.Fatal(err)
			}
			until := payment.CreatedAt.Add(5 * time.Minute)
			if !hold.Until.Equal(until) || hold.Until.Before(before.Add(5*time.Minute)) || hold.Until.After(after.Add(5*time.Minute)) {
				t.Fatal("hold must be exactly five minutes from confirmation", hold.Until)
			}
			want := until
			if deadline.Before(want) {
				want = deadline
			}
			if payment.ExpiredAt == nil || !payment.ExpiredAt.Equal(want) {
				t.Fatal("incorrect payment deadline", payment.ExpiredAt, want)
			}
			current, err := f.svc.orderRepo.GetByID(in.OrderID)
			if err != nil || current == nil || current.ExpiresAt == nil || !current.ExpiresAt.Equal(deadline) {
				t.Fatal("changed the product order deadline", err)
			}
			last, err := f.svc.paymentRepo.GetLatestPendingByOrder(in.OrderID, want.Add(-time.Second))
			if err != nil || last == nil || last.ExpiredAt == nil || !last.ExpiredAt.Equal(want) {
				t.Fatal("latest payment lost the shorter deadline", err)
			}
			if expired, err := f.svc.paymentRepo.GetLatestPendingByOrder(in.OrderID, want); err != nil || expired != nil {
				t.Fatal("expired QR still offered", err)
			}
		})
	}
}

func TestXRPayReassignAfterFiveMinutesWhileProductOrderOpen(t *testing.T) {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	in := f.order("OLD")
	orderEnd := time.Now().Add(10 * time.Minute)
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("expires_at", orderEnd).Error; err != nil {
		t.Fatal(err)
	}
	first := f.checkoutInput("OLD", in)
	other := f.order("NEW")
	if _, err := f.svc.CreatePayment(other); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatal("amount was not protected before expiry", err)
	}
	// Advance the payment and the hold together without canceling the order.
	past := time.Now().Add(-time.Second)
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", first.ID).Updates(map[string]any{
		"created_at": past.Add(-5 * time.Minute), "expired_at": past,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&paymentdomain.XRPayAmountHold{}).Where("payment_id=?", first.ID).Update("until", past).Error; err != nil {
		t.Fatal(err)
	}
	next := f.checkoutInput("NEW", other)
	f.notify(first, "POST", "", "", "success")
	f.check(first, constants.OrderStatusPendingPayment, 0)
	f.check(next, constants.OrderStatusPendingPayment, 0)
	saved, err := f.svc.paymentRepo.GetByID(first.ID)
	if err != nil || saved == nil || saved.ExceptionCode == "" || saved.XRPayReceiptHash == nil {
		t.Fatal("late receipt must be recorded for manual review", err)
	}
	if _, err := f.svc.CreatePayment(in); !errors.Is(err, paymentdomain.ErrXRPayAmountBusy) {
		t.Fatal("late receipt freed the new customer's hold", err)
	}
	f.notify(next, "POST", "", "", "success")
	f.check(next, constants.OrderStatusPaid, 1)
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

func flexFixture(t *testing.T) *xrpayFixture {
	f := newXRPayFixture(t, constants.PaymentInteractionQR)
	f.svc.xrpayConcurrency = true
	f.svc.xrpayReviewKey = []byte("fixture-key")
	f.channel.FeeRate = money.FromDecimal(decimal.RequireFromString("0.60"))
	f.channel.ConfigJSON["xrpay_trade_dedup"] = true
	f.channel.ConfigJSON["customer_fee_enabled"] = true
	if err := f.db.Save(f.channel).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.AutoMigrate(&paymentdomain.XRPayCheckout{}, &paymentdomain.XRPayWaiter{}); err != nil {
		t.Fatal(err)
	}
	return f
}

func flexInput(f *xrpayFixture, no int, amount string) CreatePaymentInput {
	f.t.Helper()
	f.g.amount = amount
	in := f.order(fmt.Sprintf("SIM-%d", no))
	in.Storefront = true
	in.ClientIP = fmt.Sprintf("192.0.2.%d", no)
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Updates(map[string]any{"guest_email": fmt.Sprintf("buyer%d@example.invalid", no), "expires_at": time.Now().Add(15 * time.Minute)}).Error; err != nil {
		f.t.Fatal(err)
	}
	return in
}
func issueFlex(f *xrpayFixture, in CreatePaymentInput, exact string) *paymentdomain.Payment {
	f.t.Helper()
	f.g.amount = exact
	f.g.quote = exact
	got, err := f.svc.CreatePayment(in)
	if err != nil || got == nil || got.Payment == nil || got.Payment.Amount.Decimal.StringFixed(2) != exact || !got.Payment.XRPayFlex {
		f.t.Fatalf("expected issued %s, got %+v, err %v", exact, got, err)
	}
	return got.Payment
}
func flexState(f *xrpayFixture, in CreatePaymentInput, want string) *paymentdomain.XRPayState {
	f.t.Helper()
	got, err := f.svc.CreatePayment(in)
	if err != nil || got == nil || got.Payment != nil || got.XRPayState == nil || got.XRPayState.State != want {
		f.t.Fatalf("expected %s, got %+v, err %v", want, got, err)
	}
	return got.XRPayState
}
func expireFlex(f *xrpayFixture, id uint) {
	if err := f.db.Model(&paymentdomain.XRPayAmountHold{}).Where("payment_id=?", id).Update("until", time.Now().Add(-time.Second)).Error; err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", id).Update("expired_at", time.Now().Add(-time.Minute)).Error; err != nil {
		f.t.Fatal(err)
	}
}

func TestXRPayFlexFIFOAndResumption(t *testing.T) {
	f := flexFixture(t)
	var ids []uint
	for i := 0; i < 6; i++ {
		in := flexInput(f, i+1, "100.00")
		price := fmt.Sprintf("100.%02d", 60-i)
		p := issueFlex(f, in, price)
		if p.XRPayStep != -i || !paymentCoveredOrderAmount(p, p.Amount.Decimal).Equal(decimal.NewFromInt(100)) {
			t.Fatal("net changed")
		}
		ids = append(ids, p.ID)
		same := issueFlex(f, in, price)
		if same.ID != p.ID || !same.ExpiredAt.Equal(*p.ExpiredAt) {
			t.Fatal("extended on reload")
		}
	}
	a := flexInput(f, 7, "100.00")
	b := flexInput(f, 8, "100.00")
	if flexState(f, a, "waiting").Position != 1 || flexState(f, b, "waiting").Position != 2 {
		t.Fatal("queue position")
	}
	expireFlex(f, ids[2])
	b.XRPayAction = &paymentdomain.XRPayAction{Action: "poll"}
	flexState(f, b, "waiting")
	a.XRPayAction = b.XRPayAction
	first := flexState(f, a, "ready")
	if first.Amount != "100.58" || !first.Until.Equal(*flexState(f, a, "ready").Until) || f.g.created != 6 {
		t.Fatal("offer changed on poll")
	}
	a.XRPayAction = &paymentdomain.XRPayAction{Action: "accept"}
	now := issueFlex(f, a, "100.58")
	if now.ID == ids[2] || f.g.created != 7 {
		t.Fatal("admission failed")
	}
	b.XRPayAction = &paymentdomain.XRPayAction{Action: "leave"}
	flexState(f, b, "left")
	b.XRPayAction = &paymentdomain.XRPayAction{Action: "accept"}
	flexState(f, b, "left")
}
func TestXRPayFlexSmallAndGlobal(t *testing.T) {
	f := flexFixture(t)
	issueFlex(f, flexInput(f, 1, "1"), "1.01")
	issueFlex(f, flexInput(f, 2, "1"), "1.00")
	flexState(f, flexInput(f, 3, "1"), "waiting")
	issueFlex(f, flexInput(f, 4, "100"), "100.60")
	issueFlex(f, flexInput(f, 5, "100.01"), "100.61")
	issueFlex(f, flexInput(f, 6, "100.01"), "100.59")
}
func forRenew(f *xrpayFixture, in CreatePaymentInput, p *paymentdomain.Payment) CreatePaymentInput {
	f.t.Helper()
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", p.ID).Update("expired_at", time.Now().Add(45*time.Second)).Error; err != nil {
		f.t.Fatal(err)
	}
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "quote", PaymentID: p.ID}
	q := flexState(f, in, "quote")
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "renew", PaymentID: p.ID, Amount: q.Amount, Token: q.Token}
	return in
}
func TestXRPayFlexRenewAndLateReceipt(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	p := issueFlex(f, in, "100.60")
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "quote", PaymentID: p.ID}
	if _, err := f.svc.CreatePayment(in); err == nil {
		t.Fatal("too early")
	}
	in = forRenew(f, in, p)
	bad := *in.XRPayAction
	bad.Amount = "100.01"
	forged := in
	forged.XRPayAction = &bad
	if _, err := f.svc.CreatePayment(forged); err == nil {
		t.Fatal("tamper")
	}
	f.g.reply = map[string]any{"status": 0, "money": "100.60"}
	p2 := issueFlex(f, in, "100.61")
	if p2.XRPayRestart != 1 || p2.XRPayStep != 1 || p2.FeeAmount.String() != "0.61" {
		t.Fatal("surcharge")
	}
	if _, err := f.svc.CreatePayment(in); err == nil {
		t.Fatal("replay")
	}
	f.g.reply = nil
	f.g.amount = "100.60"
	got, err := f.svc.CapturePayment(CapturePaymentInput{PaymentID: p.ID, Context: t.Context()})
	if err != nil || got.ExceptionCode == "" || len(f.q.orders) != 0 {
		t.Fatal("late notification shipped", err)
	}
	f.g.amount = "100.61"
	for range 2 {
		fresh, e := f.svc.CapturePayment(CapturePaymentInput{PaymentID: p2.ID, Context: t.Context()})
		if e != nil || fresh == nil || fresh.Status != constants.PaymentStatusSuccess || fresh.ExceptionCode != "" || len(f.q.orders) != 1 {
			t.Fatal("new amount should ship just once", e, len(f.q.orders))
		}
	}
}
func TestXRPayFlexAlreadyPaid(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	p := issueFlex(f, in, "100.60")
	in = forRenew(f, in, p)
	got, err := f.svc.CreatePayment(in)
	if err != nil || !got.OrderPaid || f.g.created != 1 || len(f.q.orders) != 1 {
		t.Fatal("duplicated", err)
	}
}

// Routes every request to the offline fixture, including parallel creations.
type flexGateway struct {
	mu      sync.Mutex
	fixture *xrpayOfflineGateway
}

func (m *flexGateway) RoundTrip(r *http.Request) (*http.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	if r.Method == "POST" {
		m.fixture.amount = r.PostForm.Get("money")
		m.fixture.quote = m.fixture.amount
	}
	return m.fixture.RoundTrip(r)
}

func TestXRPayFlexParallel(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprintf("same_order_%t", same), func(t *testing.T) {
			f := flexFixture(t)
			sql, _ := f.db.DB()
			sql.SetMaxOpenConns(1)
			http.DefaultTransport = &flexGateway{fixture: f.g}
			n := 12
			var inputs []CreatePaymentInput
			for i := 1; i <= n; i++ {
				if same && i > 1 {
					inputs = append(inputs, inputs[0])
				} else {
					inputs = append(inputs, flexInput(f, i, "100"))
				}
			}
			type outcome struct {
				r   *CreatePaymentResult
				err error
			}
			start := make(chan struct{})
			end := make(chan outcome, n)
			for _, in := range inputs {
				go func() { <-start; res, err := f.svc.CreatePayment(in); end <- outcome{res, err} }()
			}
			close(start)
			amounts := map[string]uint{}
			queued := 0
			for range n {
				v := <-end
				if v.err != nil || v.r == nil {
					t.Fatal(v.err)
				}
				if v.r.Payment != nil {
					p := v.r.Payment
					key := p.Amount.String()
					if id := amounts[key]; id != 0 && id != p.ID {
						t.Fatal("duplicate", key)
					}
					amounts[key] = p.ID
				} else if v.r.XRPayState != nil && v.r.XRPayState.State == "waiting" {
					queued++
				} else if !same || v.r.XRPayState == nil || v.r.XRPayState.State != "processing" {
					t.Fatalf("unexpected result %+v", v.r)
				}
			}
			if same && (len(amounts) != 1 || f.g.created != 1) || !same && (len(amounts) != 6 || f.g.created != 6 || queued != 6) {
				t.Fatal(amounts, queued, f.g.created)
			}
		})
	}
}
func TestXRPayFlexLimits(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	old := issueFlex(f, in, "100.60")
	in2 := flexInput(f, 2, "100")
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in2.OrderID).Update("guest_email", "buyer1@example.invalid").Error; err != nil {
		t.Fatal(err)
	}
	flexState(f, in2, "limited")
	in = forRenew(f, in, old)
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", old.ID).Update("xr_pay_restart", 18).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePayment(in); err == nil {
		t.Fatal("19th renewal allowed")
	}
	if f.g.created != 1 {
		t.Fatal("attempt limit ignored")
	}
}
func TestXRPayFlexRepriceAndRelease(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	old := issueFlex(f, in, "100.60")
	in = forRenew(f, in, old)
	occupied := issueFlex(f, flexInput(f, 2, "100.01"), "100.61")
	f.g.reply = map[string]any{"status": 0, "money": "100.60"}
	q := flexState(f, in, "quote")
	if q.Amount != "100.62" || q.Token == in.XRPayAction.Token || f.g.created != 2 {
		t.Fatal("stale quote charged")
	}
	expireFlex(f, occupied.ID)
	in.XRPayAction.Amount = q.Amount
	in.XRPayAction.Token = q.Token
	if q = flexState(f, in, "quote"); q.Amount != "100.61" {
		t.Fatal("did not reuse first free price")
	}
	f.g.unavailable = true
	if _, err := f.svc.CreatePayment(in); err == nil || f.g.created != 2 {
		t.Fatal("gateway failed open")
	}
}
func TestXRPayFlexSharedIPAndOwnership(t *testing.T) {
	f := flexFixture(t)
	first := flexInput(f, 1, "100")
	p := issueFlex(f, first, "100.60")
	second := flexInput(f, 2, "100")
	second.ClientIP = first.ClientIP
	other := issueFlex(f, second, "100.59")
	if other.ID == p.ID {
		t.Fatal("leaked same IP")
	}
	third := flexInput(f, 3, "100")
	third.ClientIP = first.ClientIP
	flexState(f, third, "limited")
	first.ClientIP = "198.51.100.11"
	if issueFlex(f, first, "100.60").ID != p.ID {
		t.Fatal("lost payment after network change")
	}
	hold := paymentdomain.XRPayAmountHold{}
	if err := f.db.Where("payment_id=?", p.ID).First(&hold).Error; err != nil || strings.Contains(hold.Actor, "buyer") || hold.Until.Sub(*p.ExpiredAt) < time.Minute {
		t.Fatal("invalid protection window", err)
	}
}

func TestXRPayFlexAcceptsOnlyVerifiedDiscount(t *testing.T) {
	f := flexFixture(t)
	issueFlex(f, flexInput(f, 1, "100"), "100.60")
	b := issueFlex(f, flexInput(f, 2, "100"), "100.59")
	f.g.amount = "100.60"
	if got, err := f.svc.CapturePayment(CapturePaymentInput{PaymentID: b.ID, Context: t.Context()}); err == nil && got != nil && got.Status == constants.PaymentStatusSuccess || len(f.q.orders) > 0 {
		t.Fatal("wrong total shipped")
	}
	f.g.amount = "100.59"
	for range 2 {
		got, err := f.svc.CapturePayment(CapturePaymentInput{PaymentID: b.ID, Context: t.Context()})
		if err != nil || got == nil || got.ExceptionCode != "" || got.XRPayReceiptHash == nil || len(f.q.orders) != 1 {
			t.Fatal("discounted payment", err, len(f.q.orders))
		}
	}
	issueFlex(f, flexInput(f, 3, "100"), "100.59")
}
func TestXRPayFlexStaleProviderCannotRevive(t *testing.T) {
	f := flexFixture(t)
	p := issueFlex(f, flexInput(f, 1, "100"), "100.60")
	if _, err := f.svc.paymentRepo.SupersedePendingByOrderID(p.OrderID, p.ID+1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.finalizeXRCreation(p); err == nil {
		t.Fatal("revived superseded QR")
	}
	got, err := f.svc.paymentRepo.GetByID(p.ID)
	if err != nil || got.SupersededAt == nil || got.Status != constants.PaymentStatusExpired {
		t.Fatal("lost tombstone", err)
	}
}
func TestXRPayFlexOfferExpiryAndCooldown(t *testing.T) {
	f := flexFixture(t)
	a := flexInput(f, 1, "1")
	first := issueFlex(f, a, "1.01")
	second := issueFlex(f, flexInput(f, 2, "1"), "1.00")
	b := flexInput(f, 3, "1")
	c := flexInput(f, 4, "1")
	flexState(f, b, "waiting")
	flexState(f, c, "waiting")
	expireFlex(f, second.ID)
	b.XRPayAction = &paymentdomain.XRPayAction{Action: "poll"}
	flexState(f, b, "ready")
	if err := f.db.Model(&paymentdomain.XRPayWaiter{}).Where("order_id=?", b.OrderID).Update("until", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	b.XRPayAction.Action = "accept"
	flexState(f, b, "left")
	c.XRPayAction = &paymentdomain.XRPayAction{Action: "poll"}
	if flexState(f, c, "ready").Amount != "1.00" {
		t.Fatal("abandoned offer was not handed off")
	}
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", first.ID).Update("expired_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	flexState(f, a, "limited")
	if f.g.created != 2 {
		t.Fatal("queue or cool-down created gateway request")
	}
}

func TestXRPayFlexAllRestartAttempts(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("expires_at", time.Now().Add(2*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	p := issueFlex(f, in, "100.60")
	for i := 1; i <= 18; i++ {
		// Move previous reservations beyond their protection window. The currently
		// displayed amount remains protected even though the QR image is fixed.
		if err := f.db.Model(&paymentdomain.XRPayAmountHold{}).Where("order_id=? AND payment_id<>?", p.OrderID, p.ID).Update("until", time.Now().Add(-time.Second)).Error; err != nil {
			t.Fatal(err)
		}
		in = forRenew(f, in, p)
		f.g.reply = map[string]any{"status": 0, "money": p.Amount.Decimal.StringFixed(2)}
		want := "100.61"
		if i%2 == 0 {
			want = "100.62"
		}
		p = issueFlex(f, in, want)
		if p.XRPayRestart != i {
			t.Fatalf("attempt %d reported %d", i, p.XRPayRestart)
		}
	}
	if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", p.ID).Update("expired_at", time.Now().Add(40*time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "quote", PaymentID: p.ID}
	if _, err := f.svc.CreatePayment(in); err == nil || f.g.created != 19 {
		t.Fatal("19th renewal")
	}
}
func TestXRPayFlexUpperBandFull(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	p := issueFlex(f, in, "100.60")
	for i := 1; i <= 9; i++ {
		issueFlex(f, flexInput(f, i+1, fmt.Sprintf("100.%02d", i)), fmt.Sprintf("100.%02d", 60+i))
	}
	renew := forRenew(f, in, p)
	if renew.XRPayAction.Amount != "100.70" {
		t.Fatal("wrong ceiling")
	}
	issueFlex(f, flexInput(f, 11, "100.10"), "100.70")
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "quote", PaymentID: p.ID}
	if flexState(f, in, "restart_busy").Until == nil || f.g.created != 11 {
		t.Fatal("exceeded ceiling")
	}
	in.XRPayAction = nil
	if issueFlex(f, in, "100.60").ID != p.ID {
		t.Fatal("lost original payment")
	}
}
func TestXRPayFlexWaitDoesNotDebitWallet(t *testing.T) {
	f := flexFixture(t)
	p := issueFlex(f, flexInput(f, 1, "1"), "1.01")
	issueFlex(f, flexInput(f, 2, "1"), "1.00")
	in := flexInput(f, 3, "21")
	in.UseBalance = true
	user := &userdomain.User{Email: "member@example.invalid", PasswordHash: "fixture", Status: constants.UserStatusActive}
	if err := f.db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Update("user_id", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&walletdomain.Account{UserID: user.ID, Balance: money.FromDecimal(decimal.NewFromInt(20))}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(credit int64) {
		t.Helper()
		var account walletdomain.Account
		if err := f.db.Where("user_id=?", user.ID).First(&account).Error; err != nil || !account.Balance.Decimal.Equal(decimal.NewFromInt(credit)) {
			t.Fatal("wallet changed", credit, err)
		}
	}
	flexState(f, in, "waiting")
	check(20)
	expireFlex(f, p.ID)
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "poll"}
	flexState(f, in, "ready")
	check(20)
	in.XRPayAction.Action = "accept"
	pay := issueFlex(f, in, "1.01")
	check(0)
	in.XRPayAction = nil
	if pay.ID != issueFlex(f, in, "1.01").ID {
		t.Fatal("duplicate mixed checkout")
	}
	check(0)
}

type xrFlexFundingProbe struct{ checks int }

func (r *xrFlexFundingProbe) CheckPaymentBalance(context.Context, uint) error {
	r.checks++
	return nil
}
func (r *xrFlexFundingProbe) ReadPaymentBalanceNotice(context.Context, uint, uint) string { return "" }

func TestXRPayFlexPollCannotPayOrTriggerSupplier(t *testing.T) {
	f := flexFixture(t)
	probe := &xrFlexFundingProbe{}
	f.svc.SetPaymentReadiness(probe)
	p := issueFlex(f, flexInput(f, 1, "1"), "1.01")
	issueFlex(f, flexInput(f, 2, "1"), "1.00")
	in := flexInput(f, 3, "1")
	flexState(f, in, "waiting")
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "poll"}
	for range 3 {
		flexState(f, in, "waiting")
	}
	expireFlex(f, p.ID)
	flexState(f, in, "ready")
	if probe.checks != 3 || f.g.created != 2 {
		t.Fatal("poll hit supplier or gateway")
	}
	in.XRPayAction.Action = "accept"
	issueFlex(f, in, "1.01")
	in.XRPayAction.Action = "poll"
	flexState(f, in, "left")
	in.XRPayAction.Action = "leave"
	flexState(f, in, "left")
	if probe.checks != 4 || f.g.created != 3 {
		t.Fatal("admission funding check", probe.checks, f.g.created)
	}
}

func TestXRPayFlexExactCheckoutAndDisabledMode(t *testing.T) {
	f := flexFixture(t)
	digest := func(id uint, form string) string {
		t.Helper()
		key, err := f.svc.ConcurrencyCheckoutKey(f.channel.ID, id, map[string]string{"account": form}, false)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	key := digest(1, "alpha")
	if key == "" || key != digest(1, "alpha") || key == digest(2, "alpha") || key == digest(1, "beta") {
		t.Fatal("checkout not bound to buyer and details")
	}
	f.svc.xrpayConcurrency = false
	if digest(1, "alpha") != "" {
		t.Fatal("flag off created binding")
	}
	in := flexInput(f, 1, "100")
	got, err := f.svc.CreatePayment(in)
	if err != nil || got.XRPayReview == nil || got.Payment != nil || f.g.created != 0 {
		t.Fatal("legacy review missing", err)
	}
	in.XRPayAction = &paymentdomain.XRPayAction{Action: "accept"}
	if _, err = f.svc.CreatePayment(in); err == nil || f.g.created != 0 {
		t.Fatal("accepted when disabled")
	}
}

func TestXRPayFlexRepeatedUnpaidCooldown(t *testing.T) {
	f := flexFixture(t)
	in := flexInput(f, 1, "100")
	actor := f.svc.xrActor(&orderdomain.Order{GuestEmail: "buyer1@example.invalid"})
	now := time.Now()
	// Three expiries over eight minutes. The oldest already left the last
	// ten minutes, but the pause following the third one still applies.
	for _, age := range []int{12, 8, 4} {
		at := now.Add(-time.Duration(age) * time.Minute)
		pay := paymentdomain.Payment{OrderID: in.OrderID, ChannelID: in.ChannelID, XRPayActor: actor, XRPayFlex: true, ExpiredAt: &at, Status: constants.PaymentStatusExpired, QRCode: "mock"}
		if err := f.db.Create(&pay).Error; err != nil {
			t.Fatal(err)
		}
	}
	state := flexState(f, in, "cooldown")
	if state.Until == nil || !state.Until.Equal(now.Add(6*time.Minute)) || f.g.created != 0 {
		t.Fatal("cooldown deadline", state.Until)
	}
}

func personalAlipayOrder(f *xrpayFixture, seq int, amount string, bp int) (CreatePaymentInput, *userdomain.User) {
	f.t.Helper()
	in := flexInput(f, seq, amount)
	user := &userdomain.User{Email: fmt.Sprintf("alipay-%d@example.invalid", seq), PasswordHash: "fixture", Status: constants.UserStatusActive}
	if err := f.db.Create(user).Error; err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.Table("users").Where("id=?", user.ID).Update("alipay_fee_rate_bp", bp).Error; err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.First(user, user.ID).Error; err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.Model(&orderdomain.Order{}).Where("id=?", in.OrderID).Updates(map[string]any{"user_id": user.ID, "guest_email": ""}).Error; err != nil {
		f.t.Fatal(err)
	}
	return in, user
}

func TestPersonalAlipayChannelIsolation(t *testing.T) {
	f := flexFixture(t)
	_, user := personalAlipayOrder(f, 1, "100", 35)
	check := func(u *userdomain.User, want string) {
		t.Helper()
		rows, err := f.svc.GetAvailableChannels(AvailablePaymentChannelFilter{PaymentType: constants.PaymentTypeOrder, User: u})
		if err != nil || len(rows) != 1 || rows[0]["fee_policy"] != constants.PaymentFeePolicyCustomerSurcharge || rows[0]["fee_rate"].(money.Amount).StringFixed(2) != want {
			t.Fatalf("want %s, got %+v err=%v", want, rows, err)
		}
	}
	check(nil, "0.60")
	check(user, "0.35")
	check(&userdomain.User{ID: user.ID + 1}, "0.60")
	check(nil, "0.60")
	zero := 0
	user.AlipayFeeRateBP = &zero
	check(user, "0.00")
	invalid := 10001
	user.AlipayFeeRateBP = &invalid
	if _, err := f.svc.GetAvailableChannels(AvailablePaymentChannelFilter{PaymentType: constants.PaymentTypeOrder, User: user}); err == nil {
		t.Fatal("invalid rate must fail closed")
	}
	ch := *f.channel
	ch.ChannelType = "wechat"
	if usePersonalAlipayRate(&ch, true) {
		t.Fatal("other payment channel affected")
	}
	ch = *f.channel
	ch.ConfigJSON["customer_fee_enabled"] = false
	if usePersonalAlipayRate(&ch, true) {
		t.Fatal("merchant fee policy overridden")
	}
}

func TestPersonalAlipayAmountAndSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name, amount, wallet, due, fee, rate string
		bp                                   int
	}{
		{"custom", "1000", "0", "1003.00", "3.00", "0.30", 30},
		{"free", "1000", "0", "1000.00", "0.00", "0.00", 0},
		{"wallet", "1000", "200", "802.40", "2.40", "0.30", 30},
		{"roundHalfCent", "125.00", "0", "125.38", "0.38", "0.30", 30},
		{"hundredth", "100", "0", "100.01", "0.01", "0.01", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := flexFixture(t)
			in, user := personalAlipayOrder(f, 1, tc.amount, tc.bp)
			if tc.wallet != "0" {
				in.UseBalance = true
				if err := f.db.Create(&walletdomain.Account{UserID: user.ID, Balance: money.FromDecimal(decimal.RequireFromString(tc.wallet))}).Error; err != nil {
					t.Fatal(err)
				}
			}
			p := issueFlex(f, in, tc.due)
			if p.FeeRate.StringFixed(2) != tc.rate || p.FeeAmount.StringFixed(2) != tc.fee {
				t.Fatalf("bad snapshot rate=%v fee=%v", p.FeeRate, p.FeeAmount)
			}
			if err := f.db.Table("users").Where("id=?", user.ID).Update("alipay_fee_rate_bp", 90).Error; err != nil {
				t.Fatal(err)
			}
			resumed := issueFlex(f, in, tc.due)
			if resumed.ID != p.ID || resumed.FeeRate.StringFixed(2) != tc.rate || f.g.created != 1 {
				t.Fatal("existing QR changed after price edit")
			}
			if tc.bp == 0 {
				if p.FeePolicy != constants.PaymentFeePolicyNone {
					t.Fatal("fee free order charged")
				}
				if err := f.db.Model(&paymentdomain.Payment{}).Where("id=?", p.ID).Update("expired_at", time.Now().Add(30*time.Second)).Error; err != nil {
					t.Fatal(err)
				}
				in.XRPayAction = &paymentdomain.XRPayAction{Action: "quote", PaymentID: p.ID}
				if _, err := f.svc.CreatePayment(in); err == nil {
					t.Fatal("renewal could add a fee")
				}
			}
			if tc.name == "custom" {
				renew := forRenew(f, in, p)
				if renew.XRPayAction.Amount != "1003.01" {
					t.Fatal("renewal lost the original rate", renew.XRPayAction.Amount)
				}
			}
		})
	}
}

func TestPersonalAlipayZeroQueuesAtPrincipal(t *testing.T) {
	f := flexFixture(t)
	a, _ := personalAlipayOrder(f, 1, "100", 0)
	b, _ := personalAlipayOrder(f, 2, "100", 0)
	issueFlex(f, a, "100.00")
	flexState(f, b, "waiting")
	if f.g.created != 1 {
		t.Fatal("no fee is available to reduce")
	}
}

func TestPersonalAlipayReadFailureStopsCheckout(t *testing.T) {
	f := flexFixture(t)
	in, user := personalAlipayOrder(f, 1, "100", 0)
	if err := f.db.Table("users").Where("id=?", user.ID).Update("deleted_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePayment(in); err == nil || f.g.created != 0 {
		t.Fatal("missing user charged at fallback rate")
	}
}

func TestPersonalAlipayReview(t *testing.T) {
	f := flexFixture(t)
	f.svc.xrpayConcurrency = false
	in, _ := personalAlipayOrder(f, 1, "100", 35)
	r, err := f.svc.CreatePayment(in)
	if err != nil || r.XRPayReview == nil || r.XRPayReview.Amount != "100.35" || r.XRPayReview.FeeRate != "0.35" || f.g.created != 0 {
		t.Fatal("wrong customer review", err)
	}
}
