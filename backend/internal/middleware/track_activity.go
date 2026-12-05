package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/service"
)

// TrackActivity 在每次非流式 / 非健康检查请求时 ping 一下 UpdateService.MarkActivity()，
// 用于「持续无访客时自动应用更新」的判定。
//
// 排除清单（不计入"访客活动"）：
//   - /healthz                  健康检查
//   - /.well-known/*            浏览器扩展探测
//   - /api/v1/admin/tasks/:id/stream 自更新自身的进度 SSE
//   - 所有 *Accept: text/event-stream* 的请求      其它 SSE 通道
//   - 静态资源（NoRoute 的 SPA fallback）              ——通过 Content-Type 推断不可靠，
//     这里用 path 后缀做 best-effort 排除
func TrackActivity(svc *service.UpdateService) gin.HandlerFunc {
	if svc == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		if shouldCountActivity(c) {
			svc.MarkActivity()
		}
		c.Next()
	}
}

func shouldCountActivity(c *gin.Context) bool {
	p := c.Request.URL.Path

	// 路径粗筛
	switch {
	case p == "/healthz":
		return false
	case strings.HasPrefix(p, "/.well-known/"):
		return false
	case strings.HasPrefix(p, "/otel/"):
		// 浏览器遥测（OTLP）上报是后台批量流量，不代表真实访客，
		// 否则会让自更新永远判定为"有访客"而不敢自动应用。
		return false
	case strings.HasSuffix(p, "/stream"):
		// /api/v1/admin/tasks/123/stream 等
		return false
	}

	// 静态资源后缀（SPA fallback 路径，浏览器后台 prefetch 不应算访客）
	if i := strings.LastIndex(p, "."); i > 0 {
		switch strings.ToLower(p[i:]) {
		case ".js", ".mjs", ".css", ".map", ".png", ".jpg", ".jpeg",
			".webp", ".svg", ".ico", ".woff", ".woff2", ".ttf":
			return false
		}
	}

	// SSE 请求（更通用判断，覆盖未来新增的流通道）
	if strings.Contains(c.GetHeader("Accept"), "text/event-stream") {
		return false
	}

	return true
}
