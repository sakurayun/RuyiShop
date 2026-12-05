package service

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 买家页那颗下载按钮：后端只签一条短期直链，文件由浏览器自己去取。
// 这里验的是「链接签给谁、能取到什么」——别人的订单签不出来，签出来的链接要真能打开安装包。
func TestBuyerDownloadLink(t *testing.T) {
	db := newAppDB(t)
	prod, svc := seedAppProduct(t, db)
	ctx := context.Background()
	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}

	list, err := svc.CreateRelease(ctx, prod.ID, AppReleaseInput{
		Version: "1.0.0", Status: model.AppReleaseStatusPublished,
	})
	if err != nil {
		t.Fatal(err)
	}
	relID := list.Items[0].ID
	f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "setup.zip",
		[]byte{0x50, 0x4b, 0x03, 0x04, 0x09, 0x08, 0x07, 0x06}, 1, appOwnerType, ForMerchant(prod.MerchantID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddAsset(ctx, prod.ID, relID, AppAssetInput{
		FileID: f.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64,
		Kind: model.AppAssetKindInstaller, Variant: "rtx50",
	}, 1); err != nil {
		t.Fatal(err)
	}
	listed, err := svc.List(ctx, prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	var assetID uint
	for _, a := range listed.Items[0].Assets {
		if a.Kind == model.AppAssetKindInstaller {
			assetID = a.ID
		}
	}
	if assetID == 0 {
		t.Fatal("没找到安装包制品")
	}

	// 一单已付款的订单
	buyer := uint(31)
	now := time.Now()
	order := model.Order{
		Code: "OLINK1", MerchantID: prod.MerchantID, ProductID: prod.ID,
		BuyerUserID: buyer, Status: model.OrderStatusCompleted, PaidAt: &now,
		CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: prod.ID, Code: "sku-link", ComboHash: "hl", Status: model.SkuStatusActive}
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

	link, err := svc.BuyerDownloadLink(ctx, order.Code, buyer, assetID, "https://shop.test/")
	if err != nil {
		t.Fatalf("签发直链: %v", err)
	}
	if !strings.HasPrefix(link, "https://shop.test/api/v1/mall/apps/"+prod.Code+"/artifacts/") {
		t.Fatalf("直链地址不对：%s", link)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	expires, err := strconv.ParseInt(u.Query().Get("expires"), 10, 64)
	if err != nil {
		t.Fatalf("expires: %v", err)
	}
	if expires <= time.Now().Unix() {
		t.Fatalf("链接一签出来就过期了：%d", expires)
	}

	// 链接确实能打开这个安装包（以前 artifacts 只认 updater，安装包会 404）
	file, rc, name, err := svc.OpenUpdaterArtifact(ctx, prod.Code, assetID, expires, u.Query().Get("sig"))
	if err != nil {
		t.Fatalf("按直链取文件: %v", err)
	}
	_ = rc.Close()
	if file == nil || name != "setup.zip" {
		t.Fatalf("取到的文件不对：name=%q", name)
	}

	// 改一个字符的签名要被拒
	if _, rc, _, err := svc.OpenUpdaterArtifact(ctx, prod.Code, assetID, expires, u.Query().Get("sig")+"0"); err != ErrAppArtifactBadSig {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("坏签名应当被拒：%v", err)
	}
	// 过期的链接要被拒
	if _, rc, _, err := svc.OpenUpdaterArtifact(ctx, prod.Code, assetID, time.Now().Add(-time.Minute).Unix(), "x"); err != ErrAppArtifactExpired {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("过期链接应当被拒：%v", err)
	}

	// 别人的订单 / 不存在的制品都签不出来
	if _, err := svc.BuyerDownloadLink(ctx, order.Code, buyer+1, assetID, "https://shop.test"); err == nil {
		t.Fatal("别人的订单不该签出直链")
	}
	if _, err := svc.BuyerDownloadLink(ctx, order.Code, buyer, assetID+999, "https://shop.test"); err != ErrAppAssetNotFound {
		t.Fatalf("不存在的制品：%v", err)
	}
}
