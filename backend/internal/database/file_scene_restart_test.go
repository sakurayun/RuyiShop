package database

import (
	"os"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// 管理员把商城图片场景设成「无需登录」后重新部署（重启）：启动流程不能把它改回「需要登录」。
// 用 POSTGRES_TEST_DSN 指向的服务器另建一个临时库跑完整的 Init 两次。
func TestInitKeepsAdminFileSceneVisibility(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	if logger.L == nil {
		logger.Init("production")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	const dbName = "pointshop_restart_test"
	admin.Exec("DROP DATABASE IF EXISTS " + dbName)
	if err := admin.Exec("CREATE DATABASE " + dbName).Error; err != nil {
		t.Skipf("cannot create a scratch database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + dbName + " WITH (FORCE)") })

	cfg := &config.Config{}
	kv := map[string]string{}
	for _, part := range strings.Fields(dsn) {
		if k, v, ok := strings.Cut(part, "="); ok {
			kv[k] = v
		}
	}
	port := atoiOr(kv["port"], 5432)
	cfg.Database = config.Database{Host: kv["host"], Port: port, User: kv["user"], Password: kv["password"], DBName: dbName,
		SSLMode: "disable", Timezone: "Asia/Shanghai"}

	db, err := Init(cfg)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	if err := db.Model(&model.FileScene{}).Where("code = ?", "mall").Update("visibility", model.SceneVisibilityPublic).Error; err != nil {
		t.Fatal(err)
	}
	// 其它场景也换成与默认值不同的可见性 / 读权限，确认启动流程对任何场景都不回写。
	var scenes []model.FileScene
	if err := db.Order("code").Find(&scenes).Error; err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{}
	for _, sc := range scenes {
		vis, perm := model.SceneVisibilityPublic, ""
		if sc.Code != "mall" {
			switch sc.Visibility {
			case model.SceneVisibilityPublic:
				vis = model.SceneVisibilityAuthenticated
			case model.SceneVisibilityAuthenticated:
				vis, perm = model.SceneVisibilityRole, "mall:order:read"
			default:
				vis = model.SceneVisibilityPublic
			}
		}
		if err := db.Model(&model.FileScene{}).Where("id = ?", sc.ID).
			Updates(map[string]any{"visibility": vis, "read_perm": perm}).Error; err != nil {
			t.Fatal(err)
		}
		want[sc.Code] = [2]string{vis, perm}
	}
	closeDB(db)

	// 连续重启两次（重新部署 = 重新跑一遍 Init）。
	for i := 0; i < 2; i++ {
		db, err = Init(cfg)
		if err != nil {
			t.Fatalf("restart %d: %v", i+1, err)
		}
		var after []model.FileScene
		if err := db.Order("code").Find(&after).Error; err != nil {
			t.Fatal(err)
		}
		closeDB(db)
		if len(after) != len(want) {
			t.Fatalf("restart %d: %d scenes, want %d", i+1, len(after), len(want))
		}
		for _, sc := range after {
			if got := [2]string{sc.Visibility, sc.ReadPerm}; got != want[sc.Code] {
				t.Fatalf("restart %d changed scene %q to %v, admin set %v", i+1, sc.Code, got, want[sc.Code])
			}
		}
	}
}

func atoiOr(s string, def int) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	if n == 0 {
		return def
	}
	return n
}

func closeDB(db *gorm.DB) {
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.Close()
	}
}
