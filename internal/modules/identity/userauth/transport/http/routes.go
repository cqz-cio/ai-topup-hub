package userauthhttp

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"os"
	"regexp"

	xchannel "github.com/dujiao-next/internal/modules/xchannel/transport/http"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

const xEntryCookie = "__Secure-qz-entry"

var inviteShape = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

// Only the digest is configured. Missing, malformed and rotated values fail closed.
func validXEntry(value string) bool {
	if !inviteShape.MatchString(value) {
		return false
	}
	expected, err := hex.DecodeString(os.Getenv("QZWEB_X_INVITE_SHA256"))
	if err != nil || len(expected) != sha256.Size {
		return false
	}
	actual := sha256.Sum256([]byte(value))
	return subtle.ConstantTimeCompare(actual[:], expected) == 1
}

func setXEntryCookie(c *gin.Context, value string, seconds int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: xEntryCookie, Value: value,
		Path: "/api/v1/auth/x/", MaxAge: seconds, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

// The fragment only selects the existing form. It never grants channel pricing.
func RegisterXEntryRoutes(root gin.IRoutes) {
	landing := func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Robots-Tag", "noindex, nofollow")
		c.Header("Referrer-Policy", "no-referrer")
		key := c.Param("invite")
		if !validXEntry(key) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if c.Request.Method == http.MethodGet {
			setXEntryCookie(c, key, 1800)
			xchannel.Invite(c)
		}
		c.Redirect(http.StatusFound, "/auth/register#x")
	}
	root.GET("/join/:invite", landing)
	root.HEAD("/join/:invite", landing)
}

func requireXEntry(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	value, err := c.Cookie(xEntryCookie)
	if err != nil || !validXEntry(value) {
		c.Abort()
		ginutil.RespondError(c, response.CodeForbidden, "error.x_entry_expired", nil)
		return
	}
	c.Next()
}

// RegisterUserProfileRoutes 注册当前用户资料端点。
func RegisterUserProfileRoutes(user gin.IRoutes, handler *UserProfileHandler) {
	if user == nil || handler == nil {
		panic("user profile routes: required dependency is nil")
	}
	user.GET("/me", handler.GetCurrentUser)
	user.PUT("/me/profile", handler.UpdateUserProfile)
}

// RegisterUserEmailRoutes 注册当前用户更换邮箱端点。
func RegisterUserEmailRoutes(user gin.IRoutes, handler *UserEmailHandler) {
	if user == nil || handler == nil {
		panic("user email routes: required dependency is nil")
	}
	user.POST("/me/email/send-verify-code", handler.SendChangeEmailCode)
	user.POST("/me/email/change", handler.ChangeEmail)
}

// RegisterUserVerifyAuthRoutes 注册公开的发送邮箱验证码端点。
func RegisterUserVerifyAuthRoutes(auth gin.IRoutes, handler *UserVerifyHandler) {
	if auth == nil || handler == nil {
		panic("user verify auth routes: required dependency is nil")
	}
	auth.POST("/send-verify-code", handler.SendUserVerifyCode)
	auth.POST("/x/send-verify-code", requireXEntry, handler.sendXRegisterCode)
}

// RegisterUserRegisterAuthRoutes 注册公开的用户注册端点。
func RegisterUserRegisterAuthRoutes(auth gin.IRoutes, handler *UserLoginHandler) {
	if auth == nil || handler == nil {
		panic("user register auth routes: required dependency is nil")
	}
	auth.POST("/register", handler.UserRegister)
	auth.POST("/x/register", requireXEntry, handler.registerX)
}

// RegisterUserLoginAuthRoutes 注册公开的用户登录端点（需附带限流中间件）。
func RegisterUserLoginAuthRoutes(auth gin.IRoutes, handler *UserLoginHandler, rateLimit gin.HandlerFunc) {
	if auth == nil || handler == nil || rateLimit == nil {
		panic("user login auth routes: required dependency is nil")
	}
	auth.POST("/login", rateLimit, handler.UserLogin)
}

// RegisterUser2FAAuthRoutes 注册公开的 2FA 挑战验证端点（需附带限流中间件）。
func RegisterUser2FAAuthRoutes(auth gin.IRoutes, handler *User2FAHandler, rateLimit gin.HandlerFunc) {
	if auth == nil || handler == nil || rateLimit == nil {
		panic("user 2fa auth routes: required dependency is nil")
	}
	auth.POST("/login/verify-2fa", rateLimit, handler.VerifyUser2FA)
}

// RegisterUser2FARoutes 注册登录态 2FA 管理端点。
func RegisterUser2FARoutes(user gin.IRoutes, handler *User2FAHandler) {
	if user == nil || handler == nil {
		panic("user 2fa routes: required dependency is nil")
	}
	user.GET("/me/2fa/status", handler.GetUser2FAStatus)
	user.POST("/me/2fa/setup", handler.SetupUser2FA)
	user.POST("/me/2fa/enable", handler.EnableUser2FA)
	user.POST("/me/2fa/disable", handler.DisableUser2FA)
	user.POST("/me/2fa/recovery-codes/regenerate", handler.RegenerateUser2FARecoveryCodes)
}

// RegisterUserPasswordAuthRoutes 注册公开的忘记密码端点。
func RegisterUserPasswordAuthRoutes(auth gin.IRoutes, handler *UserPasswordHandler) {
	if auth == nil || handler == nil {
		panic("user password auth routes: required dependency is nil")
	}
	auth.POST("/forgot-password", handler.UserForgotPassword)
}

// RegisterUserPasswordRoutes 注册登录态改密端点。
func RegisterUserPasswordRoutes(user gin.IRoutes, handler *UserPasswordHandler) {
	if user == nil || handler == nil {
		panic("user password routes: required dependency is nil")
	}
	user.PUT("/me/password", handler.ChangeUserPassword)
}

// RegisterUserTelegramOIDCAuthRoutes 注册公开 Telegram OIDC 登录端点（需附带限流中间件）。
func RegisterUserTelegramOIDCAuthRoutes(auth gin.IRoutes, handler *UserTelegramOIDCHandler, rateLimit gin.HandlerFunc) {
	if auth == nil || handler == nil || rateLimit == nil {
		panic("user telegram oidc auth routes: required dependency is nil")
	}
	auth.GET("/telegram/oidc/start", rateLimit, handler.StartTelegramOIDCLogin)
	auth.POST("/telegram/oidc/callback", rateLimit, handler.TelegramOIDCLoginCallback)
}

// RegisterUserTelegramOIDCRoutes 注册登录态 Telegram OIDC 绑定端点。
func RegisterUserTelegramOIDCRoutes(user gin.IRoutes, handler *UserTelegramOIDCHandler) {
	if user == nil || handler == nil {
		panic("user telegram oidc routes: required dependency is nil")
	}
	user.GET("/me/telegram/oidc/start", handler.StartTelegramOIDCBind)
	user.POST("/me/telegram/oidc/callback", handler.TelegramOIDCBindCallback)
}

// RegisterUserTelegramAuthRoutes 注册公开 Telegram widget/MiniApp 登录端点（需附带限流中间件）。
func RegisterUserTelegramAuthRoutes(auth gin.IRoutes, handler *UserTelegramHandler, rateLimit gin.HandlerFunc) {
	if auth == nil || handler == nil || rateLimit == nil {
		panic("user telegram auth routes: required dependency is nil")
	}
	auth.POST("/telegram/login", rateLimit, handler.UserTelegramLogin)
	auth.POST("/telegram/miniapp/login", rateLimit, handler.UserTelegramMiniAppLogin)
}

// RegisterUserTelegramRoutes 注册登录态 Telegram 绑定端点。
func RegisterUserTelegramRoutes(user gin.IRoutes, handler *UserTelegramHandler) {
	if user == nil || handler == nil {
		panic("user telegram routes: required dependency is nil")
	}
	user.GET("/me/telegram", handler.GetMyTelegramBinding)
	user.POST("/me/telegram/bind", handler.BindMyTelegram)
	user.POST("/me/telegram/miniapp/bind", handler.BindMyTelegramMiniApp)
	user.DELETE("/me/telegram/unbind", handler.UnbindMyTelegram)
}

// RegisterUserGoogleAuthRoutes registers public Google Identity Services login.
func RegisterUserGoogleAuthRoutes(auth gin.IRoutes, handler *UserGoogleHandler, rateLimit gin.HandlerFunc) {
	if auth == nil || handler == nil || rateLimit == nil {
		panic("user google auth routes: required dependency is nil")
	}
	auth.POST("/google/login", rateLimit, handler.UserGoogleLogin)
	auth.POST("/google/redirect/intent", rateLimit, handler.CreateGoogleRedirectLoginIntent)
	auth.POST("/google/redirect/callback", handler.CompleteGoogleRedirect)
	auth.POST("/google/redirect/exchange", handler.ExchangeGoogleRedirectLogin)
}

// RegisterUserGoogleRoutes registers authenticated Google binding endpoints.
func RegisterUserGoogleRoutes(user gin.IRoutes, handler *UserGoogleHandler, bindRateLimit gin.HandlerFunc) {
	if user == nil || handler == nil || bindRateLimit == nil {
		panic("user google routes: required dependency is nil")
	}
	user.GET("/me/google", handler.GetMyGoogleBinding)
	user.POST("/me/google/bind", bindRateLimit, handler.BindMyGoogle)
	user.POST("/me/google/redirect/intent", bindRateLimit, handler.CreateGoogleRedirectBindIntent)
	user.POST("/me/google/redirect/exchange", handler.ExchangeGoogleRedirectBind)
	user.DELETE("/me/google/unbind", handler.UnbindMyGoogle)
}
