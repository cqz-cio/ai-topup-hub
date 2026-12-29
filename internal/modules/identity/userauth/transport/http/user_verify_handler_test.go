package userauthhttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	captcha "github.com/dujiao-next/internal/modules/captcha/contract"
	captchahttp "github.com/dujiao-next/internal/modules/captcha/transport/http"
	"github.com/dujiao-next/internal/modules/identity/userauth/recovery"
	"github.com/gin-gonic/gin"
)

type verifySettingsStub struct{}

func (verifySettingsStub) GetEmailVerificationEnabled(bool) (bool, error) { return true, nil }
func (verifySettingsStub) GetRegistrationEnabled(bool) (bool, error)      { return true, nil }

type verifyAuthStub struct {
	calls int
	err   error
}

func (s *verifyAuthStub) SendVerifyCode(context.Context, string, string, string) error {
	s.calls++
	return s.err
}

func TestAnonymousPurposeWhitelistRunsBeforeService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, purpose := range []string{"change_email_old", "change_email_new", "telegram_bind"} {
		auth := &verifyAuthStub{}
		router := gin.New()
		router.POST("/code", NewUserVerifyHandler(verifySettingsStub{}, nil, auth, nil).SendUserVerifyCode)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/code", strings.NewReader(`{"email":"buyer@example.com","purpose":"`+purpose+`"}`)))
		if auth.calls != 0 || strings.Contains(rec.Body.String(), `"sent":true`) {
			t.Fatalf("purpose %s reached sender", purpose)
		}
	}
}

func TestSendProtectionUsesHTTPStatusAndRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{ErrVerifyCodeTooFrequent, 429}, {ErrVerificationUnavailable, 503}} {
		auth := &verifyAuthStub{err: tc.err}
		router := gin.New()
		router.POST("/code", NewUserVerifyHandler(verifySettingsStub{}, nil, auth, nil).SendUserVerifyCode)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/code", strings.NewReader(`{"email":"buyer@example.com","purpose":"register"}`)))
		if rec.Code != tc.status || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("status=%d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
		}
	}
}

type recoveryStub struct {
	verifySettingsStub
	replies                 chan string
	check, begin, result    error
	last                    string
	attempts, abuse, called int
}

func (s *recoveryStub) CheckIP(context.Context, string) error             { return s.check }
func (s *recoveryStub) Abuse(context.Context, string) error               { s.abuse++; return nil }
func (s *recoveryStub) Begin(context.Context, string, string, bool) error { return s.begin }
func (s *recoveryStub) Finish(_ context.Context, _ string, _ string, failed bool) error {
	if failed {
		s.attempts++
	}
	return nil
}
func (s *recoveryStub) Verify(scene string, p captchahttp.CaptchaPayloadRequest, _ string) error {
	s.last = scene
	if p.TurnstileToken != "fresh" {
		return captcha.ErrInvalid
	}
	return nil
}
func (s *recoveryStub) SendVerifyCode(_ context.Context, email, purpose, locale string) error {
	err := s.result
	s.replies <- purpose
	return err
}
func (s *recoveryStub) ResetPassword(email, code, password string) error { s.called++; return s.result }
func (s *recoveryStub) ChangePassword(uint, string, string) error        { return nil }

func TestRecoveryHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &recoveryStub{replies: make(chan string, 10)}
	r := gin.New()
	r.POST("/send", NewUserVerifyHandler(s, s, s, s).SendUserVerifyCode)
	r.POST("/submit", NewUserPasswordHandler(s, RecoveryChecks{s, s}).UserForgotPassword)
	call := func(path, token string) (int, string) {
		body := fmt.Sprintf(`{"email":"test@example.invalid","purpose":"reset","code":"000000","new_password":"test-only","captcha_payload":{"turnstile_token":%q}}`, token)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	for _, path := range []string{"/send", "/submit"} {
		for _, token := range []string{"", "invalid", strings.Repeat("a", 2049)} {
			_, b := call(path, token)
			if strings.Contains(b, `"status_code":0`) {
				t.Fatal(path, b)
			}
		}
		s.check = recovery.ErrUnavailable
		if code, _ := call(path, "fresh"); code != 503 {
			t.Fatal(code)
		}
		s.check = recovery.ErrPaused
		if code, _ := call(path, "fresh"); code != 429 {
			t.Fatal(code)
		}
		s.check = nil
		s.begin = recovery.ErrReplay
		_, b := call(path, "fresh")
		if strings.Contains(b, `"status_code":0`) {
			t.Fatal(b)
		}
		s.begin = nil
	}
	if s.called != 0 || len(s.replies) != 0 || s.abuse != 8 {
		t.Fatal("unverified entry")
	}
	var neutral string
	for _, err := range []error{nil, ErrUserNotFound, ErrVerifyCodeTooFrequent, errors.New("unavailable")} {
		s.result = err
		_, b := call("/send", "fresh")
		if neutral == "" {
			neutral = b
		}
		if b != neutral || !strings.Contains(b, `"accepted":true`) || s.last != "reset_send_code" {
			t.Fatal(b)
		}
		select {
		case p := <-s.replies:
			if p != "reset" {
				t.Fatal(p)
			}
		case <-time.After(time.Second):
			t.Fatal("no dispatch")
		}
	}
	s.begin = recovery.ErrPaused
	if _, b := call("/send", "fresh"); b != neutral {
		t.Fatal(b)
	}
	_, blocked := call("/submit", "fresh")
	if len(s.replies) != 0 || s.called != 0 {
		t.Fatal("paused requests reached application")
	}
	s.begin = nil
	for _, err := range []error{ErrUserNotFound, ErrVerifyCodeExpired, ErrVerifyCodeInvalid, ErrVerifyCodeAttemptsExceeded} {
		s.result = err
		_, b := call("/submit", "fresh")
		if b != blocked || s.last != "reset_submit" {
			t.Fatal(b, blocked)
		}
	}
	s.result = nil
	_, b := call("/submit", "fresh")
	if s.attempts != 4 || s.called != 5 || !strings.Contains(b, `"reset":true`) {
		t.Fatal(b)
	}
}
