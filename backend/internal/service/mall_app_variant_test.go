package service

import (
	"context"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 同一个版本要同时挂好几份更新包：增量包（不含显卡 SDK）和各代显卡的完整包。
// 客户端按自己的情况点名要哪一种，要不到就当没有更新 —— 不能塞一个缺 engine 的版本给他。
func TestCheckUpdatePicksVariant(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()

	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}
	// 一张能查到授权的票
	user := uint(77)
	now := time.Now()
	order := model.Order{
		Code: "OVAR1", MerchantID: prod.MerchantID, ProductID: prod.ID,
		BuyerUserID: user, Status: model.OrderStatusCompleted, PaidAt: &now,
		CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: prod.ID, Code: "sku-var", ComboHash: "hv", Status: model.SkuStatusActive}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.OrderItem{
		OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: prod.Name, Qty: 1,
		UnitBasePrice: "0", UnitAddonAmount: "0", UnitPriceFinal: "0", LineTotal: "0",
		// 这个用例只关心挑包，授权给个长期的，别让它过期把结果搅乱
		PluginLicensePermanent: true,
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

	list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{
		Version: "2.0.0", Notes: "带三代显卡包", Status: model.AppReleaseStatusPublished,
	})
	if err != nil {
		t.Fatal(err)
	}
	relID := list.Items[0].ID
	f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "pkg.zip",
		[]byte{0x50, 0x4b, 0x03, 0x04, 0x00, 0x01, 0x02, 0x03}, 1, appOwnerType, ForMerchant(prod.MerchantID))
	if err != nil {
		t.Fatal(err)
	}

	add := func(variant, sig string) error {
		_, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
			FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
			Kind: model.AppAssetKindUpdater, Variant: variant, Signature: sig,
		}, 1)
		return err
	}
	// 增量包 + 三代完整包共存
	for _, v := range []struct{ variant, sig string }{
		{"", "sig-slim"}, {"rtx30", "sig-30"}, {"rtx40", "sig-40"}, {"rtx50", "sig-50"},
	} {
		if err := add(v.variant, v.sig); err != nil {
			t.Fatalf("add %q: %v", v.variant, err)
		}
	}
	// 同一变体不能重复挂
	if err := add("rtx50", "sig-50-again"); err == nil {
		t.Fatal("同一变体重复上传应当被拒")
	}

	// 后台那张表读的是 List：四份包都要在，且变体标注正确
	listed, err := svc.List(ctx, prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range listed.Items {
		if it.Version != "2.0.0" {
			continue
		}
		for _, a := range it.Assets {
			got[a.Variant] = a.Signature
		}
	}
	if len(got) != 4 {
		t.Fatalf("List 少了包：%+v", got)
	}
	for variant, sig := range map[string]string{
		"": "sig-slim", "rtx30": "sig-30", "rtx40": "sig-40", "rtx50": "sig-50",
	} {
		if got[variant] != sig {
			t.Fatalf("变体 %q 的签名对不上：%q", variant, got[variant])
		}
	}

	check := func(variant string) (*TauriUpdateResponse, error) {
		return svc.CheckUpdate(ctx, prod.Code, model.AppTargetWindows, model.AppArchX86_64,
			"1.0.0", variant, "https://shop.test", 0, lic.Token)
	}
	for _, c := range []struct{ variant, sig string }{
		{"", "sig-slim"}, {"rtx30", "sig-30"}, {"rtx40", "sig-40"}, {"rtx50", "sig-50"},
	} {
		up, err := check(c.variant)
		if err != nil {
			t.Fatalf("查 %q: %v", c.variant, err)
		}
		if up.Signature != c.sig {
			t.Fatalf("变体 %q 拿到了别人的包：%s", c.variant, up.Signature)
		}
		if up.Version != "2.0.0" {
			t.Fatalf("version=%s", up.Version)
		}
	}

	// 没有 rtx20 那一档 → 按「没有更新」处理，而不是回退给一个不带自己 engine 的包
	if _, err := check("rtx20"); err != ErrAppNoUpdate {
		t.Fatalf("要一个不存在的变体应当没有更新：%v", err)
	}
	// 变体名非法同样按没有更新处理，不让它进 SQL
	if _, err := check("RTX50; drop table"); err != ErrAppNoUpdate {
		t.Fatalf("非法变体名应当被挡下：%v", err)
	}
}
