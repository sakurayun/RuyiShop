package database

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// NV-22 迁移：按来源给旧文件标记 sha256_verified。
//   - 对象 key 是某次单次 PUT 直传写入的（含去重后指向它的别的行）→ 保持 false；
//   - 分片直传、本机写入（没有直传会话）→ true；
//   - 没有哈希的行 → false。
//
// marker 在时不再执行。
func TestFileSHA256VerifiedBackfill(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	kv := map[string]string{}
	for _, part := range strings.Fields(dsn) {
		if k, v, ok := strings.Cut(part, "="); ok {
			kv[k] = v
		}
	}
	port, _ := strconv.Atoi(kv["port"])
	applog.Init("test")
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("file_sha_verified_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Database: config.Database{Host: kv["host"], Port: port, User: kv["user"], Password: kv["password"],
		DBName: name, SSLMode: kv["sslmode"], Timezone: "Asia/Shanghai"}}
	db, err := Init(cfg)
	if err != nil {
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		if sqlDB, err := admin.DB(); err == nil {
			sqlDB.Close()
		}
	})

	seq := 0
	file := func(key, sum string) model.File {
		t.Helper()
		seq++
		f := model.File{PublicID: fmt.Sprintf("shaverified%021d", seq), SceneCode: "avatar", StorageKey: key, Filename: "f.png",
			Mime: "image/png", Size: 10, SHA256: sum, OwnerID: 1, OwnerType: "test"}
		if err := db.Create(&f).Error; err != nil {
			t.Fatal(err)
		}
		return f
	}
	session := func(mode, key string) {
		t.Helper()
		seq++
		u := model.StorageUpload{ID: fmt.Sprintf("00000000-0000-0000-0000-%012d", seq), Purpose: model.UploadPurposeFile, UserID: 1,
			SceneCode: "avatar", Mode: mode, ObjectKey: key, Size: 10, State: model.UploadStateDone, ExpiresAt: time.Now()}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	sum := strings.Repeat("ab", 32)
	single := file("files/single.png", sum)
	session(model.UploadModeSingle, single.StorageKey)
	sharedSingle := file(single.StorageKey, sum) // 去重后指向单次 PUT 写入的对象
	multipart := file("files/multi.png", sum)
	session(model.UploadModeMultipart, multipart.StorageKey)
	server := file("files/server.png", sum)
	noHash := file("files/nohash.png", "")

	// 刚建的库已经跑过一次（没有行），marker 在：再跑不改任何行。
	if err := migrateFileSHA256Verified(db); err != nil {
		t.Fatal(err)
	}
	verified := func(f model.File) bool {
		t.Helper()
		var r model.File
		if err := db.First(&r, f.ID).Error; err != nil {
			t.Fatal(err)
		}
		return r.SHA256Verified
	}
	if verified(server) || verified(multipart) {
		t.Fatal("migration ran again although the marker exists")
	}

	if err := db.Exec("DELETE FROM system_settings WHERE key = ?", fileSHA256VerifiedMarkerKey).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateFileSHA256Verified(db); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		f    model.File
		want bool
	}{
		{"single PUT object", single, false},
		{"row sharing a single PUT object", sharedSingle, false},
		{"multipart upload", multipart, true},
		{"server-side write", server, true},
		{"row without hash", noHash, false},
	} {
		if got := verified(c.f); got != c.want {
			t.Errorf("%s: sha256_verified=%v, want %v", c.name, got, c.want)
		}
	}
	var marker int64
	db.Table("system_settings").Where("key = ?", fileSHA256VerifiedMarkerKey).Count(&marker)
	if marker != 1 {
		t.Fatalf("marker rows = %d", marker)
	}
}
