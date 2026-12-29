package smtp

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/dujiao-next/internal/modules/notification/application/format"
	"github.com/dujiao-next/internal/modules/notification/contract"
	order "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/telegramidentity"
)

func renderDelivery(m format.DeliveryMessage) (messageContent, error) {
	if len(m.Items) == 0 || strings.ContainsAny(m.Number, "\r\n") {
		return messageContent{}, errors.New("invalid delivery message")
	}
	var rich bytes.Buffer
	if err := deliveryHTML.Execute(&rich, m); err != nil {
		return messageContent{}, err
	}
	var plain strings.Builder
	fmt.Fprintf(&plain, "π星卡社 · 订单交付通知\n\n%s\n%s\n", m.Heading, m.Intro)
	for _, v := range m.Items {
		fmt.Fprintf(&plain, "\n%s × %d\n", v.Title, v.Quantity)
		if v.Spec != "" {
			fmt.Fprintln(&plain, v.Spec)
		}
		for _, code := range v.Codes {
			fmt.Fprintln(&plain, "兑换卡密", code)
		}
		fmt.Fprintf(&plain, "%s %s\n%s\n%s\n", v.Label, v.Link, v.Hint, v.Note)
		if v.Guide != "" {
			fmt.Fprintln(&plain, "查看首次登录教程", v.Guide)
		}
	}
	fmt.Fprintf(&plain, "\n订单号 %s\n交付时间 %s（北京时间）\n查看我的订单 %s\n\n售后微信 Cqz0924ttxk，联系时请提供订单号。\n请勿转发本邮件，或向他人透露卡密和验证码。\n\nπ星卡社 · 让 AI 服务更简单、更实惠\nhttps://www.qzweb.cloud/", m.Number, m.Date, format.OrderInbox)
	return messageContent{plain: plain.String(), html: rich.String()}, nil
}

func (s *Service) SendMemberDelivery(to string, o *order.Order) (bool, error) {
	if telegramidentity.IsPlaceholderEmail(to) {
		return false, contract.ErrInvalidEmail
	}
	from, addr, err := s.prepareSMTPEnvelope(to, "π星卡社")
	if err != nil {
		return !errors.Is(err, contract.ErrInvalidEmail), err
	}
	m := format.MemberDelivery(o)
	content, err := renderDelivery(m)
	if err != nil {
		return false, err
	}
	message, err := composeMessage(from, to, m.Subject, "", content)
	if err != nil {
		return false, err
	}
	err = s.sendSMTPMessage(addr, to, message)
	var reply *textproto.Error
	var network *net.OpError
	retry := isSenderQuota(err) || errors.As(err, &reply) && reply.Code/100 == 4 || errors.As(err, &network) && network.Op == "dial"
	return retry, err
}

var deliveryHTML = template.Must(template.New("delivery").Funcs(template.FuncMap{
	"domain": func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return u.Hostname()
	},
}).Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light">
<title>{{.Subject}}</title>
<style>
body{margin:0;background:#edf8fd;color:#183c58;font-family:"Microsoft YaHei","PingFang SC",Arial,sans-serif;-webkit-text-size-adjust:100%}
table{border-spacing:0;border:0;width:100%;font:inherit;color:inherit}td{padding:0}a{text-decoration:none;color:#026d9f}
.shell{padding:26px 16px}.mail{margin:auto;max-width:584px;background:white;border-top:5px solid #0486be;border-radius:15px;overflow:hidden}
.content{padding:24px 32px 22px}.intro{font-size:15px;line-height:1.75;color:#425e73;margin:9px 0 20px}
.brand{font-size:19px;font-weight:bold;color:#075985}.brand img{vertical-align:middle;margin-right:8px;width:42px;height:42px;object-fit:contain}
h1{font-size:25px;line-height:1.4;color:#113956;margin:23px 0 0}
.ticket{border:1px solid #aeddf1;background:#edf9ff;border-radius:13px;padding:19px 22px 20px}
.product{font-size:16px;line-height:1.55;font-weight:bold;color:#114964}
.code{font:700 25px/1.3 Consolas,'Courier New',monospace;letter-spacing:.5px;color:#054f77;margin:5px 0 15px;word-break:break-all}
.cta{display:inline-block;background:#0278af;color:white;border-radius:9px;line-height:1.5;padding:11px 28px;font-size:15px;font-weight:bold}
.hint{font-size:14px;line-height:1.85;color:#405e72;margin:16px 0 20px}
.order{border-top:1px solid #e0edf4;padding:16px 0 13px;font-size:14px;line-height:1.7}
.order td{padding:3px 0;vertical-align:top}.tag{color:#657e90;width:90px}.val{color:#1f4055;text-align:right;overflow-wrap:anywhere}
.note{border-top:1px solid #e0edf4;padding-top:17px;color:#506a7e;font-size:13px;line-height:1.85}
.foot{text-align:center;margin:17px auto 0;font-size:12px;color:#5e7b90;line-height:1.8}
@media(max-width:520px){.shell{padding:12px 8px!important}.content{padding:18px 17px!important}.ticket{padding:16px 13px!important}.code{font-size:clamp(17px,5.1vw,23px)!important;letter-spacing:0!important}.brand{font-size:17px!important}.brand img{width:36px!important;height:36px!important;margin-right:5px!important}h1{font-size:22px!important;margin-top:19px!important}.intro{font-size:14px!important;margin-bottom:16px!important}.order{font-size:13px!important}.tag{width:64px!important}.cta{display:block!important;padding:10px 4px!important}.product{font-size:15px!important}.hint{font-size:13px!important} .note{font-size:13px!important}.foot{font-size:11px!important}}
@media(max-width:355px){.note{font-size:12px!important}.val{font-size:12px!important}}
.code.long{font-size:clamp(12px,3.5vw,19px);letter-spacing:0;overflow-wrap:anywhere}
@media(max-width:520px){.code.long{font-size:clamp(12px,4.35vw,19px)!important}}
</style>
</head>
<body style="margin:0;background:#edf8fd;color:#183c58;font-family:'Microsoft YaHei','PingFang SC',Arial,sans-serif;-webkit-text-size-adjust:100%">
<div style="display:none;max-height:0;overflow:hidden;opacity:0">{{.Intro}}</div>
<div class="shell" style="padding:26px 16px">
<div class="mail" style="margin:auto;max-width:584px;background:white;border-top:5px solid #0486be;border-radius:15px;overflow:hidden"><div class="content" style="padding:24px 32px 22px">
<table role="presentation" style="border-spacing:0;border:0;width:100%;font:inherit;color:inherit"><tr><td class="brand" style="padding:0;font-size:19px;font-weight:bold;color:#075985"><img src="https://www.qzweb.cloud/brand/patrick-logo.png" alt="" style="vertical-align:middle;margin-right:8px;width:42px;height:42px;object-fit:contain">π星卡社</td><td style="padding:0;text-align:right;font-size:13px;color:#607c91">订单交付通知</td></tr></table>
<h1 style="font-size:25px;line-height:1.4;color:#113956;margin:23px 0 0">{{.Heading}}</h1>
<p class="intro" style="font-size:15px;line-height:1.75;color:#425e73;margin:9px 0 20px">{{.Intro}}</p>
{{range .Items}}
<div class="ticket" style="border:1px solid #aeddf1;background:#edf9ff;border-radius:13px;padding:19px 22px 20px">
<table role="presentation" class="product" style="border-spacing:0;border:0;width:100%;font:inherit;color:inherit;font-size:16px;line-height:1.55;font-weight:bold;color:#114964"><tr><td style="padding:0">{{.Title}}{{if .Spec}}<br><span style="font-size:14px;font-weight:normal">{{.Spec}}</span>{{end}}</td><td style="padding:0;text-align:right;white-space:nowrap">× {{.Quantity}}</td></tr></table>
<div style="border-top:1px dashed #a5d5ea;margin:14px 0 15px"></div>
<div style="text-align:center">
{{if .Codes}}<div style="color:#416b83;font-size:13px">兑换卡密</div>
{{range .Codes}}<div class="code{{if gt (len .) 23}} long{{end}}" style="font:700 25px/1.3 Consolas,'Courier New',monospace;letter-spacing:.5px;color:#054f77;margin:5px 0 15px;word-break:break-all;{{if gt (len .) 23}}font-size:19px;letter-spacing:0;{{end}}">{{.}}</div>{{end}}{{end}}
<a class="cta" href="{{.Link}}" style="text-decoration:none;color:#026d9f;display:inline-block;background:#0278af;color:white;border-radius:9px;line-height:1.5;padding:11px 28px;font-size:15px;font-weight:bold">{{.Label}}</a>
{{if ne .Link "https://www.qzweb.cloud/me/orders"}}<div style="font-size:13px;margin-top:9px;word-break:break-all"><a href="{{.Link}}" style="text-decoration:none;color:#026d9f">{{domain .Link}}</a></div>{{end}}
</div></div>
<p class="hint" style="font-size:14px;line-height:1.85;color:#405e72;margin:16px 0 20px"><b style="color:#193c55">{{.Hint}}</b><br>{{.Note}}{{if .Guide}} <a href="{{.Guide}}" style="text-decoration:none;color:#026d9f">查看首次登录教程</a>{{end}}</p>
{{end}}
<div class="order" style="border-top:1px solid #e0edf4;padding:16px 0 13px;font-size:14px;line-height:1.7">
<table role="presentation" style="border-spacing:0;border:0;width:100%;font:inherit;color:inherit">
<tr><td class="tag" style="padding:0;color:#657e90;width:90px">订单号</td><td class="val" style="padding:0;color:#1f4055;text-align:right;overflow-wrap:anywhere;font-family:Consolas,monospace">{{.Number}}</td></tr>
<tr><td class="tag" style="padding:0;color:#657e90;width:90px">交付时间</td><td class="val" style="padding:0;color:#1f4055;text-align:right;overflow-wrap:anywhere">{{.Date}}（北京时间）</td></tr>
<tr><td colspan="2" style="padding:0;text-align:right;padding-top:7px"><a href="https://www.qzweb.cloud/me/orders" style="text-decoration:none;color:#026d9f;font-weight:bold">查看我的订单 &nbsp;→</a></td></tr>
</table></div>
<div class="note" style="border-top:1px solid #e0edf4;padding-top:17px;color:#506a7e;font-size:13px;line-height:1.85">售后微信 <b style="color:#244b65">Cqz0924ttxk</b>，联系时请提供订单号。<br>请勿转发本邮件，或向他人透露卡密和验证码。</div>
</div></div>
<div class="foot" style="text-align:center;margin:17px auto 0;font-size:12px;color:#5e7b90;line-height:1.8">π星卡社 &nbsp;·&nbsp; 让 AI 服务更简单、更实惠<br><a style="text-decoration:none;color:#026d9f;color:#53748a" href="https://www.qzweb.cloud/">www.qzweb.cloud</a></div>
</div>
</body>
</html>`))
