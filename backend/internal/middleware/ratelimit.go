package middleware

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	rds "github.com/pointshop/backend/internal/redis"
)

// RateLimitByIP 基于客户端 IP 的固定窗口限流中间件。
// 用于登录 / 刷新 / 改密等敏感入口，缓解在线爆破与撞库。
// 计数在 Redis（原子固定窗口，见 rds.WindowIncr）；Redis 不可用时退回进程内计数。
//
// name 用于区分不同入口的计数桶（如 "login"），避免相互挤占配额。
func RateLimitByIP(name string, limit int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := "ip:" + name + ":" + c.ClientIP()
		if !rds.RateAllow(c.Request.Context(), key, limit, window) {
			response.TooManyRequests(c, "请求过于频繁，请稍后再试")
			return
		}
		c.Next()
	}
}

// RateLimitByUser 按登录用户限流（未登录时退回按 IP）。须挂在鉴权之后。
// 用于桌面端高频接口，防止单个账号刷爆服务。
func RateLimitByUser(name string, limit int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !UserRateAllow(c, name, limit, window) {
			response.TooManyRequests(c, "请求过于频繁，请稍后再试")
			return
		}
		c.Next()
	}
}

// RateLimitUserAndIP 下载类接口的限流：每个登录用户（未登录按 IP）perUser 次 / window，同一个 IP（多个账号合计）
// 最多 perIP 次 / window。两个计数原子地一起占用（被拒的请求不消耗额度）；超限 429 并带 Retry-After（窗口还剩几秒）。
// 计数桶按 name 独立，不和其他接口共用。
func RateLimitUserAndIP(name string, perUser, perIP int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ipKey := "pointshop:rl:ip:" + name + ":" + c.ClientIP()
		counters := []rds.Window{{Key: ipKey, Limit: perIP, Window: window}}
		if uid := CurrentUserID(c); uid != 0 {
			counters = append(counters, rds.Window{Key: "pointshop:rl:user:" + name + ":" + strconv.FormatUint(uint64(uid), 10),
				Limit: perUser, Window: window})
		} else {
			counters[0].Limit = min(perUser, perIP)
		}
		ok, full := rds.WindowTake(c.Request.Context(), counters...)
		if !ok {
			wait := window
			if full >= 0 && full < len(counters) {
				if d := rds.WindowTTL(c.Request.Context(), counters[full].Key); d > 0 {
					wait = d
				}
			}
			c.Header("Retry-After", strconv.Itoa(max(1, int((wait+time.Second-1)/time.Second))))
			response.TooManyRequests(c, "请求过于频繁，请稍后再试")
			return
		}
		c.Next()
	}
}

// UserRateAllow 在 RateLimitByUser 的同一个计数桶里再记一次（未登录时按 IP）。
// 用于一个 HTTP 请求里包含多份工作的接口（如 MCP 批量请求每条消息各记一次）。
func UserRateAllow(c *gin.Context, name string, limit int, window time.Duration) bool {
	key := "ip:" + name + ":" + c.ClientIP()
	if uid := CurrentUserID(c); uid != 0 {
		key = "user:" + name + ":" + strconv.FormatUint(uint64(uid), 10)
	}
	return rds.RateAllow(c.Request.Context(), key, limit, window)
}
