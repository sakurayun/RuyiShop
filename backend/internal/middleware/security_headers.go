package middleware

import "github.com/gin-gonic/gin"

// SecurityHeaders 统一给所有响应加通用安全响应头（纵深防御）：
//   - X-Content-Type-Options: nosniff —— 禁止 MIME 嗅探
//   - X-Frame-Options / CSP frame-ancestors —— 防点击劫持（不允许被 iframe 嵌套）
//   - Referrer-Policy —— 收敛 referer 泄露
//   - Content-Security-Policy —— 兜底限制脚本/对象来源，降低 XSS 影响面
//   - Strict-Transport-Security —— 仅在 HTTPS 请求下下发，强制后续走 TLS
//
// CSP 采用较宽松但有效的基线（允许同源 + inline，因前端为打包 SPA 且使用 inline 样式/主题脚本），
// 主要目的是限制 object/base/frame-ancestors 并为后续收紧留出位置。
//
// 阿里云验证码 2.0（短信发送前的人机验证）：脚本必须从 o.alicdn.com 动态加载，
// 组件还会从阿里云 CDN / 验证码域名拉样式、子脚本和校验页面，所以对这两类域名单独放行。
func SecurityHeaders() gin.HandlerFunc {
	const aliyunCaptcha = " https://*.alicdn.com https://*.aliyuncs.com"
	const csp = "default-src 'self'; " +
		"script-src 'self' 'unsafe-inline' 'unsafe-eval'" + aliyunCaptcha + "; " +
		"style-src 'self' 'unsafe-inline'" + aliyunCaptcha + "; " +
		"frame-src 'self'" + aliyunCaptcha + "; " +
		"img-src 'self' data: blob: https:; " +
		// 视频 / 音频与图片同样放行：后台预览把授权下载的素材转成 blob: 播放；文件的签名直链在 CDN 域名上。
		// 不写的话退回 default-src 'self'，<video> 直接被拦（MEDIA_ERR_SRC_NOT_SUPPORTED）。
		"media-src 'self' data: blob: https:; " +
		"font-src 'self' data:" + aliyunCaptcha + "; " +
		"connect-src 'self' https: wss: ws:; " +
		"object-src 'none'; " +
		"base-uri 'self'; " +
		"frame-ancestors 'none'"

	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", csp)
		// TLS 直连或经反代（X-Forwarded-Proto=https）时才下发 HSTS。
		if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}
