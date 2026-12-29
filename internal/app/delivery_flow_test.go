package app

import (
	"bufio"
	"fmt"
	"github.com/dujiao-next/internal/config"
	fa "github.com/dujiao-next/internal/modules/fulfillment/application"
	f "github.com/dujiao-next/internal/modules/fulfillment/domain"
	user "github.com/dujiao-next/internal/modules/identity/user/domain"
	"github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	oc "github.com/dujiao-next/internal/modules/order/contract"
	o "github.com/dujiao-next/internal/modules/order/domain"
	os "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	pc "github.com/dujiao-next/internal/modules/procurement/contract"
	ps "github.com/dujiao-next/internal/modules/procurement/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

type dummyQueue struct{ oc.Queue }

func (*dummyQueue) EnqueueStatusEmail(uint, string) error { return nil }
func TestDeliveryFlowOnLoopback(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, e := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	must(e)
	sql, e := db.DB()
	must(e)
	sql.SetMaxOpenConns(1)
	defer sql.Close()
	must(db.AutoMigrate(&user.User{}, &o.Order{}, &o.OrderItem{}, &f.Fulfillment{}))
	repo := os.New(db, "fake-demo-guest-credential-not-for-production")
	dt := time.Now()
	must(db.Create(&user.User{ID: 3, Status: "active", Email: "customer@example.invalid", EmailVerifiedAt: &dt, PasswordHash: "x"}).Error)
	parent := uint(10)
	for _, id := range []uint{9, 10, 11, 12} {
		a := o.Order{ID: id, OrderNo: fmt.Sprintf("DJ%020d", id), UserID: 3, PaidAt: &dt, Status: "paid"}
		if id > 10 {
			a.ParentID = &parent
		}
		if id == 9 {
			a.Status = "delivered"
		}
		must(db.Create(&a).Error)
		if id == 10 {
			continue
		}
		item := o.OrderItem{OrderID: id, ProductID: 47, Quantity: 1, TitleJSON: jsonmap.JSON{"zh-CN": "Codex 500 点"}, FulfillmentType: "upstream"}
		if id == 12 {
			item.TitleJSON = jsonmap.JSON{"zh-CN": "Gemini Pro 月卡"}
			item.FulfillmentType = "manual"
			item.ProductID = 141
			item.ManualFormSubmissionJSON = jsonmap.JSON{"订单邮箱": "wrong@example.invalid"}
		}
		must(db.Create(&item).Error)
	}
	must(db.Create(&f.Fulfillment{OrderID: 9, Type: "auto", Status: "delivered", Payload: "UNRELATED-PRIVATE", DeliveredAt: &dt}).Error)
	cursor, e := repo.PrepareDeliveryMail()
	must(e)
	if cursor != 1 {
		t.Fatal(cursor)
	}
	life := ps.NewLifecycle(db, nil, nil, config.EmailConfig{})
	auto := &pc.Fulfillment{Type: "auto", Status: "delivered", Payload: "卡密：PAIPLUS-ABCDEFGH23-ABCDEFGH45\n兑换地址：https://cdk.qzweb.cloud/"}
	must(life.CreateUpstreamFulfillment(11, auto, dt))
	must(repo.UpdateStatus(11, "delivered", map[string]any{"updated_at": dt}))
	status, e := life.SyncParentStatus(10, dt)
	must(e)
	if status != "partially_delivered" {
		t.Fatal(status)
	}
	must(repo.FlushDeliveryMail(t.Context(), dt, func(string, *o.Order) (bool, error) { t.Fatal("partial or history mailed"); return false, nil }))
	service := fa.New(fa.Options{OrderStore: repo, OrderQueue: &dummyQueue{}})
	_, e = service.CreateManual(fa.CreateManualInput{OrderID: 12, AdminID: 1, DeliveryData: jsonmap.JSON{"entries": []any{map[string]any{"key": "兑换码", "value": "DEMO-GEM-01"}, map[string]any{"key": "兑换入口", "value": "https://example.org/start"}}}})
	must(e)
	parentOrder, e := repo.GetByID(10)
	must(e)
	if parentOrder.Status != "delivered" {
		t.Fatal("root", parentOrder.Status)
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	must(e)
	defer ln.Close()
	box := make(chan []byte, 2)
	go func() {
		conn, e := ln.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		r := textproto.NewReader(bufio.NewReader(conn))
		fmt.Fprint(conn, "220 localhost test\r\n")
		for {
			line, e := r.ReadLine()
			if e != nil {
				return
			}
			if strings.HasPrefix(line, "RCPT") && !strings.Contains(line, "<customer@example.invalid>") {
				fmt.Fprint(conn, "550 wrong recipient\r\n")
				return
			}
			if line == "DATA" {
				fmt.Fprint(conn, "354 enter data\r\n")
				b, e := r.ReadDotBytes()
				if e == nil {
					box <- b
					fmt.Fprint(conn, "250 accepted\r\n")
				}
				return
			}
			fmt.Fprint(conn, "250 OK\r\n")
		}
	}()
	cfg := config.EmailConfig{Enabled: true, Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "demo@example.invalid"}
	sender := smtp.New(&cfg)
	must(repo.FlushDeliveryMail(t.Context(), dt.Add(time.Second), sender.SendMemberDelivery))
	if len(box) != 1 {
		t.Fatal("no receipt")
	}
	raw := <-box
	m, e := mail.ReadMessage(strings.NewReader(string(raw)))
	must(e)
	_, params, e := mime.ParseMediaType(m.Header.Get("Content-Type"))
	must(e)
	reader := multipart.NewReader(m.Body, params["boundary"])
	for range 2 {
		p, e := reader.NextPart()
		must(e)
		v, e := io.ReadAll(p)
		must(e)
		body := string(v)
		for _, needle := range []string{"PAIPLUS-ABCDEFGH23-ABCDEFGH45", "DEMO-GEM-01", "DJ00000000000000000010", "https://example.org/start", "https://cdk.qzweb.cloud/"} {
			if !strings.Contains(body, needle) {
				t.Fatal("missing", needle)
			}
		}
		for _, secret := range []string{"wrong@example.invalid", "UNRELATED-PRIVATE"} {
			if strings.Contains(body, secret) {
				t.Fatal("incorrect content")
			}
		}
	}
	must(life.CreateUpstreamFulfillment(11, auto, dt.Add(time.Second)))
	_, e = repo.PrepareDeliveryMail()
	must(e)
	must(repo.FlushDeliveryMail(t.Context(), dt.Add(time.Hour), func(string, *o.Order) (bool, error) { t.Fatal("duplicate"); return false, nil }))
	t.Log("PASS isolated prior order, automated child, partial hold, manual structured child, member RCPT, two MIME parts with both codes, repeated upstream and restart")
}
