package accountguard

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
	"github.com/mojocn/base64Captcha"
)

type pass struct {
	scope, source string
	until         time.Time
}

var unlocks = struct {
	sync.Mutex
	entries map[string]pass
}{entries: map[string]pass{}}
var images = base64Captcha.NewMemoryStore(1200, 3*time.Minute)

const challengeCookie = "__Host-cardnet-login-check"

func role(admin bool) string {
	if admin {
		return "admin"
	}
	return "auth"
}
func grant(scope, source string) (string, bool) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", false
	}
	token := hex.EncodeToString(buf)
	unlocks.Lock()
	defer unlocks.Unlock()
	now := time.Now()
	for k, v := range unlocks.entries {
		if now.After(v.until) {
			delete(unlocks.entries, k)
		}
	}
	if len(unlocks.entries) >= 1500 {
		return "", false
	}
	unlocks.entries[token] = pass{scope, source, now.Add(3 * time.Minute)}
	return token, true
}
func spend(token, scope, source string) bool {
	unlocks.Lock()
	defer unlocks.Unlock()
	p, ok := unlocks.entries[token]
	if !ok || p.scope != scope || p.source != source || !p.until.After(time.Now()) {
		return false
	}
	delete(unlocks.entries, token)
	return true
}

// Image checks authorize one password submission, never a sign-in or password reset.
func CheckPage(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", "default-src 'none'; form-action 'self'; img-src data:; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		scope := role(admin)
		g := Current()
		if g == nil || g.Reserve(c, "image-"+scope, c.ClientIP(), 30, time.Minute) != nil {
			c.String(429, "请求过于频繁，请稍后再试")
			return
		}
		title := "登录安全验证"
		line := "验证后请在本浏览器中重新登录。"
		form := ""
		ok := false
		if c.Request.Method == "POST" {
			if c.Request.Header.Get("Sec-Fetch-Site") == "cross-site" {
				c.AbortWithStatus(403)
				return
			}
			if images.Verify(c.PostForm("id"), strings.TrimSpace(c.PostForm("answer")), true) {
				if token, issued := grant(scope, c.ClientIP()); issued {
					c.SetSameSite(http.SameSiteStrictMode)
					c.SetCookie(challengeCookie, token, 180, "/", "", true, true)
					ok = true
					title = "验证已通过"
					line = "请在 3 分钟内返回原页面重新登录。仅本次提交有效。"
					form = `<a href="/">返回首页</a>`
				}
			}
			if !ok {
				line = "验证码不正确或已过期，请重试。"
			}
		}
		if !ok {
			driver := base64Captcha.NewDriverString(64, 210, 2, 2, 5, "23456789abcdefghkmnpqrstuvwxyz", nil, base64Captcha.DefaultEmbeddedFonts, nil)
			id, img, _, err := base64Captcha.NewCaptcha(driver, images).Generate()
			if err != nil {
				c.String(503, "请稍后重试")
				return
			}
			form = fmt.Sprintf(`<form method="post"><input type="hidden" name="id" value="%s"><img src="%s" alt="图形验证码"><label>输入图片中的字符<input name="answer" autocomplete="off" maxlength="5" required autofocus></label><button>验证</button></form><a href="">换一张图片</a>`, html.EscapeString(id), html.EscapeString(img))
		}
		c.Data(200, "text/html; charset=utf-8", []byte(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>π星卡社 · 登录安全验证</title><style>body{font:16px/1.65 system-ui;color:#143653;background:#f1f8ff;margin:0}main{box-sizing:border-box;background:white;max-width:420px;margin:10vh auto;padding:clamp(22px,6vw,38px);border-radius:20px;box-shadow:0 12px 44px #276c9d12}h1{font-size:23px}p{color:#506881}input,button{box-sizing:border-box;display:block;width:100%;font:inherit;border:1px solid #abcedf;border-radius:9px;padding:10px;margin:8px 0 16px}button{background:#0878ad;color:white;cursor:pointer}img{display:block;margin:14px 0;max-width:100%}a,b{color:#065e90}</style><main><b>π星卡社</b><h1>`+title+`</h1><p>`+line+`</p>`+form+`</main></html>`))
	}
}

func Error(c *gin.Context, e error) bool {
	if !Public(e) {
		return false
	}
	response.Error(c, response.CodeBadRequest, e.Error())
	return true
}
func Admit(c *gin.Context, account string, admin bool) bool {
	g := Current()
	if g == nil {
		return true
	}
	r, err := g.Measure(account, admin)
	if err != nil {
		Error(c, ErrUnavailable)
		return false
	}
	g.Alert(account, admin, r)
	if !r.Image() {
		return true
	}
	t, _ := c.Cookie(challengeCookie)
	if !spend(t, role(admin), c.ClientIP()) {
		response.Error(c, response.CodeBadRequest, "登录保护已开启。请在同一浏览器打开本站 /api/v1/"+role(admin)+"/login-check 进行图形验证，再返回登录。")
		return false
	}
	if r.Delay() {
		if err := g.Reserve(c, "slow-"+role(admin), account, 1, 30*time.Second); err != nil {
			Error(c, ErrSlow)
			return false
		}
	}
	return true
}
func Failed(account string, admin bool) {
	g := Current()
	if g != nil {
		if r, err := g.Measure(account, admin); err == nil {
			r.Ten++
			r.Thirty++
			r.Hour++
			g.Alert(account, admin, r)
		}
	}
}
