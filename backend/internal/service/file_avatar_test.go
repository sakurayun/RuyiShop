package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// NV-60：头像场景每用户每天最多 20 次上传；清理任务删除 7 天前、没有被 users.avatar 引用的头像文件，
// 当前头像、7 天内的新文件、仍被商品引用的文件都保留。
func TestAvatarUploadQuotaAndOrphanSweep(t *testing.T) {
	useTempDatabase(t, "avatar_quota")
	useLocalCounters(t)
	db, err := gorm.Open(postgres.Open(os.Getenv("POSTGRES_TEST_DSN")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.Permission{}, &model.FileScene{}, &model.File{}); err != nil {
		t.Fatal(err)
	}
	// fileInUse 查询的商品引用表（只要用到的列）。
	for _, r := range fileRefsByID {
		db.Exec("CREATE TABLE IF NOT EXISTS " + r.table + " (id bigserial PRIMARY KEY)")
		db.Exec("ALTER TABLE " + r.table + " ADD COLUMN IF NOT EXISTS " + r.column + " bigint")
	}
	for _, r := range fileRefsByURL {
		db.Exec("CREATE TABLE IF NOT EXISTS " + r.table + " (id bigserial PRIMARY KEY)")
		db.Exec("ALTER TABLE " + r.table + " ADD COLUMN IF NOT EXISTS " + r.column + " text")
	}
	if err := db.Create(&model.FileScene{Code: avatarSceneCode, Name: "头像", AllowedMimes: "image/png", AllowedExts: ".png",
		MaxBytes: 2 << 20, Visibility: model.SceneVisibilityPublic}).Error; err != nil {
		t.Fatal(err)
	}
	users := make([]model.User, 2)
	for i := range users {
		users[i] = model.User{Username: fmt.Sprintf("avatar-u%d", i), Email: fmt.Sprintf("avatar-u%d@t.local", i), Status: model.UserStatusActive}
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := NewFile(db, store, NewFileScene(db))
	ctx := context.Background()
	png := func(n int) []byte {
		return append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), []byte(fmt.Sprintf("avatar-%d-%d", n, time.Now().UnixNano()))...)
	}

	var mine []*model.File
	for i := 0; i < avatarDailyUploadLimit; i++ {
		f, err := files.UploadBytes(ctx, avatarSceneCode, "a.png", png(i), users[0].ID, "")
		if err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
		mine = append(mine, f)
	}
	if _, err := files.UploadBytes(ctx, avatarSceneCode, "a.png", png(99), users[0].ID, ""); !errors.Is(err, ErrUploadQuotaExceeded) {
		t.Fatalf("daily avatar quota not enforced: %v", err)
	}
	other, err := files.UploadBytes(ctx, avatarSceneCode, "b.png", png(100), users[1].ID, "")
	if err != nil {
		t.Fatalf("other user blocked: %v", err)
	}

	// 当前头像 = mine[5]；mine[6] 是 7 天内的新文件；mine[7] 被商品封面引用；其余都是 8 天前、没人引用。
	if err := db.Model(&model.User{}).Where("id = ?", users[0].ID).Update("avatar", "/api/v1/files/"+mine[5].PublicID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO products (cover_url) VALUES (?)", "/api/v1/files/"+mine[7].PublicID).Error; err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := db.Model(&model.File{}).Where("scene_code = ? AND owner_id = ? AND id <> ?", avatarSceneCode, users[0].ID, mine[6].ID).
		Update("created_at", old).Error; err != nil {
		t.Fatal(err)
	}

	n, err := files.SweepOrphanAvatars(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := avatarDailyUploadLimit - 3; n != want {
		t.Fatalf("removed %d orphan avatars, want %d", n, want)
	}
	for _, keep := range []*model.File{mine[5], mine[6], mine[7], other} {
		if _, err := files.Get(keep.ID); err != nil {
			t.Fatalf("file %d should be kept: %v", keep.ID, err)
		}
	}
	if _, err := files.Get(mine[0].ID); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("orphan avatar not removed: %v", err)
	}
	if rc, err := store.Open(ctx, mine[0].StorageKey); err == nil {
		rc.Close()
		t.Fatal("orphan avatar blob not removed")
	}
}
