package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 模拟只能签名交付的私有存储：签发链接不能先读取整个安装包。
type webInstallerSigner struct {
	*recordingSigner
	fail bool
}

func (s *webInstallerSigner) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("签名前不允许读取安装包")
}
func (s *webInstallerSigner) SignGet(ctx context.Context, key string, o storage.SignOptions) (storage.SignedURL, error) {
	if s.fail {
		return storage.SignedURL{}, errors.New("模拟签名失败")
	}
	return s.recordingSigner.SignGet(ctx, key, o)
}

func TestWebInstallerPrivateStorage(t *testing.T) {
	db := newAppDB(t)
	p, svc := seedAppProduct(t, db)
	ctx := context.Background()
	db.Model(&p).Update("status", model.ProductStatusListed)
	f, err := svc.files.StoreOwnedBytes(ctx, appFileScene, "安装包.zip", []byte("PK\x03\x04private-package"), 1, appOwnerType, ForMerchant(p.MerchantID))
	if err != nil {
		t.Fatal(err)
	}
	rel := model.ProductAppRelease{ProductID: p.ID, Version: "1.0.0", Status: model.AppReleaseStatusPublished, Channel: model.AppChannelStable}
	if err := db.Create(&rel).Error; err != nil {
		t.Fatal(err)
	}
	a := model.ProductAppAsset{ProductID: p.ID, ReleaseID: rel.ID, FileID: f.ID, Kind: model.AppAssetKindInstaller, Target: model.AppTargetWindows, Arch: model.AppArchX86_64, OriginalFilename: f.Filename}
	if err := db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	o := model.Order{Code: "web-download", ProductID: p.ID, MerchantID: p.MerchantID, BuyerUserID: 31, Status: model.OrderStatusCompleted, PaidAt: &now, CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0"}
	if err := db.Create(&o).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: p.ID, Code: "web-sku", ComboHash: "web", Status: model.SkuStatusActive}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.OrderItem{OrderID: o.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: p.Name, Qty: 1, UnitBasePrice: "0", UnitAddonAmount: "0", UnitPriceFinal: "0", LineTotal: "0"}).Error; err != nil {
		t.Fatal(err)
	}
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	signer := &webInstallerSigner{recordingSigner: &recordingSigner{LocalStorage: local}}
	mux := storage.NewMux(local, s3Registry{})
	mux.SetBackend(storage.BackendS3, signer)
	svc.files.AttachStorage(mux, nil)
	for i := 0; i < 2; i++ {
		link, err := svc.BuyerDownloadLink(ctx, o.Code, 31, a.ID, "https://shop.test", AppDownloadMeta{IP: "127.0.0.1", UserAgent: "浏览器测试"})
		if err != nil || !strings.HasPrefix(link, "https://cdn.example.test/") {
			t.Fatalf("应直接返回存储签名链接: %q %v", link, err)
		}
	}
	if len(signer.got) != 2 || !signer.got[0].ForceS3 || signer.got[0].Disposition != "attachment" {
		t.Fatalf("必须每次用S3签名: %+v", signer.got)
	}
	var count int64
	if err := db.Table("product_app_download_logs").Where("user_id = ? AND asset_id = ? AND status = ?", 31, a.ID, "issued").Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("逐次记录: %d %v", count, err)
	}
	signer.fail = true
	if link, err := svc.BuyerDownloadLink(ctx, o.Code, 31, a.ID, "https://shop.test"); err == nil || link != "" {
		t.Fatalf("签名失败不能返回链接: %q %v", link, err)
	}
	if err := db.Table("product_app_download_logs").Where("status = ?", "failed").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("失败记录: %d %v", count, err)
	}
	var row model.ProductAppDownloadLog
	if err := db.Where("status = ?", "issued").First(&row).Error; err != nil || row.IP != "127.0.0.1" || row.UserAgent != "浏览器测试" || row.Version != "1.0.0" || row.Entry != "order" || row.OrderCode != o.Code {
		t.Fatalf("记录元数据: %+v %v", row, err)
	}
	// 实际 S3 SDK 签名链路：匿名下载返回404，签名链接可读取相同字节。
	fake := gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Get("X-Amz-Signature") == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	defer server.Close()
	s3, err := storage.NewS3(ctx, storage.S3Config{Region: "us-east-1", Bucket: "test", Endpoint: server.URL, PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const content = "PK\x03\x04private-package"
	if err = s3.Put(ctx, f.StorageKey, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	mux.SetBackend(storage.BackendS3, s3)
	link, err := svc.BuyerDownloadLink(ctx, o.Code, 31, a.ID, "https://shop.test")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Query().Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" || parsed.Query().Get("X-Amz-Signature") == "" || !strings.Contains(parsed.Query().Get("response-content-disposition"), "attachment") {
		t.Fatalf("S3签名不完整: %v", err)
	}
	resp, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK || string(data) != content {
		t.Fatalf("签名下载失败: status=%d err=%v", resp.StatusCode, readErr)
	}
	parsed.RawQuery = ""
	resp, err = http.Get(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("匿名访问应复现404: %d", resp.StatusCode)
	}
	// 写入记录失败时，不能返回一个无法追溯的下载链接。
	if err = db.Exec(`CREATE FUNCTION reject_download_log() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test log failure'; END $$`).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec(`DROP FUNCTION reject_download_log() CASCADE`)
	if err = db.Exec(`CREATE TRIGGER reject_download_log BEFORE UPDATE ON product_app_download_logs FOR EACH ROW EXECUTE FUNCTION reject_download_log()`).Error; err != nil {
		t.Fatal(err)
	}
	if link, err = svc.BuyerDownloadLink(ctx, o.Code, 31, a.ID, "https://shop.test"); err == nil || link != "" {
		t.Fatal("日志保存失败仍然返回链接")
	}
}
