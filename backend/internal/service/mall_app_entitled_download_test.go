package service

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 后台手动发放、没有任何订单的用户：商品页能列出并下载安装包；收回后不能。
func TestEntitledInstallersWithoutOrder(t *testing.T) {
	db := newAppDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.ProductAppEntitlement{}, &model.ProductAppEntitlementGrant{},
		&model.ProductAppManifest{}, &model.ProductAppManifestBlob{}, &model.ProductAppBlob{}); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_entitlement_user_product ON product_app_entitlements (user_id, product_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_grant_ref ON product_app_entitlement_grants (user_id, product_id, ref_type, ref_id)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}

	// 已发布版本带一个安装包；草稿版本的安装包不应出现
	addInstaller := func(version, status string) uint {
		t.Helper()
		list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{Version: version, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		var relID uint
		for _, r := range list.Items {
			if r.Version == version {
				relID = r.ID
			}
		}
		f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "setup-"+version+".zip",
			[]byte{0x50, 0x4b, 0x03, 0x04, 0x09, 0x08, 0x07, byte(len(version))}, 1, appOwnerType, ForMerchant(prod.MerchantID))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
			FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64, Kind: model.AppAssetKindInstaller,
		}, 1); err != nil {
			t.Fatal(err)
		}
		var a model.ProductAppAsset
		if err := db.Where("release_id = ? AND kind = ?", relID, model.AppAssetKindInstaller).First(&a).Error; err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	published := addInstaller("1.0.0", model.AppReleaseStatusPublished)
	draft := addInstaller("1.1.0", model.AppReleaseStatusDraft)

	u := model.User{Username: "granted-only", Email: "granted-only@test.local", PasswordHash: "x", Status: model.UserStatusActive}
	stranger := model.User{Username: "no-grant", Email: "no-grant@test.local", PasswordHash: "x", Status: model.UserStatusActive}
	db.Create(&u)
	db.Create(&stranger)

	// 没有授权：面板不显示，也拿不到链接
	if b, err := svc.EntitledInstallers(ctx, prod.Code, stranger.ID, "https://shop.example"); err != nil || b.Entitled || len(b.Assets) != 0 || b.License != nil {
		t.Fatalf("no grant = %+v %v", b, err)
	}
	if _, err := svc.EntitledInstallerLink(ctx, prod.Code, stranger.ID, published, "https://shop.example"); !errors.Is(err, ErrAppNotPurchased) {
		t.Fatalf("no grant link err = %v", err)
	}
	// 未登录 / 非应用商品：不报错，只是没有授权
	if b, err := svc.EntitledInstallers(ctx, prod.Code, 0, ""); err != nil || b.Entitled {
		t.Fatalf("anonymous = %+v %v", b, err)
	}
	if b, err := svc.EntitledInstallers(ctx, "not-an-app", u.ID, ""); err != nil || b.Entitled {
		t.Fatalf("non-app product = %+v %v", b, err)
	}

	// 后台手动发放 30 天（不创建订单）
	if _, err := svc.ManualAppGrant(ctx, prod.ID, 1, AppManualGrantInput{UserID: u.ID, Days: 30}); err != nil {
		t.Fatal(err)
	}
	var orders int64
	db.Model(&model.Order{}).Where("buyer_user_id = ?", u.ID).Count(&orders)
	if orders != 0 {
		t.Fatalf("manual grant must not create orders, got %d", orders)
	}
	b, err := svc.EntitledInstallers(ctx, prod.Code, u.ID, "https://shop.example")
	if err != nil || !b.Entitled || b.License == nil || !b.License.Active || len(b.Assets) != 1 || b.Assets[0].ID != published {
		t.Fatalf("granted bundle = %+v %v", b, err)
	}
	if !strings.HasPrefix(b.Endpoint, "https://shop.example/api/v1/mall/apps/"+prod.Code+"/updates/") {
		t.Fatalf("endpoint = %q", b.Endpoint)
	}
	if _, err := svc.EntitledInstallerLink(ctx, prod.Code, u.ID, draft, ""); !errors.Is(err, ErrAppAssetNotFound) {
		t.Fatalf("draft installer link err = %v", err)
	}

	// 签发的直链能真正打开文件
	link, err := svc.EntitledInstallerLink(ctx, prod.Code, u.ID, published, "https://shop.example/")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link)
	if err != nil || !strings.HasSuffix(parsed.Path, "/api/v1/mall/apps/"+prod.Code+"/artifacts/"+strconv.Itoa(int(published))) {
		t.Fatalf("link = %q %v", link, err)
	}
	expires, _ := strconv.ParseInt(parsed.Query().Get("expires"), 10, 64)
	_, rc, name, err := svc.OpenUpdaterArtifact(ctx, prod.Code, published, expires, parsed.Query().Get("sig"))
	if err != nil {
		t.Fatalf("open signed artifact: %v", err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if len(data) == 0 || !strings.HasPrefix(name, "setup-1.0.0") {
		t.Fatalf("artifact name=%q size=%d", name, len(data))
	}

	// 收回手动发放后：不再有授权
	grants, err := svc.ListAppGrants(ctx, prod.ID, u.ID)
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants = %+v %v", grants, err)
	}
	if _, err := svc.RevokeManualAppGrant(ctx, prod.ID, grants[0].ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := svc.EntitledInstallers(ctx, prod.Code, u.ID, ""); b.Entitled || len(b.Assets) != 0 {
		t.Fatalf("after revoke = %+v", b)
	}
	if _, err := svc.EntitledInstallerLink(ctx, prod.Code, u.ID, published, ""); err == nil {
		t.Fatal("link after revoke must fail")
	}
}
