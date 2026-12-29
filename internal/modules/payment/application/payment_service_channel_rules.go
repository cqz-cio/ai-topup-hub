package application

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// computeProductChannelIntersection 计算多个商品允许支付渠道的交集
// 空列表表示不限制（全部允许），不参与交集计算
// 返回 nil 表示无限制，返回空切片表示交集为空（无可用渠道）
func computeProductChannelIntersection(products []productdomain.Product) []uint {
	var intersection map[uint]struct{}
	hasRestriction := false

	for _, p := range products {
		allowed := productdomain.DecodePaymentChannelIDs(p.PaymentChannelIDs)
		if len(allowed) == 0 {
			continue // 该商品不限制
		}
		hasRestriction = true
		allowedSet := make(map[uint]struct{}, len(allowed))
		for _, id := range allowed {
			allowedSet[id] = struct{}{}
		}
		if intersection == nil {
			intersection = allowedSet
		} else {
			for id := range intersection {
				if _, ok := allowedSet[id]; !ok {
					delete(intersection, id)
				}
			}
		}
	}

	if !hasRestriction {
		return nil // 所有商品都不限制
	}

	result := make([]uint, 0, len(intersection))
	for id := range intersection {
		result = append(result, id)
	}
	return result
}

// validateProductPaymentChannel 校验支付渠道是否被订单中的商品允许
// store 参数可选：在事务内调用时传入事务绑定的商品 Store，避免脱离工作单元。
func (s *PaymentService) validateProductPaymentChannel(items []orderdomain.OrderItem, channelID uint, stores ...productcontract.Repository) error {
	if len(items) == 0 {
		return nil
	}
	productIDSet := make(map[uint]struct{})
	for _, item := range items {
		if item.ProductID > 0 {
			productIDSet[item.ProductID] = struct{}{}
		}
	}
	if len(productIDSet) == 0 {
		return nil
	}
	productIDs := make([]uint, 0, len(productIDSet))
	for id := range productIDSet {
		productIDs = append(productIDs, id)
	}
	var repo productcontract.Repository = s.productRepo
	if len(stores) > 0 && stores[0] != nil {
		repo = stores[0]
	}
	products, err := repo.ListByIDs(productIDs)
	if err != nil {
		return ErrProductFetchFailed
	}
	allowed := computeProductChannelIntersection(products)
	if allowed == nil {
		return nil // 无限制
	}
	for _, id := range allowed {
		if id == channelID {
			return nil
		}
	}
	return ErrPaymentChannelNotAllowedForProduct
}

// validateWalletRechargeChannel 校验支付渠道是否被钱包充值设置允许
func (s *PaymentService) validateWalletRechargeChannel(channelID uint) error {
	if s.settingService == nil {
		return nil
	}
	allowedIDs := s.settingService.GetWalletRechargeChannelIDs()
	if len(allowedIDs) == 0 {
		return nil // 无限制
	}
	for _, id := range allowedIDs {
		if id == channelID {
			return nil
		}
	}
	return ErrPaymentChannelNotAllowedForRecharge
}

// GetAllowedChannelsForProducts 获取商品允许的支付渠道列表
func (s *PaymentService) GetAllowedChannelsForProducts(productIDs []uint) ([]paymentdomain.PaymentChannel, error) {
	// 仅钱包余额支付模式下不返回任何在线支付渠道
	if s.settingService != nil && s.settingService.GetWalletOnlyPayment() {
		return []paymentdomain.PaymentChannel{}, nil
	}
	channels, _, err := s.ListChannels(paymentcontract.ChannelListFilter{
		Page:       1,
		PageSize:   200,
		ActiveOnly: true,
	})
	if err != nil {
		return nil, err
	}
	if len(productIDs) == 0 {
		return channels, nil
	}
	products, err := s.productRepo.ListByIDs(productIDs)
	if err != nil {
		return nil, ErrProductFetchFailed
	}
	allowed := computeProductChannelIntersection(products)
	if allowed == nil {
		return channels, nil // 无限制
	}
	allowedSet := make(map[uint]struct{}, len(allowed))
	for _, id := range allowed {
		allowedSet[id] = struct{}{}
	}
	filtered := make([]paymentdomain.PaymentChannel, 0, len(allowed))
	for _, ch := range channels {
		if _, ok := allowedSet[ch.ID]; ok {
			filtered = append(filtered, ch)
		}
	}
	return filtered, nil
}

// GetWalletRechargeChannels 获取钱包充值允许的支付渠道列表
func (s *PaymentService) GetWalletRechargeChannels() ([]paymentdomain.PaymentChannel, error) {
	channels, _, err := s.ListChannels(paymentcontract.ChannelListFilter{
		Page:       1,
		PageSize:   200,
		ActiveOnly: true,
	})
	if err != nil {
		return nil, err
	}
	if s.settingService == nil {
		return channels, nil
	}
	allowedIDs := s.settingService.GetWalletRechargeChannelIDs()
	if len(allowedIDs) == 0 {
		return channels, nil
	}
	allowedSet := make(map[uint]struct{}, len(allowedIDs))
	for _, id := range allowedIDs {
		allowedSet[id] = struct{}{}
	}
	filtered := make([]paymentdomain.PaymentChannel, 0, len(allowedIDs))
	for _, ch := range channels {
		if _, ok := allowedSet[ch.ID]; ok {
			filtered = append(filtered, ch)
		}
	}
	return filtered, nil
}

// GetAllowedChannelIDsForOrder 获取订单中所有商品允许的支付渠道ID交集
func (s *PaymentService) GetAllowedChannelIDsForOrder(items []orderdomain.OrderItem) []uint {
	if len(items) == 0 {
		return nil
	}
	productIDSet := make(map[uint]struct{})
	for _, item := range items {
		if item.ProductID > 0 {
			productIDSet[item.ProductID] = struct{}{}
		}
	}
	if len(productIDSet) == 0 {
		return nil
	}
	productIDs := make([]uint, 0, len(productIDSet))
	for id := range productIDSet {
		productIDs = append(productIDs, id)
	}
	products, err := s.productRepo.ListByIDs(productIDs)
	if err != nil {
		return nil
	}
	return computeProductChannelIntersection(products)
}

// AvailablePaymentChannelFilter 可用支付渠道过滤参数。
type AvailablePaymentChannelFilter struct {
	TargetAmount *money.Amount
	User         *userdomain.User
	PaymentType  string
}

func (s *PaymentService) GetAvailableChannels(filter AvailablePaymentChannelFilter) ([]map[string]interface{}, error) {
	channels, _, err := s.ListChannels(paymentcontract.ChannelListFilter{
		Page: 1, PageSize: 200, ActiveOnly: true,
	})
	if err != nil {
		return nil, err
	}
	customerFeeEnabled := s.settingService != nil && s.settingService.GetPaymentFeeConfig().CustomerFeeEnabled
	available := make([]map[string]interface{}, 0, len(channels))
	for _, channel := range channels {
		if filter.PaymentType == constants.PaymentTypeWallet && s.validateWalletRechargeChannel(channel.ID) != nil {
			continue
		}
		if !matchesChannelAmount(channel, filter.TargetAmount) ||
			!matchesChannelRole(channel, filter.User) ||
			!matchesChannelMemberLevel(channel, filter.User) ||
			!matchesChannelPaymentType(channel, filter.PaymentType) {
			continue
		}
		if filter.User != nil && filter.User.ID != 0 && !waiveXAlipayFee(&channel, filter.User.XPricing, customerFeeEnabled) &&
			filter.PaymentType == constants.PaymentTypeOrder && usePersonalAlipayRate(&channel, customerFeeEnabled) {
			if err := applyPersonalAlipayRate(&channel, filter.User.AlipayFeeRateBP); err != nil {
				return nil, err
			}
		}
		item := map[string]interface{}{
			"id": channel.ID, "name": channel.Name,
			"provider_type": channel.ProviderType, "channel_type": channel.ChannelType,
			"interaction_mode": channel.InteractionMode, "min_amount": channel.MinAmount,
			"max_amount": channel.MaxAmount, "hide_amount_out_range": channel.HideAmountOutRange,
		}
		if paymentCustomerFeeEnabled(&channel, customerFeeEnabled) {
			item["fee_policy"] = constants.PaymentFeePolicyCustomerSurcharge
			item["fee_rate"] = channel.FeeRate
			item["fixed_fee"] = channel.FixedFee
			if channel.ProviderType == constants.PaymentProviderXorpay {
				item["fee_rounding"] = "ceil"
			}
		}
		if channel.Icon != "" {
			item["icon"] = channel.Icon
		}
		available = append(available, item)
	}
	return available, nil
}

func matchesChannelAmount(channel paymentdomain.PaymentChannel, targetAmount *money.Amount) bool {
	if targetAmount == nil || !channel.HideAmountOutRange {
		return true
	}
	amount := targetAmount.Decimal
	return (!channel.MinAmount.Decimal.IsPositive() || !amount.LessThan(channel.MinAmount.Decimal)) &&
		(!channel.MaxAmount.Decimal.IsPositive() || !amount.GreaterThan(channel.MaxAmount.Decimal))
}

func matchesChannelRole(channel paymentdomain.PaymentChannel, user *userdomain.User) bool {
	if len(channel.PaymentRoles) == 0 {
		return true
	}
	targetRole := constants.PaymentRoleGuest
	if user != nil {
		targetRole = constants.PaymentRoleMember
	}
	for _, role := range channel.PaymentRoles {
		if role == targetRole {
			return true
		}
	}
	return false
}

func matchesChannelMemberLevel(channel paymentdomain.PaymentChannel, user *userdomain.User) bool {
	if len(channel.MemberLevels) == 0 {
		return true
	}
	if user == nil || user.MemberLevelID == 0 {
		return false
	}
	for _, levelID := range channel.MemberLevels {
		if levelID == user.MemberLevelID {
			return true
		}
	}
	return false
}

func matchesChannelPaymentType(channel paymentdomain.PaymentChannel, paymentType string) bool {
	if len(channel.PaymentTypes) == 0 || paymentType == "" {
		return true
	}
	for _, candidate := range channel.PaymentTypes {
		if candidate == paymentType {
			return true
		}
	}
	return false
}

// validateOrderChannelEligibility 对写路径重复执行列表页使用的角色、会员等级和付款类型规则。
// 订单快照是授权事实，不能信任客户端提交的角色或等级。
func validateOrderChannelEligibility(channel paymentdomain.PaymentChannel, order *orderdomain.Order) error {
	if order == nil {
		return ErrPaymentInvalid
	}
	var user *userdomain.User
	if order.UserID > 0 {
		user = &userdomain.User{ID: order.UserID}
		if order.MemberLevelID != nil {
			user.MemberLevelID = *order.MemberLevelID
		}
	}
	if !matchesChannelRole(channel, user) ||
		!matchesChannelMemberLevel(channel, user) ||
		!matchesChannelPaymentType(channel, constants.PaymentTypeOrder) {
		return ErrPaymentChannelNotAllowedForProduct
	}
	return nil
}

func validateWalletChannelEligibility(channel paymentdomain.PaymentChannel, user *userdomain.User) error {
	if user == nil || user.ID == 0 {
		return ErrPaymentInvalid
	}
	if !matchesChannelRole(channel, user) ||
		!matchesChannelMemberLevel(channel, user) ||
		!matchesChannelPaymentType(channel, constants.PaymentTypeWallet) {
		return ErrPaymentChannelNotAllowedForRecharge
	}
	return nil
}

// waiveXAlipayFee is only called on a private channel copy. Keep any merchant
// cost when customers already pay no surcharge. Never infer X status from a URL.
func waiveXAlipayFee(ch *paymentdomain.PaymentChannel, xPricing, customerFeeEnabled bool) bool {
	if !xPricing || ch.ChannelType != constants.PaymentChannelTypeAlipay || !paymentCustomerFeeEnabled(ch, customerFeeEnabled) {
		return false
	}
	ch.FeeRate = money.FromDecimal(decimal.Zero)
	ch.FixedFee = money.FromDecimal(decimal.Zero)
	return true
}

const (
	xrReduceMax   = 5
	xrRenewMax    = 10
	xrRenewLimit  = 18
	xrCooldown    = time.Minute
	xrOfferWindow = 30 * time.Second
	xrPresence    = 20 * time.Second
)

type xrPoolStore interface {
	LockXRPool(time.Time) ([]paymentdomain.XRPayAmountHold, []paymentdomain.XRPayWaiter, error)
	SaveXRWaiter(*paymentdomain.XRPayWaiter) error
	DropXRWaiter(uint) error
	XRTimeoutCooldown(string, time.Time) (time.Time, error)
}

func (s *PaymentService) xrDigest(parts ...any) string {
	mac := hmac.New(sha256.New, s.xrpayReviewKey)
	if err := json.NewEncoder(mac).Encode(parts); err != nil {
		return ""
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *PaymentService) flexChannel(ch *paymentdomain.PaymentChannel) bool {
	return s != nil && s.xrpayConcurrency && s.usesXRPayAlipay(ch) && ch.InteractionMode == constants.PaymentInteractionQR
}

// Excludes network location so a buyer can resume on a different network.
// A guest still needs the original email and password on every access.
func (s *PaymentService) ConcurrencyCheckoutKey(id uint, fields ...any) (string, error) {
	if id == 0 || s == nil || !s.xrpayConcurrency || s.channelRepo == nil {
		return "", nil
	}
	ch, err := s.channelRepo.GetByID(id)
	if err != nil {
		return "", err
	}
	if !s.flexChannel(ch) || !ch.IsActive {
		return "", nil
	}
	if len(s.xrpayReviewKey) == 0 {
		return "", ErrPaymentChannelConfigInvalid
	}
	digest := s.xrDigest("xr/checkout/1", id, fields)
	if digest == "" {
		return "", ErrPaymentInvalid
	}
	return digest, nil
}

func (s *PaymentService) xrActor(o *orderdomain.Order) string {
	if o.UserID != 0 {
		return s.xrDigest("xr/user", o.UserID)
	}
	email := strings.ToLower(strings.TrimSpace(o.GuestEmail))
	if email == "" {
		return ""
	}
	return s.xrDigest("xr/guest", email)
}

func xrProducts(o *orderdomain.Order) string {
	ids := []string{}
	add := func(items []orderdomain.OrderItem) {
		for _, i := range items {
			if i.ProductID > 0 {
				ids = append(ids, strconv.FormatUint(uint64(i.ProductID), 10))
			}
		}
	}
	add(o.Items)
	for _, child := range o.Children {
		add(child.Items)
	}
	return strings.Join(ids, ",")
}
func sameProduct(x, y string) bool {
	for _, id := range strings.Split(x, ",") {
		if id != "" && strings.Contains(","+y+",", ","+id+",") {
			return true
		}
	}
	return false
}
func xrEarliest(t, u time.Time) time.Time {
	if t.IsZero() || (!u.IsZero() && u.Before(t)) {
		return u
	}
	return t
}

type xrPrice struct {
	paymentdomain.XRPayWaiter
	Max      int64
	Step     int
	Restart  int
	Renewing bool
}

func (p *xrPrice) state(status string, until time.Time) *paymentdomain.XRPayState {
	r := &paymentdomain.XRPayState{State: status, ChannelID: p.ChannelID, UseBalance: p.UseBalance}
	if !until.IsZero() {
		r.Until = &until
	}
	return r
}

func xrCents(amount decimal.Decimal) (int64, error) {
	v := amount.Shift(2)
	if !v.IsPositive() || !v.IsInteger() || !v.BigInt().IsInt64() || v.IntPart() > 9_007_199_254_740_980 {
		return 0, ErrPaymentInvalid
	}
	return v.IntPart(), nil
}

func xrNext(floor, top int64, busy map[int64]time.Time, up bool) (int64, time.Time) {
	var earliest time.Time
	for i := int64(0); i <= top-floor; i++ {
		cents := top - i
		if up {
			cents = floor + i
		}
		until, exists := busy[cents]
		if !exists {
			return cents, time.Time{}
		}
		earliest = xrEarliest(earliest, until)
	}
	return 0, earliest
}

func (p *xrPrice) policy(holds []paymentdomain.XRPayAmountHold) *paymentdomain.XRPayState {
	total, shared := 0, 0
	var actorEnd, ipEnd time.Time
	for _, h := range holds {
		if h.Actor == p.Actor {
			total++
			actorEnd = xrEarliest(actorEnd, h.Until)
			if h.OrderID != p.OrderID && (h.BaseCents == p.Base || sameProduct(p.Products, h.Products)) {
				return p.state("limited", h.Until)
			}
			if h.OrderID == p.OrderID && !p.Renewing {
				return p.state("limited", h.Until)
			}
		}
		if h.Network != "" && p.Network == h.Network && p.Base == h.BaseCents {
			shared++
			ipEnd = xrEarliest(ipEnd, h.Until)
		}
	}
	if total >= 2 {
		return p.state("limited", actorEnd)
	}
	if shared >= 2 {
		return p.state("limited", ipEnd)
	}
	return nil
}

// Sweep once in FIFO order. Claims overlap across SKUs, buyers and price
// bands. An offer belongs to exactly one order for up to 30 seconds.
func (p *xrPrice) admit(store xrPoolStore, action string, now time.Time) (*paymentdomain.XRPayState, error) {
	holds, line, err := store.LockXRPool(now)
	if err != nil {
		return nil, err
	}
	if action == "leave" {
		return p.state("left", time.Time{}), store.DropXRWaiter(p.OrderID)
	}
	if blocked := p.policy(holds); blocked != nil {
		return blocked, store.DropXRWaiter(p.OrderID)
	}
	until, err := store.XRTimeoutCooldown(p.Actor, now)
	if err != nil {
		return nil, err
	}
	if until.After(now) {
		return p.state("cooldown", until), store.DropXRWaiter(p.OrderID)
	}
	busy := map[int64]time.Time{}
	for _, h := range holds {
		raw, err := decimal.NewFromString(strings.TrimPrefix(h.AmountKey, "CNY:"))
		if err != nil {
			continue
		}
		if n, err := xrCents(raw); err == nil {
			busy[n] = h.Until
		}
	}
	for _, w := range line {
		if w.Offered > 0 {
			busy[w.Offered] = w.Until
		}
	}
	var own *paymentdomain.XRPayWaiter
	ahead := 0
	for i := range line {
		w := &line[i]
		if w.OrderID == p.OrderID {
			if p.Renewing || w.UseBalance != p.UseBalance || w.ChannelID != p.ChannelID || w.Actor != p.Actor || w.Floor != p.Floor || w.Base != p.Base {
				return p.state("changed", time.Time{}), store.DropXRWaiter(p.OrderID)
			}
			own = w
		} else if w.Actor == p.Actor && !p.Renewing {
			return p.state("other_queue", w.Until), nil
		}
		if w.Offered == 0 {
			n, _ := xrNext(w.Floor, w.Base, busy, false)
			if n > 0 {
				w.Offered = n
				w.Until = now.Add(xrOfferWindow)
				if err := store.SaveXRWaiter(w); err != nil {
					return nil, err
				}
				busy[n] = w.Until
			}
		}
		if own == nil && w.Floor <= p.Max && w.Base >= p.Floor {
			ahead++
		}
	}
	if own != nil && own.Offered != 0 {
		if action != "accept" {
			r := p.state("ready", own.Until)
			r.Amount = decimal.New(own.Offered, -2).StringFixed(2)
			return r, nil
		}
		p.Step = int(own.Offered - p.Base)
		return nil, store.DropXRWaiter(p.OrderID)
	}
	if action == "accept" || action == "poll" && own == nil {
		return p.state("left", time.Time{}), nil
	}
	n, until := xrNext(p.Floor, p.Max, busy, p.Renewing)
	if n > 0 {
		return nil, p.selectAmount(n)
	}
	if p.Renewing {
		return p.state("restart_busy", until), nil
	}
	if own == nil {
		own = &p.XRPayWaiter
	}
	own.Until = now.Add(xrPresence)
	if err := store.SaveXRWaiter(own); err != nil {
		return nil, err
	}
	r := p.state("waiting", until)
	r.Position = ahead + 1
	return r, nil
}
func (p *xrPrice) selectAmount(n int64) error {
	if n < p.Floor || n > p.Max {
		return fmt.Errorf("amount range: %w", ErrPaymentInvalid)
	}
	p.Step = int(n - p.Base)
	return nil
}
