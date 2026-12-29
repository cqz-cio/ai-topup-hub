package memberlevelhttp

import (
	"encoding/json"
	"errors"
	"regexp"

	memberlevelcontract "github.com/dujiao-next/internal/modules/memberlevel/contract"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type UserPriceAdminService interface {
	GetUserPrices(userID uint) ([]memberleveldomain.UserPrice, error)
	GetUserAlipayFeeRate(userID uint) (*int, error)
	UpdateUserPricing(userID uint, update memberlevelcontract.UserPricingUpdate) error
}

type UserPriceAdminHandler struct{ service UserPriceAdminService }

func NewUserPriceAdminHandler(service UserPriceAdminService) *UserPriceAdminHandler {
	return &UserPriceAdminHandler{service: service}
}

func RegisterUserPriceAdminRoutes(admin gin.IRoutes, handler *UserPriceAdminHandler) {
	admin.GET("/users/:id/prices", handler.Get)
	admin.PUT("/users/:id/prices", handler.Replace)
}

func (h *UserPriceAdminHandler) Get(c *gin.Context) {
	userID, err := ginutil.ParseParamUint(c, "id")
	if err != nil || userID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	prices, err := h.service.GetUserPrices(userID)
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.member_level_price_fetch_failed", err)
		return
	}
	if prices == nil {
		prices = []memberleveldomain.UserPrice{}
	}
	// Preserve the array response used by older admin clients.
	if c.Query("include_fee") == "1" {
		rate, err := h.service.GetUserAlipayFeeRate(userID)
		if errors.Is(err, memberlevelcontract.ErrUserNotFound) {
			ginutil.RespondError(c, response.CodeNotFound, "error.user_not_found", nil)
			return
		}
		if err != nil {
			ginutil.RespondError(c, response.CodeInternal, "error.member_level_price_fetch_failed", err)
			return
		}
		bp := memberleveldomain.DefaultAlipayFeeRateBP
		if rate != nil {
			bp = *rate
		}
		response.Success(c, gin.H{"prices": prices, "alipay_fee_rate": decimal.New(int64(bp), -2).StringFixed(2)})
		return
	}
	response.Success(c, prices)
}

var userPricePattern = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)

func (h *UserPriceAdminHandler) Replace(c *gin.Context) {
	userID, err := ginutil.ParseParamUint(c, "id")
	if err != nil || userID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	var req struct {
		Prices        json.RawMessage `json:"prices"`
		AlipayFeeRate json.RawMessage `json:"alipay_fee_rate"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	var update memberlevelcontract.UserPricingUpdate
	if req.AlipayFeeRate != nil {
		var text string
		if json.Unmarshal(req.AlipayFeeRate, &text) != nil || !userPricePattern.MatchString(text) {
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		rate, err := decimal.NewFromString(text)
		if err != nil || rate.GreaterThan(decimal.NewFromInt(100)) {
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		bp := int(rate.Shift(2).IntPart())
		update.AlipayFeeRateBP = &bp
	}
	if req.Prices != nil {
		var rows []struct {
			ProductID   uint   `json:"product_id"`
			SKUID       uint   `json:"sku_id"`
			PriceAmount string `json:"price_amount"`
		}
		if json.Unmarshal(req.Prices, &rows) != nil || rows == nil || len(rows) > 5000 {
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
			return
		}
		prices := make([]memberleveldomain.UserPrice, 0, len(rows))
		for _, row := range rows {
			if !userPricePattern.MatchString(row.PriceAmount) {
				ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
				return
			}
			amount, err := decimal.NewFromString(row.PriceAmount)
			if err != nil {
				ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
				return
			}
			prices = append(prices, memberleveldomain.UserPrice{UserID: userID, ProductID: row.ProductID, SKUID: row.SKUID, PriceAmount: money.FromDecimal(amount)})
		}
		update.Prices = &prices
	}
	if err := h.service.UpdateUserPricing(userID, update); err != nil {
		if errors.Is(err, memberlevelcontract.ErrUserNotFound) {
			ginutil.RespondError(c, response.CodeNotFound, "error.user_not_found", nil)
		} else if errors.Is(err, memberlevelcontract.ErrPriceInvalid) {
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		} else {
			ginutil.RespondError(c, response.CodeInternal, "error.member_level_price_save_failed", err)
		}
		return
	}
	response.Success(c, gin.H{"saved": true})
}
