package userauthhttp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	captcha "github.com/dujiao-next/internal/modules/captcha/contract"
	captchahttp "github.com/dujiao-next/internal/modules/captcha/transport/http"
	"github.com/dujiao-next/internal/modules/identity/userauth/challenge"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

var (
	ErrVerificationUnavailable = errors.New("verification protection unavailable")
	ErrInvalidVerifyPurpose    = errors.New("invalid verify purpose")
	ErrEmailExists             = errors.New("email exists")
	ErrEmailDomainNotAllowed   = errors.New("email domain not allowed")
)

// CaptchaVerifier 是发送验证码所需的验证码端口。
type CaptchaVerifier interface {
	Verify(scene string, payload captchahttp.CaptchaPayloadRequest, clientIP string) error
}

// UserVerifySettings 是发送验证码所需的设置端口。
type UserVerifySettings interface {
	GetEmailVerificationEnabled(defaultValue bool) (bool, error)
	GetRegistrationEnabled(defaultValue bool) (bool, error)
}

// UserVerifyAuth 是发送邮箱验证码端口。
type UserVerifyAuth interface {
	SendVerifyCode(ctx context.Context, email, purpose, locale string) error
}

// UserVerifyHandler 处理公开的发送邮箱验证码 HTTP 请求。
type UserVerifyHandler struct {
	settings UserVerifySettings
	captcha  CaptchaVerifier
	auth     UserVerifyAuth
}

func NewUserVerifyHandler(settings UserVerifySettings, captcha CaptchaVerifier, auth UserVerifyAuth) *UserVerifyHandler {
	if settings == nil {
		panic("user verify handler: settings is nil")
	}
	if auth == nil {
		panic("user verify handler: auth is nil")
	}
	return &UserVerifyHandler{settings: settings, captcha: captcha, auth: auth}
}

// UserSendVerifyCodeRequest 发送验证码请求。
type UserSendVerifyCodeRequest struct {
	Email          string                            `json:"email" binding:"required"`
	Purpose        string                            `json:"purpose" binding:"required"`
	CaptchaPayload captchahttp.CaptchaPayloadRequest `json:"captcha_payload"`
}

func (h *UserVerifyHandler) sendXRegisterCode(c *gin.Context) {
	c.Request = c.Request.WithContext(challenge.WithXRegistration(c.Request.Context()))
	h.SendUserVerifyCode(c)
}

// SendUserVerifyCode 发送用户邮箱验证码。
func (h *UserVerifyHandler) SendUserVerifyCode(c *gin.Context) {
	var req UserSendVerifyCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}

	purpose := strings.ToLower(strings.TrimSpace(req.Purpose))
	if purpose != constants.VerifyPurposeRegister && (purpose != constants.VerifyPurposeReset || challenge.IsXRegistration(c.Request.Context())) {
		ginutil.RespondError(c, response.CodeBadRequest, "error.verify_purpose_invalid", nil)
		return
	}

	emailVerificationEnabled, err := h.settings.GetEmailVerificationEnabled(true)
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.send_verify_code_failed", err)
		return
	}
	if !emailVerificationEnabled {
		ginutil.RespondError(c, response.CodeForbidden, "error.email_verification_disabled", nil)
		return
	}

	if purpose == constants.VerifyPurposeRegister {
		registrationEnabled, err := h.settings.GetRegistrationEnabled(true)
		if err != nil {
			ginutil.RespondError(c, response.CodeInternal, "error.send_verify_code_failed", err)
			return
		}
		if !registrationEnabled {
			ginutil.RespondError(c, response.CodeForbidden, "error.registration_disabled", nil)
			return
		}
	}

	captchaScene := ""
	switch purpose {
	case constants.VerifyPurposeRegister:
		captchaScene = constants.CaptchaSceneRegisterSendCode
	case constants.VerifyPurposeReset:
		captchaScene = constants.CaptchaSceneResetSendCode
	}
	if captchaScene != "" && h.captcha != nil {
		if captchaErr := h.captcha.Verify(captchaScene, req.CaptchaPayload, c.ClientIP()); captchaErr != nil {
			respondCaptchaError(c, captchaErr)
			return
		}
	}

	locale := i18n.ResolveLocale(c)
	if err := h.auth.SendVerifyCode(c.Request.Context(), req.Email, purpose, locale); err != nil {
		switch {
		case errors.Is(err, ErrInvalidEmail):
			ginutil.RespondError(c, response.CodeBadRequest, "error.email_invalid", nil)
		case errors.Is(err, ErrInvalidVerifyPurpose):
			ginutil.RespondError(c, response.CodeBadRequest, "error.verify_purpose_invalid", nil)
		case errors.Is(err, ErrEmailExists):
			ginutil.RespondError(c, response.CodeBadRequest, "error.email_exists", nil)
		case errors.Is(err, ErrEmailDomainNotAllowed):
			ginutil.RespondError(c, response.CodeBadRequest, "error.email_domain_not_allowed", nil)
		case errors.Is(err, ErrUserNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.user_not_found", nil)
		case errors.Is(err, ErrVerifyCodeTooFrequent), errors.Is(err, ErrVerificationUnavailable):
			respondVerificationProtectionError(c, err)
		case errors.Is(err, ErrEmailRecipientRejected):
			ginutil.RespondError(c, response.CodeBadRequest, "error.email_recipient_not_found", nil)
		case errors.Is(err, ErrEmailServiceDisabled),
			errors.Is(err, ErrEmailServiceNotConfigured):
			ginutil.RespondError(c, response.CodeInternal, "error.email_service_not_configured", err)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.send_verify_code_failed", err)
		}
		return
	}

	response.Success(c, gin.H{"sent": true})
}

func respondCaptchaError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, captcha.ErrRequired):
		ginutil.RespondError(c, response.CodeBadRequest, "error.captcha_required", nil)
	case errors.Is(err, captcha.ErrInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.captcha_invalid", nil)
	case errors.Is(err, captcha.ErrConfigInvalid):
		ginutil.RespondError(c, response.CodeInternal, "error.captcha_config_invalid", err)
	default:
		ginutil.RespondError(c, response.CodeInternal, "error.captcha_verify_failed", err)
	}
}

func respondVerificationProtectionError(c *gin.Context, err error) {
	retry := 60
	var rate interface{ RetryAfterSeconds() int }
	if errors.As(err, &rate) {
		retry = max(1, rate.RetryAfterSeconds())
	}
	status := http.StatusTooManyRequests
	code := response.CodeTooManyRequests
	message := i18n.Sprintf(i18n.ResolveLocale(c), "error.rate_limited", retry)
	if errors.Is(err, ErrVerificationUnavailable) {
		status = http.StatusServiceUnavailable
		code = response.CodeInternal
		retry = 5
		message = i18n.T(i18n.ResolveLocale(c), "error.send_verify_code_failed")
	}
	c.Header("Retry-After", strconv.Itoa(retry))
	response.ErrorWithHTTPStatus(c, status, code, message)
}
