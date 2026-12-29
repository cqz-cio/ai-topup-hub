package integrationtest

import (
	"context"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/modules/identity/emailverification/digest"
	code "github.com/dujiao-next/internal/modules/identity/emailverification/domain"
	"github.com/dujiao-next/internal/shared/mailbrand"
)

const fixtureVerificationKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func verificationFixture(t *testing.T, email, purpose, raw string) string {
	t.Helper()
	key, err := digest.Key(fixtureVerificationKey)
	if err != nil {
		t.Fatal(err)
	}
	value, err := digest.Seal(key, email+"\x00"+purpose, raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

type captureCode struct{ value string }

func (c *captureCode) SendVerifyCode(_ string, raw string, _, _ string, _ mailbrand.Brand) error {
	c.value = raw
	return nil
}
func TestVerificationMailStoresOnlyScopedDigest(t *testing.T) {
	mail := &captureCode{}
	service, _, db := newRegistrationDomainPolicyAuthServiceWithSender(t, mail)
	email := "buyer@example.com"
	if err := service.SendVerifyCode(context.Background(), email, "register", "zh-CN"); err != nil {
		t.Fatal(err)
	}
	var row code.Code
	if err := db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	key, _ := digest.Key(fixtureVerificationKey)
	if len(mail.value) == 0 || !strings.HasPrefix(row.Code, "h1.") || !digest.Matches(key, email+"\x00register", row.Code, mail.value) {
		t.Fatal("verification delivery and digest do not match")
	}
	if digest.Matches(key, email+"\x00reset", row.Code, mail.value) || digest.Matches(key, "other@example.com\x00register", row.Code, mail.value) || digest.Matches(key, email+"\x00register", mail.value, mail.value) {
		t.Fatal("scope or legacy protection missing")
	}
}
