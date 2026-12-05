package config

import (
	"path/filepath"
	"testing"
)

func TestSMTPEnvironmentConfiguration(t *testing.T) {
	clearPlatformEnv(t)
	path, _, err := Generate(filepath.Join(t.TempDir(), "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"SMTP_HOST": "smtpdm.aliyun.com", "SMTP_PORT": "465", "SMTP_USERNAME": "mail@example.com", "SMTP_FROM": "mail@example.com", "SMTP_PASSWORD": "test-only", "SMTP_ENABLED": "true"} {
		t.Setenv(key, value)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SMTP.Configured() || cfg.SMTP.Port != 465 || cfg.SMTP.Password != "test-only" {
		t.Fatal("SMTP environment overrides not loaded")
	}
}
