package smtp

import (
	"errors"
	"fmt"
	"html"
	"net"
	"net/textproto"
	"strings"

	d "github.com/dujiao-next/internal/modules/coupon/domain"
	"github.com/dujiao-next/internal/modules/notification/contract"
	"github.com/dujiao-next/internal/telegramidentity"
)

func rewardYuan(n int64) string { return fmt.Sprintf("%d.%02d", n/100, n%100) }
func renderReward(r d.Reward) (string, messageContent) {
	return rewardMessage(r, false)
}
func rewardMessage(r d.Reward, reminder bool) (string, messageContent) {
	subject := "🎁 您的本月专属优惠券已到账，感谢您一直以来的支持！"
	heading := "💙 感谢您一路相伴"
	copy := "感谢您一直以来对 π星卡社 的信任与支持。\n根据您上个月的消费记录及连续购买情况，我们为您送上本月专属优惠。"
	label := "🎁 会员专属回购券"
	extra := fmt.Sprintf("您的专属奖励记录\n上月有效消费　¥%s\n连续购买时间　%d 个月\n基础消费奖励　¥%s\n连续购买奖励　¥%s\n本月获得优惠　¥%s\n\n保持每月购买，即可持续享受会员专属奖励。连续购买满 12 个月，还可获得更高额度的回购优惠！", rewardYuan(r.Spend), r.Streak, rewardYuan(r.Base), rewardYuan(r.Bonus), rewardYuan(r.Face()))
	end := "感谢您的陪伴，祝您使用愉快！"
	if r.Kind == d.Welcome {
		subject = fmt.Sprintf("🎁 感谢您的首次购买，π星卡社送您一张 %d 元优惠券！", r.Face()/100)
		heading = "🎉 欢迎加入 π星卡社"
		copy = "感谢您对 π星卡社 的信任与支持，很高兴为您提供服务。\n为感谢您的首次购买，我们为您准备了一份专属回购礼物，期待您的再次光临！"
		label = "🎁 新用户专属回购券"
		extra = "💙 持续购买，享受更多优惠\n在 π星卡社，您的每一次购买都值得回馈。\n\n每月消费达标，次月可获得专属优惠券。\n连续购买时间越长，优惠券金额越高。\n登录会员账户，结算时即可享受符合条件的优惠。"
		end = "感谢您的支持，期待与您长久相伴！"
	}
	if r.IsGift() {
		subject = "🎁 π星卡社 12 月回馈，满 100 减 5 元优惠券已到账"
		heading = "💙 感谢您 12 月的支持"
		copy = "感谢您本月在 π星卡社 购物。我们已为您的会员账户送上一张 5 元回购券，下次购买时就能用。"
		label = "🎁 12 月专属回购券"
		extra = "使用方法\n登录本次购买时使用的会员账户，符合条件的商品满 100 元，结算时系统将自动选用可用优惠中金额最高的一张，无需输入券码。\n\n这是一次额外回馈，不影响您参加首购及月度回购活动。"
		end = "祝您使用愉快，期待下次见！"
		if r.Kind == d.HistoryGift {
			heading = "💙 感谢您一直以来的支持"
			copy = "感谢您曾在 π星卡社 购物。我们已为您的会员账户送上一张 5 元回购券，下次购买时就能用。"
		}
	}
	const link = "https://www.qzweb.cloud/"
	const note = "温馨提示\n优惠券仅限本人账户使用，不可提现、转赠或叠加使用，逾期自动失效。部分商品不参与活动，具体以结算页面为准。"
	const sign = "π星卡社\n让 AI 服务更简单、更实惠\nwww.qzweb.cloud"
	amount := "¥" + rewardYuan(r.Face())
	terms := fmt.Sprintf("满 %d 元即可使用\n有效期：45 天\n到期时间：%s（北京时间）\n已自动发放至您的会员账户", r.Minimum/100, r.ExpiresAt.In(d.Beijing).Format("2006-01-02 15:04:05"))
	if reminder {
		subject = fmt.Sprintf("π星卡社 · 您的 %d 元回购券即将到期", r.Face()/100)
		heading = "别忘了您的会员回购券"
		copy = "您有一张尚未使用的回购券。若近期准备续费，请留意下面的到期时间。"
		label = "会员回购券"
		terms = fmt.Sprintf("满 %d 元可用\n请在北京时间 %s 前使用", r.Minimum/100, r.ExpiresAt.In(d.Beijing).Format("2006-01-02 15:04:05"))
		extra = "请登录收到本邮件的会员账号，结算时自动选择符合条件的最优惠券，无需输入券码。如已使用，请忽略此邮件。"
		end = "感谢您的支持，祝您使用愉快！"
	}
	intro := "亲爱的用户，您好！\n\n" + copy
	plain := strings.Join([]string{heading, intro, label, amount, terms, "立即前往商城使用 " + link, extra, note, end, sign}, "\n\n")
	rich := func(text string) string { return strings.ReplaceAll(html.EscapeString(text), "\n", "<br>") }
	body := fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body style="margin:0;background:#edf9ff;font-family:Arial,'Microsoft YaHei',sans-serif;color:#183c58"><div style="max-width:560px;margin:auto;background:white;border-top:6px solid #0586be;padding:24px 20px;line-height:1.8;font-size:15px"><div style="font-size:21px;font-weight:bold;color:#075985">%s</div><p>%s</p><div style="border-radius:14px;background:#e7f8ff;border:1px solid #9edaf3;text-align:center;padding:18px 6px;color:#075985"><b>%s</b><div style="font-size:36px;font-weight:bold;color:#007fb4">%s</div>%s</div><p style="text-align:center;margin:22px auto"><a href="%s" style="display:inline-block;color:white;background:#0278af;padding:10px 25px;border-radius:20px;text-decoration:none;font-weight:bold">立即前往商城使用</a></p><p>%s</p><p style="border-top:1px solid #ddeef7;padding-top:15px;font-size:13px;color:#425d74">%s</p><p>%s</p><div style="color:#075985;font-size:14px">%s</div></div></body></html>`,
		rich(heading), rich(intro), rich(label), rich(amount), rich(terms), link, rich(extra), rich(note), rich(end), rich(sign))
	return subject, messageContent{plain: plain, html: body}
}
func (s *Service) SendReward(to string, r d.Reward) (bool, error) {
	return s.sendRewardMail(to, r, false)
}
func (s *Service) SendRewardReminder(to string, r d.Reward) (bool, error) {
	return s.sendRewardMail(to, r, true)
}
func (s *Service) sendRewardMail(to string, r d.Reward, reminder bool) (bool, error) {
	if telegramidentity.IsPlaceholderEmail(to) {
		return false, contract.ErrInvalidEmail
	}
	from, addr, err := s.prepareSMTPEnvelope(to, "π星卡社")
	if err != nil {
		return !errors.Is(err, contract.ErrInvalidEmail), err
	}
	subject, body := rewardMessage(r, reminder)
	msg, err := composeMessage(from, to, subject, "", body)
	if err != nil {
		return false, err
	}
	err = s.sendSMTPMessage(addr, to, msg)
	if isSenderQuota(err) {
		return true, d.ErrMailQuota
	}
	var response *textproto.Error
	var op *net.OpError
	retry := errors.As(err, &response) && response.Code/100 == 4 || errors.As(err, &op) && op.Op == "dial"
	return retry, err
}

func isSenderQuota(err error) bool {
	var reply *textproto.Error
	if !errors.As(err, &reply) || reply.Code < 400 || reply.Code >= 600 {
		return false
	}
	msg := strings.ToLower(reply.Msg)
	for _, s := range []string{"5.4.5", "daily user sending limit", "daily sending quota", "daily sending limit", "sender rate limit", "user-rate limit exceeded", "reached a limit for sending mail"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}
