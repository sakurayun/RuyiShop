package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"text/template"
	"time"
)

// configTemplate 是首次启动时落盘的 YAML 模板。
// 设计原则：
//   - 能给合理默认值的字段都给（app/jwt/cors/frontend/storage），无需用户编辑即可启动
//   - 必须用户提供凭据的字段（database.password / redis.password）留空 + 醒目注释
//   - JWT secret 由 crypto/rand 当场生成，不复用历史值
//   - 不再有 seed 段：首位注册用户即超管，详见 service.AuthService.Register
//
// 模板变量：仅 .JWTSecret 一个，由 Generate 注入 64 字符 hex。
const configTemplate = `# PointShop 自动生成的运行配置
# 生成时间：{{.GeneratedAt}}
# 生成主机：{{.Hostname}}
#
# 编辑提示：
#   1. 必填：database.password / redis.password（如未设置 Redis 密码则留空字符串）
#   2. JWT secret 已为本次部署独立生成，请勿与其他实例共用
#   3. 改完后重启二进制，再访问 http://localhost:8080/signup 注册首位账号（自动成为超管）

app:
  name: pointshop
  env: prod                # dev | prod；prod 会强制校验 JWT secret 强度
  http_addr: ":8080"

database:
  host: 127.0.0.1
  port: 5432
  user: postgres
  password: ""             # ⚠ 请替换为真实数据库密码
  dbname: pointshop
  sslmode: disable
  timezone: Asia/Shanghai

redis:
  addr: "127.0.0.1:6379"
  password: ""             # Redis 未设密码时留空
  db: 0

jwt:
  # 64 字符 hex（256 bit）随机生成；切勿外泄
  secret: "{{.JWTSecret}}"
  access_ttl_min: 15
  refresh_ttl_hour: 168    # 7 天

# 号码认证短信认证。AK/SK 用环境变量 DYPNS_ACCESS_KEY_ID / DYPNS_ACCESS_KEY_SECRET
dypns:
  region: cn-hangzhou
  sign_name: ""
  access_key_id: ""
  access_key_secret: ""

# 前端 SPA 已嵌入二进制；prod 模式不再需要 dev server
frontend:
  enabled: false

cors:
  # 显式精确匹配的来源白名单（生产时填实际前端域名，单机部署留空即可）
  allow_origins: []
  # 通配符模式：本机调试端口默认放行
  allow_origin_patterns:
    - "http://localhost:*"
    - "http://127.0.0.1:*"
  allow_methods: ["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"]
  allow_headers: ["Origin", "Content-Type", "Authorization"]
  expose_headers: ["Content-Length"]
  allow_credentials: true
  max_age_hour: 12

storage:
  driver: local
  # 上传文件落盘根目录；相对路径基于二进制工作目录
  local_root: "./data/uploads"
`

// Generate 在 path 处写入一份默认配置；目录不存在会自动创建。
// 已存在则返回 (path, false, nil) 不覆盖。
// 成功新建返回 (path, true, nil)。
func Generate(path string) (string, bool, error) {
	if path == "" {
		return "", false, fmt.Errorf("config.Generate: empty path")
	}

	// 已存在 → 直接返回，永不覆盖（避免覆盖运维已经在手编辑的文件）
	if _, err := os.Stat(path); err == nil {
		return path, false, nil
	} else if !os.IsNotExist(err) {
		return "", false, err
	}

	// 保证目录
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}

	secret, err := randomHex(32) // 32 bytes = 64 char hex
	if err != nil {
		return "", false, fmt.Errorf("random jwt secret: %w", err)
	}
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "unknown"
	}

	tpl, err := template.New("config").Parse(configTemplate)
	if err != nil {
		return "", false, err
	}

	// 0600：包含 JWT secret 与未来的 DB 密码，权限要严
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", false, fmt.Errorf("create %s: %w", path, err)
	}
	defer f.Close()

	if err := tpl.Execute(f, map[string]string{
		"JWTSecret":   secret,
		"GeneratedAt": time.Now().UTC().Format(time.RFC3339),
		"Hostname":    hostname,
	}); err != nil {
		_ = os.Remove(path) // 写一半失败，回滚避免半成品文件
		return "", false, err
	}
	return path, true, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
