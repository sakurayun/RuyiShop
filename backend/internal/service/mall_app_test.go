package service

import (
	"context"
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

func newAppDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// 每次使用独立 schema，避免上一次测试的账号和授权残留，也不删除共用库里的业务表。
	schema := fmt.Sprintf("app_test_%d", time.Now().UnixNano())
	if err := root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn, _ := db.DB()
		_ = conn.Close()
		root.Exec("DROP SCHEMA " + schema + " CASCADE")
		rootConn, _ := root.DB()
		_ = rootConn.Close()
	})
	tables := []any{
		&model.ProductAppDownloadLog{},
		&model.ProductAppManifest{}, &model.ProductAppManifestBlob{}, &model.ProductAppBlob{},
		&model.ProductAppLicense{}, &model.ProductAppAsset{}, &model.ProductAppRelease{},
		&model.File{}, &model.FileScene{}, &model.Sku{}, &model.OrderItem{}, &model.Order{},
		&model.Product{}, &model.ProductCategory{}, &model.Merchant{}, &model.SystemSetting{},
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_asset_updater_variant ON product_app_assets (release_id, target, arch, variant) WHERE kind = 'updater'`).Error
	return db
}

func seedAppProduct(t *testing.T, db *gorm.DB) (model.Product, *AppService) {
	t.Helper()
	cat := model.ProductCategory{Code: ReservedApplicationCategoryCode, Name: "应用程序", IsEnabled: true}
	if err := db.Create(&cat).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "app-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "desktop-app", Name: "桌面应用",
		CategoryID: &cat.ID, ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusDraft, SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.FileScene{
		Code: appFileScene, Name: "应用程序安装包",
		AllowedMimes: "application/octet-stream,application/zip",
		AllowedExts:  ".zip,.exe,.sig",
		MaxBytes:     10 << 20,
		Visibility:   model.SceneVisibilityRole,
		ReadPerm:     "mall:product:read",
		UploadPerm:   "mall:product:write",
	}).Error; err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	store, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	files := NewFile(db, store, NewFileScene(db))
	settings := NewSettingService(db)
	return prod, NewMallApp(db, files, settings)
}

func TestAssertAppHasInstaller(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	if err := assertAppHasInstaller(db, prod.ID); err == nil {
		t.Fatal("expected missing installer")
	}
	ctx := context.Background()
	if _, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{Version: "1.0.0", Status: model.AppReleaseStatusPublished}); err != nil {
		t.Fatal(err)
	}
	if err := assertAppHasInstaller(db, prod.ID); err == nil {
		t.Fatal("published without installer still blocked")
	}
}

func TestAppUpdaterUniqueAndCheck(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{
		Version: "1.0.0", Notes: "first", Status: model.AppReleaseStatusPublished,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("items=%d", len(list.Items))
	}
	f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "app.exe", []byte{0x4d, 0x5a, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05}, 1, appOwnerType, ForMerchant(prod.MerchantID))
	if err != nil {
		t.Fatal(err)
	}
	relID := list.Items[0].ID
	if _, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
		FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
		Kind: model.AppAssetKindInstaller,
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := assertAppHasInstaller(db, prod.ID); err != nil {
		t.Fatal(err)
	}
	var installerID uint
	{
		listed, err := svc.List(ctx, prod.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range listed.Items[0].Assets {
			if a.Kind == model.AppAssetKindInstaller {
				installerID = a.ID
			}
		}
		if installerID == 0 {
			t.Fatal("missing installer id")
		}
	}
	if _, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
		FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
		Kind: model.AppAssetKindUpdater, Signature: "untrusted comment: minisign\nSIG",
	}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
		FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
		Kind: model.AppAssetKindUpdater, Signature: "other",
	}, 1); err == nil {
		t.Fatal("expected duplicate updater")
	}

	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}
	user := uint(9)
	now := time.Now()
	order := model.Order{
		Code: "OAPP1", MerchantID: prod.MerchantID, ProductID: prod.ID,
		BuyerUserID: user, Status: model.OrderStatusCompleted, PaidAt: &now,
		CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: prod.ID, Code: "sku-app", ComboHash: "h", Status: model.SkuStatusActive}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.OrderItem{
		OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: prod.Name, Qty: 1,
		UnitBasePrice: "0", UnitAddonAmount: "0", UnitPriceFinal: "0", LineTotal: "0",
		PluginLicensePermanent: true,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ensureAppLicensesForPaidOrder(db, &order); err != nil {
		t.Fatal(err)
	}
	if err := ensureAppLicensesForPaidOrder(db, &order); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.Model(&model.ProductAppLicense{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("licenses=%d err=%v", n, err)
	}
	var lic model.ProductAppLicense
	if err := db.First(&lic).Error; err != nil {
		t.Fatal(err)
	}

	_, err = svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "1.0.0", "", "https://shop.test", 0, lic.Token)
	if err != ErrAppNoUpdate {
		t.Fatalf("same version should 204: %v", err)
	}
	list, err = svc.CreateRelease(ctx, prod.ID, AppReleaseInput{
		Version: "1.1.0", Notes: "next", Status: model.AppReleaseStatusPublished,
	})
	if err != nil {
		t.Fatal(err)
	}
	var rel11 uint
	for _, it := range list.Items {
		if it.Version == "1.1.0" {
			rel11 = it.ID
		}
	}
	if _, err := svc.AddAsset(ctx, prod.ID, rel11, AppAssetInput{
		FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
		Kind: model.AppAssetKindUpdater, Signature: "sig-1.1",
	}, 1); err != nil {
		t.Fatal(err)
	}
	up, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "1.0.0", "", "https://shop.test", 0, lic.Token)
	if err != nil {
		t.Fatal(err)
	}
	if up.Version != "1.1.0" || up.Signature != "sig-1.1" || up.URL == "" {
		t.Fatalf("update=%+v", up)
	}
	if _, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "1.0.0", "", "https://shop.test", 0, ""); err != ErrAppLicenseRequired {
		t.Fatalf("empty token: %v", err)
	}
	if _, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "1.0.0", "", "https://shop.test", 0, lic.Token+"x"); err != ErrAppLicenseRequired {
		t.Fatalf("bad token: %v", err)
	}

	p2 := prod
	p2.ID = 0
	p2.Code = "other-desktop"
	if err := db.Create(&p2).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckUpdate(ctx, p2.Code, model.AppTargetWindows, model.AppArchX86_64, "1.0.0", "", "https://shop.test", 0, lic.Token); err != ErrAppNotPurchased {
		t.Fatalf("cross-product license: %v", err)
	}

	// 上面那份 list 是加制品之前取的，这里重新拉一次才有 assets
	list, err = svc.List(ctx, prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	var updaterID uint
	for _, it := range list.Items {
		if it.Version != "1.1.0" {
			continue
		}
		for _, a := range it.Assets {
			if a.Kind == model.AppAssetKindUpdater {
				updaterID = a.ID
			}
		}
	}
	if updaterID == 0 {
		t.Fatal("missing updater asset id")
	}
	secret, err := svc.settings.GetAppUpdaterSecret(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).Unix()
	insSig := signAppArtifact(secret, installerID, expires)
	_, rc, _, err := svc.OpenUpdaterArtifact(ctx, prod.Code, installerID, expires, insSig)
	if err != ErrAppAssetNotFound {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("installer via artifact: %v", err)
	}
	_, rc, _, err = svc.OpenUpdaterArtifact(ctx, prod.Code, updaterID, time.Now().Add(-time.Minute).Unix(), "dead")
	if err != ErrAppArtifactExpired {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("expired: %v", err)
	}
	_, rc, _, err = svc.OpenUpdaterArtifact(ctx, prod.Code, updaterID, time.Now().Add(time.Hour).Unix(), "dead")
	if err != ErrAppArtifactBadSig {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("badsig: %v", err)
	}
}

func TestListPublicAppReleasesOmitsDraft(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	if _, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{
		Version: "0.9.0", Status: model.AppReleaseStatusDraft,
	}); err != nil {
		t.Fatal(err)
	}
	if n := ListPublicAppReleases(db, prod.ID); len(n) != 0 {
		t.Fatalf("draft leaked: %+v", n)
	}
	list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{
		Version: "1.0.0", Status: model.AppReleaseStatusPublished,
	})
	if err != nil {
		t.Fatal(err)
	}
	var relID uint
	for _, it := range list.Items {
		if it.Version == "1.0.0" {
			relID = it.ID
		}
	}
	if relID == 0 {
		t.Fatal("missing published release")
	}
	f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "app.exe", []byte{0x4d, 0x5a, 0x00, 0x01}, 1, appOwnerType, ForMerchant(prod.MerchantID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
		FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
		Kind: model.AppAssetKindInstaller,
	}, 1); err != nil {
		t.Fatal(err)
	}
	pub := ListPublicAppReleases(db, prod.ID)
	if len(pub) != 1 || pub[0].Version != "1.0.0" || len(pub[0].Platforms) != 1 {
		t.Fatalf("public=%+v", pub)
	}
	if pub[0].Platforms[0] != "windows-x86_64" {
		t.Fatalf("platform=%v", pub[0].Platforms)
	}
}

func TestClosedOrderDoesNotRestoreAppLicense(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	user := uint(11)
	now := time.Now()
	order := model.Order{
		Code: "OAPPCLS", MerchantID: prod.MerchantID, ProductID: prod.ID,
		BuyerUserID: user, Status: model.OrderStatusCompleted, PaidAt: &now,
		CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: prod.ID, Code: "sku-app-cls", ComboHash: "h-cls", Status: model.SkuStatusActive}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.OrderItem{
		OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: prod.Name, Qty: 1,
		UnitBasePrice: "0", UnitAddonAmount: "0", UnitPriceFinal: "0", LineTotal: "0",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ensureAppLicensesForPaidOrder(db, &order); err != nil {
		t.Fatal(err)
	}
	if err := revokeAppLicensesForOrder(db, order.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&order).Update("status", model.OrderStatusClosed).Error; err != nil {
		t.Fatal(err)
	}
	order.Status = model.OrderStatusClosed
	if err := ensureAppLicensesForPaidOrder(db, &order); err != nil {
		t.Fatal(err)
	}
	var lic model.ProductAppLicense
	if err := db.First(&lic).Error; err != nil {
		t.Fatal(err)
	}
	if lic.RevokedAt == nil {
		t.Fatal("closed order restored license")
	}
	if _, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "0.0.1", "", "https://shop.test", user, ""); err != ErrAppNotPurchased {
		t.Fatalf("jwt after close: %v", err)
	}
	if _, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "0.0.1", "", "https://shop.test", 0, lic.Token); err != ErrAppLicenseRequired {
		t.Fatalf("token after revoke: %v", err)
	}
	if _, err := svc.BuyerBundle(ctx, order.Code, user, "https://shop.test"); err != ErrAppNotPurchased {
		t.Fatalf("bundle after close: %v", err)
	}
}

func TestAppLicenseExpiredBlocksUpdateAndOAuthView(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	user := uint(21)
	paid := time.Now().Add(-48 * time.Hour)
	order := model.Order{
		Code: "OAPPEXP", MerchantID: prod.MerchantID, ProductID: prod.ID,
		BuyerUserID: user, Status: model.OrderStatusCompleted, PaidAt: &paid, PlacedAt: paid,
		CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: prod.ID, Code: "sku-app-exp", ComboHash: "h-exp", Status: model.SkuStatusActive}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.OrderItem{
		OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: prod.Name, Qty: 1,
		UnitBasePrice: "0", UnitAddonAmount: "0", UnitPriceFinal: "0", LineTotal: "0",
		PluginLicensePermanent: false, PluginValiditySeconds: 3600,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ensureAppLicensesForPaidOrder(db, &order); err != nil {
		t.Fatal(err)
	}
	var lic model.ProductAppLicense
	if err := db.First(&lic).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "0.0.1", "", "https://shop.test", user, ""); err != ErrAppLicenseExpired {
		t.Fatalf("jwt expired: %v", err)
	}
	if _, err := svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64, "0.0.1", "", "https://shop.test", 0, lic.Token); err != ErrAppLicenseExpired {
		t.Fatalf("token expired: %v", err)
	}

	view, err := svc.OAuthAppLicense(ctx, user, prod.Code, "https://shop.test")
	if err != nil {
		t.Fatal(err)
	}
	if !view.Purchased || view.Active || view.Status != AppLicenseStatusExpired || view.Permanent {
		t.Fatalf("%+v", view)
	}
	if view.ExpiresAt == nil || view.OrderCode != order.Code {
		t.Fatalf("%+v", view)
	}
	if view.UpdateEndpoint == "" {
		t.Fatal("missing update endpoint")
	}

	other, err := svc.OAuthAppLicense(ctx, user+1, prod.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	if other.Purchased || other.Status != AppLicenseStatusNone {
		t.Fatalf("must not leak another buyer's license: %+v", other)
	}

	bundle, err := svc.BuyerBundle(ctx, order.Code, user, "https://shop.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Licenses) != 1 || bundle.Licenses[0].Active || bundle.Licenses[0].Status != AppLicenseStatusExpired {
		t.Fatalf("bundle=%+v", bundle.Licenses)
	}
}

func TestOAuthAppLicenseUnpurchasedAndWrongCategory(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	view, err := svc.OAuthAppLicense(ctx, 9, prod.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	if view.Purchased || view.Status != AppLicenseStatusNone {
		t.Fatalf("%+v", view)
	}
	if _, err := svc.OAuthAppLicense(ctx, 9, "no-such-app", ""); err != ErrProductNotFound {
		t.Fatalf("missing product: %v", err)
	}

	other := model.Product{
		MerchantID: prod.MerchantID, Code: "not-an-app", Name: "普通商品",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed, SpecSnapshot: "{}",
	}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OAuthAppLicense(ctx, 9, other.Code, ""); err != ErrProductNotFound {
		t.Fatalf("non-application product must 404: %v", err)
	}
}
