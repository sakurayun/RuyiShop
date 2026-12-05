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

// S6 回填：只按没有歧义的商品引用给旧的店铺交付文件补 merchant_id。
//   - 只被一家店引用、上传者是这家店成员 / 已不属于任何店铺 / 匿名 → 绑定；
//   - 被两家店引用（含交付表单跨商品挂附件）→ 留空；
//   - 只被 A 店引用但上传者只属于 B 店（越权挂上去的别家店文件）→ 留空；
//   - 非店铺交付场景、没有引用的文件 → 留空。
//
// 迁移幂等：marker 在时不再执行；重跑回填也不会改已绑定的行。
func TestFileMerchantBackfill(t *testing.T) {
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
	name := fmt.Sprintf("file_merchant_backfill_%d", time.Now().UnixNano())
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
	var marker int64
	if db.Table("system_settings").Where("key = ?", fileMerchantMarkerKey).Count(&marker); marker != 1 {
		t.Fatal("fresh database should already carry the backfill marker")
	}
	mustCreate := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}

	shopA := model.Merchant{Code: "bf-a", Name: "A", IsEnabled: true}
	shopB := model.Merchant{Code: "bf-b", Name: "B", IsEnabled: true}
	mustCreate(&shopA)
	mustCreate(&shopB)
	users := map[string]uint{}
	for _, who := range []string{"memberA", "memberB", "gone", "both"} {
		u := model.User{Username: "bf-" + strings.ToLower(who), Nickname: who, Email: "bf-" + strings.ToLower(who) + "@test.local", Status: model.UserStatusActive}
		mustCreate(&u)
		users[who] = u.ID
	}
	mustCreate(&model.MerchantMember{MerchantID: shopA.ID, UserID: users["memberA"], Role: model.MerchantRoleAdmin})
	mustCreate(&model.MerchantMember{MerchantID: shopB.ID, UserID: users["memberB"], Role: model.MerchantRoleAdmin})
	mustCreate(&model.MerchantMember{MerchantID: shopA.ID, UserID: users["both"], Role: model.MerchantRoleAdmin})
	mustCreate(&model.MerchantMember{MerchantID: shopB.ID, UserID: users["both"], Role: model.MerchantRoleStaff})

	prodA := model.Product{MerchantID: shopA.ID, Code: "bf-pa", Name: "PA", ProductType: model.ProductTypeVirtual, SpecSnapshot: "{}"}
	prodB := model.Product{MerchantID: shopB.ID, Code: "bf-pb", Name: "PB", ProductType: model.ProductTypeVirtual, SpecSnapshot: "{}"}
	mustCreate(&prodA)
	mustCreate(&prodB)
	skuA := model.Sku{ProductID: prodA.ID, Code: "bf-sku-a"}
	mustCreate(&skuA)

	seq := 0
	file := func(scene string, owner uint) *model.File {
		t.Helper()
		seq++
		f := &model.File{PublicID: fmt.Sprintf("BackfillToken%019d", seq), SceneCode: scene, StorageKey: fmt.Sprintf("bf/%d", seq),
			Filename: fmt.Sprintf("f%d.bin", seq), Mime: "application/octet-stream", Size: 1, SHA256: fmt.Sprintf("%064d", seq), OwnerID: owner}
		mustCreate(f)
		return f
	}
	url := func(f *model.File) string { return "/api/v1/files/" + f.PublicID }
	attach := func(p model.Product, f *model.File) model.ProductAttachment {
		t.Helper()
		a := model.ProductAttachment{ProductID: p.ID, Name: f.Filename, URL: url(f), Scope: model.AttachmentScopeAttachment}
		mustCreate(&a)
		return a
	}

	ownA := file("mall-attachment", users["memberA"]) // A 附件、A 成员上传 → A
	attach(prodA, ownA)
	sharedAB := file("mall-attachment", users["memberB"]) // 两家店都引用 → 空
	attach(prodA, sharedAB)
	attach(prodB, sharedAB)
	stolen := file("mall-virtual-gift", users["memberB"]) // 只有 A 引用，但上传者只属于 B → 空
	attach(prodA, stolen)
	formFile := file("mall-attachment", users["memberB"]) // B 的附件被 A 的交付表单挂上 → 两家店 → 空
	attB := attach(prodB, formFile)
	schema := model.FormSchema{SubjectType: model.FormSubjectSku, SubjectID: skuA.ID, Title: "表单", IsEnabled: true}
	mustCreate(&schema)
	mustCreate(&model.FormAttachment{SchemaID: schema.ID, AttachmentID: attB.ID, SortOrder: 1})
	appFile := file("mall-application", users["gone"]) // 已离开所有店铺的上传者，B 的制品 → B
	mustCreate(&model.ProductAppAsset{ReleaseID: 1, ProductID: prodB.ID, Target: "windows", Arch: "x86_64", Kind: "installer", FileID: appFile.ID})
	slotFile := file("mall-virtual-gift", 0) // 匿名上传，B 的应用制品 → B
	mustCreate(&model.ProductAppAsset{ReleaseID: 2, ProductID: prodB.ID, Target: "darwin", Arch: "aarch64", Kind: "installer", FileID: slotFile.ID})
	deckFile := file("mall-deck-plugin", users["both"]) // 两家店的成员，引用方 A 是其中之一 → A
	mustCreate(&model.ProductDeckPluginRelease{ProductID: prodA.ID, PluginID: "p", PluginIDMD5: "m", Version: "1.0.0", FileID: deckFile.ID,
		FileMD5: "x", Signature: "s"})
	imageFile := file("mall", users["memberA"]) // 商品图场景不按店铺归属 → 空
	attach(prodA, imageFile)
	orphan := file("mall-attachment", users["memberA"])   // 没有引用 → 空
	preBound := file("mall-attachment", users["memberB"]) // 已经绑定的不动
	if err := db.Model(preBound).Update("merchant_id", shopB.ID).Error; err != nil {
		t.Fatal(err)
	}
	attach(prodA, preBound)

	// marker 在时不执行。
	if err := migrateFileMerchant(db); err != nil {
		t.Fatal(err)
	}
	var bound int64
	db.Model(&model.File{}).Where("merchant_id IS NOT NULL").Count(&bound)
	if bound != 1 {
		t.Fatalf("migration ran despite the marker: %d bound rows", bound)
	}
	if err := db.Exec("DELETE FROM system_settings WHERE key = ?", fileMerchantMarkerKey).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateFileMerchant(db); err != nil {
		t.Fatal(err)
	}
	want := map[uint]uint{
		ownA.ID: shopA.ID, sharedAB.ID: 0, stolen.ID: 0, formFile.ID: 0, appFile.ID: shopB.ID, slotFile.ID: shopB.ID,
		deckFile.ID: shopA.ID, imageFile.ID: 0, orphan.ID: 0, preBound.ID: shopB.ID,
	}
	check := func(label string) {
		t.Helper()
		for id, mid := range want {
			var f model.File
			if err := db.First(&f, id).Error; err != nil {
				t.Fatal(err)
			}
			got := uint(0)
			if f.MerchantID != nil {
				got = *f.MerchantID
			}
			if got != mid {
				t.Errorf("%s: file %d (%s, owner %d) merchant=%d, want %d", label, id, f.SceneCode, f.OwnerID, got, mid)
			}
		}
	}
	check("first run")
	if db.Table("system_settings").Where("key = ?", fileMerchantMarkerKey).Count(&marker); marker != 1 {
		t.Fatal("marker not written")
	}
	// 重跑回填：已绑定的不再改，结果一致。
	rep, err := backfillFileMerchant(db)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Bound != 0 {
		t.Fatalf("second backfill re-bound %d rows", rep.Bound)
	}
	check("second run")
}
