package swagger

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pterm/pterm"
	"github.com/swaggo/swag"
)

// Check 在 dev 启动时检测 Swagger 是否就绪：
//  1. 优先看 swag.GetSwagger("swagger") 是否注册（即 docs 包已被 import 且生成）
//  2. 否则检查 backend/docs/docs.go 是否存在
//  3. 都缺失则尝试调用 swag init 兜底；找不到 swag 二进制则只 Warning
func Check(workdir string) {
	if _, err := swag.ReadDoc(); err == nil {
		pterm.Success.Println("Swagger spec loaded ✓")
		return
	}
	docsGo := filepath.Join(workdir, "docs", "docs.go")
	if _, err := os.Stat(docsGo); err == nil {
		pterm.Warning.Println("Swagger docs 文件已存在但未注册，可能未在 main.go import _ \"github.com/pointshop/backend/docs\"")
		return
	}

	pterm.Warning.Println("Swagger 文档缺失，正在尝试自动 swag init ...")
	if _, err := exec.LookPath("swag"); err != nil {
		pterm.Error.Println("未找到 swag 命令，请运行: go install github.com/swaggo/swag/cmd/swag@latest")
		pterm.Info.Println("然后执行: cd backend && swag init -g cmd/server/main.go -o docs")
		return
	}
	cmd := exec.Command("swag", "init", "-g", "cmd/server/main.go", "-o", "docs")
	cmd.Dir = workdir
	out, err := cmd.CombinedOutput()
	if err != nil {
		pterm.Error.Printfln("swag init 失败: %v\n%s", err, string(out))
		return
	}
	pterm.Success.Println("swag init 完成 ✓ （首次启动后请重启以加载新文档）")
	logger.L.Debug("swag output", "out", string(out))
}
