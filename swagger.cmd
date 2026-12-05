@echo off
REM 一键重新生成 Swagger 文档（在改了 handler/service 上的 swagger 注释之后跑）
REM 用法：在项目根目录双击 swagger.cmd 或在终端执行 .\swagger.cmd
setlocal
cd /d "%~dp0backend"
echo [swagger] regenerating docs in %CD%\docs ...
swag init -g cmd/server/main.go -o docs --parseDependency --quiet
if errorlevel 1 (
  echo [swagger] FAILED. swag CLI is required: go install github.com/swaggo/swag/cmd/swag@latest
  exit /b 1
)
echo [swagger] done.
endlocal
