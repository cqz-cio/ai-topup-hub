package xchannelhttp

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/xchannel"
	"github.com/gin-gonic/gin"
)

const cookieName = "__Host-qz-xa"
const contextName = "qzweb.x.conversions"
const shopHost = "www.qzweb.cloud"

func allowed(c *gin.Context) bool {
	req := c.Request
	if req == nil || strings.ToLower(req.Host) != shopHost || req.Header.Get("DNT") == "1" || req.Header.Get("Sec-GPC") == "1" {
		return false
	}
	for _, h := range []string{"Purpose", "Sec-Purpose", "X-Purpose"} {
		p := strings.ToLower(req.Header.Get(h))
		if strings.Contains(p, "prefetch") || strings.Contains(p, "prerender") {
			return false
		}
	}
	a := strings.ToLower(req.UserAgent())
	return a != "" && !strings.Contains(a, "bot") && !strings.Contains(a, "crawler") && !strings.Contains(a, "spider")
}
func marker(c *gin.Context, v string, ttl int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Value: v, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: ttl})
}
func Install(r *gin.Engine) {
	s, err := xchannel.Configured()
	if err != nil {
		log.Print("X conversion store unavailable")
	}
	if s != nil {
		r.Use(bind(s))
	}
}
func bind(s *xchannel.Service) gin.HandlerFunc {
	return func(c *gin.Context) { c.Set(contextName, s); c.Next() }
}
func get(c *gin.Context) *xchannel.Service {
	v, _ := c.Get(contextName)
	s, _ := v.(*xchannel.Service)
	return s
}

// Invite runs only after the existing X credential was verified. GET and
// link previews do not count as visits. The opaque marker grants no rights.
func Invite(c *gin.Context) {
	s := get(c)
	if s == nil || c.Request.Method != "GET" || !allowed(c) {
		return
	}
	old, _ := c.Cookie(cookieName)
	marker(c, s.Issue(old, c.Request.URL.Query()["utm_content"]), int(xchannel.Lifetime/time.Second))
}
func Arrive(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	s := get(c)
	if s == nil || !allowed(c) || c.Request.Method != "POST" || c.GetHeader("Origin") != "https://"+shopHost ||
		c.GetHeader("X-Qz-X-Arrival") != "1" || c.Request.ContentLength != 0 || c.Request.URL.RawQuery != "" ||
		(c.GetHeader("Sec-Fetch-Site") != "" && c.GetHeader("Sec-Fetch-Site") != "same-origin") {
		c.Status(204)
		return
	}
	raw, _ := c.Cookie(cookieName)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 350*time.Millisecond)
	defer cancel()
	fresh, err := s.Arrive(ctx, raw)
	if err != nil {
		log.Print("X conversion arrival not recorded")
		c.Status(503)
		return
	}
	if fresh {
		c.Status(201)
		return
	}
	c.Status(204)
}
func Registered(c *gin.Context, uid uint) {
	s := get(c)
	if s == nil {
		return
	}
	marker(c, "", -1)
	if !allowed(c) || uid == 0 {
		return
	}
	raw, _ := c.Cookie(cookieName)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if s.Register(ctx, raw, uid) != nil {
		log.Print("X registration attribution not recorded")
	}
}

func ProductViewed(c *gin.Context, uid uint) {
	s := get(c)
	if s == nil || uid == 0 || !allowed(c) || c.Request.Method != "GET" {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 80*time.Millisecond)
	defer cancel()
	if s.View(ctx, uid) != nil {
		log.Print("X conversion product view not recorded")
	}
}

// The existing dashboard overview route has already checked admin JWT and RBAC.
func Dashboard(c *gin.Context) bool {
	if c.Query("report") != "x-conversions" {
		return false
	}
	c.Header("Cache-Control", "private, no-store")
	s := get(c)
	if s == nil {
		c.AbortWithStatus(503)
		return true
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	report, err := s.Summary(ctx, c.Query("from"), c.Query("to"))
	if err == xchannel.ErrPeriod {
		c.AbortWithStatus(400)
		return true
	}
	if err != nil {
		log.Print("X conversion summary unavailable")
		c.AbortWithStatus(503)
		return true
	}
	c.JSON(200, gin.H{"status_code": 0, "data": report})
	return true
}
