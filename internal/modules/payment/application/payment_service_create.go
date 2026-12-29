package application

import (
	"context"
	"crypto/hmac"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// CreatePaymentInput 创建支付请求
type CreatePaymentInput struct {
	OrderID          uint
	ChannelID        uint
	UseBalance       bool
	ClientIP         string
	Context          context.Context
	ReturnBizType    string
	ReturnBusinessNo string
	ReturnGuest      bool
	Storefront       bool // set by the shop adapters only, never bound from user data
	XRPayToken       string
	XRPayAction      *paymentdomain.XRPayAction
	// RequestScheme 当前请求的 scheme（http/https），用于分销站动态生成 return_url；空值默认 https。
	RequestScheme string
}

// CreatePaymentResult 创建支付结果
type CreatePaymentResult struct {
	Payment          *paymentdomain.Payment
	Channel          *paymentdomain.PaymentChannel
	OrderPaid        bool
	XRPayReview      *paymentdomain.XRPayReview
	XRPayState       *paymentdomain.XRPayState
	WalletPaidAmount money.Amount
	OnlinePayAmount  money.Amount
}

func hasProviderResult(payment *paymentdomain.Payment) bool {
	if payment == nil {
		return false
	}
	return strings.TrimSpace(payment.PayURL) != "" || strings.TrimSpace(payment.QRCode) != ""
}

// CreatePayment 创建支付单
func (s *PaymentService) CreatePayment(input CreatePaymentInput) (*CreatePaymentResult, error) {
	if input.OrderID == 0 {
		return nil, ErrPaymentInvalid
	}

	// Poll/leave must never initiate a payment or call an upstream supplier.
	// Admission still checks inventory funding on the explicit accept request.
	queueOnly := input.XRPayAction != nil && (input.XRPayAction.Action == "poll" || input.XRPayAction.Action == "leave")
	if !queueOnly {
		if err := s.CheckPaymentBalance(input.Context, input.OrderID); err != nil {
			return nil, err
		}
	}

	if paid, err := s.beforeRenew(input); err != nil || paid != nil {
		return paid, err
	}
	var allocation *xrPrice
	var state *paymentdomain.XRPayState
	log := paymentLogger(
		"order_id", input.OrderID,
		"channel_id", input.ChannelID,
	)

	var payment *paymentdomain.Payment
	var review *paymentdomain.XRPayReview
	var order *orderdomain.Order
	var channel *paymentdomain.PaymentChannel
	reusedPending := false
	orderPaidByWallet := false
	feeConfig := settingsapp.DefaultPaymentFeeConfig()
	// Default only for imported orders without an expiration timestamp.
	expireMinutes := s.expireMinutes
	if expireMinutes <= 0 {
		expireMinutes = 15
	}
	if s.settingService != nil {
		feeConfig = s.settingService.GetPaymentFeeConfig()
	}

	// 在事务外查询设置，避免 SQLite 单连接池下自锁
	walletOnly := s.settingService != nil && s.settingService.GetWalletOnlyPayment()
	if walletOnly {
		input.UseBalance = true
		if input.ChannelID != 0 {
			return nil, walletcontract.ErrOnlyPaymentRequired
		}
	}

	err := s.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
		preloaded, err := tx.Orders().GetByIDForUpdateWithChildren(input.OrderID)
		if err != nil {
			return orderapp.ErrOrderFetchFailed
		}
		if preloaded == nil {
			return orderapp.ErrOrderNotFound
		}
		lockedOrder := *preloaded
		if lockedOrder.ParentID != nil {
			return ErrPaymentInvalid
		}
		if lockedOrder.Status != constants.OrderStatusPendingPayment {
			return orderapp.ErrOrderStatusInvalid
		}
		if lockedOrder.ExpiresAt != nil && !lockedOrder.ExpiresAt.After(time.Now()) {
			return orderapp.ErrOrderStatusInvalid
		}

		if input.XRPayToken != "" && (!input.Storefront || input.ChannelID == 0) {
			return ErrPaymentInvalid
		}
		var old *paymentdomain.Payment
		var flex bool
		paymentRepo := tx.Payments()
		channelRepo := tx.PaymentChannels()
		if input.ChannelID != 0 {
			if channel == nil {
				// 事务内必须使用 tx 绑定仓储，避免在单连接池下发生自锁等待。
				resolvedChannel, err := channelRepo.GetByID(input.ChannelID)
				if err != nil {
					return err
				}
				if resolvedChannel == nil {
					return ErrPaymentChannelNotFound
				}
				if !resolvedChannel.IsActive {
					return ErrPaymentChannelInactive
				}
				resolvedFeeRate := resolvedChannel.FeeRate.Decimal.Round(2)
				if resolvedFeeRate.LessThan(decimal.Zero) || resolvedFeeRate.GreaterThan(decimal.NewFromInt(100)) {
					return ErrPaymentChannelConfigInvalid
				}
				// Personal pricing is local to this checkout, never to the shared channel.
				orderChannel := *resolvedChannel
				channel = &orderChannel
			}
			if err := validateOrderChannelEligibility(*channel, &lockedOrder); err != nil {
				return err
			}

			// 校验商品是否允许该支付渠道（传入 tx 避免 SQLite 自锁）
			allItems := lockedOrder.Items
			for _, child := range lockedOrder.Children {
				allItems = append(allItems, child.Items...)
			}
			if err := s.validateProductPaymentChannel(allItems, channel.ID, tx.Products()); err != nil {
				return err
			}

			if input.XRPayToken != "" && !s.usesXRPayAlipay(channel) {
				return ErrPaymentInvalid
			}
			flex = input.Storefront && s.flexChannel(channel)
			if input.XRPayAction != nil && !flex {
				return ErrPaymentInvalid
			}
			existing, err := paymentRepo.GetLatestPendingByOrderChannel(lockedOrder.ID, channel.ID, time.Now())
			if err != nil {
				return ErrPaymentCreateFailed
			}
			renew := input.XRPayAction != nil && (input.XRPayAction.Action == "quote" || input.XRPayAction.Action == "renew")
			if renew {
				if existing == nil || existing.ID != input.XRPayAction.PaymentID {
					return ErrPaymentInvalid
				}
				old = existing
				// Renew the same payment split. A switch in wallet use is a different checkout.
				input.UseBalance = lockedOrder.WalletPaidAmount.Decimal.IsPositive()
			}
			if existing != nil && !renew && hasProviderResult(existing) {
				if queueOnly {
					// Another tab finished. Let the normal latest-payment path
					// authorize and recover it instead of returning a QR on poll.
					state = &paymentdomain.XRPayState{State: "left", ChannelID: channel.ID}
					return nil
				}
				if s.usesXRPayAlipay(channel) {
					owns, err := tx.OwnsXRPayAmount(xrpayAmountKey(existing.Amount.Decimal), existing.ID, time.Now())
					if err != nil {
						return ErrPaymentCreateFailed
					}
					if !owns {
						return paymentdomain.ErrXRPayAmountBusy
					}
				}
				legacyFeePayment := existing.FeeAmount.Decimal.IsPositive() &&
					(existing.FeePolicy == "" || existing.FeePolicy == constants.PaymentFeePolicyLegacyCustomerSurcharge)
				if !legacyFeePayment || feeConfig.ReuseLegacyOrderFeePayment {
					reusedPending = true
					payment = existing
					order = &lockedOrder
					return nil
				}
			}
		}

		if channel != nil && lockedOrder.UserID != 0 && usePersonalAlipayRate(channel, feeConfig.CustomerFeeEnabled) {
			if old != nil {
				// A renewed QR uses the original split and rate, including after an admin edit.
				channel.FeeRate, channel.FixedFee = old.FeeRate, old.FixedFee
			} else {
				pricing, err := tx.OrderAlipayPricing(lockedOrder.UserID)
				if err != nil {
					return err
				}
				// X pricing waives both fees even when a per-user rate is configured.
				if !waiveXAlipayFee(channel, pricing.XPricing, feeConfig.CustomerFeeEnabled) {
					if err := applyPersonalAlipayRate(channel, pricing.AlipayFeeRateBP); err != nil {
						return err
					}
				}
			}
		}
		var reviewedDue decimal.Decimal
		if flex {
			allocation, state, reviewedDue, err = s.xrAdmit(tx, &lockedOrder, channel, input, feeConfig.CustomerFeeEnabled, old)
			if err != nil || state != nil {
				return err
			}
		} else if input.Storefront && s.usesXRPayAlipay(channel) {
			review, reviewedDue, err = s.reviewXRPay(tx, &lockedOrder, channel, input, feeConfig.CustomerFeeEnabled, time.Now())
			if err != nil || review != nil {
				return err
			}
		}
		if queueOnly {
			return ErrPaymentInvalid
		}
		if s.walletSvc != nil {
			if input.UseBalance {
				if _, err := orderapp.ApplyWalletBalance(s.walletSvc, tx, &lockedOrder, true, walletcontract.SpendActorFrom(input.Context)); err != nil {
					return err
				}
			} else if lockedOrder.WalletPaidAmount.Decimal.GreaterThan(decimal.Zero) {
				if _, err := orderapp.ReleaseWalletBalance(s.walletSvc, tx, &lockedOrder, constants.WalletTxnTypeOrderRefund, "用户改为在线支付，退回余额"); err != nil {
					return err
				}
			}
		}

		onlineAmount := normalizeOrderAmount(lockedOrder.TotalAmount.Decimal.Sub(lockedOrder.WalletPaidAmount.Decimal))
		if onlineAmount.LessThanOrEqual(decimal.Zero) {
			if reviewedDue.IsPositive() {
				return ErrPaymentAmountMismatch
			}
			walletPaidAmount := normalizeOrderAmount(lockedOrder.WalletPaidAmount.Decimal)
			paidAt := time.Now()
			payment = &paymentdomain.Payment{
				OrderID:         lockedOrder.ID,
				ChannelID:       0,
				ProviderType:    constants.PaymentProviderWallet,
				ChannelType:     constants.PaymentChannelTypeBalance,
				InteractionMode: constants.PaymentInteractionBalance,
				Amount:          money.FromDecimal(walletPaidAmount),
				FeeRate:         money.FromDecimal(decimal.Zero),
				FixedFee:        money.FromDecimal(decimal.Zero),
				FeeAmount:       money.FromDecimal(decimal.Zero),
				FeePolicy:       constants.PaymentFeePolicyNone,
				Currency:        lockedOrder.Currency,
				Status:          constants.PaymentStatusSuccess,
				CreatedAt:       paidAt,
				UpdatedAt:       paidAt,
				PaidAt:          &paidAt,
			}
			if err := paymentRepo.Create(payment); err != nil {
				return ErrPaymentCreateFailed
			}
			// 余额已覆盖全额，订单遗留的在线链接必须同时作废，避免用户再付一次。
			if _, err := paymentRepo.SupersedePendingByOrderID(lockedOrder.ID, payment.ID, paidAt); err != nil {
				return ErrPaymentCreateFailed
			}
			if err := s.markOrderPaid(tx, &lockedOrder, paidAt); err != nil {
				return err
			}
			orderPaidByWallet = true
			order = &lockedOrder
			return nil
		}
		if channel == nil {
			if walletOnly {
				return walletcontract.ErrOnlyPaymentRequired
			}
			return ErrPaymentInvalid
		}
		if err := validatePaymentCurrencyForChannel(lockedOrder.Currency, channel); err != nil {
			return err
		}
		if err := validatePaymentAmountForChannel(onlineAmount, channel); err != nil {
			return err
		}

		fixedFee := decimal.Zero
		if channel.FixedFee.Decimal.GreaterThan(decimal.Zero) {
			fixedFee = channel.FixedFee.Decimal.Round(2)
		}

		paymentAmount, feeAmount, feePolicy := calculateChannelPaymentAmounts(onlineAmount, channel, feeConfig.CustomerFeeEnabled)
		if input.Storefront && s.usesXRPayAlipay(channel) && !reviewedDue.Equal(paymentAmount) {
			return ErrPaymentAmountMismatch
		}
		// The amount is reserved before the gateway call. Polling never extends its lifetime.
		now := time.Now()
		payment = &paymentdomain.Payment{
			OrderID:         lockedOrder.ID,
			ChannelID:       channel.ID,
			ProviderType:    channel.ProviderType,
			ChannelType:     channel.ChannelType,
			InteractionMode: channel.InteractionMode,
			Amount:          money.FromDecimal(paymentAmount),
			FeeRate:         money.FromDecimal(channel.FeeRate.Decimal.Round(2)),
			FixedFee:        money.FromDecimal(fixedFee),
			FeeAmount:       money.FromDecimal(feeAmount),
			FeePolicy:       feePolicy,
			Currency:        lockedOrder.Currency,
			Status:          constants.PaymentStatusInitiated,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if shouldUseCNYPaymentCurrency(channel) {
			payment.Currency = "CNY"
		}
		if err := allocation.adjust(payment); err != nil {
			return err
		}
		guarded := s.usesXRPayAlipay(channel)
		if guarded {
			deadline := now.Add(xrpayOrderWindow)
			if lockedOrder.ExpiresAt != nil {
				if lockedOrder.ExpiresAt.Before(deadline) {
					deadline = *lockedOrder.ExpiresAt
				}
			} else if fallback := now.Add(time.Duration(expireMinutes) * time.Minute); fallback.Before(deadline) {
				deadline = fallback
			}
			payment.ExpiredAt = &deadline
		}

		if err := paymentRepo.Create(payment); err != nil {
			return ErrPaymentCreateFailed
		}
		if guarded {
			if err := s.claimXRPayPayment(tx, payment, allocation); err != nil {
				return err
			}
		}
		if allocation != nil {
			// Tombstone the previous attempt before releasing the order lock, so
			// a late success during the gateway request cannot ship the goods.
			if _, err := paymentRepo.SupersedePendingByOrderID(lockedOrder.ID, payment.ID, now); err != nil {
				return ErrPaymentCreateFailed
			}
		}
		if err := tx.Orders().UpdateFields(lockedOrder.ID, map[string]interface{}{
			"online_paid_amount": money.FromDecimal(onlineAmount),
			"updated_at":         time.Now(),
		}); err != nil {
			return orderapp.ErrOrderUpdateFailed
		}
		lockedOrder.OnlinePaidAmount = money.FromDecimal(onlineAmount)
		lockedOrder.UpdatedAt = time.Now()
		order = &lockedOrder
		return nil
	})
	if err != nil {
		return nil, err
	}

	if state != nil {
		return &CreatePaymentResult{XRPayState: state}, nil
	}
	if review != nil {
		return &CreatePaymentResult{XRPayReview: review}, nil
	}
	if order == nil {
		return nil, orderapp.ErrOrderFetchFailed
	}

	if reusedPending {
		if _, err := s.supersedeAfterCreation(order.ID, payment); err != nil {
			return nil, ErrPaymentCreateFailed
		}
		log.Infow("payment_create_reuse_pending",
			"payment_id", payment.ID,
			"provider_type", payment.ProviderType,
			"channel_type", payment.ChannelType,
		)
		return &CreatePaymentResult{
			Payment:          payment,
			Channel:          channel,
			WalletPaidAmount: order.WalletPaidAmount,
			OnlinePayAmount:  order.OnlinePaidAmount,
		}, nil
	}

	if orderPaidByWallet {
		log.Infow("payment_create_wallet_success",
			"payment_id", payment.ID,
			"provider_type", payment.ProviderType,
			"channel_type", payment.ChannelType,
			"interaction_mode", payment.InteractionMode,
			"currency", payment.Currency,
			"amount", payment.Amount.String(),
			"wallet_paid_amount", order.WalletPaidAmount.String(),
			"online_pay_amount", order.OnlinePaidAmount.String(),
		)
		s.enqueueOrderPaidAsync(order, payment, log)
		return &CreatePaymentResult{
			Payment:          nil,
			Channel:          nil,
			OrderPaid:        true,
			WalletPaidAmount: order.WalletPaidAmount,
			OnlinePayAmount:  money.FromDecimal(decimal.Zero),
		}, nil
	}

	if payment == nil {
		return nil, ErrPaymentCreateFailed
	}

	if err := s.applyProviderPayment(input, order, channel, payment); err != nil {
		rollbackErr := s.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
			paymentRepo := tx.Payments()
			if payment.XRPayFlex {
				current, checkErr := currentXRCreation(tx, payment)
				if checkErr != nil || !current {
					return checkErr
				}
				payment.PayURL, payment.QRCode = "", ""
			}
			payment.Status = constants.PaymentStatusFailed
			payment.UpdatedAt = time.Now()
			if updateErr := paymentRepo.Update(payment); updateErr != nil {
				return updateErr
			}
			if s.walletSvc == nil {
				return nil
			}
			preloaded, findErr := tx.Orders().GetByIDForUpdate(order.ID)
			if findErr != nil {
				return findErr
			}
			if preloaded == nil {
				return orderapp.ErrOrderNotFound
			}
			lockedOrder := *preloaded
			_, refundErr := orderapp.ReleaseWalletBalance(s.walletSvc, tx, &lockedOrder, constants.WalletTxnTypeOrderRefund, "在线支付创建失败，退回余额")
			return refundErr
		})
		if rollbackErr != nil {
			log.Errorw("payment_create_provider_failed_with_rollback_error",
				"payment_id", payment.ID,
				"order_id", order.ID,
				"provider_type", payment.ProviderType,
				"channel_type", payment.ChannelType,
				"provider_error", err,
				"rollback_error", rollbackErr,
			)
		} else {
			log.Errorw("payment_create_provider_failed",
				"payment_id", payment.ID,
				"provider_type", payment.ProviderType,
				"channel_type", payment.ChannelType,
				"error", err,
			)
		}
		return nil, err
	}
	if _, err := s.supersedeAfterCreation(order.ID, payment); err != nil {
		log.Errorw("payment_create_supersede_previous_failed",
			"payment_id", payment.ID,
			"order_id", order.ID,
			"error", err,
		)
		return nil, ErrPaymentCreateFailed
	}

	log.Infow("payment_create_success",
		"payment_id", payment.ID,
		"provider_type", payment.ProviderType,
		"channel_type", payment.ChannelType,
		"interaction_mode", payment.InteractionMode,
		"currency", payment.Currency,
		"amount", payment.Amount.String(),
		"wallet_paid_amount", order.WalletPaidAmount.String(),
		"online_pay_amount", order.OnlinePaidAmount.String(),
	)

	return &CreatePaymentResult{
		Payment:          payment,
		Channel:          channel,
		WalletPaidAmount: order.WalletPaidAmount,
		OnlinePayAmount:  order.OnlinePaidAmount,
	}, nil
}

func canRenew(p *paymentdomain.Payment, now time.Time) bool {
	// Renewal needs a higher unique amount. Never add a surcharge to a fee-free QR.
	return p != nil && p.XRPayFlex && p.FeePolicy != constants.PaymentFeePolicyNone &&
		p.Status == constants.PaymentStatusPending && p.SupersededAt == nil && p.ExpiredAt != nil &&
		p.ExpiredAt.After(now) && !p.ExpiredAt.After(now.Add(time.Minute)) && p.XRPayRestart < xrRenewLimit
}

// Never call out while holding a checkout, wallet or amount lock. Revalidate
// both the order and the old payment under the transaction afterwards.
func (s *PaymentService) beforeRenew(in CreatePaymentInput) (*CreatePaymentResult, error) {
	req := in.XRPayAction
	if req == nil {
		return nil, nil
	}
	if !s.xrpayConcurrency || !in.Storefront || in.ChannelID == 0 || in.XRPayToken != "" {
		return nil, ErrPaymentInvalid
	}
	switch req.Action {
	case "poll", "accept", "leave":
		return nil, nil
	case "quote", "renew":
	default:
		return nil, ErrPaymentInvalid
	}
	if req.PaymentID == 0 {
		return nil, ErrPaymentInvalid
	}
	pay, err := s.paymentRepo.GetByID(req.PaymentID)
	if err != nil || !canRenew(pay, time.Now()) || pay.OrderID != in.OrderID || pay.ChannelID != in.ChannelID {
		return nil, ErrPaymentInvalid
	}
	if req.Action == "quote" {
		return nil, nil
	}
	if !hmac.Equal([]byte(req.Token), []byte(s.renewToken(pay, req.Amount))) {
		return nil, ErrPaymentInvalid
	}
	fresh, err := s.CapturePayment(CapturePaymentInput{PaymentID: pay.ID, Context: in.Context})
	if err != nil {
		return nil, err
	}
	if fresh != nil && fresh.Status == constants.PaymentStatusSuccess && fresh.ExceptionCode == "" {
		return &CreatePaymentResult{OrderPaid: true}, nil
	}
	if fresh == nil || !canRenew(fresh, time.Now()) {
		return nil, ErrPaymentInvalid
	}
	return nil, nil
}
func (s *PaymentService) renewToken(p *paymentdomain.Payment, amount string) string {
	return s.xrDigest("xr/renew/1", p.OrderID, p.ChannelID, p.ID, p.Amount.String(), amount, p.XRPayRestart)
}

// Before any wallet debit, issue a queue response or choose the only price
// the transaction may use. The old payment remains valid during a quote.
func (s *PaymentService) xrAdmit(tx paymentcontract.Transaction, o *orderdomain.Order, ch *paymentdomain.PaymentChannel, in CreatePaymentInput, customerFee bool, old *paymentdomain.Payment) (*xrPrice, *paymentdomain.XRPayState, decimal.Decimal, error) {
	now := time.Now()
	store, ok := tx.Payments().(xrPoolStore)
	if !ok || len(s.xrpayReviewKey) == 0 {
		return nil, nil, decimal.Zero, ErrPaymentChannelConfigInvalid
	}
	actor := s.xrActor(o)
	if actor == "" {
		return nil, nil, decimal.Zero, ErrPaymentInvalid
	}
	action := ""
	if in.XRPayAction != nil {
		action = in.XRPayAction.Action
	}
	if action == "leave" {
		return nil, &paymentdomain.XRPayState{State: "left", ChannelID: ch.ID}, decimal.Zero, store.DropXRWaiter(o.ID)
	}
	in.XRPayToken = ""
	q, _, err := s.reviewXRPay(tx, o, ch, in, customerFee, now)
	if err != nil {
		return nil, nil, decimal.Zero, err
	}
	if q == nil {
		if action != "" {
			return nil, &paymentdomain.XRPayState{State: "changed", ChannelID: ch.ID}, decimal.Zero, store.DropXRWaiter(o.ID)
		}
		return nil, nil, decimal.Zero, nil
	}
	due, err := decimal.NewFromString(q.Amount)
	if err != nil {
		return nil, nil, decimal.Zero, ErrPaymentInvalid
	}
	cents, err := xrCents(due)
	if err != nil {
		return nil, nil, decimal.Zero, err
	}
	var rebate int64
	if q.FeeAmount != "" {
		fee, e := decimal.NewFromString(q.FeeAmount)
		if e != nil {
			return nil, nil, decimal.Zero, ErrPaymentInvalid
		}
		rebate = min(int64(xrReduceMax), fee.Shift(2).IntPart())
	}
	p := &xrPrice{XRPayWaiter: paymentdomain.XRPayWaiter{OrderID: o.ID, ChannelID: ch.ID, UseBalance: in.UseBalance, Base: cents, Floor: cents - rebate, Actor: actor, Products: xrProducts(o)}, Max: cents}
	if in.ClientIP != "" {
		p.Network = s.xrDigest("xr/network", in.ClientIP)
	}
	payments, err := tx.Payments().ListByOrderID(o.ID)
	if err != nil {
		return nil, nil, decimal.Zero, err
	}
	attempts := 0
	for _, v := range payments {
		if v.XRPayFlex {
			if v.Status == constants.PaymentStatusInitiated && v.SupersededAt == nil && v.ExpiredAt != nil && v.ExpiredAt.After(now) {
				return nil, p.state("processing", *v.ExpiredAt), decimal.Zero, nil
			}
			if v.Status == constants.PaymentStatusSuccess {
				return nil, p.state("check", time.Time{}), decimal.Zero, nil
			}
			attempts = max(attempts, v.XRPayRestart)
		}
	}
	p.Restart = attempts
	p.Renewing = action == "renew" || action == "quote"
	if p.Renewing {
		if !canRenew(old, now) || in.XRPayAction.PaymentID != old.ID || old.XRPayActor != actor || attempts >= xrRenewLimit || !paymentCustomerFeeEnabled(ch, customerFee) ||
			(o.ExpiresAt != nil && !o.ExpiresAt.After(*old.ExpiredAt)) || !old.Amount.Decimal.Sub(decimal.New(int64(old.XRPayStep), -2)).Equal(due) {
			return nil, nil, decimal.Zero, ErrPaymentInvalid
		}
		p.Restart = attempts + 1
		p.Floor = cents + 1
		p.Max = cents + xrRenewMax
	}
	if ch.MaxAmount.Decimal.IsPositive() {
		p.Max = min(p.Max, ch.MaxAmount.Decimal.Shift(2).IntPart())
	}
	if ch.MinAmount.Decimal.IsPositive() {
		p.Floor = max(p.Floor, ch.MinAmount.Decimal.Shift(2).IntPart())
	}
	if p.Max < p.Floor || (!p.Renewing && p.Max < p.Base) {
		return nil, nil, decimal.Zero, ErrPaymentInvalid
	}
	if err := s.xrpaySafety.allow(tx.Payments(), now); err != nil {
		return nil, nil, decimal.Zero, err
	}
	state, err := p.admit(store, action, now)
	if err != nil || state != nil {
		return nil, state, decimal.Zero, err
	}
	if p.Renewing {
		amount := decimal.New(cents+int64(p.Step), -2).StringFixed(2)
		if action == "quote" || amount != in.XRPayAction.Amount {
			r := p.state("quote", *old.ExpiredAt)
			r.PaymentID = old.ID
			r.Amount = amount
			r.Step = p.Step
			r.Token = s.renewToken(old, amount)
			return nil, r, decimal.Zero, nil
		}
	}
	return p, nil, due, nil
}

func (p *xrPrice) adjust(pay *paymentdomain.Payment) error {
	if p == nil {
		return nil
	}
	if !pay.Amount.Decimal.Equal(decimal.New(p.Base, -2)) {
		return ErrPaymentAmountMismatch
	}
	pay.XRPayFlex = true
	pay.XRPayActor = p.Actor
	pay.XRPayStep = p.Step
	pay.XRPayRestart = p.Restart
	if p.Step != 0 {
		delta := decimal.New(int64(p.Step), -2)
		if pay.FeePolicy == constants.PaymentFeePolicyMerchantAbsorbed || pay.FeeAmount.Decimal.Add(delta).IsNegative() {
			return ErrPaymentAmountMismatch
		}
		pay.Amount = money.FromDecimal(pay.Amount.Decimal.Add(delta))
		pay.FeeAmount = money.FromDecimal(pay.FeeAmount.Decimal.Add(delta))
		pay.FeePolicy = constants.PaymentFeePolicyCustomerSurcharge
	}
	return nil
}

// A callback, cancellation or wallet payment may win while the gateway is
// creating the QR. Never replace that result or refund the winning wallet debit.
func currentXRCreation(tx paymentcontract.Transaction, pay *paymentdomain.Payment) (bool, error) {
	order, err := tx.Orders().GetByIDForUpdate(pay.OrderID)
	if err != nil || order == nil || order.Status != constants.OrderStatusPendingPayment || order.PaidAt != nil {
		return false, err
	}
	fresh, err := tx.Payments().GetByIDForUpdate(pay.ID)
	if err != nil || fresh == nil || fresh.Status != constants.PaymentStatusInitiated ||
		fresh.SupersededAt != nil || fresh.PaidAt != nil || fresh.OrderID != order.ID || !fresh.XRPayFlex {
		return false, err
	}
	return true, nil
}

func (s *PaymentService) finalizeXRCreation(pay *paymentdomain.Payment) error {
	return s.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
		current, err := currentXRCreation(tx, pay)
		if err != nil || !current || pay.ExpiredAt == nil || !pay.ExpiredAt.After(time.Now()) || !hasProviderResult(pay) {
			return ErrPaymentUpdateFailed
		}
		owned, err := tx.OwnsXRPayAmount(xrpayAmountKey(pay.Amount.Decimal), pay.ID, time.Now())
		if err != nil || !owned {
			return ErrPaymentUpdateFailed
		}
		return tx.Payments().Update(pay)
	})
}
