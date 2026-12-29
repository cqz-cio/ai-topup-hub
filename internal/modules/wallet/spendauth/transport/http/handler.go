package spendhttp

import (
	"github.com/dujiao-next/internal/modules/wallet/spendauth"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

func (h handler) StartHTTP(c *gin.Context) {
	var req struct {
		Ticket string `json:"ticket" binding:"required,max=2048"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	result, err := h.service.Start(c.Request.Context(), req.Ticket)
	if err != nil {
		response.ErrorWithData(c, response.CodeBadRequest, spendauth.CustomerError(err), nil)
		return
	}
	response.Success(c, result)
}
func (h handler) VerifyHTTP(c *gin.Context) {
	var req struct {
		Ticket string `json:"ticket" binding:"required,max=2048"`
		ID     uint   `json:"id" binding:"required"`
		Code   string `json:"code" binding:"required,len=6"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	if err := h.service.Verify(c.Request.Context(), req.Ticket, req.ID, req.Code); err != nil {
		response.ErrorWithData(c, response.CodeBadRequest, spendauth.CustomerError(err), nil)
		return
	}
	response.Success(c, gin.H{})
}

type handler struct{ service spendauth.ConfirmationService }

func Register(group gin.IRoutes, service spendauth.ConfirmationService) {
	h := handler{service}
	group.POST("/wallet/spend-confirmation/start", h.StartHTTP)
	group.POST("/wallet/spend-confirmation/verify", h.VerifyHTTP)
}
