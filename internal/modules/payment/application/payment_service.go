package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	externalidentitycontract "github.com/dujiao-next/internal/modules/identity/externalidentity/contract"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	procurementcontract "github.com/dujiao-next/internal/modules/procurement/contract"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	walletapp "github.com/dujiao-next/internal/modules/wallet/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

var (
	ErrPaymentInvalid                      = errors.New("payment invalid")
	ErrPaymentNotFound                     = errors.New("payment not found")
	ErrPaymentCreateFailed                 = errors.New("payment create failed")
	ErrPaymentUpdateFailed                 = errors.New("payment update failed")
	ErrPaymentStatusInvalid                = errors.New("payment status invalid")
	ErrPaymentAmountMismatch               = errors.New("payment amount mismatch")
	ErrPaymentCurrencyMismatch             = errors.New("payment currency mismatch")
	ErrPaymentChannelNotFound              = errors.New("payment channel not found")
	ErrPaymentChannelInactive              = errors.New("payment channel inactive")
	ErrPaymentProviderNotSupported         = errors.New("payment provider not supported")
	ErrPaymentChannelConfigInvalid         = errors.New("payment channel config invalid")
	ErrPaymentAmountTooSmall               = errors.New("payment amount too small")
	ErrPaymentAmountTooLarge               = errors.New("payment amount too large")
	ErrPaymentGatewayRequestFailed         = errors.New("payment gateway request failed")
	ErrPaymentGatewayResponseInvalid       = errors.New("payment gateway response invalid")
	ErrPaymentChannelNotAllowedForProduct  = errors.New("payment channel not allowed for product")
	ErrPaymentChannelNotAllowedForRecharge = errors.New("payment channel not allowed for wallet recharge")
	ErrProductFetchFailed                  = errors.New("product fetch failed")
	ErrQueueUnavailable                    = errors.New("queue unavailable")
)

// PaymentService 支付服务
type PaymentService struct {
	orderRepo               ordercontract.Store
	productRepo             productcontract.Repository
	productSKURepo          productcontract.SKURepository
	paymentRepo             paymentcontract.Store
	channelRepo             paymentcontract.ChannelStore
	walletRepo              walletcontract.Repository
	userRepo                usercontract.Store
	userOAuthIdentityRepo   externalidentitycontract.Store
	queue                   paymentcontract.Queue
	walletSvc               *walletapp.Service
	settingService          *settingsapp.Service
	defaultEmailConfig      config.EmailConfig
	expireMinutes           int
	affiliateSvc            AffiliatePaymentLifecycle
	notificationSvc         notificationcontract.NotificationEnqueuer
	procurementSvc          ProcurementCreator
	paymentReadiness        PaymentReadiness
	autoRechargeSvc         ProcurementCreator
	downstreamCallbackSvc   DownstreamCallbackEnqueuer
	memberLevelSvc          MemberLevelProgressor
	paymentProviderRegistry paymentcontract.GatewayRegistry
	resellerAccounting      resellerAccountingTransactions
	xrpaySafety             *XRPaySafety
	xrpayReviewKey          []byte
	xrpayConcurrency        bool
}

type MemberLevelProgressor interface {
	OnOrderPaid(userID uint, amount decimal.Decimal) error
	OnRechargeCompleted(userID uint, amount decimal.Decimal) error
}

type ProcurementCreator interface {
	CreateForOrder(orderID uint) error
}

// DownstreamCallbackEnqueuer 是支付与交付上下文触发下游回调所需的最小端口。
type DownstreamCallbackEnqueuer interface {
	EnqueueCallback(orderID uint)
}

// AffiliatePaymentLifecycle 是支付成功回调所需的推广返利用例端口。
type AffiliatePaymentLifecycle interface {
	HandleOrderPaid(orderID uint) error
}

type resellerAccountingTransactions interface {
	PostOrderProfit(store resellercontract.AccountingLedgerStore, order *orderdomain.Order, payment *paymentdomain.Payment) error
}

// SetProcurementService 设置采购单服务（解决循环依赖）
func (s *PaymentService) SetProcurementService(svc ProcurementCreator) {
	s.procurementSvc = svc
}

// SetAutoRechargeService attaches the durable paid-order recharge scheduler.
func (s *PaymentService) SetAutoRechargeService(svc ProcurementCreator) {
	s.autoRechargeSvc = svc
}

// SetDownstreamCallbackService 设置下游回调服务（解决循环依赖）
func (s *PaymentService) SetDownstreamCallbackService(svc DownstreamCallbackEnqueuer) {
	s.downstreamCallbackSvc = svc
}

// SetMemberLevelService 设置会员等级服务
func (s *PaymentService) SetMemberLevelService(svc MemberLevelProgressor) {
	s.memberLevelSvc = svc
}

// PaymentServiceOptions 支付服务构造参数
type PaymentServiceOptions struct {
	OrderStore              ordercontract.Store
	ProductRepo             productcontract.Repository
	ProductSKURepo          productcontract.SKURepository
	PaymentStore            paymentcontract.Store
	ChannelStore            paymentcontract.ChannelStore
	WalletRepo              walletcontract.Repository
	UserStore               usercontract.Store
	ExternalIdentityStore   externalidentitycontract.Store
	Queue                   paymentcontract.Queue
	WalletService           *walletapp.Service
	SettingService          *settingsapp.Service
	DefaultEmailConfig      config.EmailConfig
	ExpireMinutes           int
	AffiliateService        AffiliatePaymentLifecycle
	NotificationService     notificationcontract.NotificationEnqueuer
	PaymentProviderRegistry paymentcontract.GatewayRegistry
	ResellerAccounting      resellerAccountingTransactions
	XRPayReviewKey          []byte
	XRPayConcurrency        bool
}

// NewPaymentService 创建支付服务
func NewPaymentService(opts PaymentServiceOptions) *PaymentService {
	return &PaymentService{
		orderRepo:               opts.OrderStore,
		productRepo:             opts.ProductRepo,
		productSKURepo:          opts.ProductSKURepo,
		paymentRepo:             opts.PaymentStore,
		channelRepo:             opts.ChannelStore,
		walletRepo:              opts.WalletRepo,
		userRepo:                opts.UserStore,
		userOAuthIdentityRepo:   opts.ExternalIdentityStore,
		queue:                   opts.Queue,
		walletSvc:               opts.WalletService,
		settingService:          opts.SettingService,
		defaultEmailConfig:      opts.DefaultEmailConfig,
		expireMinutes:           opts.ExpireMinutes,
		affiliateSvc:            opts.AffiliateService,
		notificationSvc:         opts.NotificationService,
		paymentProviderRegistry: opts.PaymentProviderRegistry,
		resellerAccounting:      opts.ResellerAccounting,
		xrpayReviewKey:          opts.XRPayReviewKey,
		xrpayConcurrency:        opts.XRPayConcurrency,
	}
}

// ListPayments 管理端支付列表。
func (s *PaymentService) ListPayments(filter paymentcontract.ListFilter) ([]paymentdomain.Payment, int64, error) {
	return s.paymentRepo.ListAdmin(filter)
}

// GetPayment 获取支付记录。
func (s *PaymentService) GetPayment(id uint) (*paymentdomain.Payment, error) {
	if id == 0 {
		return nil, ErrPaymentInvalid
	}
	payment, err := s.paymentRepo.GetByID(id)
	if err != nil {
		return nil, ErrPaymentUpdateFailed
	}
	if payment == nil {
		return nil, ErrPaymentNotFound
	}
	return payment, nil
}

// ListChannels 支付渠道列表。
func (s *PaymentService) ListChannels(filter paymentcontract.ChannelListFilter) ([]paymentdomain.PaymentChannel, int64, error) {
	return s.channelRepo.List(filter)
}

// GetChannel 获取支付渠道。
func (s *PaymentService) GetChannel(id uint) (*paymentdomain.PaymentChannel, error) {
	if id == 0 {
		return nil, ErrPaymentInvalid
	}
	channel, err := s.channelRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	if channel == nil {
		return nil, ErrPaymentChannelNotFound
	}
	return channel, nil
}

func paymentLogger(kv ...interface{}) *zap.SugaredLogger {
	if len(kv) == 0 {
		return logger.S()
	}
	return logger.SW(kv...)
}

type PaymentReadiness interface {
	CheckPaymentBalance(context.Context, uint) error
	ReadPaymentBalanceNotice(context.Context, uint, uint) string
}

func (s *PaymentService) SetPaymentReadiness(checker PaymentReadiness) { s.paymentReadiness = checker }

func (s *PaymentService) CheckPaymentBalance(ctx context.Context, orderID uint) error {
	if ctx == nil {
		ctx = context.Background()
	}
	order, err := s.orderRepo.GetByID(orderID)
	if err != nil {
		return orderapp.ErrOrderFetchFailed
	}
	if order == nil {
		return orderapp.ErrOrderNotFound
	}
	if order.ParentID != nil || order.Status != constants.OrderStatusPendingPayment ||
		(order.ExpiresAt != nil && !order.ExpiresAt.After(time.Now())) {
		return orderapp.ErrOrderStatusInvalid
	}
	if s.paymentReadiness != nil {
		return s.paymentReadiness.CheckPaymentBalance(ctx, orderID)
	}
	orders := append([]orderdomain.Order{*order}, order.Children...)
	for _, candidate := range orders {
		for _, item := range candidate.Items {
			if item.FulfillmentType == constants.FulfillmentTypeUpstream {
				return &procurementcontract.PaymentBlock{Code: procurementcontract.BalanceUnavailable, NotificationStatus: "not_sent"}
			}
		}
	}
	return nil
}

func (s *PaymentService) ReadPaymentBalanceNotice(ctx context.Context, orderID, noticeID uint) string {
	if s.paymentReadiness == nil {
		return "not_sent"
	}
	return s.paymentReadiness.ReadPaymentBalanceNotice(ctx, orderID, noticeID)
}

// XRPaySafety runs in the storefront worker. Its persistent gate is read
// by all API processes. Neither callbacks nor captures consult that gate.
type XRPaySafety struct {
	service *PaymentService
	store   paymentcontract.XRPaySafetyStore
	monitor func(time.Time) bool
	send    func(string, string) error
}

func (s *PaymentService) EnableXRPaySafety(monitor func(time.Time) bool, send func(string, string) error) (*XRPaySafety, error) {
	store, ok := s.paymentRepo.(paymentcontract.XRPaySafetyStore)
	if !ok || monitor == nil || send == nil {
		return nil, errors.New("missing XRPay safety dependency")
	}
	x := &XRPaySafety{service: s, store: store, monitor: monitor, send: send}
	s.xrpaySafety = x
	return x, nil
}

func (x *XRPaySafety) allow(store paymentcontract.Store, now time.Time) error {
	if x == nil {
		return nil
	}
	// Both guest checkout and a payment retry know how to surface a busy
	// channel and keep the customer's order available for another method.
	gate, ok := store.(paymentcontract.XRPayGate)
	if !ok || !x.monitor(now) {
		return paymentdomain.ErrXRPayAmountBusy
	}
	ready, err := gate.XRPayReady(now)
	if err != nil || !ready {
		return paymentdomain.ErrXRPayAmountBusy
	}
	return nil
}

// Only a signed notice or a server-side lookup reaches this function.
// Keep the application error even if secondary incident storage fails.
func (x *XRPaySafety) recordFailure(id uint, hash string, err error) {
	if x == nil || id == 0 || err == nil {
		return
	}
	issue := ""
	switch {
	case errors.Is(err, ErrPaymentAmountMismatch), errors.Is(err, ErrPaymentCurrencyMismatch), errors.Is(err, ErrPaymentInvalid):
		issue = paymentdomain.XRPayMismatch
	case errors.Is(err, ErrPaymentUpdateFailed):
		issue = paymentdomain.XRPayWriteFailed
		if hash != "" {
			if conflict, _ := x.store.ReceiptOwnerXRPay(hash, id); conflict {
				issue = paymentdomain.XRPayReceiptConflict
			}
		}
	}
	if issue != "" {
		if e := x.store.ReviewXRPay(id, issue, time.Now()); e != nil {
			logger.Warnw("xrpay_review_record_failed")
		}
	}
}

// A valid unpaid response is evidence that the lookup service works.
// An amount/receipt conflict belongs to the individual order, not an outage.
func (x *XRPaySafety) check(ctx context.Context, id uint, now time.Time) (queried bool, unavailable bool, err error) {
	s := x.service
	p, err := s.paymentRepo.GetByID(id)
	if err != nil {
		return false, false, err
	}
	if p == nil || p.OrderID == 0 || p.ProviderPayload["xrpay_alipay"] != true {
		return false, false, x.store.ScheduleXRPay(id, now.Add(30*time.Minute), false)
	}
	channel, err := s.channelRepo.GetByID(p.ChannelID)
	if err != nil {
		return false, false, err
	}
	if !s.usesXRPayAlipay(channel) {
		return false, false, x.store.ScheduleXRPay(id, now.Add(time.Minute), true)
	}
	provider, _ := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
	_, err = s.verifyXRPayPayment(ctx, provider.(paymentcontract.GatewayOrderVerifier), channel, p, nil)
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	outage := errors.Is(err, ErrPaymentGatewayRequestFailed) || errors.Is(err, ErrPaymentGatewayResponseInvalid) || errors.Is(err, ErrPaymentChannelConfigInvalid)
	delay := 20 * time.Second
	if p.SupersededAt != nil || p.ExpiredAt != nil && !p.ExpiredAt.After(now) {
		delay = time.Minute
	}
	if outage {
		delay = 30 * time.Second
	}
	return err == nil || outage, outage, x.store.ScheduleXRPay(id, now.Add(delay), outage)
}

// One vote per round, regardless of batch size. Three unavailable rounds
// close the gate. Recheck an existing payment while closed so there is a
// recovery path even without new business.
func (x *XRPaySafety) RunOnce(ctx context.Context, now time.Time) error {
	h, err := x.store.LeaseXRPay(ctx, now)
	if err != nil || h == nil {
		return err
	}
	ids, err := x.store.DueXRPay(ctx, now, 8)
	if err != nil {
		return err
	}
	if h.BadRounds >= 3 && h.ProbeID != 0 {
		ids = append(ids, h.ProbeID)
	}
	seen := map[uint]bool{}
	var okHandle, failedID uint
	started := time.Now()
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(started) > 6*time.Second {
			break
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		checked, failed, e := x.check(ctx, id, now)
		if e != nil {
			return e
		}
		if !checked {
			continue
		}
		if failed {
			failedID = id
		} else {
			okHandle = id
		}
	}
	if okHandle != 0 {
		h.GoodRounds = min(2, h.GoodRounds+1)
		if h.BadRounds < 3 || h.GoodRounds >= 2 {
			h.BadRounds = 0
			h.ProbeID = 0
		}
	} else if failedID != 0 {
		h.BadRounds = min(3, h.BadRounds+1)
		h.GoodRounds = 0
		h.ProbeID = failedID
	}
	h.Reason = ""
	if h.BadRounds >= 3 {
		h.Reason = paymentdomain.XRPayLookupDown
	}
	if !x.monitor(now) {
		h.Reason = paymentdomain.XRPayMonitorDown
	}
	if err = x.store.CollectXRPay(ctx, now); err != nil {
		return err
	}
	if err = x.store.SaveXRPay(ctx, h, now); err != nil {
		return err
	}
	return x.notify(ctx, now)
}

var xrpayReasons = map[string]string{
	paymentdomain.XRPayMonitorDown:                 "监测失联或状态异常，暂停新收款",
	paymentdomain.XRPayLookupDown:                  "连续三轮无法查单，暂停新收款",
	paymentdomain.XRPayLookupFailed:                "连续查单失败",
	paymentdomain.XRPayDeliveryLate:                "已收款超过 60 秒，自动交付未完成",
	paymentdomain.XRPayMismatch:                    "付款信息或金额不符",
	paymentdomain.XRPayReceiptConflict:             "同一交易已用于另一笔支付",
	paymentdomain.XRPayWriteFailed:                 "收款确认未能入账",
	constants.PaymentExceptionClosedOrderSucceeded: "已关闭或过期订单收到款项",
	constants.PaymentExceptionDuplicateSucceeded:   "重复收款",
	constants.PaymentExceptionSupersededSucceeded:  "已替换的支付链接收到款项",
	constants.PaymentExceptionUnderpaidSucceeded:   "实际支付不足",
}

func (x *XRPaySafety) notify(ctx context.Context, now time.Time) error {
	alerts, err := x.store.AlertsXRPay(ctx, now)
	if err != nil || len(alerts) == 0 {
		return err
	}
	lines := []string{now.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05") + " 北京时间"}
	subject := "【卡网】支付宝收款恢复提醒"
	for _, a := range alerts {
		reason := xrpayReasons[a.Issue]
		if a.Issue != "" {
			subject = "【卡网】支付宝收款异常提醒"
			if reason == "" {
				reason = "有异常款项需要人工核实"
			}
		} else if a.PaymentID == 0 {
			reason = "监测及查单保护已恢复，仍遵循原通道设置"
		} else {
			reason = "此前的异常已解除"
		}
		if a.PaymentID == 0 {
			lines = append(lines, reason)
		} else {
			lines = append(lines, fmt.Sprintf("支付记录 #%d  %s", a.PaymentID, reason))
		}
	}
	lines = append(lines, "请在后台支付记录查看支付宝待核实列表。核对收款与交付记录前，请勿重复采购或补发。")
	if err = x.send(subject, strings.Join(lines, "\n")); err != nil {
		return errors.New("XRPay merchant alert pending retry")
	}
	for _, a := range alerts {
		if err = x.store.SentXRPay(ctx, a); err != nil {
			return err
		}
	}
	return nil
}
