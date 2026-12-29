package turnstile

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	settingssecurity "github.com/dujiao-next/internal/modules/settings/schema/security"
)

func TestRecoveryRequiresCorrectSiteAndAction(t *testing.T) {
	for _, tc := range []struct {
		host, action    string
		success, accept bool
	}{
		{"www.qzweb.cloud", "password_recovery", true, true},
		{"other.invalid", "password_recovery", true, false},
		{"www.qzweb.cloud", "storefront_entry", true, false},
		{"www.qzweb.cloud", "", true, false},
		{"www.qzweb.cloud", "password_recovery", false, false},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"success":%t,"action":%q,"hostname":%q}`, tc.success, tc.action, tc.host)
		}))
		err := New().VerifyRecovery(settingssecurity.CaptchaTurnstileSetting{SecretKey: "fixture", VerifyURL: s.URL}, "fixture", "127.0.0.1")
		s.Close()
		if (err == nil) != tc.accept {
			t.Fatal(tc, err)
		}
	}
}
