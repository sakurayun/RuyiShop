//go:build !release

// dev / 普通构建：携带 Swagger 文档与自检。
// 配合 router 包同名 build tag 文件一起作用，正式发布编译时（-tags release）
// 整套 swagger 体系都会被剥离，不再生成 docs.go 也不暴露 /swagger UI。
package main

import (
	_ "github.com/pointshop/backend/docs" // swag init 生成；启动时副作用注册 Swagger 文档
	"github.com/pointshop/backend/internal/logger"
	swaggercheck "github.com/pointshop/backend/internal/pkg/swagger"
)

const swaggerEnabled = true

func swaggerSelfCheck(wd string) {
	logger.Section("Swagger")
	swaggercheck.Check(wd)
}
