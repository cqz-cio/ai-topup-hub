package ipaccessrules

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/ipaccess"
	ipstore "github.com/dujiao-next/internal/modules/ipaccess/infrastructure/gormstore"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestIPAccessMigrationAndLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		nested  bool
	}{{"enabled flat", true, false}, {"disabled nested", false, true}, {"enabled nested", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ip.db")), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { sqlDB.Close() })
			if err = db.AutoMigrate(&ipaccess.Rule{}, &ipaccess.Version{}, &settingsstore.SettingRecord{}); err != nil {
				t.Fatal(err)
			}
			list := []string{"192.0.2.4", "::ffff:192.0.2.4", "2001:db8:1::a/64", "invalid"}
			raw := jsonmap.JSON{"enabled": tc.enabled, "max_pending_orders_per_user": float64(7)}
			if tc.nested {
				raw["guest"] = map[string]any{"enabled": true}
				raw["common"] = map[string]any{"ip_blacklist": list, "other": "keep"}
			} else {
				raw["ip_blacklist"] = list
			}
			if err = db.Create(&settingsstore.SettingRecord{Key: constants.SettingKeyOrderRiskControlConfig, ValueJSON: raw}).Error; err != nil {
				t.Fatal(err)
			}
			if tc.nested {
				if err = db.Exec("UPDATE settings SET value_json=CAST(value_json AS TEXT) WHERE key=?", constants.SettingKeyOrderRiskControlConfig).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err = Migrate(db); err != nil {
				t.Fatal(err)
			}
			if err = Migrate(db); err != nil {
				t.Fatal(err)
			}
			var setting settingsstore.SettingRecord
			if err = db.First(&setting).Error; err != nil {
				t.Fatal(err)
			}
			if _, has := setting.ValueJSON["ip_blacklist"]; has || setting.ValueJSON["max_pending_orders_per_user"] != float64(7) {
				t.Fatalf("order settings changed: %v", setting.ValueJSON)
			}
			if tc.nested {
				common := setting.ValueJSON["common"].(map[string]any)
				if len(common) != 1 || common["other"] != "keep" {
					t.Fatal(common)
				}
			}
			ctx := context.Background()
			store := ipstore.New(db)
			svc := ipaccess.New(store, []string{"198.51.100.0/28"})
			rows, total, err := svc.History(ctx, "", "", 1, 20)
			if err != nil || total != 2 {
				t.Fatalf("migration count %d: %v", total, err)
			}
			var old uint
			for _, row := range rows {
				if row.Address == "192.0.2.4" {
					old = row.ID
				}
			}
			for _, ip := range []string{"::ffff:192.0.2.4", "2001:db8:1::ffff"} {
				blocked, err := svc.OrderBlocked(ip)
				if err != nil || blocked != tc.enabled {
					t.Fatalf("order scope %s: %v %v", ip, blocked, err)
				}
				blocked, err = svc.Blocked(ctx, ip, false)
				if err != nil || blocked {
					t.Fatal("legacy scope widened")
				}
			}
			if err = svc.Create(ctx, "192.0.2.4", "reviewed", 24, 11, "203.0.113.1", old); err != nil {
				t.Fatal(err)
			}
			if blocked, err := svc.Blocked(ctx, "::ffff:192.0.2.4", false); err != nil || !blocked {
				t.Fatal("promotion did not take effect", err)
			}
			if err = svc.Create(ctx, "192.0.2.4", "duplicate", 0, 11, "203.0.113.1", 0); !errors.Is(err, ipaccess.ErrConflict) {
				t.Fatal("duplicate", err)
			}
			if err = svc.Create(ctx, "192.0.2.4", "stale", 0, 11, "203.0.113.1", old); !errors.Is(err, ipaccess.ErrConflict) {
				t.Fatal("stale promotion", err)
			}
			for _, target := range []string{"203.0.113.0/24", "198.51.100.0/24", "127.0.0.1", "::ffff:203.0.113.1", "::/0"} {
				if err = svc.Create(ctx, target, "reason", 0, 11, "203.0.113.1", 0); !errors.Is(err, ipaccess.ErrProtected) {
					t.Fatalf("unprotected %s: %v", target, err)
				}
			}
			active, _, _ := svc.History(ctx, "192.0.2", "active", 1, 20)
			if len(active) != 1 || active[0].ReplacesID == nil || active[0].ExpiresAt == nil {
				t.Fatal(active)
			}
			if err = svc.Revoke(ctx, active[0].ID, 19); err != nil {
				t.Fatal(err)
			}
			if err = Migrate(db); err != nil {
				t.Fatal(err)
			}
			if blocked, err := svc.OrderBlocked("192.0.2.4"); err != nil || blocked {
				t.Fatal("old rule resurrected", err)
			}
			// An expired slot is reusable without revoking the historical rule.
			if err = svc.Create(ctx, "192.0.2.4", "second", 1, 20, "203.0.113.1", 0); err != nil {
				t.Fatal(err)
			}
			if err = db.Model(&ipaccess.Rule{}).Where("slot = ?", "192.0.2.4").Update("expires_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
				t.Fatal(err)
			}
			if err = svc.Create(ctx, "192.0.2.4", "third", 0, 20, "203.0.113.1", 0); err != nil {
				t.Fatal(err)
			}
			expired, total, err := svc.History(ctx, "", "expired", 1, 20)
			if err != nil || total != 1 || expired[0].RevokedAt != nil {
				t.Fatalf("expiry history: %+v %v", expired, err)
			}
		})
	}
}
