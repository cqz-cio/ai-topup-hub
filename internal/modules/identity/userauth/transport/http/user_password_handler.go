package userauthhttp

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/dujiao-next/internal/accountguard"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/i18n"
	captcha "github.com/dujiao-next/internal/modules/captcha/contract"
	captchahttp "github.com/dujiao-next/internal/modules/captcha/transport/http"
	"github.com/dujiao-next/internal/modules/identity/userauth/recovery"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

var (
	ErrWeakPassword    = errors.New("weak password")
	ErrInvalidPassword = errors.New("invalid password")
)

// WeakPasswordError 携带可本地化的弱密码策略详情。
type WeakPasswordError struct {
	key  string
	args []interface{}
}

func NewWeakPasswordError(key string, args ...interface{}) error {
	if key == "" {
		return ErrWeakPassword
	}
	return WeakPasswordError{key: key, args: args}
}

func (e WeakPasswordError) Error() string { return e.key }

func (e WeakPasswordError) Is(target error) bool { return target == ErrWeakPassword }

func (e WeakPasswordError) Key() string { return e.key }

func (e WeakPasswordError) Args() []interface{} { return e.args }

// UserPasswordService 是密码重置/改密端点所需的最小端口。
type UserPasswordService interface {
	GetEmailVerificationEnabled(defaultValue bool) (bool, error)
	ResetPassword(email, code, newPassword string) error
	ChangePassword(userID uint, oldPassword, newPassword string) error
}

// UserPasswordHandler 处理忘记密码与登录态改密 HTTP 请求。
type UserPasswordHandler struct {
	service  UserPasswordService
	recovery RecoveryChecks
}

func NewUserPasswordHandler(service UserPasswordService, checks RecoveryChecks) *UserPasswordHandler {
	if service == nil {
		panic("user password handler: service is nil")
	}
	return &UserPasswordHandler{service: service, recovery: checks}
}

// UserResetPasswordRequest 重置密码请求。
type UserResetPasswordRequest struct {
	CaptchaPayload captchahttp.CaptchaPayloadRequest `json:"captcha_payload"`
	Factor         string                            `json:"second_factor"`
	Email          string                            `json:"email" binding:"required"`
	Code           string                            `json:"code" binding:"required"`
	NewPassword    string                            `json:"new_password" binding:"required"`
}

// UserForgotPassword 忘记密码重置。
func (h *UserPasswordHandler) UserForgotPassword(c *gin.Context) {
	emailVerificationEnabled, err := h.service.GetEmailVerificationEnabled(true)
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.reset_failed", err)
		return
	}
	if !emailVerificationEnabled {
		ginutil.RespondError(c, response.CodeForbidden, "error.password_reset_disabled", nil)
		return
	}

	var req UserResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}

	if !h.recovery.begin(c, req.Email, req.CaptchaPayload, true) {
		return
	}
	if req.Factor != "" {
		req.Code += " " + req.Factor
	}
	err = h.service.ResetPassword(req.Email, req.Code, req.NewPassword)
	failed := errors.Is(err, ErrUserNotFound) || errors.Is(err, ErrVerifyCodeInvalid) ||
		errors.Is(err, ErrVerifyCodeExpired) || errors.Is(err, ErrVerifyCodeAttemptsExceeded)
	finish := h.recovery.Guard.Finish(context.WithoutCancel(c.Request.Context()), req.Email, req.CaptchaPayload.TurnstileToken, failed)
	if finish != nil && !errors.Is(finish, recovery.ErrPaused) {
		log.Print("password_recovery_finish_unavailable")
	}
	if failed {
		h.recovery.recordAbuse(c)
		rejectCode(c)
		return
	}
	if err != nil {
		if accountguard.Error(c, err) {
			return
		}
		switch {
		case errors.Is(err, ErrInvalidEmail):
			ginutil.RespondError(c, response.CodeBadRequest, "error.email_invalid", nil)
		case errors.Is(err, ErrWeakPassword):
			respondWeakPassword(c, err)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.reset_failed", err)
		}
		return
	}

	response.Success(c, gin.H{"reset": true})
}

// ChangeUserPasswordRequest 用户改密请求。
type ChangeUserPasswordRequest struct {
	Factor      string `json:"second_factor"`
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password" binding:"required"`
}

// ChangeUserPassword 用户登录态修改密码。
func (h *UserPasswordHandler) ChangeUserPassword(c *gin.Context) {
	id, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}

	var req ChangeUserPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}

	var err error
	if svc, ok := h.service.(interface {
		ChangePasswordWithFactor(uint, string, string, string) error
	}); ok {
		err = svc.ChangePasswordWithFactor(id, req.OldPassword, req.NewPassword, req.Factor)
	} else {
		err = h.service.ChangePassword(id, req.OldPassword, req.NewPassword)
	}
	if err != nil {
		if accountguard.Error(c, err) {
			return
		}
		switch {
		case errors.Is(err, ErrInvalidPassword):
			ginutil.RespondError(c, response.CodeBadRequest, "error.password_old_invalid", nil)
		case errors.Is(err, ErrWeakPassword):
			respondWeakPassword(c, err)
		case errors.Is(err, ErrUserNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.user_not_found", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}

	response.Success(c, gin.H{"updated": true})
}

func respondWeakPassword(c *gin.Context, err error) {
	locale := i18n.ResolveLocale(c)
	if perr, ok := err.(interface {
		Key() string
		Args() []interface{}
	}); ok {
		msg := i18n.Sprintf(locale, perr.Key(), perr.Args()...)
		ginutil.RespondErrorWithMsg(c, response.CodeBadRequest, msg, nil)
		return
	}
	ginutil.RespondError(c, response.CodeBadRequest, "error.password_weak", nil)
}

type RecoveryGuard interface {
	CheckIP(context.Context, string) error
	Abuse(context.Context, string) error
	Begin(context.Context, string, string, bool) error
	Finish(context.Context, string, string, bool) error
}

type RecoveryChecks struct {
	Captcha CaptchaVerifier
	Guard   RecoveryGuard
}

func rejectCode(c *gin.Context) {
	ginutil.RespondError(c, response.CodeBadRequest, "error.verify_code_invalid", nil)
}

func acknowledge(c *gin.Context) {
	response.Success(c, gin.H{"accepted": true})
}

func (checks RecoveryChecks) recordAbuse(c *gin.Context) {
	if err := checks.Guard.Abuse(context.WithoutCancel(c.Request.Context()), c.ClientIP()); errors.Is(err, recovery.ErrUnavailable) {
		log.Print("password_recovery_source_guard_unavailable")
	}
}

func (checks RecoveryChecks) begin(c *gin.Context, email string, payload captchahttp.CaptchaPayloadRequest, submit bool) bool {
	ctx, ip := c.Request.Context(), c.ClientIP()
	if checks.Guard == nil || checks.Captcha == nil {
		respondVerificationProtectionError(c, ErrVerificationUnavailable)
		return false
	}
	if err := checks.Guard.CheckIP(ctx, ip); err != nil {
		if errors.Is(err, recovery.ErrPaused) {
			response.ErrorWithHTTPStatus(c, http.StatusTooManyRequests, response.CodeTooManyRequests, "请求过于频繁，请稍后再试")
		} else {
			respondVerificationProtectionError(c, ErrVerificationUnavailable)
		}
		return false
	}
	scene := constants.CaptchaSceneResetSendCode
	if submit {
		scene = constants.CaptchaSceneResetSubmit
	}
	token := strings.TrimSpace(payload.TurnstileToken)
	var err error
	if token == "" {
		err = captcha.ErrRequired
	} else if len(token) > 2048 {
		err = captcha.ErrInvalid
	} else {
		err = checks.Captcha.Verify(scene, payload, ip)
	}
	if err != nil {
		if errors.Is(err, captcha.ErrRequired) || errors.Is(err, captcha.ErrInvalid) {
			checks.recordAbuse(c)
		}
		respondCaptchaError(c, err)
		return false
	}
	if err = checks.Guard.Begin(ctx, email, token, submit); err == nil {
		return true
	}
	switch {
	case errors.Is(err, recovery.ErrReplay):
		checks.recordAbuse(c)
		respondCaptchaError(c, captcha.ErrInvalid)
	case errors.Is(err, recovery.ErrPaused):
		checks.recordAbuse(c)
		if submit {
			rejectCode(c)
		} else {
			acknowledge(c)
		}
	default:
		respondVerificationProtectionError(c, ErrVerificationUnavailable)
	}
	return false
}

// Return the same acknowledgment before looking up an account or contacting SMTP.
// The bounded workers use only immutable values, never a recycled Gin context.
var mailWorkers = make(chan struct{}, 16)

func (h *UserVerifyHandler) recoveryMail(c *gin.Context, email, locale string) {
	select {
	case mailWorkers <- struct{}{}:
		go func() {
			defer func() {
				<-mailWorkers
				if recover() != nil {
					log.Print("password_recovery_mail_error")
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := h.auth.SendVerifyCode(ctx, email, constants.VerifyPurposeReset, locale)
			if err != nil && !errors.Is(err, ErrUserNotFound) && !errors.Is(err, ErrVerifyCodeTooFrequent) && !errors.Is(err, ErrInvalidEmail) {
				log.Print("password_recovery_mail_unavailable")
			}
		}()
		acknowledge(c)
	default:
		respondVerificationProtectionError(c, ErrVerificationUnavailable)
	}
}
