package httpserver

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/accountguard"
	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/app/httpserver/middleware"
	affiliatebootstrap "github.com/dujiao-next/internal/bootstrap/affiliate"
	"github.com/dujiao-next/internal/config"
	affiliatetransport "github.com/dujiao-next/internal/modules/affiliate/transport/http"
	apicredentialtransport "github.com/dujiao-next/internal/modules/apicredential/transport/http"
	auditlogtransport "github.com/dujiao-next/internal/modules/auditlog/transport/http"
	rechargehttp "github.com/dujiao-next/internal/modules/autorecharge/transport/http"
	captchatransport "github.com/dujiao-next/internal/modules/captcha/transport/http"
	carttransport "github.com/dujiao-next/internal/modules/cart/transport/http"
	categoryhttp "github.com/dujiao-next/internal/modules/catalog/category/transport/http"
	producthttp "github.com/dujiao-next/internal/modules/catalog/product/transport/http"
	contenttransport "github.com/dujiao-next/internal/modules/content/transport/http"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	giftcardtransport "github.com/dujiao-next/internal/modules/giftcard/transport/http"
	browsersession "github.com/dujiao-next/internal/modules/identity/userauth/browsersession/transport/http"
	userauthtransport "github.com/dujiao-next/internal/modules/identity/userauth/transport/http"
	memberleveltransport "github.com/dujiao-next/internal/modules/memberlevel/transport/http"
	ordertransport "github.com/dujiao-next/internal/modules/order/transport/http"
	paymenttransport "github.com/dujiao-next/internal/modules/payment/transport/http"
	paymentcallbacktransport "github.com/dujiao-next/internal/modules/payment/transport/http/callback"
	resellertransport "github.com/dujiao-next/internal/modules/reseller/transport/http/user"
	publicconfigtransport "github.com/dujiao-next/internal/modules/settings/transport/http/public"
	spendhttp "github.com/dujiao-next/internal/modules/wallet/spendauth/transport/http"
	wallettransport "github.com/dujiao-next/internal/modules/wallet/transport/http"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func registerStorefrontRoutes(
	apiV1 *gin.RouterGroup,
	cfg *config.Config,
	c *container.Container,
	publicContentHandler *contenttransport.PublicHandler,
	publicCatalogHandler *producthttp.PublicHandler,
	publicCategoryHandler *categoryhttp.PublicHandler,
	userResellerHandler *resellertransport.UserHandler,
	userResellerProductSettingHandler *resellertransport.UserProductSettingHandler,
	userResellerFinanceHandler *resellertransport.UserFinanceHandler,
	userResellerOrderHandler *resellertransport.UserOrderHandler,
	userApiCredentialHandler *apicredentialtransport.UserHandler,
	userAuditLogHandler *auditlogtransport.UserHandler,
	userGiftCardHandler *giftcardtransport.UserHandler,
	publicMemberLevelHandler *memberleveltransport.PublicHandler,
	userProfileHandler *userauthtransport.UserProfileHandler,
	userEmailHandler *userauthtransport.UserEmailHandler,
	userPasswordHandler *userauthtransport.UserPasswordHandler,
	userVerifyHandler *userauthtransport.UserVerifyHandler,
	userTelegramOIDCHandler *userauthtransport.UserTelegramOIDCHandler,
	userTelegramHandler *userauthtransport.UserTelegramHandler,
	userGoogleHandler *userauthtransport.UserGoogleHandler,
	userLoginHandler *userauthtransport.UserLoginHandler,
	user2FAHandler *userauthtransport.User2FAHandler,
	publicConfigHandler *publicconfigtransport.Handler,
	userCartHandler *carttransport.UserHandler,
	userOrderHandler *ordertransport.UserHandler,
	guestOrderHandler *ordertransport.GuestHandler,
	orderPreviewHandler *ordertransport.PreviewHandler,
	orderCreateHandler *ordertransport.CreateHandler,
	paymentLatestHandler *paymenttransport.LatestHandler,
	paymentWriteHandler *paymenttransport.WriteHandler,
	userWalletHandler *wallettransport.UserHandler,
	redisClient *redis.Client,
	loginRule middleware.RateLimitRule,
	guestReadRule middleware.RateLimitRule,
	guestWriteRule middleware.RateLimitRule,
	giftCardRedeemRule middleware.RateLimitRule,
) {

	protection := cfg.Security.AbuseProtection.WithDefaults()
	rule := func(name string, requests int) middleware.RateLimitRule {
		return middleware.RateLimitRule{Prefix: cfg.Redis.Prefix + ":rate:" + name, WindowSeconds: 60, MaxRequests: requests, BlockSeconds: 60}
	}
	storefront := apiV1.Group("", browsersession.Attach(c.BrowserSessions))
	storefront.Use(
		middleware.ConcurrencyLimit(64),
		middleware.RateLimitMiddleware(redisClient, rule("storefront", protection.PublicPerMinute), middleware.KeyByIP),
		middleware.BodyLimit(1<<20),
	)
	storefront.Use(middleware.ResellerTenantMiddleware(c.ResellerDomainResolver))
	if c.AutoRechargeService != nil {
		redemption := storefront.Group("/recharge/redemptions", middleware.RateLimitMiddleware(redisClient, middleware.RateLimitRule{Prefix: "recharge-redemption", WindowSeconds: 60, MaxRequests: 30, BlockSeconds: 60}, middleware.KeyByIP))
		rechargehttp.RegisterRedemptionRoutes(redemption, rechargehttp.New(c.AutoRechargeService))
	}
	affiliateHandler := affiliatebootstrap.NewStorefrontHandler(c)

	// 公开接口
	public := storefront.Group("/public")
	{
		publicconfigtransport.RegisterPublicRoutes(public, publicConfigHandler)
		producthttp.RegisterPublicRoutes(public.Group("", middleware.OptionalUserJWTAuthMiddleware(cfg.UserJWT.SecretKey, c.UserStore)), publicCatalogHandler)
		categoryhttp.RegisterPublicRoutes(public, publicCategoryHandler)
		contenttransport.RegisterPublicRoutes(public, publicContentHandler)
		captchatransport.RegisterPublicRoutes(public.Group("", middleware.RateLimitMiddleware(redisClient, rule("captcha", protection.CaptchaPerMinute), middleware.KeyByIP)), captchatransport.NewPublicHandler(c.CaptchaService))
		affiliatetransport.RegisterPublicRoutes(public, affiliateHandler)
		memberleveltransport.RegisterPublicRoutes(public, publicMemberLevelHandler)
	}

	// 游客接口
	guest := storefront.Group("/guest")
	guestRead := guest.Group("")
	guestRead.Use(middleware.RateLimitMiddleware(redisClient, guestReadRule, middleware.KeyByIP))
	{
		ordertransport.RegisterGuestPreviewRoute(guestRead, orderPreviewHandler)
		ordertransport.RegisterGuestReadRoutes(guestRead, guestOrderHandler)
		paymenttransport.RegisterGuestLatestRoute(guestRead, paymentLatestHandler)
	}
	guestWrite := guest.Group("")
	guestWrite.Use(middleware.RateLimitMiddleware(redisClient, guestWriteRule, middleware.KeyByIP))
	{
		ordertransport.RegisterGuestCreateRoute(guestWrite, orderCreateHandler)
		ordertransport.RegisterGuestCreateAndPayRoute(guestWrite, orderCreateHandler)
		paymenttransport.RegisterGuestWriteRoutes(guestWrite, paymentWriteHandler)
	}

	// 用户认证接口
	auth := storefront.Group("/auth",
		middleware.ConcurrencyLimit(protection.AuthMaxConcurrent),
		middleware.RateLimitMiddleware(redisClient, rule("auth-ip", protection.AuthPerMinute), middleware.KeyByIP),
		middleware.BodyLimit(64<<10),
	)
	auth.GET("/login-check", accountguard.CheckPage(false))
	auth.POST("/login-check", accountguard.CheckPage(false))
	sensitiveAuth := auth.Group("", middleware.RateLimitMiddleware(redisClient, rule("verify-ip", protection.SendCodePerMinute), middleware.KeyByIP))
	accountRule := loginRule
	accountRule.Prefix += ":account"
	if accountRule.WindowSeconds <= 0 {
		accountRule.WindowSeconds = 300
	}
	if accountRule.MaxRequests <= 0 {
		accountRule.MaxRequests = 5
	}
	if accountRule.BlockSeconds <= 0 {
		accountRule.BlockSeconds = 900
	}
	login := auth.Group("", middleware.RateLimitMiddleware(redisClient, accountRule, middleware.KeyByJSONField("email")))
	{
		userauthtransport.RegisterUserVerifyAuthRoutes(sensitiveAuth, userVerifyHandler)
		userauthtransport.RegisterUserRegisterAuthRoutes(sensitiveAuth, userLoginHandler)
		userauthtransport.RegisterUserLoginAuthRoutes(login, userLoginHandler, middleware.RateLimitMiddleware(redisClient, loginRule, middleware.KeyByIPAndJSONField("email")))
		userauthtransport.RegisterUser2FAAuthRoutes(auth, user2FAHandler, middleware.RateLimitMiddleware(redisClient, loginRule, middleware.KeyByIP))
		userauthtransport.RegisterUserTelegramAuthRoutes(auth, userTelegramHandler, middleware.RateLimitMiddleware(redisClient, loginRule, middleware.KeyByIP))
		userauthtransport.RegisterUserTelegramOIDCAuthRoutes(auth, userTelegramOIDCHandler, middleware.RateLimitMiddleware(redisClient, loginRule, middleware.KeyByIP))
		userauthtransport.RegisterUserGoogleAuthRoutes(auth, userGoogleHandler, middleware.RateLimitMiddleware(redisClient, loginRule, middleware.KeyByIP))
		userauthtransport.RegisterUserPasswordAuthRoutes(sensitiveAuth, userPasswordHandler)
	}

	// 用户接口（需鉴权）
	user := storefront.Group("")
	user.Use(middleware.UserJWTAuthMiddleware(cfg.UserJWT.SecretKey, c.UserStore))
	user.Use(middleware.MutationsOnly(middleware.RateLimitMiddleware(redisClient, rule("user-write", protection.MutationPerMinute), middleware.KeyByUserID)))
	if c.AutoRechargeService != nil {
		rechargehttp.RegisterUserRoutes(user, rechargehttp.New(c.AutoRechargeService))
	}
	{
		userauthtransport.RegisterUserProfileRoutes(user, userProfileHandler)
		user.GET("/me/rewards", memberRewardProgress(c.CouponRepo, c.MemberRewardsEnabled))
		auditlogtransport.RegisterUserRoutes(user, userAuditLogHandler)
		userauthtransport.RegisterUserPasswordRoutes(user, userPasswordHandler)
		userauthtransport.RegisterUserTelegramRoutes(user, userTelegramHandler)
		userauthtransport.RegisterUserTelegramOIDCRoutes(user, userTelegramOIDCHandler)
		userauthtransport.RegisterUserGoogleRoutes(
			user,
			userGoogleHandler,
			middleware.RateLimitMiddleware(redisClient, loginRule, middleware.KeyByUserIDAndIP),
		)
		userauthtransport.RegisterUserEmailRoutes(user.Group("", browsersession.ProtectFirstEmail(), middleware.RateLimitMiddleware(redisClient, rule("user-email", protection.SendCodePerMinute), middleware.KeyByUserID)), userEmailHandler)
		userauthtransport.RegisterUser2FARoutes(user, user2FAHandler)
		carttransport.RegisterUserRoutes(user, userCartHandler)
		ordertransport.RegisterUserCreateRoute(user, orderCreateHandler)
		ordertransport.RegisterUserCreateAndPayRoute(user, orderCreateHandler)
		ordertransport.RegisterUserPreviewRoute(user, orderPreviewHandler)
		ordertransport.RegisterUserPaymentChannelsRoute(user, userOrderHandler)
		ordertransport.RegisterUserReadRoutes(user, userOrderHandler)
		ordertransport.RegisterUserCancelRoute(user, userOrderHandler)
		paymenttransport.RegisterUserWriteRoutes(user, paymentWriteHandler)
		paymenttransport.RegisterUserLatestRoute(user, paymentLatestHandler)
		spendhttp.Register(user, c.WalletSpendConfirmations)
		user.POST("/me/session/logout", browsersession.Logout)
		user.POST("/me/session/logout-all", browsersession.LogoutAll)
		wallettransport.RegisterUserRoutes(user, userWalletHandler)
		giftCardRedeem := user.Group("", middleware.RateLimitMiddleware(redisClient, giftCardRedeemRule, middleware.KeyByUserIDAndIP))
		giftcardtransport.RegisterUserRoutes(giftCardRedeem, userGiftCardHandler)
		affiliatetransport.RegisterUserRoutes(user, affiliateHandler)

		resellerConsole := user.Group("/reseller")
		resellerConsole.Use(middleware.RequireMainTenantForResellerConsole())
		{
			resellertransport.RegisterUserConsoleRoutes(resellerConsole, userResellerHandler)
			resellertransport.RegisterUserProductSettingRoutes(resellerConsole, userResellerProductSettingHandler)
			resellertransport.RegisterUserFinanceRoutes(resellerConsole, userResellerFinanceHandler)
			resellertransport.RegisterUserOrderRoutes(resellerConsole, userResellerOrderHandler)
		}

		// API 对接权限（用户中心）
		apicredentialtransport.RegisterUserRoutes(user, userApiCredentialHandler)
	}
}

func registerPaymentCallbackRoutes(apiV1 *gin.RouterGroup, callbackHandler *paymentcallbacktransport.Handler, webhookHandler *paymenttransport.WebhookHandler, redisClient *redis.Client, callbackRule middleware.RateLimitRule) {
	callbacks := apiV1.Group("", middleware.ConcurrencyLimit(16), middleware.RateLimitMiddleware(redisClient, callbackRule, middleware.KeyByIP), middleware.BodyLimit(4<<20))
	paymentcallbacktransport.RegisterRoutes(callbacks, callbackHandler)
	paymenttransport.RegisterWebhookRoutes(callbacks, webhookHandler)
}

type rewardProgressReader interface {
	RewardProgress(context.Context, uint, time.Time) (d.RewardProgress, error)
}

func memberRewardProgress(reader rewardProgressReader, enabled func() bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		id, ok := ginutil.GetUserID(c)
		if !ok || id == 0 {
			return
		}
		if enabled == nil || !enabled() {
			response.Success(c, d.RewardProgress{})
			return
		}
		data, err := reader.RewardProgress(c.Request.Context(), id, time.Now())
		if err != nil {
			response.Error(c, response.CodeInternal, "暂时无法获取回购进度，请稍后重试")
			return
		}
		response.Success(c, data)
	}
}
