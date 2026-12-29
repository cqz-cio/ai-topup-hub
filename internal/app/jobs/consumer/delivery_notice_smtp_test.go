package consumer

import (
	"bufio"
	"context"
	"fmt"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	fd "github.com/dujiao-next/internal/modules/fulfillment/domain"
	smtp "github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	od "github.com/dujiao-next/internal/modules/order/domain"
	settings "github.com/dujiao-next/internal/modules/settings/application"
	ss "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"mime"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestGeminiNoticeLocalSMTP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan string, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(6 * time.Second))
		r := textproto.NewReader(bufio.NewReader(conn))
		reply := func(line string) { fmt.Fprintf(conn, "%s\r\n", line) }
		reply("220 test.invalid")
		for {
			line, e := r.ReadLine()
			if e != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "RCPT TO:") && !strings.Contains(line, "<fixture@example.invalid>"):
				reply("550 wrong recipient")
			case line == "DATA":
				reply("354 enter data")
				b, e := r.ReadDotBytes()
				if e != nil {
					return
				}
				accepted <- string(b)
				reply("250 accepted")
			case line == "QUIT":
				reply("221 bye")
				return
			default:
				reply("250 test.invalid")
			}
		}
	}()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	db, e := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	must(e)
	must(db.AutoMigrate(&ss.SettingRecord{}))
	repo := ss.New(db)
	_, e = repo.Upsert(constants.SettingKeySMTPConfig, jsonmap.JSON{"enabled": true, "order_notification_enabled": false})
	must(e)
	cfg := &config.Config{Email: config.EmailConfig{Enabled: true, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, From: "shop@example.invalid"}}
	admin := uint(44)
	now := time.Now()
	o := &od.Order{ID: 91, OrderNo: "SAMPLE-091", GuestEmail: "fixture@example.invalid", Status: "completed", Items: []od.OrderItem{{FulfillmentType: "manual", SKUSnapshotJSON: jsonmap.JSON{}, ManualFormSubmissionJSON: jsonmap.JSON{od.DeliveryNoticeEmail: "fixture@example.invalid"}}}, Fulfillment: &fd.Fulfillment{Type: "manual", Status: "delivered", DeliveredBy: &admin, DeliveredAt: &now, Payload: "UNSAFE-SAMPLE"}}
	consumer := &Consumer{Container: &container.Container{Config: cfg, SettingService: settings.NewService(repo), EmailSender: smtp.New(&cfg.Email)}, orderReader: orderStatusEmailWorkerOrderRepoStub{order: o}}
	current, err := consumer.SettingService.GetSMTPSetting(cfg.Email)
	must(err)
	if !current.Enabled || current.OrderNotificationEnabled {
		t.Fatal("test toggles do not match site")
	}
	task, e := queue.NewOrderStatusEmailTask(queue.OrderStatusEmailPayload{OrderID: o.ID, Status: "delivered"})
	must(e)
	must(consumer.handleOrderStatusEmail(context.Background(), task))
	if len(accepted) != 0 {
		t.Fatal("leaked global mail")
	}
	o.Items[0].SKUSnapshotJSON[od.DeliveryNoticeFlag] = true
	must(consumer.handleOrderStatusEmail(context.Background(), task))
	select {
	case raw := <-accepted:
		msg, e := mail.ReadMessage(strings.NewReader(raw))
		must(e)
		subject, e := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
		must(e)
		if !strings.Contains(subject, "已发货") || !strings.Contains(msg.Header.Get("To"), "fixture@example.invalid") || strings.Contains(raw, "attachment;") || strings.Contains(raw, "UNSAFE-SAMPLE") {
			t.Fatal("receipt headers or private data")
		}
		t.Log("receipt accepted by isolated loopback SMTP; standard mail suppressed, recipient and subject verified")
	case <-time.After(2 * time.Second):
		t.Fatal("no receipt")
	}
}
