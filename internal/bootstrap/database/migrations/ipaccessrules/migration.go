package ipaccessrules

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/ipaccess"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The source field is removed in the same transaction. Restarting cannot resurrect a revoked import.
func Migrate(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Some earlier imports stored JSON as SQLite TEXT rather than a BLOB.
		var row struct {
			ValueJSON []byte `gorm:"column:value_json"`
		}
		err := tx.Model(&settingsstore.SettingRecord{}).Select("value_json").Clauses(clause.Locking{Strength: "UPDATE"}).Where("key = ?", constants.SettingKeyOrderRiskControlConfig).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var raw jsonmap.JSON
		if len(row.ValueJSON) == 0 {
			return nil
		}
		if err = json.Unmarshal(row.ValueJSON, &raw); err != nil {
			return err
		}
		common, _ := raw["common"].(map[string]any)
		flat, hasFlat := raw["ip_blacklist"]
		nested, hasNested := common["ip_blacklist"]
		if !hasFlat && !hasNested {
			return nil
		}
		value := flat
		if _, v2 := raw["guest"]; v2 {
			value = nested
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var entries []string
		if err = json.Unmarshal(data, &entries); err != nil {
			return err
		}
		scope := ipaccess.Inactive
		if on, _ := raw["enabled"].(bool); on {
			scope = ipaccess.OrderOnly
		}
		for _, entry := range entries {
			p, err := ipaccess.Prefix(entry)
			if err != nil {
				continue
			} // The former order policy also ignored invalid entries.
			address := ipaccess.Address(p)
			r := ipaccess.Rule{Address: address, Slot: &address, Scope: scope, Reason: "由订单风控迁入", CreatedAt: time.Now().UTC()}
			if err = tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "slot"}}, DoNothing: true}).Create(&r).Error; err != nil {
				return err
			}
		}
		delete(raw, "ip_blacklist")
		delete(common, "ip_blacklist")
		if len(common) == 0 {
			delete(raw, "common")
		}
		return tx.Model(&settingsstore.SettingRecord{}).Where("key = ?", constants.SettingKeyOrderRiskControlConfig).Update("value_json", raw).Error
	})
}
