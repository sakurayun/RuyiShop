package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 发新版时只保留每个平台、每种包最近 2 个已发布版本：更旧版本的安装包 / 更新包 / 热更清单连同文件删掉，
// 版本号和更新说明保留；草稿、另一个通道的版本、只在旧版本里有的变体（按组算）不受影响；
// 删掉版本后留下的孤儿文件超过宽限期才回收。
func TestAppPruneKeepsLatestTwoPerGroup(t *testing.T) {
	useTempDatabase(t, "app_prune")
	db := newAppDB(t)
	if err := db.AutoMigrate(&model.ProductAppRetention{}, &model.ProductAppManifest{}, &model.ProductAppManifestBlob{}, &model.ProductAppBlob{},
		&model.ProductDeckPluginRelease{}, &model.ProductAttachment{}, &model.ProductMedia{}, &model.ProductAddonOption{}, &model.SpecOption{}); err != nil {
		t.Fatal(err)
	}
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	seq := 0
	file := func() *model.File {
		t.Helper()
		seq++
		f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, fmt.Sprintf("app-%d.exe", seq),
			[]byte{0x4d, 0x5a, 0x00, 0x01, 0x02, 0x00, byte(seq), byte(seq >> 8)}, 1, appOwnerType, ForMerchant(prod.MerchantID))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	release := func(version, channel, status string) uint {
		t.Helper()
		list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{Version: version, Notes: "notes " + version,
			Status: status, Channel: channel})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list.Items {
			if it.Version == version {
				return it.ID
			}
		}
		t.Fatalf("release %s not listed", version)
		return 0
	}
	type added struct {
		release uint
		asset   uint
		file    uint
	}
	var all []added
	asset := func(rel uint, kind, variant string) {
		t.Helper()
		f := file()
		in := AppAssetInput{FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64, Kind: kind, Variant: variant}
		if kind == model.AppAssetKindUpdater {
			in.Signature = "sig"
		}
		if _, err := svc.AddAsset(ctx, prod.ID, rel, in, 1); err != nil {
			t.Fatal(err)
		}
		var a model.ProductAppAsset
		if err := db.Where("file_id = ?", f.ID).First(&a).Error; err != nil {
			t.Fatal(err)
		}
		all = append(all, added{rel, a.ID, f.ID})
	}
	manifest := func(rel uint) uint {
		t.Helper()
		m := model.ProductAppManifest{ReleaseID: rel, ProductID: prod.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
			ManifestGZ: []byte{1}, Signature: "s", FileCount: 1, TotalSize: 1}
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
		return m.ID
	}

	// 正式版 1.0.0 / 1.1.0 / 1.2.0：安装包 + 增量包；rtx40 完整包只有 1.0.0、1.1.0 有。
	r100 := release("1.0.0", model.AppChannelStable, model.AppReleaseStatusPublished)
	asset(r100, model.AppAssetKindInstaller, "")
	asset(r100, model.AppAssetKindUpdater, "")
	asset(r100, model.AppAssetKindUpdater, "rtx40")
	m100 := manifest(r100)
	r110 := release("1.1.0", model.AppChannelStable, model.AppReleaseStatusPublished)
	asset(r110, model.AppAssetKindInstaller, "")
	asset(r110, model.AppAssetKindUpdater, "")
	asset(r110, model.AppAssetKindUpdater, "rtx40")
	m110 := manifest(r110)
	r120 := release("1.2.0", model.AppChannelStable, model.AppReleaseStatusPublished)
	asset(r120, model.AppAssetKindInstaller, "")
	asset(r120, model.AppAssetKindUpdater, "")
	m120 := manifest(r120)
	// 草稿 1.3.0 和测试版不参与正式版的保留计数。
	r130 := release("1.3.0", model.AppChannelStable, model.AppReleaseStatusDraft)
	asset(r130, model.AppAssetKindInstaller, "")
	rBeta := release("2.0.0-beta.1", model.AppChannelBeta, model.AppReleaseStatusPublished)
	asset(rBeta, model.AppAssetKindInstaller, "")

	// 删掉版本留下的孤儿文件：一个早已过了宽限期，一个刚上传（可能正在发布）。
	oldOrphan, freshOrphan := file(), file()
	if err := db.Model(&model.File{}).Where("id = ?", oldOrphan.ID).
		Update("created_at", time.Now().Add(-2*appOrphanFileGrace)).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := svc.PruneAllPackages(ctx); err != nil {
		t.Fatal(err)
	}

	exists := func(table string, id uint) bool {
		var n int64
		db.Table(table).Where("id = ?", id).Count(&n)
		return n > 0
	}
	// 1.0.0 的安装包、增量包删掉（组里还有更新的两个版本）；rtx40 组只有两个版本，都留着。
	// 删掉的制品连同文件一起删，留着的制品文件也留着。
	for _, a := range all {
		assetGone := !exists("product_app_assets", a.asset)
		if a.release != r100 && assetGone {
			t.Fatalf("asset %d of release %d must be kept", a.asset, a.release)
		}
		if assetGone && exists("files", a.file) {
			t.Fatalf("file %d of pruned asset must be deleted", a.file)
		}
		if !assetGone && !exists("files", a.file) {
			t.Fatalf("file %d of kept asset must stay", a.file)
		}
	}
	var left []model.ProductAppAsset
	db.Where("release_id = ?", r100).Find(&left)
	if len(left) != 1 || left[0].Variant != "rtx40" {
		t.Fatalf("1.0.0 must keep only its rtx40 package (newest two of that group), got %+v", left)
	}
	// 版本号和更新说明保留。
	if !exists("product_app_releases", r100) {
		t.Fatal("old release row (version + notes) must be kept")
	}
	// 热更清单：1.0.0 的删掉，1.1.0 / 1.2.0 的保留。
	if exists("product_app_manifests", m100) || !exists("product_app_manifests", m110) || !exists("product_app_manifests", m120) {
		t.Fatal("manifests must keep only the newest two releases")
	}
	// 孤儿文件：过了宽限期的回收，刚上传的留着。
	if exists("files", oldOrphan.ID) || !exists("files", freshOrphan.ID) {
		t.Fatal("only orphan files older than the grace period are reclaimed")
	}

	// 再发 1.4.0 并上传增量包：上传时立即清理，1.1.0 的增量包随之删除，程序内更新取 1.4.0。
	r140 := release("1.4.0", model.AppChannelStable, model.AppReleaseStatusPublished)
	asset(r140, model.AppAssetKindUpdater, "")
	var updaters []model.ProductAppAsset
	db.Where("kind = ? AND variant = ''", model.AppAssetKindUpdater).Find(&updaters)
	got := map[uint]bool{}
	for _, u := range updaters {
		got[u.ReleaseID] = true
	}
	if len(updaters) != 2 || !got[r120] || !got[r140] {
		t.Fatalf("after 1.4.0 the updater group must keep 1.2.0 and 1.4.0, got %+v", updaters)
	}
}

// 后台管理：保留数与自动清理开关、预览、立即清理、永久保留，以及孤儿文件统计。
func TestAppPruneSettingsPreviewAndPin(t *testing.T) {
	useTempDatabase(t, "app_prune_cfg")
	db := newAppDB(t)
	if err := db.AutoMigrate(&model.ProductAppRetention{}, &model.ProductAppManifest{}, &model.ProductAppManifestBlob{}, &model.ProductAppBlob{},
		&model.ProductDeckPluginRelease{}, &model.ProductAttachment{}, &model.ProductMedia{}, &model.ProductAddonOption{}, &model.SpecOption{}); err != nil {
		t.Fatal(err)
	}
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	// 先关掉自动清理、只留 1 个版本：上传时不会删，只能手动清理。
	if _, err := svc.UpdateRetention(ctx, prod.ID, AppRetentionSettings{KeepReleases: 1, AutoPrune: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateRetention(ctx, prod.ID, AppRetentionSettings{KeepReleases: 0}); err == nil {
		t.Fatal("keep 0 must be rejected")
	}
	rels := map[string]uint{}
	for i, v := range []string{"1.0.0", "1.1.0", "1.2.0", "1.3.0"} {
		list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{Version: v, Status: model.AppReleaseStatusPublished})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list.Items {
			if it.Version == v {
				rels[v] = it.ID
			}
		}
		f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, fmt.Sprintf("u-%d.exe", i),
			[]byte{0x4d, 0x5a, 0x00, 0x02, 0x03, 0x00, byte(i)}, 1, appOwnerType, ForMerchant(prod.MerchantID))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AddAsset(ctx, prod.ID, rels[v], AppAssetInput{FileID: f.ID, Target: model.AppTargetWindows,
			Arch: model.AppArchX86_64, Kind: model.AppAssetKindUpdater, Signature: "sig"}, 1); err != nil {
			t.Fatal(err)
		}
	}
	pin := true
	if _, err := svc.UpdateRelease(ctx, prod.ID, rels["1.0.0"], AppReleasePatch{Pinned: &pin}); err != nil {
		t.Fatal(err)
	}
	count := func() int64 {
		var n int64
		db.Model(&model.ProductAppAsset{}).Where("product_id = ?", prod.ID).Count(&n)
		return n
	}
	if count() != 4 {
		t.Fatal("auto prune is off: nothing may be deleted on upload")
	}

	pv, err := svc.PreviewPrune(ctx, prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uint]bool{}
	for _, it := range pv.Items {
		got[it.ReleaseID] = true
	}
	// 留 1 个：1.3.0 留着；1.0.0 永久保留；预览列出 1.1.0、1.2.0。
	if pv.Assets != 2 || !got[rels["1.1.0"]] || !got[rels["1.2.0"]] || got[rels["1.0.0"]] || got[rels["1.3.0"]] || pv.Bytes <= 0 {
		t.Fatalf("preview = %+v", pv)
	}
	if count() != 4 {
		t.Fatal("preview must not delete")
	}
	res, err := svc.PruneNow(ctx, prod.ID)
	if err != nil || res.Assets != 2 || res.Files != 2 {
		t.Fatalf("prune now = %+v %v", res, err)
	}
	if count() != 2 {
		t.Fatalf("after prune %d assets left", count())
	}
	// 打开自动清理、取消 1.0.0 的永久保留：它成了超出保留数的旧版本，随即被清理。
	if _, err := svc.UpdateRetention(ctx, prod.ID, AppRetentionSettings{KeepReleases: 1, AutoPrune: true}); err != nil {
		t.Fatal(err)
	}
	unpin := false
	list, err := svc.UpdateRelease(ctx, prod.ID, rels["1.0.0"], AppReleasePatch{Pinned: &unpin})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list.Items {
		if it.ID == rels["1.0.0"] && (it.Pinned || len(it.Assets) != 0) {
			t.Fatalf("unpinned 1.0.0 must be pruned: %+v", it)
		}
	}
	if set, err := svc.Retention(ctx, prod.ID); err != nil || set.KeepReleases != 1 || !set.AutoPrune {
		t.Fatalf("settings = %+v %v", set, err)
	}

	// 孤儿文件统计：过了宽限期的才算。
	orphan, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "orphan.exe", []byte{0x4d, 0x5a, 0x00, 0x09, 0x09}, 1, appOwnerType, ForMerchant(prod.MerchantID))
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.OrphanFileStats(ctx); st.Count != 0 {
		t.Fatalf("fresh upload must not count as orphan: %+v", st)
	}
	db.Model(&model.File{}).Where("id = ?", orphan.ID).Update("created_at", time.Now().Add(-2*appOrphanFileGrace))
	if st, _ := svc.OrphanFileStats(ctx); st.Count != 1 || st.Bytes != orphan.Size {
		t.Fatalf("orphan stats = %+v", st)
	}
	if r, err := svc.PruneAllOrphanFiles(ctx); err != nil || r.Files != 1 {
		t.Fatalf("prune orphans = %+v %v", r, err)
	}
	if st, _ := svc.OrphanFileStats(ctx); st.Count != 0 {
		t.Fatalf("orphans left: %+v", st)
	}
}
