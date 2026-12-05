package service

import (
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 上传组件只读上传规则：不需要「文件场景」管理权限；没有上传权限时 can_upload=false；系统场景、不存在的场景当作没有。
func TestFileUploadRules(t *testing.T) {
	_, db, merchant, _ := newApiTokenTest(t)
	if err := db.AutoMigrate(&model.FileScene{}); err != nil {
		t.Fatal(err)
	}
	for _, sc := range []model.FileScene{
		{Code: "mall", Name: "商城图片", AllowedMimes: "image/png,image/jpeg", AllowedExts: ".png,.jpg", MaxBytes: 8 << 20,
			Visibility: model.SceneVisibilityAuthenticated, UploadPerm: "mall:product:write"},
		{Code: "secret-admin", Name: "后台", MaxBytes: 1 << 20, Visibility: model.SceneVisibilityRole, UploadPerm: "file:scene:manage"},
		{Code: "sys-owl", Name: "系统", MaxBytes: 1 << 20, Visibility: model.SceneVisibilityRole, IsSystem: true},
	} {
		if err := db.Create(&sc).Error; err != nil {
			t.Fatal(err)
		}
	}
	files := NewFile(db, nil, NewFileScene(db))

	r, err := files.UploadRules("mall", merchant)
	if err != nil || !r.CanUpload || r.MaxBytes != 8<<20 || r.AllowedMimes != "image/png,image/jpeg" {
		t.Fatalf("mall rules = %+v %v", r, err)
	}
	if r, err = files.UploadRules("secret-admin", merchant); err != nil || r.CanUpload {
		t.Fatalf("no upload perm → can_upload false: %+v %v", r, err)
	}
	if r, err = files.UploadRules("mall", 0); err != nil || r.CanUpload {
		t.Fatalf("anonymous → can_upload false: %+v %v", r, err)
	}
	for _, code := range []string{"sys-owl", "nope"} {
		if _, err := files.UploadRules(code, merchant); !errors.Is(err, ErrSceneNotFound) {
			t.Fatalf("%s err = %v", code, err)
		}
	}
}

// 文件元信息：能读这个文件的人能看（上传组件回显）；读不了的、OAuth（allowReaders=false）且没有 file:read 的当作不存在。
func TestFileMetaFor(t *testing.T) {
	_, db, merchant, _ := newApiTokenTest(t)
	if err := db.AutoMigrate(&model.FileScene{}, &model.File{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&model.FileScene{Code: "mall", Name: "商城图片", MaxBytes: 8 << 20, Visibility: model.SceneVisibilityAuthenticated})
	db.Create(&model.FileScene{Code: "private", Name: "私密", MaxBytes: 8 << 20, Visibility: model.SceneVisibilityRole,
		ReadPerm: "file:scene:manage"})
	shared := model.File{PublicID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1", SceneCode: "mall", StorageKey: "k1", Filename: "cover.png",
		Mime: "image/png", Size: 10, OwnerID: 999}
	secret := model.File{PublicID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2", SceneCode: "private", StorageKey: "k2", Filename: "s.png",
		Mime: "image/png", Size: 10, OwnerID: 999}
	db.Create(&shared)
	db.Create(&secret)
	files := NewFile(db, nil, NewFileScene(db))

	if f, err := files.MetaFor(shared.PublicID, merchant, true); err != nil || f.Filename != "cover.png" {
		t.Fatalf("reader meta = %+v %v", f, err)
	}
	if _, err := files.MetaFor(secret.PublicID, merchant, true); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("unreadable file err = %v", err)
	}
	if _, err := files.MetaFor(shared.PublicID, merchant, false); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("oauth without file:read err = %v", err)
	}
}
