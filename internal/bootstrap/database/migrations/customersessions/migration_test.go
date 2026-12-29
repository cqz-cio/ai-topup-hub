package customersessions

import (
	"fmt"
	"testing"
	"time"

	user "github.com/dujiao-next/internal/modules/identity/user/domain"
	settings "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestExistingCustomerCredentialCutoverRunsOnce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:customer_cutover_%d?mode=memory&cache=shared", time.Now().UnixNano())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&user.User{}, &settings.SettingRecord{}); err != nil {
		t.Fatal(err)
	}
	before := user.User{Email: "cutover@example.invalid", PasswordHash: "test", Status: "active", TokenVersion: 4}
	if err := db.Create(&before).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	var after user.User
	if err := db.First(&after, before.ID).Error; err != nil || after.TokenVersion != 5 || after.TokenInvalidBefore == nil {
		t.Fatal("cutover was not idempotent", err, after.TokenVersion)
	}
}
