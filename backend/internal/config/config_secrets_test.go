package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// backendRoot 返回 backend/ 目录（本包位于 backend/internal/config）。
func backendRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("backend root not found at %s: %v", root, err)
	}
	return root
}

// trackedYAML 列出 backend/ 下被 git 跟踪的 YAML 文件；没有 git 时退回目录下的 *.yaml / *.yml。
func trackedYAML(t *testing.T, root string) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-files", "--", "*.yaml", "*.yml").Output()
	var files []string
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				files = append(files, filepath.Join(root, filepath.FromSlash(line)))
			}
		}
		return files
	}
	t.Logf("git unavailable (%v); falling back to globbing %s", err, root)
	for _, pat := range []string{"*.yaml", "*.yml"} {
		m, _ := filepath.Glob(filepath.Join(root, pat))
		for _, f := range m {
			if filepath.Base(f) != LocalOverlayName {
				files = append(files, f)
			}
		}
	}
	return files
}

// NV-01：被跟踪的配置文件不能带任何真实凭据。数据库 / Redis 密码、遥测 token、短信 / S3 / CloudFront
// 密钥一律留空，改由环境变量或未跟踪的 config.local.yaml 提供；jwt.secret 只能为空或是
// 生产会拒绝的公开占位值。失败信息只给字段名和长度，不打印值。
func TestTrackedConfigFilesCarryNoCredentials(t *testing.T) {
	root := backendRoot(t)
	files := trackedYAML(t, root)
	if len(files) == 0 {
		t.Fatal("no tracked yaml config found under backend/")
	}
	mustBeEmpty := []string{
		"database.password",
		"redis.password",
		"telemetry.token",
		"dypns.access_key_secret",
		"storage.s3.secret_access_key",
		"storage.cloudfront.private_key",
	}
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		v := viper.New()
		v.SetConfigFile(f)
		v.SetConfigType("yaml")
		if err := v.ReadInConfig(); err != nil {
			t.Fatalf("%s: parse: %v", rel, err)
		}
		for _, key := range mustBeEmpty {
			if s := strings.TrimSpace(v.GetString(key)); s != "" {
				t.Errorf("%s: %s 是非空字面量（长度 %d）；改用环境变量或 %s", rel, key, len(s), LocalOverlayName)
			}
		}
		if s := strings.TrimSpace(v.GetString("jwt.secret")); s != "" && !isWeakSecret(s) {
			t.Errorf("%s: jwt.secret 像是真实密钥（长度 %d）；被跟踪的文件只能放公开占位值", rel, len(s))
		}
	}
}

// 本机覆盖文件必须被 .gitignore 排除，否则把密码挪进去等于没挪。
func TestLocalOverlayIsGitIgnored(t *testing.T) {
	root := backendRoot(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	if err := exec.Command("git", "-C", root, "check-ignore", "-q", LocalOverlayName).Run(); err != nil {
		t.Fatalf("backend/%s 没有被 .gitignore 排除: %v", LocalOverlayName, err)
	}
	// jwt.secret 自动轮换留下的备份（含数据库密码）、旁路文件与中断残留的临时文件（含新密钥）。
	for _, name := range []string{
		"config.yaml" + rotationBackupInfix + "20261008T000000Z", LocalOverlayName + rotationBackupInfix + "20261008T000000Z",
		"config.yaml" + rotationSidecarSuffix, ".config.yaml.tmp-123", ".config.yaml" + rotationSidecarSuffix + ".tmp-123",
	} {
		if err := exec.Command("git", "-C", root, "check-ignore", "-q", "--no-index", name).Run(); err != nil {
			t.Errorf("backend/%s 没有被 .gitignore 排除: %v", name, err)
		}
	}
}

func clearPlatformEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"DATABASE_URL", "POSTGRES_URI", "REDIS_URL", "REDIS_URI", "APP_ENV", "JWT_SECRET",
		"DATABASE_PASSWORD", "REDIS_PASSWORD"} {
		t.Setenv(k, "")
	}
}

// 密码来源的优先级：主配置 < 同目录 config.local.yaml < 环境变量 DATABASE_PASSWORD / REDIS_PASSWORD。
func TestLoadPasswordsFromLocalOverlayAndEnv(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "config.dev.yaml")
	mainYAML := "app:\n  env: dev\n" +
		"database:\n  host: db.internal\n  port: 5432\n  user: u\n  password: \"\"\n  dbname: main_db\n" +
		"redis:\n  addr: \"cache:6379\"\n  password: \"\"\n" +
		"jwt:\n  secret: \"" + DevJWTSecretPlaceholder + "\"\n  access_ttl_min: 15\n  refresh_ttl_hour: 168\n"
	if err := os.WriteFile(mainPath, []byte(mainYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// 只有主配置：密码为空。
	cfg, err := Load(mainPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.Password != "" || cfg.Redis.Password != "" {
		t.Fatal("expected empty passwords without overlay or env")
	}

	// 叠加 config.local.yaml：只覆盖写到的键，其余保持主配置。
	local := "database:\n  password: from-local\nredis:\n  password: redis-local\n"
	if err := os.WriteFile(filepath.Join(dir, LocalOverlayName), []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(mainPath)
	if err != nil {
		t.Fatalf("Load with overlay: %v", err)
	}
	if cfg.Database.Password != "from-local" || cfg.Redis.Password != "redis-local" {
		t.Fatalf("overlay not applied: db=%q redis=%q", cfg.Database.Password, cfg.Redis.Password)
	}
	if cfg.Database.Host != "db.internal" || cfg.Database.DBName != "main_db" || cfg.Redis.Addr != "cache:6379" {
		t.Fatalf("overlay clobbered unrelated keys: db=%+v redis=%+v", cfg.Database, cfg.Redis)
	}

	// 环境变量优先于两者。
	t.Setenv("DATABASE_PASSWORD", "from-env")
	t.Setenv("REDIS_PASSWORD", "redis-env")
	t.Setenv("STORAGE_S3_PUBLIC_ENDPOINT", "https://objects.example.com")
	t.Setenv("STORAGE_EDGEONE_DOMAIN", "assets.example.com")
	t.Setenv("STORAGE_EDGEONE_SECRET_KEY", "testkey123456")
	t.Setenv("STORAGE_EDGEONE_TTL_SECONDS", "86400")
	cfg, err = Load(mainPath)
	if err != nil {
		t.Fatalf("Load with env: %v", err)
	}
	if cfg.Database.Password != "from-env" || cfg.Redis.Password != "redis-env" {
		t.Fatalf("env override not applied: db=%q redis=%q", cfg.Database.Password, cfg.Redis.Password)
	}
	if cfg.Storage.S3.PublicEndpoint != "https://objects.example.com" {
		t.Fatal("STORAGE_S3_PUBLIC_ENDPOINT 未绑定")
	}
	if cfg.Storage.EdgeOne.Domain != "assets.example.com" || cfg.Storage.EdgeOne.SecretKey != "testkey123456" || cfg.Storage.EdgeOne.TTLSeconds != 86400 {
		t.Fatal("EdgeOne 环境变量未绑定")
	}
}
