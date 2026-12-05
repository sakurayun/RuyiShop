package middleware

import (
	"mime/multipart"

	"github.com/gin-gonic/gin"
)

// MultipartCleanup 请求结束后删除 multipart 表单解析时落盘的临时文件（multipart-*）。
//
// net/http 只会清理挂在**原始** *http.Request 上的 MultipartForm；otelgin 等中间件把 c.Request
// 换成了 WithContext 副本，handler 解析出的表单只挂在副本上，临时文件就永远留在临时目录里
// （认证前的 /oauth/token、/files 上传都能触发）。这里在 handler 返回后（含 panic）把原始请求和
// 当前 c.Request 上的表单都 RemoveAll 一遍。须挂在全局链最前面（Recover 之后、otelgin 之前）。
func MultipartCleanup() gin.HandlerFunc {
	return func(c *gin.Context) {
		orig := c.Request
		defer func() {
			removeForm(c.Request.MultipartForm)
			if orig.MultipartForm != c.Request.MultipartForm {
				removeForm(orig.MultipartForm)
			}
		}()
		c.Next()
	}
}

func removeForm(f *multipart.Form) {
	if f != nil {
		_ = f.RemoveAll()
	}
}
