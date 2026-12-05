package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"gorm.io/gorm"
)

// 补丁发布走真实 SQL（FOR SHARE、部分唯一索引），需要 POSTGRES_TEST_DSN（newAppDB 会重建相关表）。

type appPatchFixture struct {
	db    *gorm.DB
	app   *AppService
	svc   *AppPatchService
	store storage.Storage
	prod  model.Product
	token string // 买家的许可证
}

func newAppPatchFixture(t *testing.T) *appPatchFixture {
	t.Helper()
	db := newAppDB(t)
	extra := []any{&model.ProductAppBlob{}, &model.ProductAppBlobUpload{}, &model.ProductAppBlobChunk{},
		&model.ProductAppManifest{}, &model.ProductAppManifestBlob{},
		&model.ProductAppEntitlement{}, &model.ProductAppEntitlementGrant{}}
	if err := db.Migrator().DropTable(extra...); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(extra...); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_blob_upload_active ON product_app_blob_uploads (blob_id) WHERE state IN ('uploading', 'assembling')`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_entitlement_user_product ON product_app_entitlements (user_id, product_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_grant_ref ON product_app_entitlement_grants (user_id, product_id, ref_type, ref_id)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	prod, app := seedAppProduct(t, db)
	if err := db.Model(&prod).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}
	prod.Status = model.ProductStatusListed
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAppPatch(db, store, NewSettingService(db), app)
	token := mkPaidOrder(t, db, prod, 7001, 30*24*time.Hour)
	return &appPatchFixture{db: db, app: app, svc: svc, store: store, prod: prod, token: token}
}

// upload 分块上传一个文件并等它就绪，返回 sha256。
func (f *appPatchFixture) upload(t *testing.T, data []byte) string {
	t.Helper()
	ctx := context.Background()
	sha := ContentHash(data)
	v, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: sha, Size: int64(len(data))})
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if v.State == "ready" {
		return sha
	}
	for i := 0; i < v.ChunkCount; i++ {
		from := int64(i) * v.ChunkSize
		to := min(from+v.ChunkSize, int64(len(data)))
		part := data[from:to]
		if err := f.svc.PutBlobChunk(ctx, f.prod.ID, v.UploadID, i, ContentHash(part), bytes.NewReader(part)); err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
	}
	if _, err := f.svc.CompleteBlobUpload(ctx, f.prod.ID, v.UploadID); err != nil {
		t.Fatalf("complete: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		u, err := f.svc.GetBlobUpload(ctx, f.prod.ID, v.UploadID)
		if err != nil {
			t.Fatal(err)
		}
		if u.State == "ready" {
			return sha
		}
		if u.State == appBlobUploadFailed {
			t.Fatalf("upload failed: %s", u.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("upload did not finish")
	return ""
}

func fakeSig() string {
	b := make([]byte, 384)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

func patchManifest(product, version, aot string, files, hot map[string][]byte) string {
	m := AppPatchManifest{Format: 1, Product: product, Version: version, Target: "windows", Arch: "x86_64",
		Exe: "App.exe", AotID: aot, Files: []AppPatchFile{}, Hot: []AppPatchFile{}}
	for p, d := range files {
		m.Files = append(m.Files, AppPatchFile{Path: p, SHA256: ContentHash(d), Size: int64(len(d))})
	}
	for p, d := range hot {
		m.Hot = append(m.Hot, AppPatchFile{Path: p, SHA256: ContentHash(d), Size: int64(len(d))})
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

func (f *appPatchFixture) release(t *testing.T, version, channel string) uint {
	t.Helper()
	view, err := f.app.CreateRelease(context.Background(), f.prod.ID, AppReleaseInput{Version: version, Channel: channel})
	if err != nil {
		t.Fatalf("create release %s: %v", version, err)
	}
	for _, r := range view.Items {
		if r.Version == version {
			return r.ID
		}
	}
	t.Fatalf("release %s not listed", version)
	return 0
}

func (f *appPatchFixture) publish(t *testing.T, rid uint) {
	t.Helper()
	st := model.AppReleaseStatusPublished
	if _, err := f.app.UpdateRelease(context.Background(), f.prod.ID, rid, AppReleasePatch{Status: &st}); err != nil {
		t.Fatalf("publish: %v", err)
	}
}

func TestAppPatchPublishCheckAndDownload(t *testing.T) {
	f := newAppPatchFixture(t)
	ctx := context.Background()
	aot1 := strings.Repeat("a", 64)
	exe := []byte("MZ app exe v1")
	big := bytes.Repeat([]byte("0123456789abcdef"), (appBlobChunkSize/16)+100) // 2 块
	hot1 := []byte("hot dll v1")
	hot2 := []byte("hot dll v2")
	empty := []byte{}

	// 还没有的文件都报缺；上传后不再缺（空文件也能上传）
	all := []string{ContentHash(exe), ContentHash(big), ContentHash(hot1), ContentHash(empty)}
	missing, err := f.svc.MissingBlobs(ctx, f.prod.ID, all)
	if err != nil || len(missing) != 4 {
		t.Fatalf("missing = %v %v", missing, err)
	}
	for _, d := range [][]byte{exe, big, hot1, empty} {
		f.upload(t, d)
	}
	if missing, _ = f.svc.MissingBlobs(ctx, f.prod.ID, all); len(missing) != 0 {
		t.Fatalf("still missing %v", missing)
	}
	// 再声明同一个文件：直接 ready
	if v, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: ContentHash(big), Size: int64(len(big))}); err != nil || v.State != "ready" {
		t.Fatalf("redeclare = %+v %v", v, err)
	}

	files1 := map[string][]byte{"App.exe": exe, "App_Data/data.bin": big, "App_Data/StreamingAssets/hot/App.Runtime.dll.bytes": hot1, "App_Data/empty": empty}
	hotFiles1 := map[string][]byte{"App.Runtime.dll.bytes": hot1}
	r1 := f.release(t, "1.0.0", "")
	put := func(rid uint, raw string) error {
		_, err := f.svc.PutManifest(ctx, f.prod.ID, rid, "windows", "x86_64", AppManifestInput{Manifest: raw, Signature: fakeSig()})
		return err
	}
	// 校验：版本不符 / 商品不符 / 越界路径 / 未知字段 / 没有启动程序 / 文件未上传 / 签名无效
	bad := map[string]string{
		"version": patchManifest(f.prod.Code, "1.0.1", aot1, files1, hotFiles1),
		"product": patchManifest("other", "1.0.0", aot1, files1, hotFiles1),
		"path":    patchManifest(f.prod.Code, "1.0.0", aot1, map[string][]byte{"App.exe": exe, "../evil.dll": hot1}, nil),
		"field":   strings.Replace(patchManifest(f.prod.Code, "1.0.0", aot1, files1, hotFiles1), `"format":1`, `"format":1,"x":1`, 1),
		"exe":     patchManifest(f.prod.Code, "1.0.0", aot1, map[string][]byte{"Game.exe": exe}, nil),
		"blob":    patchManifest(f.prod.Code, "1.0.0", aot1, map[string][]byte{"App.exe": exe, "new.dll": []byte("never uploaded")}, nil),
	}
	for name, raw := range bad {
		if err := put(r1, raw); !errors.Is(err, ErrAppPatchInput) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	good1 := patchManifest(f.prod.Code, "1.0.0", aot1, files1, hotFiles1)
	if _, err := f.svc.PutManifest(ctx, f.prod.ID, r1, "windows", "x86_64", AppManifestInput{Manifest: good1, Signature: "short"}); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("bad signature err = %v", err)
	}
	if err := put(r1, good1); err != nil {
		t.Fatal(err)
	}
	if err := put(r1, good1); err != nil { // 草稿可以替换
		t.Fatalf("replace: %v", err)
	}

	// 草稿不对客户端可见
	if _, err := f.svc.CheckPatch(ctx, f.prod.Code, "windows", "x86_64", "stable", "0.9.0", "https://shop.example", 0, f.token); !errors.Is(err, ErrAppNoUpdate) {
		t.Fatalf("draft visible: %v", err)
	}
	f.publish(t, r1)
	if err := put(r1, good1); !errors.Is(err, ErrAppManifestLock) {
		t.Fatalf("published manifest must be locked: %v", err)
	}

	// 1.1.0 测试版：只改了热更 dll（aot 不变）
	f.upload(t, hot2)
	files2 := map[string][]byte{"App.exe": exe, "App_Data/data.bin": big, "App_Data/StreamingAssets/hot/App.Runtime.dll.bytes": hot2, "App_Data/empty": empty}
	r2 := f.release(t, "1.1.0", model.AppChannelBeta)
	if err := put(r2, patchManifest(f.prod.Code, "1.1.0", aot1, files2, map[string][]byte{"App.Runtime.dll.bytes": hot2})); err != nil {
		t.Fatal(err)
	}
	f.publish(t, r2)

	list, err := f.app.List(ctx, f.prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Items {
		if len(r.Manifests) != 1 {
			t.Fatalf("release %s manifests = %+v", r.Version, r.Manifests)
		}
		m := r.Manifests[0]
		if (r.Version == "1.1.0") != m.HotOnly || m.FileCount != 4 || m.HotCount != 1 {
			t.Fatalf("release %s manifest = %+v", r.Version, m)
		}
		if r.Version == "1.1.0" && (r.Channel != model.AppChannelBeta || r.IsLatest) {
			t.Fatalf("beta release = %+v (beta must not become the web latest)", r)
		}
	}

	check := func(channel, current string) (*AppPatchView, error) {
		return f.svc.CheckPatch(ctx, f.prod.Code, "windows", "x86_64", channel, current, "https://shop.example", 0, f.token)
	}
	// 正式版用户只看到 1.0.0；测试版用户看到 1.1.0；已是最新 → 没有更新
	if v, err := check("stable", "0.9.0"); err != nil || v.Version != "1.0.0" {
		t.Fatalf("stable = %+v %v", v, err)
	}
	if _, err := check("stable", "1.0.0"); !errors.Is(err, ErrAppNoUpdate) {
		t.Fatalf("stable up to date err = %v", err)
	}
	v, err := check("beta", "1.0.0")
	if err != nil || v.Version != "1.1.0" || v.Channel != model.AppChannelBeta || v.Signature == "" {
		t.Fatalf("beta = %+v %v", v, err)
	}
	var got AppPatchManifest
	if err := json.Unmarshal([]byte(v.Manifest), &got); err != nil || got.Version != "1.1.0" || len(got.Hot) != 1 {
		t.Fatalf("manifest round trip = %+v %v", got, err)
	}
	if _, err := check("nightly", "1.0.0"); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("bad channel err = %v", err)
	}
	// 其他平台没有清单
	if _, err := f.svc.CheckPatch(ctx, f.prod.Code, "darwin", "aarch64", "beta", "0.1.0", "https://shop.example", 0, f.token); !errors.Is(err, ErrAppNoUpdate) {
		t.Fatalf("other platform err = %v", err)
	}
	// 没买 / 许可证不对：拒绝
	if _, err := f.svc.CheckPatch(ctx, f.prod.Code, "windows", "x86_64", "stable", "0.1.0", "", 999999, ""); !errors.Is(err, ErrAppNotPurchased) {
		t.Fatalf("not purchased err = %v", err)
	}
	if _, err := f.svc.CheckPatch(ctx, f.prod.Code, "windows", "x86_64", "stable", "0.1.0", "", 0, "psapp_nope"); !errors.Is(err, ErrAppLicenseRequired) {
		t.Fatalf("bad token err = %v", err)
	}

	// 直链：能下载（大文件也完整）；过期 / 篡改 / 不存在的文件拒绝
	link := strings.Replace(v.BlobURL, "{sha256}", ContentHash(big), 1)
	u, err := url.Parse(link)
	if err != nil || !strings.HasPrefix(link, "https://shop.example/api/v1/mall/apps/"+f.prod.Code+"/blobs/") {
		t.Fatalf("blob url = %s", link)
	}
	expires, _ := strconv.ParseInt(u.Query().Get("expires"), 10, 64)
	sig := u.Query().Get("sig")
	r, b, err := f.svc.OpenBlob(ctx, f.prod.Code, ContentHash(big), expires, sig)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(data, big) || b.Size != int64(len(big)) {
		t.Fatal("downloaded blob differs")
	}
	if _, ok := r.(io.ReadSeeker); !ok {
		t.Fatal("local storage should allow Range downloads")
	}
	if _, _, err := f.svc.OpenBlob(ctx, f.prod.Code, ContentHash(big), expires, strings.Repeat("0", 64)); !errors.Is(err, ErrAppArtifactBadSig) {
		t.Fatalf("tampered sig err = %v", err)
	}
	if _, _, err := f.svc.OpenBlob(ctx, f.prod.Code, ContentHash(big), time.Now().Add(-time.Minute).Unix(), sig); !errors.Is(err, ErrAppArtifactExpired) {
		t.Fatalf("expired err = %v", err)
	}
	if _, _, err := f.svc.OpenBlob(ctx, f.prod.Code, ContentHash([]byte("nope")), expires, sig); !errors.Is(err, ErrAppAssetNotFound) {
		t.Fatalf("unknown blob err = %v", err)
	}

	// 商品下架后，已授权用户仍能检查补丁更新（直链同样有效）
	if err := f.db.Model(&model.Product{}).Where("id = ?", f.prod.ID).Update("status", model.ProductStatusDraft).Error; err != nil {
		t.Fatal(err)
	}
	if v, err := check("beta", "1.0.0"); err != nil || v.Version != "1.1.0" {
		t.Fatalf("unlisted product = %+v %v", v, err)
	}
	if r, _, err := f.svc.OpenBlob(ctx, f.prod.Code, ContentHash(big), expires, sig); err != nil {
		t.Fatalf("unlisted blob: %v", err)
	} else {
		r.Close()
	}
	if err := f.db.Model(&model.Product{}).Where("id = ?", f.prod.ID).Update("status", model.ProductStatusListed).Error; err != nil {
		t.Fatal(err)
	}

	// 测试版转正式版：正式版用户也收到
	ch := model.AppChannelStable
	if _, err := f.app.UpdateRelease(ctx, f.prod.ID, r2, AppReleasePatch{Channel: &ch}); err != nil {
		t.Fatal(err)
	}
	if v, err := check("stable", "1.0.0"); err != nil || v.Version != "1.1.0" {
		t.Fatalf("promoted = %+v %v", v, err)
	}
}

func TestAppPatchChunkResumeAndSweep(t *testing.T) {
	f := newAppPatchFixture(t)
	f.svc.blobGrace = -time.Hour // 测试里无引用的文件立即可回收
	ctx := context.Background()
	data := bytes.Repeat([]byte("xy"), appBlobChunkSize) // 2 块
	sha := ContentHash(data)
	v, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: sha, Size: int64(len(data))})
	if err != nil || v.ChunkCount != 2 {
		t.Fatalf("init = %+v %v", v, err)
	}
	chunk := func(i int) []byte { return data[i*appBlobChunkSize : (i+1)*appBlobChunkSize] }
	// 校验值不符的分块被丢弃；合法分块可重复上传
	if err := f.svc.PutBlobChunk(ctx, f.prod.ID, v.UploadID, 1, ContentHash([]byte("x")), bytes.NewReader(chunk(1))); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("bad chunk err = %v", err)
	}
	for _, i := range []int{1, 1} {
		if err := f.svc.PutBlobChunk(ctx, f.prod.ID, v.UploadID, i, ContentHash(chunk(i)), bytes.NewReader(chunk(i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.CompleteBlobUpload(ctx, f.prod.ID, v.UploadID); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("complete with missing chunk err = %v", err)
	}
	// 断线后重新声明：拿回同一会话与已收到的分块
	again, err := f.svc.InitBlobUpload(ctx, f.prod.ID, 1, AppBlobUploadInput{SHA256: sha, Size: int64(len(data))})
	if err != nil || again.UploadID != v.UploadID || len(again.Received) != 1 || again.Received[0] != 1 {
		t.Fatalf("resume = %+v %v", again, err)
	}
	// 别的商品看不到这个会话
	if _, err := f.svc.GetBlobUpload(ctx, f.prod.ID+1000, v.UploadID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cross-product err = %v", err)
	}
	f.upload(t, data) // 补齐第 0 块并合并
	if _, err := f.store.Stat(ctx, appBlobKey(f.prod.ID, sha)); err != nil {
		t.Fatalf("blob file missing: %v", err)
	}

	// 被清单引用的文件不回收；删掉版本后回收（行与文件）
	exe := []byte("exe")
	f.upload(t, exe)
	rid := f.release(t, "2.0.0", "")
	raw := patchManifest(f.prod.Code, "2.0.0", "", map[string][]byte{"App.exe": exe, "big.bin": data}, nil)
	if _, err := f.svc.PutManifest(ctx, f.prod.ID, rid, "windows", "x86_64", AppManifestInput{Manifest: raw, Signature: fakeSig()}); err != nil {
		t.Fatal(err)
	}
	orphan := []byte("orphan")
	f.upload(t, orphan)
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	var n int64
	f.db.Model(&model.ProductAppBlob{}).Where("product_id = ?", f.prod.ID).Count(&n)
	if n != 2 {
		t.Fatalf("blobs after sweep = %d, want 2 (orphan removed)", n)
	}
	if _, err := f.store.Stat(ctx, appBlobKey(f.prod.ID, ContentHash(orphan))); err == nil {
		t.Fatal("orphan file should be deleted")
	}
	if _, err := f.app.DeleteRelease(ctx, f.prod.ID, rid); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	f.db.Model(&model.ProductAppBlob{}).Where("product_id = ?", f.prod.ID).Count(&n)
	if n != 0 {
		t.Fatalf("blobs after deleting the release = %d", n)
	}
	f.db.Model(&model.ProductAppManifestBlob{}).Count(&n)
	if n != 0 {
		t.Fatalf("manifest links left = %d", n)
	}
}

func TestValidAppPatchPath(t *testing.T) {
	ok := []string{"App.exe", "App_Data/Managed/a.dll", "App_Data/StreamingAssets/hot/App.Runtime.dll.bytes", "a b/c.txt"}
	bad := []string{"", "/abs", "a/../b", "../x", "./x", "a//b", `a\b`, "C:/x", "a/b.", "a /b", "a\x01b"}
	for _, p := range ok {
		if !validAppPatchPath(p) {
			t.Errorf("%q should be valid", p)
		}
	}
	for _, p := range bad {
		if validAppPatchPath(p) {
			t.Errorf("%q should be invalid", p)
		}
	}
}

// 大安装包走分块上传，再登记为版本的安装包：与网页上传的安装包一样出现在版本里（订单页可下载）。
func TestAppPatchInstallerFromBlob(t *testing.T) {
	f := newAppPatchFixture(t)
	ctx := context.Background()
	setup := append([]byte("MZ"), bytes.Repeat([]byte{0x90, 0x01, 0x7f}, 50000)...)
	sha := f.upload(t, setup)
	rid := f.release(t, "3.0.0", "")
	in := AppAssetFromBlobInput{SHA256: sha, Filename: "App-Setup-3.0.0.exe",
		AppAssetInput: AppAssetInput{Target: "windows", Arch: "x86_64", Kind: model.AppAssetKindInstaller}}
	view, err := f.svc.AddAssetFromBlob(ctx, f.prod.ID, rid, 1, in)
	if err != nil {
		t.Fatal(err)
	}
	var found *AppAssetView
	for _, r := range view.Items {
		for i := range r.Assets {
			if r.ID == rid && r.Assets[i].Kind == model.AppAssetKindInstaller {
				found = &r.Assets[i]
			}
		}
	}
	if found == nil || found.SHA256 != sha || found.Size != int64(len(setup)) || found.OriginalFilename != "App-Setup-3.0.0.exe" {
		t.Fatalf("installer asset = %+v", found)
	}
	// 文件库里有独立的一份：之后 blob 被回收也不影响下载
	_, _, rc, err := f.app.files.Open(ctx, found.FileID)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, setup) {
		t.Fatal("stored installer differs")
	}
	// 没上传的文件、带路径的文件名：拒绝
	bad := in
	bad.SHA256 = ContentHash([]byte("nope"))
	if _, err := f.svc.AddAssetFromBlob(ctx, f.prod.ID, rid, 1, bad); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("missing blob err = %v", err)
	}
	bad = in
	bad.Filename = "../x.exe"
	if _, err := f.svc.AddAssetFromBlob(ctx, f.prod.ID, rid, 1, bad); !errors.Is(err, ErrAppPatchInput) {
		t.Fatalf("path filename err = %v", err)
	}
}
