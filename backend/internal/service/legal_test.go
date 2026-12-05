package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newLegalTestService(t *testing.T) *LegalService {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	db.Where("key LIKE ?", "legal.%").Delete(&model.SystemSetting{})
	t.Cleanup(func() { db.Where("key LIKE ?", "legal.%").Delete(&model.SystemSetting{}) })
	return NewLegal(NewSettingService(db))
}

func TestLegalEditTakesEffectAtOnce(t *testing.T) {
	s := newLegalTestService(t)
	ctx := context.Background()

	// 没有预置正文：空正文、空版本、标题用默认标题。
	v, err := s.Get(ctx, "terms")
	if err != nil || v.Customized || !v.Empty || v.Version != "" || v.Markdown != "" || v.HTML != "" || v.Title != "用户协议" {
		t.Fatalf("default: %+v %v", v, err)
	}
	if s.CurrentVersion(ctx) != "" {
		t.Fatalf("current version without docs: %q", s.CurrentVersion(ctx))
	}

	// 发布为新版本：正文、标题、版本号都立即变。
	saved, err := s.Update(ctx, "terms", LegalUpdateInput{Markdown: "# 新协议\r\n\r\n## 一、条款\r\n\r\n内容", NewVersion: true}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Customized || saved.Empty || saved.Title != "新协议" || saved.UpdatedBy != 7 || saved.Version == "" {
		t.Fatalf("saved %+v", saved)
	}
	got, _ := s.Get(ctx, "terms")
	if got.Title != "新协议" || !strings.Contains(got.HTML, "<h2>一、条款</h2>") || strings.Contains(got.Markdown, "\r") {
		t.Fatalf("public view not updated: %+v", got)
	}
	if s.CurrentVersion(ctx) != got.Version {
		t.Fatalf("current version %q, terms %q", s.CurrentVersion(ctx), got.Version)
	}

	// 小修改不发布新版本：版本号不变。
	again, err := s.Update(ctx, "terms", LegalUpdateInput{Markdown: "# 新协议\n\n修正错别字"}, 7)
	if err != nil || again.Version != got.Version || !strings.Contains(again.Markdown, "修正错别字") {
		t.Fatalf("minor edit: %+v %v", again, err)
	}

	// 另一份还没写过：仍是空的。第一次保存即使不勾「发布为新版本」也会生成版本号。
	admin, _ := s.AdminGet(ctx, "privacy")
	if admin.DefaultMarkdown != "" || admin.Customized || !admin.Empty {
		t.Fatalf("privacy admin view %+v", admin)
	}
	first, err := s.Update(ctx, "privacy", LegalUpdateInput{Markdown: "# 隐私政策\n\n内容"}, 7)
	if err != nil || first.Version == "" || first.Empty {
		t.Fatalf("first save: %+v %v", first, err)
	}

	if _, err := s.Update(ctx, "terms", LegalUpdateInput{Markdown: "  \n"}, 7); !errors.Is(err, ErrLegalEmpty) {
		t.Fatalf("empty: %v", err)
	}
	if _, err := s.Update(ctx, "nope", LegalUpdateInput{Markdown: "x"}, 7); !errors.Is(err, ErrLegalUnknown) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestLegalVersionAt(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	at := time.Date(2026, 10, 5, 9, 30, 0, 0, loc)
	if v := legalVersionAt(at, "2026-10-02"); v != "2026-10-05" {
		t.Fatalf("new day: %s", v)
	}
	if v := legalVersionAt(at, "2026-10-05"); v != "2026-10-05 09:30" {
		t.Fatalf("same day: %s", v)
	}
	if v := legalVersionAt(at, "2026-10-05 09:30"); v != "2026-10-05 09:30:00" {
		t.Fatalf("same minute: %s", v)
	}
}
