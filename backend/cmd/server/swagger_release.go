//go:build release

// release 构建：剥离 Swagger，避免生产环境暴露 API 调试 UI 与文档元数据。
// 这里不 import docs / swagger 自检包；swag init 在 CI 中也无需运行。
package main

const swaggerEnabled = false

func swaggerSelfCheck(_ string) {
	// 无操作：release 模式不附带 Swagger 文档
}
