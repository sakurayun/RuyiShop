package router

import (
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
)

// ConfigureClientIP 决定 c.ClientIP() 信任谁给的 X-Forwarded-For。
//
// 所有按 IP 的限流（登录、短信、令牌端点）都靠 ClientIP。gin 默认信任任何来源的 XFF，
// 客户端随手加一个 X-Forwarded-For 就能换一个「IP」绕过限流。配置 trusted_proxies 后，
// 只有来自这些代理的 XFF 才被采信。未配置时保持旧行为并告警——先看 sampleClientIP
// 打出的真实链路（RemoteAddr 是哪个网段）再填，填错会把所有用户算成同一个 IP。
func ConfigureClientIP(r *gin.Engine, app config.App) error {
	switch p := strings.TrimSpace(app.TrustedPlatform); strings.ToLower(p) {
	case "":
	case "cloudflare":
		r.TrustedPlatform = gin.PlatformCloudflare
	default:
		r.TrustedPlatform = p
	}
	if len(app.TrustedProxies) == 0 {
		logger.L.Warn("trusted_proxies not set: X-Forwarded-For from any peer is trusted (per-IP rate limits can be bypassed)")
		return nil
	}
	if err := r.SetTrustedProxies(app.TrustedProxies); err != nil {
		return err
	}
	logger.L.Info("trusted proxies", "proxies", strings.Join(app.TrustedProxies, ","), "platform", r.TrustedPlatform)
	return nil
}

var lastClientIPSample atomic.Int64

// sampleClientIP 每分钟最多记一条请求的来源链路，用来确定入口代理的网段（见 ConfigureClientIP）。
func sampleClientIP() gin.HandlerFunc {
	return func(c *gin.Context) {
		now := time.Now().Unix()
		last := lastClientIPSample.Load()
		if now-last >= 60 && lastClientIPSample.CompareAndSwap(last, now) {
			logger.L.Info("client ip sample",
				"remote_addr", c.Request.RemoteAddr,
				"x_forwarded_for", c.GetHeader("X-Forwarded-For"),
				"x_real_ip", c.GetHeader("X-Real-IP"),
				"cf_connecting_ip", c.GetHeader("CF-Connecting-IP"),
				"client_ip", c.ClientIP(),
			)
		}
		c.Next()
	}
}
