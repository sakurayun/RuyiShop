package service

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// useTempDatabase 在 POSTGRES_TEST_DSN 所在实例上建一个本测试专用的临时库，并把本测试的
// POSTGRES_TEST_DSN 指向它（t.Setenv），测试结束删库。这样沿用现有夹具（newLicenseTestDB、
// newOAuthLimitDB 等直接用 DSN 的）也不会碰共享库里的表。不能与 t.Parallel 同用。
func useTempDatabase(t *testing.T, prefix string) {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		if sqlDB, err := admin.DB(); err == nil {
			sqlDB.Close()
		}
	})
	parts := strings.Fields(dsn)
	replaced := false
	for i, p := range parts {
		if strings.HasPrefix(p, "dbname=") {
			parts[i], replaced = "dbname="+name, true
		}
	}
	if !replaced {
		parts = append(parts, "dbname="+name)
	}
	t.Setenv("POSTGRES_TEST_DSN", strings.Join(parts, " "))
}
