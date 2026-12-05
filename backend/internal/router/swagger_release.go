//go:build release

package router

import "github.com/gin-gonic/gin"

// attachSwagger 在 release 构建里完全 noop —— 不注册 /swagger UI，
// 也不会引入 swaggerFiles / ginSwagger 依赖到最终二进制里。
func attachSwagger(_ *gin.Engine) {
	// 故意为空
}
