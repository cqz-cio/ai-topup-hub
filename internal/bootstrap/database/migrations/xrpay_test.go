package migrations

import (
	"strings"
	"testing"

	"github.com/dujiao-next/internal/constants"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// Simulate the previous SQLite schema (receipt index only) with synthetic
// history. No production database, credentials or real checkout is used.
func TestXRPayUpgradeKeepsExistingPayments(t *testing.T) {
	db := setupRegistryMigrationTestDB(t)
	if err := db.AutoMigrate(&paymentdomain.Payment{}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP INDEX idx_payments_xr_pay_trade_hash",
		"ALTER TABLE payments DROP COLUMN xr_pay_trade_hash",
		"ALTER TABLE payments ADD COLUMN manual_receipt_key TEXT",
		"CREATE UNIQUE INDEX idx_payments_manual_receipt_key ON payments(manual_receipt_key)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	receipt := strings.Repeat("a", 64)
	for i := 1; i <= 3; i++ {
		p := paymentdomain.Payment{OrderID: uint(i), ChannelID: 1, ProviderType: constants.PaymentProviderEpay,
			ChannelType: constants.PaymentChannelTypeAlipay, Currency: "CNY", Amount: money.FromDecimal(decimal.New(1234, -2)),
			Status: constants.PaymentStatusPending, FeePolicy: constants.PaymentFeePolicyNone}
		if i == 1 {
			p.Status = constants.PaymentStatusSuccess
			p.XRPayReceiptHash = &receipt
		}
		if err := db.Omit("XRPayTradeHash").Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("UPDATE payments SET manual_receipt_key='old' WHERE order_id=1").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := AutoMigrate(); err != nil {
			t.Fatal(err)
		}
		if !db.Migrator().HasTable(&paymentdomain.XRPayAmountHold{}) {
			t.Fatal("missing amount guard")
		}
		var idx int64
		if err := db.Raw(`SELECT COUNT(*) FROM pragma_index_list('payments') WHERE "unique"=1 AND name IN ('idx_payments_xr_pay_receipt_hash','idx_payments_xr_pay_trade_hash','idx_payments_manual_receipt_key')`).Scan(&idx).Error; err != nil || idx != 3 {
			t.Fatalf("unique indexes=%d err=%v", idx, err)
		}
		var kept int64
		if err := db.Raw(`SELECT COUNT(*) FROM payments WHERE amount=12.34 AND currency='CNY' AND xr_pay_trade_hash IS NULL AND
            ((order_id=1 AND status='success' AND xr_pay_receipt_hash=? AND manual_receipt_key='old') OR
            (order_id IN (2,3) AND status='pending' AND xr_pay_receipt_hash IS NULL))`, receipt).Scan(&kept).Error; err != nil || kept != 3 {
			t.Fatalf("history changed count=%d err=%v", kept, err)
		}
		var holds int64
		if err := db.Model(&paymentdomain.XRPayAmountHold{}).Count(&holds).Error; err != nil || holds != 0 {
			t.Fatal("upgrade invented payment ownership")
		}
	}
}
