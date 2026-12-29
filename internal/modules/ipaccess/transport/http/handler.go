package ipaccesshttp

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/ipaccess"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

func Guard(s *ipaccess.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		blocked, err := s.Blocked(c.Request.Context(), c.ClientIP(), false)
		if err != nil {
			ginutil.PrivateNoStore(c)
			response.ErrorWithHTTPStatus(c, 503, 503, "访问规则暂时不可用")
			return
		}
		if blocked {
			ginutil.PrivateNoStore(c)
			response.ErrorWithHTTPStatus(c, 403, 403, "禁止访问")
			return
		}
		c.Next()
	}
}

// Only global addresses, rule times and explicitly public messages reach the local gateway.
func RegisterSnapshot(r *gin.Engine, s *ipaccess.Service, token string) {
	if len(token) < 32 {
		return
	}
	r.GET("/_internal/ip-access/snapshot", func(c *gin.Context) {
		ginutil.PrivateNoStore(c)
		peer := net.ParseIP(c.RemoteIP())
		if !peer.IsLoopback() || subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+token)) != 1 {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		export, err := s.Export(c.Request.Context())
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		c.JSON(http.StatusOK, export)
	})
}

type receipt struct {
	Digest    string `json:"digest"`
	CheckedAt int64  `json:"checked_at"`
}

func gatewayStatus(path, digest string, now time.Time) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "unverified"
	}
	var v receipt
	if json.Unmarshal(b, &v) != nil || v.CheckedAt > now.Unix() || now.Unix()-v.CheckedAt > 30 {
		return "unverified"
	}
	if v.Digest != digest {
		return "pending"
	}
	return "ready"
}
func RegisterAdmin(r *gin.RouterGroup, s *ipaccess.Service, receiptPath string) {
	group := r.Group("/ip-bans", func(c *gin.Context) { ginutil.PrivateNoStore(c); c.Next() })
	group.GET("", func(c *gin.Context) {
		page, _ := strconv.Atoi(c.Query("page"))
		size, _ := strconv.Atoi(c.Query("page_size"))
		if page < 1 || page > 1000000 {
			page = 1
		}
		if size < 1 || size > 100 {
			size = 20
		}
		address := strings.TrimSpace(c.Query("address"))
		if len(address) > 64 {
			response.Error(c, 400, "地址过长")
			return
		}
		rows, count, err := s.History(c.Request.Context(), address, c.Query("state"), page, size)
		if err != nil {
			sendError(c, err)
			return
		}
		export, err := s.Export(c.Request.Context())
		if err != nil {
			sendError(c, err)
			return
		}
		response.Success(c, gin.H{"rows": rows, "total": count, "gateway": gatewayStatus(receiptPath, export.Digest, time.Now()), "now": time.Now().UTC()})
	})
	group.POST("", func(c *gin.Context) {
		actor, ok := ginutil.GetAdminID(c)
		if !ok {
			return
		}
		var v struct {
			Address      string `json:"address"`
			Reason       string `json:"reason"`
			PublicReason string `json:"public_reason"`
			Hours        *int   `json:"hours"`
			Replaces     uint   `json:"replaces_id"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		if c.ShouldBindJSON(&v) != nil || v.Hours == nil {
			sendError(c, ipaccess.ErrInput)
			return
		}
		if err := s.CreateWithNotice(c.Request.Context(), v.Address, v.Reason, v.PublicReason, *v.Hours, actor, c.ClientIP(), v.Replaces); err != nil {
			sendError(c, err)
			return
		}
		response.Success(c, nil)
	})
	group.POST("/:id/revoke", func(c *gin.Context) {
		actor, ok := ginutil.GetAdminID(c)
		if !ok {
			return
		}
		id, err := strconv.ParseUint(c.Param("id"), 10, 32)
		if err != nil {
			sendError(c, ipaccess.ErrInput)
			return
		}
		if err = s.Revoke(c.Request.Context(), uint(id), actor); err != nil {
			sendError(c, err)
			return
		}
		response.Success(c, nil)
	})
}
func sendError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ipaccess.ErrConflict):
		response.Error(c, 409, err.Error())
	case errors.Is(err, ipaccess.ErrAddress), errors.Is(err, ipaccess.ErrInput), errors.Is(err, ipaccess.ErrProtected):
		response.Error(c, 400, err.Error())
	default:
		response.Error(c, 500, "无法读取或保存 IP 规则，请稍后重试")
	}
}
