package gormstore

import (
	"errors"
	"fmt"
	"testing"
	"time"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	externalidentitydomain "github.com/dujiao-next/internal/modules/identity/externalidentity/domain"
	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupAdminSearchRepositoryTest(t *testing.T) (*userstore.Store, *Store, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:admin_search_repo_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.AutoMigrate(&userdomain.User{}, &externalidentitydomain.Identity{}, &orderdomain.Order{}, &orderdomain.OrderItem{}, &fulfillmentdomain.Fulfillment{}); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}
	return userstore.New(db), New(db, "test-guest-credential-secret-with-32-bytes"), db
}

func TestUserRepositoryListSupportsOAuthKeyword(t *testing.T) {
	userRepo, _, db := setupAdminSearchRepositoryTest(t)

	user1 := userdomain.User{Email: "telegram_6059928735@login.local", PasswordHash: "hash", DisplayName: "TG Buyer", Status: "active"}
	user2 := userdomain.User{Email: "normal@example.com", PasswordHash: "hash", DisplayName: "Normal User", Status: "active"}
	if err := db.Create(&user1).Error; err != nil {
		t.Fatalf("create user1 failed: %v", err)
	}
	if err := db.Create(&user2).Error; err != nil {
		t.Fatalf("create user2 failed: %v", err)
	}
	if err := db.Create(&externalidentitydomain.Identity{
		UserID:         user1.ID,
		Provider:       "telegram",
		ProviderUserID: "6059928735",
		Username:       "tg_demo_user",
	}).Error; err != nil {
		t.Fatalf("create oauth identity failed: %v", err)
	}

	users, total, err := userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, Keyword: "tg_demo_user"})
	if err != nil {
		t.Fatalf("list by username failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user1.ID {
		t.Fatalf("unexpected result by username: total=%d users=%+v", total, users)
	}

	users, total, err = userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, Keyword: "6059928735"})
	if err != nil {
		t.Fatalf("list by provider user id failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user1.ID {
		t.Fatalf("unexpected result by provider user id: total=%d users=%+v", total, users)
	}

	users, total, err = userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, UserID: user2.ID})
	if err != nil {
		t.Fatalf("list by user id failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user2.ID {
		t.Fatalf("unexpected result by user id: total=%d users=%+v", total, users)
	}
}

func TestOrderRepositoryListAdminSupportsUserKeyword(t *testing.T) {
	_, orderRepo, db := setupAdminSearchRepositoryTest(t)

	user := userdomain.User{Email: "telegram_6059928735@login.local", PasswordHash: "hash", DisplayName: "TG Buyer", Status: "active"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}
	if err := db.Create(&externalidentitydomain.Identity{
		UserID:         user.ID,
		Provider:       "telegram",
		ProviderUserID: "6059928735",
		Username:       "tg_demo_user",
	}).Error; err != nil {
		t.Fatalf("create oauth identity failed: %v", err)
	}

	order := orderdomain.Order{
		OrderNo:   "DJ-ORDER-TG-001",
		UserID:    user.ID,
		Status:    "paid",
		Currency:  "USD",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	rows, total, err := orderRepo.ListAdmin(ordercontract.ListFilter{Page: 1, PageSize: 20, UserKeyword: "tg_demo_user"})
	if err != nil {
		t.Fatalf("list orders by oauth username failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != order.ID {
		t.Fatalf("unexpected result by oauth username: total=%d rows=%+v", total, rows)
	}

	rows, total, err = orderRepo.ListAdmin(ordercontract.ListFilter{Page: 1, PageSize: 20, UserKeyword: "6059928735"})
	if err != nil {
		t.Fatalf("list orders by provider user id failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != order.ID {
		t.Fatalf("unexpected result by provider user id: total=%d rows=%+v", total, rows)
	}
}

func TestMemberDeliveryOutbox(t *testing.T) {
	s, db := setupOrderRefundRecordRepositoryTest(t)
	sql, _ := db.DB()
	defer sql.Close()
	sql.SetMaxOpenConns(1)
	now := time.Now().Truncate(time.Second)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(db.AutoMigrate(&fulfillmentdomain.Fulfillment{}))
	must(db.Create(&userdomain.User{ID: 3, Status: "active", Email: "member@example.org", PasswordHash: "x", EmailVerifiedAt: &now}).Error)
	add := func(id, userID, parent uint, status string) {
		a := orderdomain.Order{ID: id, UserID: userID, OrderNo: fmt.Sprintf("DJ%020d", id), PaidAt: &now, Status: status, GuestEmail: "guest@example.org"}
		if parent != 0 {
			a.ParentID = &parent
		}
		must(db.Create(&a).Error)
		must(db.Create(&orderdomain.OrderItem{OrderID: id, ProductID: 47, Quantity: 1, TitleJSON: jsonmap.JSON{"zh-CN": "Codex"}, FulfillmentType: "upstream"}).Error)
	}
	fulfill := func(id uint) {
		stamp := now.Add(-48 * time.Hour)
		must(db.Create(&fulfillmentdomain.Fulfillment{OrderID: id, Type: "upstream", Status: "delivered", Payload: "样例", DeliveredAt: &stamp}).Error)
	}
	add(1, 3, 0, "delivered")
	fulfill(1)
	add(2, 3, 0, "partially_delivered")
	add(3, 3, 2, "delivered")
	fulfill(3)
	add(4, 3, 2, "paid")
	cur, err := s.PrepareDeliveryMail()
	must(err)
	if cur != 2 {
		t.Fatal(cur)
	}
	calls := map[uint]int{}
	send := func(to string, order *orderdomain.Order) (bool, error) {
		if to != "member@example.org" {
			t.Fatal("wrong recipient")
		}
		calls[order.ID]++
		if order.ID == 2 && len(order.Children) != 2 {
			t.Fatal("missing children")
		}
		if order.ID == 6 || order.ID == 7 || order.ID == 12 {
			if calls[order.ID] == 1 {
				return true, errors.New("temporary")
			}
		}
		if order.ID == 8 {
			return false, errors.New("ambiguous")
		}
		return false, nil
	}
	flush := func() error { return s.FlushDeliveryMail(t.Context(), now, send) }
	must(flush())
	if len(calls) > 0 {
		t.Fatal("history was mailed")
	}
	add(5, 0, 0, "delivered")
	fulfill(5)
	for _, id := range []uint{6, 7, 8, 9, 10, 11, 12, 13} {
		add(id, 3, 0, "delivered")
		fulfill(id)
	}
	must(db.Model(&orderdomain.Order{}).Where("id=9").Update("paid_at", nil).Error)
	must(db.Model(&orderdomain.Order{}).Where("id=10").Update("reseller_id", 123).Error)
	must(db.Model(&orderdomain.Order{}).Where("id=11").Update("status", "refunded").Error)
	must(db.Model(&orderdomain.Order{}).Where("id=13").Update("status", "canceled").Error)
	fulfill(4)
	if flush() == nil || len(calls) != 4 || calls[2] > 0 {
		t.Fatalf("invalid send set %#v", calls)
	}
	must(db.Model(&orderdomain.Order{}).Where("id IN ?", []int{2, 4}).Update("status", "completed").Error)
	must(db.Model(&orderdomain.Order{}).Where("id=7").Update("status", "refunded").Error)
	// Stop after commit, before polling. A new start retains both queued work and cursor.
	add(14, 3, 0, "completed")
	fulfill(14)
	_, err = s.PrepareDeliveryMail()
	must(err)
	now = now.Add(2 * time.Minute)
	must(flush())
	must(flush())
	if len(calls) != 6 || calls[14] != 1 || calls[2] != 1 || calls[6] != 2 || calls[7] != 1 || calls[8] != 1 || calls[12] != 2 {
		t.Fatal(calls)
	}
	add(15, 3, 0, "delivered")
	fulfill(15)
	must(s.discoverDeliveryMail(db, now))
	must(db.Model(&userdomain.User{}).Where("id=3").Update("email", "changed@example.org").Error)
	must(flush())
	if calls[15] > 0 {
		t.Fatal("forwarded secret to changed mailbox")
	}
	var sent int64
	must(db.Model(&deliveryMail{}).Where("state='sent'").Count(&sent).Error)
	if sent != 4 {
		t.Fatal(sent)
	}
}
func TestMemberDeliveryConcurrent(t *testing.T) {
	s, db := setupOrderRefundRecordRepositoryTest(t)
	sql, _ := db.DB()
	defer sql.Close()
	sql.SetMaxOpenConns(1)
	now := time.Now()
	if err := db.AutoMigrate(&fulfillmentdomain.Fulfillment{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareDeliveryMail(); err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{&userdomain.User{ID: 1, Status: "active", Email: "a@example.org", PasswordHash: "x", EmailVerifiedAt: &now}, &orderdomain.Order{ID: 1, UserID: 1, OrderNo: "TEST", PaidAt: &now, Status: "delivered"}, &orderdomain.OrderItem{OrderID: 1, ProductID: 47, Quantity: 1, TitleJSON: jsonmap.JSON{"zh-CN": "x"}, FulfillmentType: "manual"}, &fulfillmentdomain.Fulfillment{OrderID: 1, Type: "manual", Status: "delivered", DeliveredAt: &now}} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	sends := make(chan string, 10)
	done := make(chan error, 8)
	for range 8 {
		go func() {
			done <- s.FlushDeliveryMail(t.Context(), now, func(to string, _ *orderdomain.Order) (bool, error) {
				sends <- to
				time.Sleep(10 * time.Millisecond)
				return false, nil
			})
		}()
	}
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if len(sends) != 1 {
		t.Fatal("duplicate or missing", len(sends))
	}
}
