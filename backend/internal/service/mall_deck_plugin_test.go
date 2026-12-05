package service

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/pkg/vtdplugin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 1x1 PNG so mall scene MIME sniff accepts the cover bytes.
var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func newDeckPluginCoverDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	tables := []any{
		&model.ProductMedia{}, &model.File{}, &model.FileScene{},
		&model.Product{}, &model.Merchant{}, &model.ProductDeckPluginRelease{},
	}
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestFillProductCoverFromPluginDefaultCover(t *testing.T) {
	db := newDeckPluginCoverDB(t)
	root := t.TempDir()
	store, err := storage.NewLocal(filepath.Join(root, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.FileScene{
		Code:         "mall",
		Name:         "商城图片",
		AllowedMimes: "image/png,image/jpeg,image/webp,image/gif,image/svg+xml",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif,.svg",
		MaxBytes:     8 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
	}).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "deck-cover-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "deck-cover-p", Name: "插件",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}

	files := NewFile(db, store, NewFileScene(db))
	svc := NewMallDeckPlugin(db, files, nil)
	pkg := &vtdplugin.ParsedPackage{
		Icon:       "icon.svg",
		IconName:   "icon.svg",
		IconBytes:  []byte("<svg/>"),
		Cover:      "assets/cover.png",
		CoverName:  "cover.png",
		CoverBytes: tinyPNG,
	}
	if err := svc.fillProductCover(context.Background(), prod.ID, pkg, 1); err != nil {
		t.Fatal(err)
	}

	var got model.Product
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.CoverURL, "/api/v1/files/") {
		t.Fatalf("cover_url=%q", got.CoverURL)
	}
	var media []model.ProductMedia
	if err := db.Where("product_id = ?", prod.ID).Find(&media).Error; err != nil {
		t.Fatal(err)
	}
	if len(media) != 1 || media[0].Kind != model.MediaKindCover || media[0].URL != got.CoverURL {
		t.Fatalf("media=%+v", media)
	}

	// 已有封面时不得覆盖。
	if err := db.Model(&got).Update("cover_url", "/keep").Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.fillProductCover(context.Background(), prod.ID, pkg, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.CoverURL != "/keep" {
		t.Fatalf("should keep merchant cover: %q", got.CoverURL)
	}
}

func TestFillProductCoverFromPluginIconSVG(t *testing.T) {
	db := newDeckPluginCoverDB(t)
	root := t.TempDir()
	store, err := storage.NewLocal(filepath.Join(root, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.FileScene{
		Code:         "mall",
		Name:         "商城图片",
		AllowedMimes: "image/png,image/jpeg,image/webp,image/gif,image/svg+xml",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif,.svg",
		MaxBytes:     8 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
	}).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "deck-svg-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "deck-svg-p", Name: "插件",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}

	files := NewFile(db, store, NewFileScene(db))
	svc := NewMallDeckPlugin(db, files, nil)
	svg := []byte(`<svg width="512" height="512" xmlns="http://www.w3.org/2000/svg"><rect width="512" height="512" fill="#48828E"/></svg>`)
	pkg := &vtdplugin.ParsedPackage{
		Icon:      "assets/icon.svg",
		IconName:  "icon.svg",
		IconBytes: svg,
	}
	if err := svc.fillProductCover(context.Background(), prod.ID, pkg, 1); err != nil {
		t.Fatal(err)
	}
	var got model.Product
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.CoverURL, "/api/v1/files/") {
		t.Fatalf("cover_url=%q", got.CoverURL)
	}
	var file model.File
	if err := db.Where("owner_type = ?", fmt.Sprintf("mall.product.%d.cover", prod.ID)).First(&file).Error; err != nil {
		t.Fatal(err)
	}
	if file.Mime != "image/svg+xml" {
		t.Fatalf("mime=%q", file.Mime)
	}
}

func zipPluginWithIcon(t *testing.T, iconName string, icon []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	files := map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"` + iconName + `"}`),
		"readme.md":   []byte("# Hello\n"),
		iconName:      icon,
	}
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEnsureCoverRereadsStoredPluginIcon(t *testing.T) {
	db := newDeckPluginCoverDB(t)
	root := t.TempDir()
	store, err := storage.NewLocal(filepath.Join(root, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.FileScene{
		Code:         "mall",
		Name:         "商城图片",
		AllowedMimes: "image/png,image/jpeg,image/webp,image/gif,image/svg+xml",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif,.svg",
		MaxBytes:     8 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.FileScene{
		Code:         "mall-deck-plugin",
		Name:         "Deck 插件包",
		AllowedMimes: "application/zip,application/octet-stream",
		AllowedExts:  ".vtdplugin,.zip",
		MaxBytes:     20 * 1024 * 1024,
		Visibility:   model.SceneVisibilityRole,
	}).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "deck-reread-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "deck-reread-p", Name: "插件",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}

	files := NewFile(db, store, NewFileScene(db))
	svc := NewMallDeckPlugin(db, files, nil)
	svg := []byte(`<svg width="64" height="64" xmlns="http://www.w3.org/2000/svg"><rect width="64" height="64" fill="#111"/></svg>`)
	zipRaw := zipPluginWithIcon(t, "assets/icon.svg", svg)
	stored, err := files.StoreOwnedBytes(context.Background(), "mall-deck-plugin", "pack.vtdplugin", zipRaw, 1, deckPluginOwnerType)
	if err != nil {
		t.Fatal(err)
	}
	rel := model.ProductDeckPluginRelease{
		ProductID:        prod.ID,
		PluginID:         "com.example.pack",
		PluginIDMD5:      vtdplugin.PluginIDMD5("com.example.pack"),
		Version:          "0.1.0",
		FileID:           stored.ID,
		FileMD5:          vtdplugin.FileMD5(zipRaw),
		FileSHA256:       stored.SHA256,
		Signature:        "sig",
		IsLatest:         true,
		OriginalFilename: "pack.vtdplugin",
		ReadmeMD:         "# Hello",
	}
	if err := db.Create(&rel).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := svc.SyncCoverFromLatest(context.Background(), prod.ID); err != nil {
		t.Fatal(err)
	}
	var got model.Product
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.CoverURL, "/api/v1/files/") {
		t.Fatalf("cover_url=%q", got.CoverURL)
	}

	if n := svc.BackfillAllEmptyCovers(context.Background()); n != 0 {
		t.Fatalf("already filled, backfill=%d", n)
	}
}

func TestFillProductCopyFromStoredReadme(t *testing.T) {
	db := newDeckPluginCoverDB(t)
	m := model.Merchant{Code: "deck-copy-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "deck-copy-p", Name: "插件",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	readme := "# Folia\n\n连接 Folia 桌面版 Stage API，在 VtubeDeck 里搜歌、点播和控制播放。\n\n## 功能\n\n- 搜歌\n- 点播\n\n## 1.0.1\n\n- 完善功能介绍\n"
	if err := db.Create(&model.ProductDeckPluginRelease{
		ProductID: prod.ID, PluginID: "com.example.folia", PluginIDMD5: "md5",
		Version: "1.0.1", FileID: 1, FileMD5: "file", Signature: "sig",
		IsLatest: true, OriginalFilename: "pack.vtdplugin", ReadmeMD: readme,
	}).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewMallDeckPlugin(db, nil, nil)
	svc.EnsureCopy(context.Background(), prod.ID)
	var got model.Product
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Brief, "连接 Folia 桌面版 Stage API") {
		t.Fatalf("brief=%q", got.Brief)
	}
	if !strings.Contains(got.Brief, "搜歌") {
		t.Fatalf("brief missing features: %q", got.Brief)
	}
	if !strings.Contains(got.DetailMD, "<li>搜歌</li>") || strings.Contains(got.DetailMD, "1.0.1") {
		t.Fatalf("detail_md=%q", got.DetailMD)
	}

	if err := db.Model(&prod).Updates(map[string]any{
		"brief": "商家手写", "detail_md": "<p>手写详情</p>",
	}).Error; err != nil {
		t.Fatal(err)
	}
	svc.EnsureCopy(context.Background(), prod.ID)
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Brief != "商家手写" || got.DetailMD != "<p>手写详情</p>" {
		t.Fatalf("overwrote merchant copy: brief=%q detail=%q", got.Brief, got.DetailMD)
	}

	notes := ListProductPluginUpdates(db, prod.ID)
	if len(notes) != 1 || !strings.Contains(notes[0].ReadmeMD, "完善功能介绍") {
		t.Fatalf("updates=%+v", notes)
	}
	if strings.Contains(notes[0].ReadmeMD, "搜歌") {
		t.Fatalf("update notes leaked intro: %q", notes[0].ReadmeMD)
	}
}

func TestEnsureCopyFillsEmptyEditorHTML(t *testing.T) {
	db := newDeckPluginCoverDB(t)
	m := model.Merchant{Code: "deck-empty-html-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "deck-empty-html-p", Name: "插件",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft,
		SpecSnapshot: "{}",
		Brief:        " ",
		DetailMD:     "<p><br></p>",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ProductDeckPluginRelease{
		ProductID: prod.ID, PluginID: "com.example.emptyhtml", PluginIDMD5: "md5",
		Version: "1.0.3", FileID: 1, FileMD5: "file", Signature: "sig",
		IsLatest: true, OriginalFilename: "pack.vtdplugin",
		ReadmeMD: "# Folia\n\n连接 Folia。\n\n## 功能\n\n- 搜歌\n\n## 1.0.3\n\n- 刷新简介\n",
	}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewMallDeckPlugin(db, nil, nil)
	svc.EnsureCopy(context.Background(), prod.ID)
	var got model.Product
	if err := db.First(&got, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Brief, "连接 Folia") || !strings.Contains(got.DetailMD, "<li>搜歌</li>") {
		t.Fatalf("blank html not filled: brief=%q detail=%q", got.Brief, got.DetailMD)
	}
}
