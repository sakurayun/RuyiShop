package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// NV-03：模板 / 示例里的占位值、含 replace / change-me 写法的值、短值都算弱密钥。
// 模板占位值从 config.example.yaml 现读，保证常量与模板一致。
func TestIsWeakSecretRejectsTemplatePlaceholders(t *testing.T) {
	v := viper.New()
	v.SetConfigFile(filepath.Join(backendRoot(t), "config.example.yaml"))
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	tpl := v.GetString("jwt.secret")
	if tpl != TemplateJWTSecretPlaceholder {
		t.Fatalf("config.example.yaml 的 jwt.secret 与 TemplateJWTSecretPlaceholder 不一致（长度 %d）", len(tpl))
	}
	weak := []string{
		tpl,
		strings.ToLower(tpl),
		DevJWTSecretPlaceholder,
		"please-replace-me-with-a-long-random-value-0123",
		"change-me-but-this-one-is-long-enough-to-pass-length",
		"0123456789abcdef", // 太短
		"",
	}
	for _, s := range weak {
		if !isWeakSecret(s) {
			t.Errorf("expected weak: len=%d prefix=%q", len(s), s[:min(4, len(s))])
		}
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	if isWeakSecret(hex.EncodeToString(raw[:])) {
		t.Error("random hex secret must not be weak")
	}
}

// NV-03：把发布模板原样当 config.yaml 用（不改 jwt.secret、也没有 JWT_SECRET）时，prod 模式必须拒绝启动。
func TestLoadRejectsReleaseTemplateInProd(t *testing.T) {
	clearPlatformEnv(t)
	raw, err := os.ReadFile(filepath.Join(backendRoot(t), "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Load(path)
	if err == nil || !strings.Contains(err.Error(), "jwt.secret is too weak") {
		t.Fatalf("expected template config to be rejected in prod, got %v", err)
	}
}

// 归档里不再带 config.yaml 时走自动生成：生成的配置（随机 64 位 hex）能通过 prod 校验。
func TestGeneratedConfigPassesProdValidation(t *testing.T) {
	clearPlatformEnv(t)
	path, created, err := Generate(filepath.Join(t.TempDir(), "config.yaml"))
	if err != nil || !created {
		t.Fatalf("Generate: created=%v err=%v", created, err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("generated config rejected: %v", err)
	}
	if cfg.IsDev() || isWeakSecret(cfg.JWT.Secret) {
		t.Fatal("generated config must be prod with a strong secret")
	}
}

// 发布打包不能再把模板装成生效的 config.yaml（否则又绕过随机密钥生成）。
func TestReleasePackagingDoesNotInstallTemplateAsConfig(t *testing.T) {
	wf := filepath.Join(backendRoot(t), "..", ".github", "workflows", "release.yml")
	raw, err := os.ReadFile(wf)
	if err != nil {
		t.Skipf("release workflow not found: %v", err)
	}
	re := regexp.MustCompile(`config\.example\.yaml"?\s+"?[^\s"]*/config\.yaml"?`)
	if loc := re.Find(raw); loc != nil {
		t.Fatalf("release.yml still installs the template as config.yaml: %s", loc)
	}
}

// 生产环境必须显式提供强 JWT secret；默认 "change-me..." 应被拒绝。
func TestValidateRejectsProductionWeakSecrets(t *testing.T) {
	cfg := &Config{
		App: App{Env: "prod"},
		JWT: JWT{
			Secret:         "change-me-pointshop-jwt-secret",
			AccessTTLMin:   15,
			RefreshTTLHour: 168,
		},
	}

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected production config with weak JWT secret to be rejected")
	}
}

// 强 JWT secret + 合法 TTL 应通过；不再校验管理员密码 —— 首位注册用户即超管。
func TestValidateAcceptsStrongProductionSecrets(t *testing.T) {
	cfg := &Config{
		App: App{Env: "prod"},
		JWT: JWT{
			Secret:         "0123456789abcdef0123456789abcdef",
			AccessTTLMin:   15,
			RefreshTTLHour: 168,
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected strong production config to pass, got %v", err)
	}
}
