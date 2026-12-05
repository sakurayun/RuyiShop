package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// appPatchOnS3 把补丁服务接到「默认存 S3」的存储路由上（模拟 S3），返回路由。
func appPatchOnS3(t *testing.T, f *appPatchFixture, cdn bool) *storage.Mux {
	t.Helper()
	ctx := context.Background()
	if err := f.db.AutoMigrate(&model.StorageObject{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
	t.Cleanup(srv.Close)
	local, _ := storage.NewLocal(t.TempDir())
	mux := storage.NewMux(local, NewStorageRegistry(f.db))
	settings := NewStorageSettings(NewSettingService(f.db), mux, config.Storage{})
	settings.SetSecretKey(bytes.Repeat([]byte{7}, 32))
	policy := NewStoragePolicy(f.db, settings, mux)
	mux.SetResolver(policy.Resolver())
	st := StorageSettings{
		S3: StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "apps", Endpoint: srv.URL, PathStyle: true,
			AccessKeyID: "AK", SecretAccessKey: "SK", Prefix: "ps"},
		Defaults: StorageDefaults{Backend: "s3"},
	}
	if cdn {
		key, _ := rsa.GenerateKey(rand.Reader, 2048)
		st.CloudFront = StorageCloudFrontSettings{Enabled: true, Domain: "cdn.example.com", KeyPairID: "K1",
			PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}
	}
	if _, err := settings.Save(ctx, st, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Where("key = ?", model.SettingKeyStorage).Delete(&model.SystemSetting{}) })
	f.svc.store = mux
	f.svc.AttachStorage(mux, policy)
	f.store = mux
	return mux
}

func (f *appPatchFixture) waitReady(t *testing.T, id string) *AppBlobUploadView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		v, err := f.svc.GetBlobUpload(context.Background(), f.prod.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		if v.State == "ready" || v.State == appBlobUploadFailed {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("upload did not finish")
	return nil
}

// 补丁文件存 S3：发布端拿签名地址直传分块，连不上 S3 的分块由服务端代传；缺块时不能完成、可以续传；
// 完成后对象在 S3 的 app-blobs/<商品>/<sha256>、已登记，下载与登记为安装包照常。旧版发布工具（只用分块 PUT）也能传。
func TestAppPatchBlobUploadOnS3(t *testing.T) {
	f := newAppPatchFixture(t)
	mux := appPatchOnS3(t, f, false)
	ctx := context.Background()

	data := make([]byte, appBlobChunkSize+4096)
	rand.Read(data)
	sha := ContentHash(data)
	v, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: sha, Size: int64(len(data))})
	if err != nil || v.Transport != "s3" || v.ChunkCount != 2 {
		t.Fatalf("init = %+v %v", v, err)
	}
	c0, c1 := data[:appBlobChunkSize], data[appBlobChunkSize:]
	urls, err := f.svc.SignBlobChunks(ctx, f.prod.ID, v.UploadID, []AppBlobChunkSign{{Idx: 0, SHA256: ContentHash(c0)}})
	if err != nil || len(urls) != 1 || urls[0].ExpiresIn <= 0 {
		t.Fatalf("sign = %+v %v", urls, err)
	}
	putPresigned(t, urls[0].URL, urls[0].Headers, c0)
	if _, err := f.svc.SignBlobChunks(ctx, f.prod.ID, v.UploadID, []AppBlobChunkSign{{Idx: 2, SHA256: ContentHash(c1)}}); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("越界分块应被拒: %v", err)
	}
	if _, err := f.svc.CompleteBlobUpload(ctx, f.prod.ID, v.UploadID); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("缺块时完成应被拒: %v", err)
	}
	got, err := f.svc.GetBlobUpload(ctx, f.prod.ID, v.UploadID)
	if err != nil || got.State != appBlobUploadUploading || len(got.Received) != 1 || got.Received[0] != 0 {
		t.Fatalf("resume = %+v %v", got, err)
	}
	// 同一文件再次声明：续用同一个会话。
	again, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: sha, Size: int64(len(data))})
	if err != nil || again.UploadID != v.UploadID || again.Transport != "s3" {
		t.Fatalf("re-init = %+v %v", again, err)
	}
	if err := f.svc.PutBlobChunk(ctx, f.prod.ID, v.UploadID, 1, ContentHash(c0), bytes.NewReader(c1)); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("代传分块校验不符应被拒: %v", err)
	}
	if err := f.svc.PutBlobChunk(ctx, f.prod.ID, v.UploadID, 1, ContentHash(c1), bytes.NewReader(c1)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CompleteBlobUpload(ctx, f.prod.ID, v.UploadID); err != nil {
		t.Fatal(err)
	}
	if done := f.waitReady(t, v.UploadID); done.State != "ready" {
		t.Fatalf("upload = %+v", done)
	}
	key := appBlobKey(f.prod.ID, sha)
	if name, _, _, _ := mux.Locate(ctx, key); name != storage.BackendS3 {
		t.Fatalf("补丁文件应在 S3，实际 %s", name)
	}
	if _, err := mux.S3().Stat(ctx, "tmp/app-up/"+v.UploadID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("暂存对象应已删除")
	}
	rc, err := mux.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(stored, data) {
		t.Fatal("合并后的内容不一致")
	}

	// 旧版发布工具：只用分块 PUT（全部由服务端代传到 S3）。
	small := append([]byte("MZ"), bytes.Repeat([]byte{0x90, 0x01, 0x7f}, 1000)...)
	smallSHA := f.upload(t, small)
	if name, _, _, _ := mux.Locate(ctx, appBlobKey(f.prod.ID, smallSHA)); name != storage.BackendS3 {
		t.Fatalf("旧版发布工具上传的文件也应在 S3，实际 %s", name)
	}

	// 登记为安装包：从 S3 复制到文件库。
	rid := f.release(t, "4.0.0", "")
	if _, err := f.svc.AddAssetFromBlob(ctx, f.prod.ID, rid, 1, AppAssetFromBlobInput{SHA256: smallSHA, Filename: "Setup.exe",
		AppAssetInput: AppAssetInput{Target: "windows", Arch: "x86_64", Kind: model.AppAssetKindInstaller}}); err != nil {
		t.Fatal(err)
	}

	// 过期会话的清理：放弃 S3 分片上传。
	other := bytes.Repeat([]byte{1}, 100)
	ov, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: ContentHash(other), Size: int64(len(other))})
	if err != nil || ov.Transport != "s3" {
		t.Fatalf("init other = %+v %v", ov, err)
	}
	f.db.Model(&model.ProductAppBlobUpload{}).Where("id = ?", ov.UploadID).Update("expires_at", time.Now().Add(-time.Minute))
	if err := f.svc.sweepBlobUploads(ctx); err != nil {
		t.Fatal(err)
	}
	var row model.ProductAppBlobUpload
	if err := f.db.Where("id = ?", ov.UploadID).First(&row).Error; err == nil {
		t.Fatal("过期会话应已清理")
	}
}

// 清单引用的文件全部在 S3 且下发方式是 CDN 签名：检查更新返回 CloudFront 通配签名的地址模板；有文件不在 S3 时退回商城转发。
func TestAppPatchCDNBlobTemplate(t *testing.T) {
	f := newAppPatchFixture(t)
	appPatchOnS3(t, f, true)
	ctx := context.Background()
	exe := append([]byte("MZ"), bytes.Repeat([]byte{0x4d, 0x5a}, 500)...)
	sha := f.upload(t, exe)
	rid := f.release(t, "1.0.0", "")
	raw := patchManifest(f.prod.Code, "1.0.0", strings.Repeat("a", 64), map[string][]byte{"App.exe": exe}, nil)
	if _, err := f.svc.PutManifest(ctx, f.prod.ID, rid, "windows", "x86_64", AppManifestInput{Manifest: raw, Signature: fakeSig()}); err != nil {
		t.Fatal(err)
	}
	f.publish(t, rid)
	check := func() *AppPatchView {
		v, err := f.svc.CheckPatch(ctx, f.prod.Code, "windows", "x86_64", "stable", "0.1.0", "https://shop.example", 0, f.token)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := check()
	prefix := fmt.Sprintf("https://cdn.example.com/ps/app-blobs/%d/{sha256}?", f.prod.ID)
	if !strings.HasPrefix(v.BlobURL, prefix) || !strings.Contains(v.BlobURL, "Key-Pair-Id=K1") || !strings.Contains(v.BlobURL, "Policy=") {
		t.Fatalf("blob url = %s", v.BlobURL)
	}
	if strings.Contains(strings.Replace(v.BlobURL, "{sha256}", sha, 1), "{") {
		t.Fatal("模板里只能有一个 {sha256}")
	}
	// 有文件还没迁到 S3：退回商城转发的地址。
	f.db.Where("key = ?", appBlobKey(f.prod.ID, sha)).Delete(&model.StorageObject{})
	if v := check(); !strings.HasPrefix(v.BlobURL, "https://shop.example/api/v1/mall/apps/") {
		t.Fatalf("fallback blob url = %s", v.BlobURL)
	}
}
