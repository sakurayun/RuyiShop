package config

import (
	"os"
	"path/filepath"
	"testing"
)

const testSecret = "0123456789abcdef0123456789abcdef"

// 无配置文件时完全由平台变量驱动：Zeabur 共享的 POSTGRES_URI / REDIS_URI + PORT + WEB_ORIGIN。
func TestLoadEnvOnlyFromPlatformVariables(t *testing.T) {
	t.Setenv("POSTGRES_URI", "postgresql://root:p%40ss@service-pg:5432/zeabur")
	t.Setenv("REDIS_URI", "redis://:r-pass@service-redis:6379")
	t.Setenv("PORT", "8080")
	t.Setenv("JWT_SECRET", testSecret)
	t.Setenv("WEB_ORIGIN", "https://shop.example.com/")
	t.Setenv("APP_NAME", "ruyishop")

	if !EnvOnly() {
		t.Fatal("EnvOnly should be true when POSTGRES_URI is set")
	}
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d := cfg.Database
	if d.Host != "service-pg" || d.Port != 5432 || d.User != "root" || d.Password != "p@ss" || d.DBName != "zeabur" {
		t.Fatalf("database = %+v", d)
	}
	if d.SSLMode != "disable" || d.Timezone != "Asia/Shanghai" {
		t.Fatalf("database defaults lost: %+v", d)
	}
	if cfg.Redis.Addr != "service-redis:6379" || cfg.Redis.Password != "r-pass" || cfg.Redis.DB != 0 {
		t.Fatalf("redis = %+v", cfg.Redis)
	}
	if cfg.App.HTTPAddr != ":8080" || cfg.App.Env != "prod" || cfg.App.Name != "ruyishop" {
		t.Fatalf("app = %+v", cfg.App)
	}
	if cfg.JWT.Secret != testSecret || cfg.JWT.AccessTTLMin != 15 {
		t.Fatalf("jwt = %+v", cfg.JWT)
	}
	if len(cfg.CORS.AllowOrigins) != 1 || cfg.CORS.AllowOrigins[0] != "https://shop.example.com" {
		t.Fatalf("cors origins = %v", cfg.CORS.AllowOrigins)
	}
	if len(cfg.CORS.AllowMethods) == 0 || cfg.Storage.LocalRoot != "./data/uploads" {
		t.Fatalf("defaults missing: cors=%+v storage=%+v", cfg.CORS, cfg.Storage)
	}
}

// DATABASE_URL 优先于 POSTGRES_URI（用于指定库名等）；非数字 PORT 被忽略。
func TestLoadDatabaseURLOverridesPostgresURI(t *testing.T) {
	t.Setenv("POSTGRES_URI", "postgresql://root:a@service-pg:5432/zeabur")
	t.Setenv("DATABASE_URL", "postgres://root:a@service-pg:5433/ruyishop?sslmode=require")
	t.Setenv("PORT", "${PORT}")
	t.Setenv("JWT_SECRET", testSecret)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.DBName != "ruyishop" || cfg.Database.Port != 5433 || cfg.Database.SSLMode != "require" {
		t.Fatalf("database = %+v", cfg.Database)
	}
	if cfg.App.HTTPAddr != ":8080" {
		t.Fatalf("http addr = %q", cfg.App.HTTPAddr)
	}
}

// 生产环境缺 JWT_SECRET 必须拒绝启动。
func TestLoadEnvOnlyRequiresJWTSecret(t *testing.T) {
	t.Setenv("POSTGRES_URI", "postgresql://root:a@service-pg:5432/zeabur")
	t.Setenv("JWT_SECRET", "")
	if _, err := Load(""); err == nil {
		t.Fatal("expected missing JWT_SECRET to be rejected")
	}
}

// 有配置文件时平台变量仍覆盖对应字段，其余字段保持文件值。
func TestLoadFileWithPlatformOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := "app:\n  env: prod\n  http_addr: \":9000\"\n" +
		"database:\n  host: 127.0.0.1\n  port: 5432\n  user: u\n  password: p\n  dbname: file_db\n  sslmode: disable\n" +
		"redis:\n  addr: \"127.0.0.1:6379\"\n" +
		"jwt:\n  secret: \"" + testSecret + "\"\n  access_ttl_min: 15\n  refresh_ttl_hour: 168\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REDIS_URL", "redis://:x@cache:6380/2")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.DBName != "file_db" || cfg.App.HTTPAddr != ":9000" {
		t.Fatalf("file values lost: db=%+v app=%+v", cfg.Database, cfg.App)
	}
	if cfg.Redis.Addr != "cache:6380" || cfg.Redis.Password != "x" || cfg.Redis.DB != 2 {
		t.Fatalf("redis = %+v", cfg.Redis)
	}
}

func TestLoadRejectsMalformedDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "mysql://root@host/db")
	t.Setenv("JWT_SECRET", testSecret)
	if _, err := Load(""); err == nil {
		t.Fatal("expected non-postgres DATABASE_URL to be rejected")
	}
}
