package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/pkg/response"
)

// MaxBodyBytes 把请求体限制在 n 字节内：声明的 Content-Length 超过 n 直接 413；
// 未声明长度（分块上传）的用 http.MaxBytesReader 截断，读超时表单 / JSON 解析失败。
// 用于匿名可达、只需要很小请求体的接口（如 /oauth/token、/oauth/revoke），
// 避免一次请求就让服务端把大体积表单整个解析进内存。
func MaxBodyBytes(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.ContentLength > n {
			response.Fail(c, http.StatusRequestEntityTooLarge, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		}
		c.Next()
	}
}
