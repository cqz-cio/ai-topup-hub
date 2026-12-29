package format

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	f "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

type OrderItemCounts struct {
	Total    int
	Auto     int
	Manual   int
	Upstream int
}

func BuildOrderItemSummaries(items []orderdomain.OrderItem, locale string) (string, string, OrderItemCounts) {
	counts := OrderItemCounts{Total: len(items)}
	if len(items) == 0 {
		empty := localizedNotificationText(locale, "暂无商品明细", "暫無商品明細", "No item details")
		return empty, empty, counts
	}

	allLines := make([]string, 0, len(items))
	fulfillmentLines := make([]string, 0, len(items))
	for idx, item := range items {
		line := buildNotificationOrderItemLine(idx, item, locale)
		allLines = append(allLines, line)

		switch NormalizeFulfillmentType(item.FulfillmentType) {
		case constants.FulfillmentTypeAuto:
			counts.Auto++
		case constants.FulfillmentTypeUpstream:
			counts.Upstream++
			fulfillmentLines = append(fulfillmentLines, line)
		default:
			counts.Manual++
			fulfillmentLines = append(fulfillmentLines, line)
		}
	}

	if len(fulfillmentLines) == 0 {
		fulfillmentLines = append(fulfillmentLines, localizedNotificationText(locale, "无需人工跟进", "無需人工跟進", "No manual follow-up required"))
	}
	return strings.Join(allLines, "\n"), strings.Join(fulfillmentLines, "\n"), counts
}

func buildNotificationOrderItemLine(index int, item orderdomain.OrderItem, locale string) string {
	title := resolveNotificationLocalizedJSON(item.TitleJSON, locale, constants.LocaleZhCN)
	if title == "" {
		title = localizedNotificationText(locale, "未命名商品", "未命名商品", "Unnamed item")
	}

	skuText := buildNotificationSKUSummary(item.SKUSnapshotJSON, locale)
	fulfillmentLabel := notificationFulfillmentLabel(locale, item.FulfillmentType)
	line := fmt.Sprintf("%d. %s", index+1, title)
	if skuText != "" {
		line += " / " + skuText
	}
	line += fmt.Sprintf(" x%d", item.Quantity)
	if fulfillmentLabel != "" {
		line += " [" + fulfillmentLabel + "]"
	}
	return line
}

func buildNotificationSKUSummary(snapshot jsonmap.JSON, locale string) string {
	if len(snapshot) == 0 {
		return ""
	}
	specText := notificationInterfaceText(snapshot["spec_values"], locale, constants.LocaleZhCN)
	if specText != "" {
		return specText
	}
	code := strings.TrimSpace(fmt.Sprintf("%v", snapshot["sku_code"]))
	if code == "" || code == "<nil>" {
		return ""
	}
	return code
}

func BuildDeliverySummary(locale string, counts OrderItemCounts) string {
	return localizedNotificationText(
		locale,
		fmt.Sprintf("共%d项，自动交付%d项，人工交付%d项，上游交付%d项", counts.Total, counts.Auto, counts.Manual, counts.Upstream),
		fmt.Sprintf("共%d項，自動交付%d項，人工交付%d項，上游交付%d項", counts.Total, counts.Auto, counts.Manual, counts.Upstream),
		fmt.Sprintf("Total %d items, auto %d, manual %d, upstream %d", counts.Total, counts.Auto, counts.Manual, counts.Upstream),
	)
}

func notificationFulfillmentLabel(locale, fulfillmentType string) string {
	switch NormalizeFulfillmentType(fulfillmentType) {
	case constants.FulfillmentTypeAuto:
		return localizedNotificationText(locale, "自动交付", "自動交付", "Auto")
	case constants.FulfillmentTypeUpstream:
		return localizedNotificationText(locale, "上游交付", "上游交付", "Upstream")
	default:
		return localizedNotificationText(locale, "人工交付", "人工交付", "Manual")
	}
}

func NormalizeFulfillmentType(fulfillmentType string) string {
	switch strings.ToLower(strings.TrimSpace(fulfillmentType)) {
	case constants.FulfillmentTypeAuto:
		return constants.FulfillmentTypeAuto
	case constants.FulfillmentTypeUpstream:
		return constants.FulfillmentTypeUpstream
	default:
		return constants.FulfillmentTypeManual
	}
}

func notificationInterfaceText(value interface{}, locale, defaultLocale string) string {
	switch typed := value.(type) {
	case jsonmap.JSON:
		return resolveNotificationLocalizedJSON(typed, locale, defaultLocale)
	case map[string]interface{}:
		return resolveNotificationLocalizedJSON(jsonmap.JSON(typed), locale, defaultLocale)
	case nil:
		return ""
	default:
		text := strings.TrimSpace(fmt.Sprintf("%v", typed))
		if text == "<nil>" {
			return ""
		}
		return text
	}
}

func resolveNotificationLocalizedJSON(value jsonmap.JSON, locale, defaultLocale string) string {
	if len(value) == 0 {
		return ""
	}
	if text := strings.TrimSpace(fmt.Sprintf("%v", value[locale])); text != "" && text != "<nil>" {
		return text
	}
	if text := strings.TrimSpace(fmt.Sprintf("%v", value[defaultLocale])); text != "" && text != "<nil>" {
		return text
	}
	for _, item := range value {
		if text := strings.TrimSpace(fmt.Sprintf("%v", item)); text != "" && text != "<nil>" {
			return text
		}
	}
	return ""
}

func localizedNotificationText(locale, zhCN, zhTW, enUS string) string {
	switch normalizeNotificationLocale(locale) {
	case constants.LocaleZhTW:
		return zhTW
	case constants.LocaleEnUS:
		return enUS
	default:
		return zhCN
	}
}

const OrderInbox = "https://www.qzweb.cloud/me/orders"
const redemption = "https://cdk.qzweb.cloud/"

type DeliveryItem struct {
	Title, Spec                    string
	Quantity                       int
	Codes                          []string
	Link, Label, Hint, Note, Guide string
}
type DeliveryMessage struct {
	Subject, Heading, Intro, Number, Date string
	Items                                 []DeliveryItem
}

var storeCard = regexp.MustCompile(`^PAIPLUS-[A-HJ-NP-Z2-9]{10}-[A-HJ-NP-Z2-9]{10}$`)
var codeLine = regexp.MustCompile(`(?i)^(?:(?:兑换卡密|卡密|兑换码|卡号|CDK|CODE|激活码)(?:\s*#?\d+)?\s*[:：]\s*)?([A-Za-z0-9_-]{6,128})$`)
var addressLine = regexp.MustCompile(`^(?:(?:兑换|充值|激活|使用)(?:站|入口|地址|链接|网址|网站)\s*[:：]\s*)?(https://\S+)$`)
var geminiCode = regexp.MustCompile(`(?i)^(?:兑换卡密|卡密|兑换码|CDK|CODE|激活码)(?:\s*#?\d+)?\s*[:：]`)
var sensitive = regexp.MustCompile(`(?i)密码|密钥|账号|帐号|邮箱|2fa|验证码|token|session|password|secret|@`)
var codexPoints = map[uint]int{130: 150, 46: 250, 47: 500, 131: 750, 48: 1000, 132: 1500, 49: 2500}

func manualURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" || len(raw) > 320 || !strings.Contains(u.Hostname(), ".") || net.ParseIP(u.Hostname()) != nil || strings.ContainsAny(raw, `<>"'\`) {
		return ""
	}
	return u.String()
}

// Only extract customer-facing codes. No raw fulfillment, upstream prose,
// account credentials, operator notes or checkout form ever reach the template.
func deliveryCodes(item orderdomain.OrderItem, ful *f.Fulfillment) ([]string, string) {
	manual := item.ProductID >= 141 && item.ProductID <= 143 && ful.Type == constants.FulfillmentTypeManual
	ios := item.ProductID == 121 && ful.Type == constants.FulfillmentTypeUpstream
	external := manual || ios
	text := ful.Payload
	if manual {
		if rows, ok := ful.LogisticsJSON["entries"].([]any); ok {
			for _, r := range rows {
				pair, _ := r.(map[string]any)
				key, _ := pair["key"].(string)
				val, _ := pair["value"].(string)
				text += "\n" + key + "：" + val
			}
		}
	}
	var link string
	seen := map[string]bool{}
	var codes []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := addressLine.FindStringSubmatch(line); m != nil {
			if !external {
				continue
			}
			u := manualURL(m[1])
			if u == "" || link != "" && link != u {
				return nil, ""
			}
			link = u
			continue
		}
		m := codeLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		code := m[1]
		if !external && !storeCard.MatchString(code) && !(ful.Type == constants.FulfillmentTypeAuto && !sensitive.MatchString(text)) {
			continue
		}
		if external && !geminiCode.MatchString(line) && sensitive.MatchString(text) {
			continue
		}
		if !seen[code] {
			codes = append(codes, code)
			seen[code] = true
		}
	}
	if len(codes) == 0 || len(codes) != item.Quantity || len(codes) > 100 {
		return nil, ""
	}
	if !external && storeCard.MatchString(codes[0]) {
		link = redemption
	}
	return codes, link
}

func deliveryItem(it orderdomain.OrderItem, ful *f.Fulfillment, allowCodes bool) DeliveryItem {
	title := resolveNotificationLocalizedJSON(it.TitleJSON, "zh-CN", "zh-CN")
	if title == "" {
		title = "订单商品"
	}
	x := DeliveryItem{Title: title, Quantity: it.Quantity, Link: OrderInbox, Label: "查看交付内容", Hint: "领取说明", Note: "请登录下单账号，在「我的订单」中查看交付内容和使用说明。"}
	if ful.ManualMark != nil {
		x.Note = "商家已确认交付。请在订单详情中核对交付说明，如有疑问请提供订单号联系客服。"
		return x
	}
	if it.ProductID == 125 || it.ProductID == 128 || it.SKUSnapshotJSON[orderdomain.DeliveryNoticeFlag] == true || strings.Contains(title, "成品") || strings.Contains(title, "账号") {
		x.Spec = notificationInterfaceText(it.SKUSnapshotJSON["spec_values"], constants.LocaleZhCN, constants.LocaleZhCN)
		x.Note = "请登录商城，在「我的订单」中领取账号资料，并按照商品说明核对登录和质保期限。"
		if it.ProductID == 125 {
			x.Note = "请登录商城领取账号和登录说明，并于交付当天激活。订阅质保一个月。"
		}
		if it.ProductID == 128 {
			x.Note = "请在发货后 6 小时内完成首次登录并核对订阅。质保按所选规格从发货时起算。"
			x.Label = "领取账号资料"
			x.Guide = "https://www.qzweb.cloud/blog/gemini-pro-login"
		}
		return x
	}
	if allowCodes {
		x.Codes, x.Link = deliveryCodes(it, ful)
	}
	if len(x.Codes) == 0 {
		x.Link = OrderInbox
		if strings.Contains(title, "代充") {
			x.Note = "您的代充订单已交付。请登录目标账号核对充值结果，交付记录可在订单详情中查看。"
		}
		return x
	}
	x.Label = "前往兑换中心"
	x.Hint = "兑换前请确认"
	x.Note = "请核对目标账号和商品规格，按订单中的说明完成兑换。提交后可查询进度，请勿重复提交。"
	if x.Link == "" {
		x.Link = OrderInbox
		x.Label = "查看兑换说明"
	}
	if points := codexPoints[it.ProductID]; points > 0 {
		x.Title = fmt.Sprintf("Codex %d 点（菲律宾）", points)
		x.Note = "仅限付费订阅有效、账单币种为菲律宾比索（PHP）的账号。请核对账号和点数后再提交。兑换不会延长订阅。"
	}
	if it.ProductID >= 141 && it.ProductID <= 143 {
		x.Note = "请等原会员或试用到期、账号恢复免费状态后再兑换。订阅质保从成功开通起算 30 天。"
		if x.Link != OrderInbox {
			x.Label = "前往兑换"
		}
	}
	if it.ProductID == 121 {
		x.Note = "请按订单中的 iOS 美区兑换说明及时使用，核对目标账号后再确认充值。"
		if x.Link != OrderInbox {
			x.Label = "前往兑换"
		}
	}
	return x
}

func MemberDelivery(o *orderdomain.Order) DeliveryMessage {
	msg := DeliveryMessage{Number: o.OrderNo, Heading: "您的订单已交付", Intro: "您好！感谢您的购买。请查看下方商品的交付信息和使用说明。"}
	suffix := o.OrderNo[max(0, len(o.OrderNo)-6):]
	msg.Subject = fmt.Sprintf("【π星卡社】订单已交付（尾号 %s）", suffix)
	var latest time.Time
	leaves := append([]orderdomain.Order(nil), o.Children...)
	if len(leaves) == 0 {
		leaves = []orderdomain.Order{*o}
	}
	sort.Slice(leaves, func(i, j int) bool { return leaves[i].ID < leaves[j].ID })
	for _, child := range leaves {
		ful := child.Fulfillment
		if ful == nil || ful.DeliveredAt == nil {
			continue
		}
		if ful.DeliveredAt.After(latest) {
			latest = *ful.DeliveredAt
		}
		for _, it := range child.Items {
			msg.Items = append(msg.Items, deliveryItem(it, ful, len(child.Items) == 1))
		}
	}
	msg.Date = latest.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04")
	if len(msg.Items) == 1 && len(msg.Items[0].Codes) > 0 {
		msg.Subject = fmt.Sprintf("【π星卡社】订单已交付，请查收卡密（尾号 %s）", suffix)
		msg.Heading = "您的卡密已发放"
		msg.Intro = "您好！感谢您的购买。请复制下方卡密，按提示完成兑换。"
		if msg.Items[0].Link == redemption {
			msg.Intro = "您好！感谢您的购买。请复制下方卡密，前往兑换中心完成充值。"
		}
	}
	return msg
}
