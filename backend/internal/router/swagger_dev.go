//go:build !release

package router

import (
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// attachSwagger 在 dev 构建里挂载 /swagger UI。
// release 构建（-tags release）使用 swagger_release.go 里的 noop 版本，
// 完全不引用 swaggerFiles / ginSwagger，可执行文件也不会包含 swagger UI 资源。
func attachSwagger(r *gin.Engine) {
	r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
}
