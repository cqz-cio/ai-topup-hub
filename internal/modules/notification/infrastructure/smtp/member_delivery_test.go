package smtp

import (
	"bufio"
	"fmt"
	"github.com/dujiao-next/internal/config"
	f "github.com/dujiao-next/internal/modules/fulfillment/domain"
	"github.com/dujiao-next/internal/modules/notification/application/format"
	o "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeCard = "PAIPLUS-ABCDEFGH23-ABCDEFGH45"

func fixtureDelivery(id uint, title, text string) o.Order {
	when := time.Date(2026, 12, 25, 6, 28, 0, 0, time.UTC)
	return o.Order{ID: id, OrderNo: "DJ00000000000000000042", Status: "delivered", PaidAt: &when, UserID: 3,
		Items:       []o.OrderItem{{OrderID: id, ProductID: id, Quantity: 1, TitleJSON: jsonmap.JSON{"zh-CN": title}, ManualFormSubmissionJSON: jsonmap.JSON{"订单邮箱": "WRONG@example.org"}}},
		Fulfillment: &f.Fulfillment{OrderID: id, DeliveredAt: &when, Type: "upstream", Status: "delivered", Payload: text}}
}

func TestMemberDeliveryContent(t *testing.T) {
	for _, tc := range []struct {
		name           string
		id             uint
		title, payload string
		wants          []string
	}{
		{"codex", 47, "Codex 500 点数充值", "卡密：" + fakeCard + "\n兑换地址：https://cdk.qzweb.cloud/", []string{fakeCard, "菲律宾", "500", "PHP", "cdk.qzweb.cloud"}},
		{"plus", 30, "ChatGPT Plus", "卡密：" + fakeCard + "\n上游 DO_NOT_MAIL", []string{fakeCard, "Plus", "cdk.qzweb.cloud"}},
		{"ios", 121, "ChatGPT Pro 100 美元（iOS 美区）", "卡密：IOS-DEMO-0000\n兑换地址：https://example.org/ios", []string{"IOS-DEMO-0000", "example.org/ios", "iOS 美区"}},
		{"iosNoURL", 121, "ChatGPT Pro 100 美元（iOS 美区）", "IOS-DEMO-1000", []string{"IOS-DEMO-1000", "查看兑换说明"}},
		{"account", 125, "Plus 成品号", "邮箱密码：DO_NOT_MAIL\n兑换卡密：" + fakeCard, []string{"当天", "质保"}},
		{"geminiAccount", 128, "Gemini 成品号", "DO_NOT_MAIL", []string{"6 小时", "gemini-pro-login", "美国"}},
		{"geminiCard", 141, "Gemini 月卡", "兑换码：DEMO-CODE-01\n兑换地址：https://redeem.example.org/act\n补充备注 DO_NOT_MAIL", []string{"DEMO-CODE-01", "redeem.example.org/act", "30 天"}},
		{"fallback", 47, "Codex", "ELLPLUS-DO_NOT_MAIL\nhttps://bad.example.org", []string{"我的订单"}},
		{"manual", 44, "人工代充", "DO_NOT_MAIL", []string{"充值结果"}},
		{"stock", 99, "新商品", "LOCAL-TEST-01", []string{"LOCAL-TEST-01"}},
		{"handoff", 47, "Codex", "DO_NOT_MAIL", []string{"商家已确认交付"}},
		{"unsafe", 141, "Gemini 月卡", "卡密：DO_NOT_MAIL\n兑换地址：https://bad.example.org@bad.example.org/", []string{"订单"}},
		{"missing", 141, "Gemini 月卡", "卡密：DO_NOT_MAIL", []string{"订单"}},
		{"fields", 143, "Gemini 月卡", "请先核对账号", []string{"DEMO-CODE-02", "redeem.example.org"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := fixtureDelivery(tc.id, tc.title, tc.payload)
			if tc.id >= 141 || tc.id == 128 {
				a.Fulfillment.Type = "manual"
			}
			switch tc.name {
			case "account", "geminiAccount":
				a.Items[0].SKUSnapshotJSON = jsonmap.JSON{"spec_values": map[string]any{"zh-CN": "美国"}}
			case "missing":
				a.Items[0].Quantity = 2
			case "stock":
				a.Fulfillment.Type = "auto"
			case "fields":
				a.Fulfillment.LogisticsJSON = jsonmap.JSON{"entries": []any{map[string]any{"key": "兑换码", "value": "DEMO-CODE-02"}, map[string]any{"key": "兑换入口", "value": "https://redeem.example.org/"}}}
			case "handoff":
				a.Fulfillment.ManualMark = &f.ManualMark{Remark: "DO_NOT_MAIL"}
			}
			m := format.MemberDelivery(&a)
			v, err := renderDelivery(m)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(m.Subject, fakeCard) || !strings.Contains(m.Subject, "000042") {
				t.Fatal("invalid subject")
			}
			for _, b := range []string{v.html, v.plain} {
				for _, part := range append(tc.wants, "2026-12-25 14:28", "Cqz0924ttxk", "www.qzweb.cloud/me/orders", a.OrderNo) {
					if !strings.Contains(b, part) {
						t.Error("missing", part)
					}
				}
				for _, part := range []string{"bad.example.org", "DO_NOT_MAIL", "WRONG@", "ZgotmplZ"} {
					if strings.Contains(b, part) {
						t.Error("unsafe", part)
					}
				}
				if tc.id == 125 && strings.Contains(b, fakeCard) {
					t.Fatal("account leaked")
				}
			}
		})
	}
}

func TestMemberDeliverySMTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	raw := make(chan string, 3)
	go func() {
		for i := 0; i < 3; i++ {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			reader := textproto.NewReader(bufio.NewReader(conn))
			fmt.Fprint(conn, "220 localhost test\r\n")
			for {
				line, e := reader.ReadLine()
				if e != nil {
					break
				}
				if strings.HasPrefix(line, "RCPT") && i == 0 {
					fmt.Fprint(conn, "451 try again later\r\n")
					break
				}
				if line == "DATA" {
					fmt.Fprint(conn, "354 send\r\n")
					body, e := reader.ReadDotBytes()
					if e == nil {
						raw <- string(body)
						fmt.Fprint(conn, "250 accepted\r\n")
					}
					break
				}
				fmt.Fprint(conn, "250 OK\r\n")
			}
			conn.Close()
		}
	}()
	svc := New(&config.EmailConfig{Enabled: true, Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "demo@example.org"})
	a := fixtureDelivery(47, "Codex 500 点", "卡密："+fakeCard+"\n兑换地址：https://cdk.qzweb.cloud/")
	if r, e := svc.SendMemberDelivery("owner@example.org", &a); e == nil || !r {
		t.Fatal("temporary failure should retry")
	}
	for _, name := range []string{"single", "mixed"} {
		if name == "mixed" {
			b := fixtureDelivery(125, "Plus 成品号", "密码 DO_NOT_MAIL")
			c := fixtureDelivery(141, "Gemini <script>alert(1)</script>", "兑换码：DEMO-GEM-1\n兑换码：DEMO-GEM-2\n兑换链接：https://redeem.example.org/")
			c.Fulfillment.Type = "manual"
			c.Items[0].Quantity = 2
			a.Children = []o.Order{a, b, c}
		}
		if r, e := svc.SendMemberDelivery("owner@example.org", &a); e != nil || r {
			t.Fatal("SMTP", e)
		}
		select {
		case payload := <-raw:
			m, e := mail.ReadMessage(strings.NewReader(payload))
			if e != nil {
				t.Fatal(e)
			}
			typ, params, e := mime.ParseMediaType(m.Header.Get("Content-Type"))
			if typ != "multipart/alternative" || e != nil || m.Header.Get("To") != "owner@example.org" || !strings.Contains(m.Header.Get("Subject"), "000042") {
				t.Fatal("headers")
			}
			reader := multipart.NewReader(m.Body, params["boundary"])
			for _, mimeType := range []string{"text/plain", "text/html"} {
				part, e := reader.NextPart()
				if e != nil || !strings.HasPrefix(part.Header.Get("Content-Type"), mimeType) {
					t.Fatal("part", e)
				}
				data, e := io.ReadAll(part)
				if e != nil {
					t.Fatal(e)
				}
				body := string(data)
				if strings.Count(body, fakeCard) != 1 || strings.Contains(body, "DO_NOT_MAIL") || strings.Contains(body, "WRONG@example.org") || strings.Contains(body, "ZgotmplZ") {
					t.Fatal("customer content")
				}
				if name == "mixed" && (!strings.Contains(body, "Plus 成品号") || strings.Count(body, "DEMO-GEM-") != 2 || mimeType == "text/html" && strings.Contains(body, "<script>")) {
					t.Fatal("mixed delivery")
				}
				if dir := os.Getenv("DELIVERY_PREVIEW"); dir != "" && mimeType == "text/html" {
					if e = os.WriteFile(filepath.Join(dir, name+".html"), data, 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			if _, e = reader.NextPart(); e != io.EOF {
				t.Fatal("unexpected attachment")
			}
		case <-time.After(time.Second):
			t.Fatal("loopback mailbox empty")
		}
	}
}
