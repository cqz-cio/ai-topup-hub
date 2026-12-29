package spendstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	user "github.com/dujiao-next/internal/modules/identity/user/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/modules/wallet/spendauth"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const testKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func openTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:wallet_guard_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if err := db.AutoMigrate(&domain.SpendConfirmation{}, &domain.Transaction{}, &domain.Account{}, &user.User{}); err != nil {
		t.Fatal(err)
	}
	return db
}
func TestWalletRiskAndAtomicConsumption(t *testing.T) {
	db := openTestDB(t)
	now := time.Now()
	scope := wallet.SpendScope{UserID: 1, OrderID: 2, OrderNo: "TEST2", Session: "device", Total: "80.00", Amount: "80.00", Currency: "CNY"}
	required := func(scope wallet.SpendScope) bool {
		t.Helper()
		var r *wallet.SpendConfirmationRequired
		return errors.As(Authorize(db, scope, testKey), &r)
	}
	if !required(scope) {
		t.Fatal("new session")
	}
	approved := domain.SpendConfirmation{UserID: 1, Session: "device", Scope: scopeID(scope), ApprovedAt: &now, ExpiresAt: now.Add(lifetime)}
	if err := db.Create(&approved).Error; err != nil {
		t.Fatal(err)
	}
	expired := now.Add(-time.Second)
	if err := db.Model(&approved).Update("expires_at", expired).Error; err != nil {
		t.Fatal(err)
	}
	if !required(scope) {
		t.Fatal("expired approval")
	}
	if err := db.Model(&approved).Update("expires_at", now.Add(lifetime)).Error; err != nil {
		t.Fatal(err)
	}
	abort := errors.New("synthetic payment failure")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := Authorize(tx, scope, testKey); err != nil {
			return err
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out <- db.Transaction(func(tx *gorm.DB) error { return Authorize(tx, scope, testKey) })
		}()
	}
	wg.Wait()
	close(out)
	successes := 0
	for err := range out {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("expected one committed consumption", successes)
	}
	scope.OrderID++
	scope.OrderNo = "TEST3"
	if err := Authorize(db, scope, testKey); err != nil {
		t.Fatal("trusted small purchase", err)
	}
	high := scope
	high.Amount = "100.00"
	if !required(high) {
		t.Fatal("large purchase")
	}
	high.Amount = "1.00"
	high.Currency = "USD"
	if !required(high) {
		t.Fatal("foreign currency requires approval")
	}
	for i := 0; i < 2; i++ {
		r := domain.Transaction{UserID: 1, Type: constants.WalletTxnTypeOrderPay, Reference: fmt.Sprintf("fixture%d", i), CreatedAt: now}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if !required(scope) {
		t.Fatal("burst spending")
	}
	if !errors.Is(Authorize(db, scope, ""), spendauth.ErrUnavailable) {
		t.Fatal("absent independent key")
	}
}

type fixtureTOTP struct{}

func (fixtureTOTP) VerifyChallengeCode(uid uint, code string) error {
	if uid == 1 && code == "123456" {
		return nil
	}
	return spendauth.ErrCode
}
func TestAuthenticatorScopeAndAttemptLimit(t *testing.T) {
	db := openTestDB(t)
	now := time.Now()
	u := user.User{ID: 1, Email: "buyer@example.invalid", Status: "active", TOTPSecret: "fixture", TOTPEnabledAt: &now}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	actor := wallet.SpendActor{UserID: 1, Session: "device"}
	ctx := wallet.WithSpendActor(context.Background(), actor)
	service := New(db, testKey, nil, fixtureTOTP{})
	makeTicket := func(n uint) string {
		t.Helper()
		s := wallet.SpendScope{UserID: 1, Session: actor.Session, OrderID: n, OrderNo: fmt.Sprint(n), Amount: "120.00", Total: "120.00", Currency: "CNY"}
		var r *wallet.SpendConfirmationRequired
		if !errors.As(Authorize(db, s, testKey), &r) {
			t.Fatal("missing request")
		}
		return r.Ticket
	}
	a, b := makeTicket(1), makeTicket(2)
	first, err := service.Start(ctx, a)
	if err != nil || first.Method != "totp" {
		t.Fatal(err)
	}
	if err := service.Verify(ctx, b, first.ID, "123456"); err == nil {
		t.Fatal("cross-order confirmation")
	}
	if err := service.Verify(ctx, a, first.ID, "123456"); err != nil {
		t.Fatal(err)
	}
	second, err := service.Start(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Verify(ctx, b, second.ID, "123456"); err == nil {
		t.Fatal("TOTP used for a second order in same window")
	}
	for i := 0; i < 4; i++ {
		if !errors.Is(service.Verify(ctx, b, second.ID, "000000"), spendauth.ErrCode) {
			t.Fatal("expected failed attempt")
		}
	}
	if !errors.Is(service.Verify(ctx, b, second.ID, "123456"), spendauth.ErrInvalid) {
		t.Fatal("attempt limit")
	}
}

type failingWalletMailer struct{}

func (failingWalletMailer) SendCustomEmail(to, subject, body string) error {
	return errors.New("fixture delivery failed")
}
func TestImportedBalanceKeepsMailboxAndFailedEmailCannotAuthorize(t *testing.T) {
	db := openTestDB(t)
	now := time.Now()
	u := user.User{Email: "anchored@example.invalid", EmailVerifiedAt: &now, Status: "active", TOTPEnabledAt: &now, TOTPSecret: "new-fixture-factor"}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&domain.Account{UserID: u.ID, Balance: money.FromDecimal(decimal.NewFromInt(50)), CreatedAt: now.Add(-24 * time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	method, _, err := factor(db, u)
	if err != nil || method != "email" {
		t.Fatal("existing funds lost mailbox protection", err, method)
	}
	scope := wallet.SpendScope{UserID: u.ID, OrderID: 4, OrderNo: "FIX4", Session: "fixture", Amount: "20.00", Total: "20.00", Currency: "CNY"}
	var req *wallet.SpendConfirmationRequired
	if !errors.As(Authorize(db, scope, testKey), &req) {
		t.Fatal("missing confirmation")
	}
	guard := New(db, testKey, failingWalletMailer{}, fixtureTOTP{})
	ctx := wallet.WithSpendActor(context.Background(), wallet.SpendActor{UserID: u.ID, Session: scope.Session})
	if _, err := guard.Start(ctx, req.Ticket); !errors.Is(err, spendauth.ErrUnavailable) {
		t.Fatal("SMTP failure", err)
	}
	var row domain.SpendConfirmation
	if err := db.Where("user_id=?", u.ID).First(&row).Error; err != nil || row.Code != "" {
		t.Fatal("undelivered code armed", err)
	}
	if err := guard.Verify(ctx, req.Ticket, row.ID, "123456"); err == nil {
		t.Fatal("undelivered challenge verified")
	}
}
