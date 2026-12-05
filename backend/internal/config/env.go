package config

import (
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

// 平台环境变量（Zeabur 等）直读，优先级高于配置文件：
//
//	DATABASE_URL > POSTGRES_URI   postgres://user:pass@host:port/dbname?sslmode=...
//	REDIS_URL    > REDIS_URI      redis://:pass@host:port/db
//	PORT                          监听端口（仅纯数字生效）
//	WEB_ORIGIN                    追加到 cors.allow_origins，逗号分隔
//	JWT_SECRET                    jwt.secret（Load 中 BindEnv）
//
// 同名的 viper 路径式变量（DATABASE_HOST、APP_ENV …）仍由 AutomaticEnv 处理。

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// setEnvOnlyDefaults 无配置文件时的内置默认值，与 config.example.yaml 保持一致。
func setEnvOnlyDefaults(v *viper.Viper) {
	for key, val := range map[string]any{
		"app.name":                "pointshop",
		"app.env":                 "prod",
		"app.http_addr":           ":8080",
		"database.host":           "127.0.0.1",
		"database.port":           5432,
		"database.user":           "postgres",
		"database.password":       "",
		"database.dbname":         "pointshop",
		"database.sslmode":        "disable",
		"database.timezone":       "Asia/Shanghai",
		"redis.addr":              "127.0.0.1:6379",
		"redis.password":          "",
		"redis.db":                0,
		"jwt.secret":              "",
		"jwt.access_ttl_min":      15,
		"jwt.refresh_ttl_hour":    168,
		"frontend.enabled":        false,
		"cors.allow_origins":      []string{},
		"cors.allow_methods":      []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		"cors.allow_headers":      []string{"Origin", "Content-Type", "Authorization"},
		"cors.expose_headers":     []string{"Content-Length"},
		"cors.allow_credentials":  true,
		"cors.max_age_hour":       12,
		"storage.driver":          "local",
		"storage.local_root":      "./data/uploads",
		"dypns.region":            "cn-hangzhou",
		"telemetry.enabled":       false,
		"telemetry.endpoint":      "",
		"telemetry.token":         "",
		"dypns.sign_name":         "",
		"dypns.access_key_id":     "",
		"dypns.access_key_secret": "",
	} {
		v.SetDefault(key, val)
	}
}

func applyPlatformEnv(cfg *Config) error {
	if raw := firstEnv("DATABASE_URL", "POSTGRES_URI"); raw != "" {
		if err := applyPostgresURL(&cfg.Database, raw); err != nil {
			return err
		}
	}
	if raw := firstEnv("REDIS_URL", "REDIS_URI"); raw != "" {
		if err := applyRedisURL(&cfg.Redis, raw); err != nil {
			return err
		}
	}
	// Zeabur 扁平变量空间里 PORT 偶尔是未展开的 ${...} 模板，非数字一律忽略。
	if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
		if _, err := strconv.Atoi(port); err == nil {
			cfg.App.HTTPAddr = ":" + port
		}
	}
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); raw != "" {
		cfg.App.TrustedProxies = nil
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				cfg.App.TrustedProxies = append(cfg.App.TrustedProxies, p)
			}
		}
	}
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PLATFORM")); raw != "" {
		cfg.App.TrustedPlatform = raw
	}
	for _, origin := range strings.Split(os.Getenv("WEB_ORIGIN"), ",") {
		origin = strings.TrimRight(strings.TrimSpace(origin), "/")
		if origin != "" && !slices.Contains(cfg.CORS.AllowOrigins, origin) {
			cfg.CORS.AllowOrigins = append(cfg.CORS.AllowOrigins, origin)
		}
	}
	return nil
}

func applyPostgresURL(d *Database, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" {
		return fmt.Errorf("invalid postgres url in DATABASE_URL/POSTGRES_URI")
	}
	d.Host = u.Hostname()
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return fmt.Errorf("invalid postgres port %q", p)
		}
		d.Port = n
	}
	if u.User != nil {
		d.User = u.User.Username()
		d.Password, _ = u.User.Password()
	}
	if name := strings.TrimPrefix(u.Path, "/"); name != "" {
		d.DBName = name
	}
	if mode := u.Query().Get("sslmode"); mode != "" {
		d.SSLMode = mode
	}
	return nil
}

func applyRedisURL(r *Redis, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "redis" || u.Host == "" {
		return fmt.Errorf("invalid redis url in REDIS_URL/REDIS_URI")
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = "6379"
	}
	r.Addr = host + ":" + port
	if u.User != nil {
		r.Password, _ = u.User.Password()
	}
	if db := strings.TrimPrefix(u.Path, "/"); db != "" {
		n, err := strconv.Atoi(db)
		if err != nil {
			return fmt.Errorf("invalid redis db %q", db)
		}
		r.DB = n
	}
	return nil
}
