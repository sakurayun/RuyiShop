package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// newSchemaDB 每个测试一个临时 schema（需要 POSTGRES_TEST_DSN）。
func newSchemaDB(t *testing.T, name string, models ...any) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("%s_%d", name, time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if a, err := admin.DB(); err == nil {
			a.Close()
		}
	})
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

type storageFixture struct {
	db       *gorm.DB
	local    *storage.LocalStorage
	mux      *storage.Mux
	settings *StorageSettingsService
	policy   *StoragePolicyService
	scenes   *FileSceneService
	s3URL    string
	pemKey   string
}

func newStorageFixture(t *testing.T, file config.Storage) *storageFixture {
	t.Helper()
	db := newSchemaDB(t, "storage_test", &model.SystemSetting{}, &model.FileScene{}, &model.File{}, &model.StorageObject{},
		&model.StorageUpload{}, &model.StorageMigrationJob{}, &model.StorageMigrationFailure{})
	srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
	t.Cleanup(srv.Close)
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mux := storage.NewMux(local, NewStorageRegistry(db))
	settings := NewStorageSettings(NewSettingService(db), mux, file)
	settings.SetSecretKey(bytes.Repeat([]byte{9}, 32))
	policy := NewStoragePolicy(db, settings, mux)
	mux.SetResolver(policy.Resolver())
	scenes := NewFileScene(db)
	scenes.OnChange(policy.Invalidate)
	for _, sc := range []model.FileScene{
		{Code: "image", Name: "图片", MaxBytes: 5 << 20, Visibility: model.SceneVisibilityAuthenticated},
		{Code: "avatar", Name: "头像", MaxBytes: 2 << 20, Visibility: model.SceneVisibilityPublic},
		{Code: "sys-app-blob", Name: "应用补丁文件", MaxBytes: 8 << 30, Visibility: model.SceneVisibilityRole, IsSystem: true, Subsystem: "app-blob"},
	} {
		if err := db.Create(&sc).Error; err != nil {
			t.Fatal(err)
		}
	}
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	return &storageFixture{db: db, local: local, mux: mux, settings: settings, policy: policy, scenes: scenes,
		s3URL: srv.URL, pemKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}
}

func (f *storageFixture) s3Settings(backend string) StorageSettings {
	return StorageSettings{
		S3: StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "assets", Endpoint: f.s3URL, PathStyle: true,
			AccessKeyID: "AKIDTEST", SecretAccessKey: "super-secret", Prefix: "ps"},
		CloudFront: StorageCloudFrontSettings{Enabled: true, Domain: "cdn.example.com", KeyPairID: "K1", PrivateKey: f.pemKey},
		Defaults:   StorageDefaults{Backend: backend},
	}
}

// 设置：密钥加密落库、页面只看到掩码、掩码保存 = 沿用、__clear__ = 清空；生效后新对象按场景策略写到 S3。
func TestStorageSettingsAndPolicy(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()

	if _, err := f.settings.Save(ctx, StorageSettings{Defaults: StorageDefaults{Backend: "s3"}}, 1); err == nil ||
		!strings.Contains(err.Error(), "先启用 S3") {
		t.Fatalf("默认 S3 但没启用 S3 应被拒: %v", err)
	}
	view, err := f.settings.Save(ctx, f.s3Settings("s3"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Status.S3Active || !view.Status.CloudFrontActive || view.Settings.S3.SecretAccessKey != SecretUnchanged ||
		view.Settings.CloudFront.PrivateKey != SecretUnchanged {
		t.Fatalf("view = %+v", view)
	}
	var raw model.SystemSetting
	f.db.Where("key = ?", model.SettingKeyStorage).First(&raw)
	if strings.Contains(raw.Value, "super-secret") || strings.Contains(raw.Value, "PRIVATE KEY") || !strings.Contains(raw.Value, "enc:v1:") {
		t.Fatalf("密钥应加密落库: %s", raw.Value)
	}
	// 掩码回传 = 沿用已保存的 Secret。
	in := view.Settings
	in.Defaults.UploadURLTTL = 120
	if _, err := f.settings.Save(ctx, in, 1); err != nil {
		t.Fatal(err)
	}
	if cur := f.settings.Current(); cur.S3.SecretAccessKey != "super-secret" || cur.Defaults.UploadURLTTL != 120 || !strings.Contains(cur.CloudFront.PrivateKey, "PRIVATE KEY") {
		t.Fatalf("current = %+v", cur.S3)
	}

	// 场景策略：image 继承默认（S3 + CDN 签名），avatar 单独改成本地，系统场景按子系统。
	pol := f.policy.Effective(ctx, storage.Scope{Scene: "image"})
	if pol.Backend != "s3" || pol.Delivery != model.DeliveryCDNSigned || pol.UploadURLTTL != 2*time.Minute || !pol.DirectUpload {
		t.Fatalf("image policy = %+v", pol)
	}
	avatar, _ := f.scenes.GetByCode("avatar")
	if _, err := f.scenes.Update(avatar.ID, FileSceneInput{Name: "头像", Storage: &model.SceneStorage{Backend: "local"}}); err != nil {
		t.Fatal(err)
	}
	if pol := f.policy.Effective(ctx, storage.Scope{Scene: "avatar"}); pol.Backend != "local" || pol.Delivery != model.DeliveryProxy || pol.DirectUpload {
		t.Fatalf("avatar policy = %+v", pol)
	}
	if _, err := f.scenes.Update(avatar.ID, FileSceneInput{Name: "头像", Storage: &model.SceneStorage{Delivery: model.DeliveryCDNPublic}}); err != nil {
		t.Fatal(err)
	}
	image, _ := f.scenes.GetByCode("image")
	if _, err := f.scenes.Update(image.ID, FileSceneInput{Name: "图片", Storage: &model.SceneStorage{Delivery: model.DeliveryCDNPublic}}); err == nil {
		t.Fatal("非公开场景不能设 CDN 公开地址")
	}
	sys, _ := f.scenes.GetByCode("sys-app-blob")
	if err := f.scenes.Delete(sys.ID); err == nil {
		t.Fatal("系统场景不能删除")
	}
	if _, err := f.scenes.Update(sys.ID, FileSceneInput{Name: "应用补丁文件", MaxBytes: 1, Storage: &model.SceneStorage{StorageClass: "STANDARD_IA"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.scenes.GetByCode("sys-app-blob"); got.MaxBytes != 8<<30 || got.Storage.StorageClass != "STANDARD_IA" {
		t.Fatalf("系统场景只能改名称、说明、存储设置: %+v", got)
	}
	if pol := f.policy.Effective(ctx, storage.Scope{Subsystem: "app-blob"}); pol.Scene != "sys-app-blob" || pol.StorageClass != "STANDARD_IA" {
		t.Fatalf("app blob policy = %+v", pol)
	}

	// 新对象：image 写 S3、avatar（public + cdn_public）仍按默认 S3，本地场景写本地，都登记。
	if err := f.mux.Put(ctx, "files/image/a.png", strings.NewReader("png"), 3, storage.WithScope(storage.Scope{Scene: "image", OwnerID: 7})); err != nil {
		t.Fatal(err)
	}
	if err := f.mux.Put(ctx, "app-blobs/7/abc", strings.NewReader("asset"), 5); err != nil {
		t.Fatal(err)
	}
	var objs []model.StorageObject
	f.db.Order("key").Find(&objs)
	// 按 key 排序：app-blobs/… 在 files/… 前面。
	if len(objs) != 2 || objs[1].Backend != "s3" || objs[1].SceneCode != "image" || objs[1].OwnerID != 7 ||
		objs[0].Subsystem != "app-blob" || objs[0].StorageClass != "STANDARD_IA" {
		t.Fatalf("objects = %+v", objs)
	}
	if _, err := f.local.Stat(ctx, "files/image/a.png"); err == nil {
		t.Fatal("不该写到本地")
	}
	s3 := f.mux.S3()
	if info, err := s3.Stat(ctx, "files/image/a.png"); err != nil || info.Size != 3 {
		t.Fatalf("S3 上应有对象（含 ps/ 前缀）: %+v %v", info, err)
	}

	// 清空 Secret、关掉 S3：读写退回本地。
	off := f.s3Settings("local")
	off.S3.Enabled, off.CloudFront.Enabled = false, false
	off.S3.AccessKeyID, off.S3.SecretAccessKey = "", SecretClear
	off.CloudFront.PrivateKey = SecretClear
	if v, err := f.settings.Save(ctx, off, 1); err != nil || v.Status.S3Active || v.Settings.S3.SecretAccessKey != "" {
		t.Fatalf("off = %+v %v", v, err)
	}
	if pol := f.policy.Effective(ctx, storage.Scope{Scene: "image"}); pol.Backend != "local" {
		t.Fatalf("S3 关掉后应写本地: %+v", pol)
	}
}

// 配置文件提供 S3 时以配置文件为准，页面保存不改它。
func TestStorageSettingsFileManaged(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	file := config.Storage{S3: config.StorageS3{Region: "us-east-1", Bucket: "from-file", Endpoint: f.s3URL, PathStyle: true,
		AccessKeyID: "AKFILE", SecretAccessKey: "file-secret", PublicEndpoint: "https://objects.example.com"}}
	f.settings = NewStorageSettings(NewSettingService(f.db), f.mux, file)
	f.settings.SetSecretKey(bytes.Repeat([]byte{9}, 32))
	ctx := context.Background()
	if err := f.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := f.settings.View(ctx)
	if err != nil || len(v.FileManaged) != 1 || v.FileManaged[0] != "s3" || v.Settings.S3.Bucket != "from-file" || !v.Status.S3Active {
		t.Fatalf("view = %+v %v", v, err)
	}
	in := v.Settings
	in.S3.Bucket = "changed-on-page"
	in.S3.PublicEndpoint = "https://ignored.example.com"
	in.S3.StorageClass = "STANDARD_IA"
	saved, err := f.settings.Save(ctx, in, 1)
	if err != nil || saved.Settings.S3.Bucket != "from-file" || f.settings.Current().S3.StorageClass != "STANDARD_IA" {
		t.Fatalf("saved = %+v %v", saved, err)
	}
	if saved.Settings.S3.PublicEndpoint != file.S3.PublicEndpoint {
		t.Fatal("配置文件的公网地址必须覆盖页面设置")
	}
	u, err := f.mux.S3().SignGet(ctx, "sample.txt", storage.SignOptions{})
	if err != nil || !strings.HasPrefix(u.URL, "https://objects.example.com/from-file/sample.txt?") {
		t.Fatalf("配置文件公网地址未生效: %s %v", u.URL, err)
	}
}

// 页面保存、重新加载与 CloudFront 优先级共同保证主站域名无需参与对象分发。
func TestStoragePublicEndpointSettings(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	in := f.s3Settings("s3")
	in.S3.PublicEndpoint = "https://objects.example.com"
	view, err := f.settings.Save(ctx, in, 1)
	if err != nil {
		t.Fatal(err)
	}
	if view.Settings.S3.PublicEndpoint != in.S3.PublicEndpoint {
		t.Fatal("公网地址未返回")
	}
	if err := f.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	st := f.mux.S3()
	for _, forceS3 := range []bool{false, true} {
		u, err := st.SignGet(ctx, "test.txt", storage.SignOptions{ForceS3: forceS3})
		if err != nil {
			t.Fatal(err)
		}
		want := "https://cdn.example.com/"
		if forceS3 {
			want = "https://objects.example.com/assets/"
		}
		if !strings.HasPrefix(u.URL, want) {
			t.Fatalf("下载地址 = %s, 需要 %s", u.URL, want)
		}
	}
}

// 测试连接：在模拟 S3 上跑通桶、预签名单次上传 / 下载、分片上传；模拟 S3 不校验 SHA-256 → 提示（不是失败）。
func TestStorageConnectionTest(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	cand := f.s3Settings("local")
	cand.CloudFront.Enabled = false
	cand.S3.SecretAccessKey = "super-secret"
	results := f.settings.TestStorage(ctx, cand, 1)
	levels := map[string]string{}
	for _, r := range results {
		levels[r.Check] = r.Level
	}
	for check, want := range map[string]string{
		"凭据与桶": "ok", "预签名上传（单次）": "ok", "预签名下载（S3）": "ok", "预签名分片上传": "ok",
		"写入校验 SHA-256": "warn", "复制并校验整文件 SHA-256": "warn", "CORS": "skip",
	} {
		if levels[check] != want {
			t.Fatalf("%s = %q, want %q (all: %+v)", check, levels[check], want, results)
		}
	}
	// 测试对象已清理。
	backend, _ := BuildS3Backend(ctx, cand)
	n := 0
	_ = backend.Walk(ctx, "tmp/_conntest/", func(storage.ObjectInfo) error { n++; return nil })
	if n != 0 {
		t.Fatalf("测试对象没有清理: %d", n)
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 通用文件：按场景写到 S3（探到图片尺寸）、签 CloudFront / S3 下载地址；本地场景走服务端转发；去重不跨后端。
func TestFileServiceOnS3(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	if _, err := f.settings.Save(ctx, f.s3Settings("s3"), 1); err != nil {
		t.Fatal(err)
	}
	fs := NewFile(f.db, f.mux, f.scenes)
	fs.AttachStorage(f.mux, f.policy)
	data := testPNG(t, 40, 30)

	a, err := fs.StoreOwnedBytes(ctx, "image", "封面.png", data, 7, "test")
	if err != nil {
		t.Fatal(err)
	}
	if a.Width != 40 || a.Height != 30 || f.mux.S3() == nil {
		t.Fatalf("file = %+v", a)
	}
	if name, _, _, _ := f.mux.Locate(ctx, a.StorageKey); name != "s3" {
		t.Fatalf("应写到 S3，实际 %s", name)
	}
	scene, _ := f.scenes.GetByCode("image")
	u, ok, err := fs.DownloadURL(ctx, a, scene, false)
	if err != nil || !ok || u.Via != "cloudfront" || !strings.HasPrefix(u.URL, "https://cdn.example.com/ps/") || !strings.Contains(u.URL, "Key-Pair-Id=K1") {
		t.Fatalf("download url = %+v %v %v", u, ok, err)
	}
	if d, _, _ := fs.DownloadURL(ctx, a, scene, true); !strings.Contains(d.URL, "response-content-disposition=attachment") {
		t.Fatalf("download=1 应带 attachment: %s", d.URL)
	}

	// 同内容、同后端：复用对象。
	b, err := fs.StoreOwnedBytes(ctx, "image", "again.png", data, 8, "test")
	if err != nil || b.StorageKey != a.StorageKey {
		t.Fatalf("dedup = %+v %v", b, err)
	}
	// 头像场景改成本地：同内容也写本地，不复用 S3 上的对象；下载走服务端转发。
	avatar, _ := f.scenes.GetByCode("avatar")
	if _, err := f.scenes.Update(avatar.ID, FileSceneInput{Name: "头像", Storage: &model.SceneStorage{Backend: "local"}}); err != nil {
		t.Fatal(err)
	}
	c, err := fs.StoreOwnedBytes(ctx, "avatar", "me.png", data, 9, "test")
	if err != nil || c.StorageKey == a.StorageKey {
		t.Fatalf("不同后端不应复用: %+v %v", c, err)
	}
	if name, _, _, _ := f.mux.Locate(ctx, c.StorageKey); name != "local" {
		t.Fatalf("avatar 应在本地，实际 %s", name)
	}
	avatar, _ = f.scenes.GetByCode("avatar")
	if _, ok, _ := fs.DownloadURL(ctx, c, avatar, false); ok {
		t.Fatal("本地文件应由服务端转发")
	}
	// 下发方式改成 S3 预签名：签 S3 地址而不是 CDN。
	if _, err := f.scenes.Update(scene.ID, FileSceneInput{Name: "图片", Storage: &model.SceneStorage{Delivery: model.DeliveryS3Presigned}}); err != nil {
		t.Fatal(err)
	}
	scene, _ = f.scenes.GetByCode("image")
	if u, ok, _ := fs.DownloadURL(ctx, a, scene, false); !ok || u.Via != "s3" || !strings.HasPrefix(u.URL, f.s3URL) {
		t.Fatalf("s3 presigned = %+v", u)
	}
	// 能读到内容（服务端转发路径）。
	rc, err := fs.OpenForProxy(ctx, a, scene)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("proxy read content")
	}
}

func putPresigned(t *testing.T, url string, headers map[string]string, body []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT %d", resp.StatusCode)
	}
}

func shaHex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// 客户端直传：单次 PUT、分片（含服务端代传一片、提前完成后补传）、类型不符删除、本地场景走 proxy、取消与过期清理。
func TestDirectUpload(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	st := f.s3Settings("s3")
	st.CloudFront.Enabled = false
	st.Defaults.SinglePutMax = 1 << 20
	st.Defaults.PartSize = 5 << 20
	if _, err := f.settings.Save(ctx, st, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.FileScene{Code: "big", Name: "大文件", MaxBytes: 64 << 20, Visibility: model.SceneVisibilityAuthenticated}).Error; err != nil {
		t.Fatal(err)
	}
	f.policy.Invalidate()
	fs := NewFile(f.db, f.mux, f.scenes)
	fs.AttachStorage(f.mux, f.policy)
	const uid = 5

	// 单次 PUT：带 SHA-256，完成后得到文件（图片尺寸已探测）。
	png := testPNG(t, 20, 10)
	v, err := fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "image", Filename: "a.png", Size: int64(len(png)), Mime: "image/png", SHA256: shaHex(png)})
	if err != nil || v.Mode != "single" || v.URL == "" || v.Headers["Content-Type"] != "image/png" {
		t.Fatalf("init single = %+v %v", v, err)
	}
	putPresigned(t, v.URL, v.Headers, png)
	done, err := fs.CompleteDirectUpload(ctx, uid, v.UploadID)
	if err != nil || done.File == nil || done.File.SHA256 != shaHex(png) || done.File.Width != 20 || done.File.URL == "" {
		t.Fatalf("complete single = %+v %v", done, err)
	}
	if name, _, _, _ := f.mux.Locate(ctx, done.File.StorageKey); name != "s3" {
		t.Fatalf("直传的对象应登记在 S3，实际 %s", name)
	}

	// 分片：3 片，第 2 片由服务端代传；只传了 2 片时完成 → 提示补传，会话还在。
	data := make([]byte, 11<<20)
	rand.Read(data)
	v, err = fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "big", Filename: "video.bin", Size: int64(len(data)), Mime: "application/octet-stream"})
	if err != nil || v.Mode != "multipart" || v.PartCount != 3 || v.PartSize != 5<<20 {
		t.Fatalf("init multipart = %+v %v", v, err)
	}
	part := func(n int) []byte {
		end := min(n*int(v.PartSize), len(data))
		return data[(n-1)*int(v.PartSize) : end]
	}
	urls, err := fs.SignUploadParts(ctx, uid, v.UploadID, []UploadPartRequest{{N: 1, SHA256: shaHex(part(1))}, {N: 3, SHA256: shaHex(part(3))}})
	if err != nil || len(urls) != 2 {
		t.Fatalf("sign parts = %+v %v", urls, err)
	}
	putPresigned(t, urls[0].URL, urls[0].Headers, part(1))
	if err := fs.UploadPartProxy(ctx, uid, v.UploadID, 2, bytes.NewReader(part(2)), shaHex(part(1))); !errors.Is(err, ErrUploadSHA256) {
		t.Fatalf("错误的分片校验应被拒: %v", err)
	}
	if err := fs.UploadPartProxy(ctx, uid, v.UploadID, 2, bytes.NewReader(part(2)), shaHex(part(2))); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.CompleteDirectUpload(ctx, uid, v.UploadID); !errors.Is(err, ErrUploadParts) {
		t.Fatalf("缺分片时完成应提示补传: %v", err)
	}
	got, err := fs.GetDirectUpload(ctx, uid, v.UploadID)
	if err != nil || got.State != model.UploadStateUploading || len(got.Received) != 2 {
		t.Fatalf("resume view = %+v %v", got, err)
	}
	putPresigned(t, urls[1].URL, urls[1].Headers, part(3))
	done, err = fs.CompleteDirectUpload(ctx, uid, v.UploadID)
	if err != nil || done.File == nil || done.File.SHA256 != shaHex(data) || done.File.Size != int64(len(data)) {
		t.Fatalf("complete multipart = %+v %v", done, err)
	}
	if _, err := f.mux.S3().Stat(ctx, "tmp/up/"+v.UploadID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("暂存对象应已删除")
	}
	rc, _ := f.mux.Open(ctx, done.File.StorageKey)
	stored, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(stored, data) {
		t.Fatal("合并后的内容不一致")
	}

	// 头像场景只收图片：传一个改了扩展名的 PDF，完成时按文件头判断类型 → 拒绝并删掉对象。
	f.db.Model(&model.FileScene{}).Where("code = ?", "avatar").Update("allowed_mimes", "image/png")
	f.policy.Invalidate()
	text := []byte("%PDF-1.4 1 0 obj << >> endobj trailer")
	v, err = fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "avatar", Filename: "x.png", Size: int64(len(text)), Mime: "image/png", SHA256: shaHex(text)})
	if err != nil {
		t.Fatal(err)
	}
	putPresigned(t, v.URL, v.Headers, text)
	if _, err := fs.CompleteDirectUpload(ctx, uid, v.UploadID); !errors.Is(err, ErrMimeNotAllowed) {
		t.Fatalf("类型不符应拒绝: %v", err)
	}
	var rejected model.StorageUpload
	f.db.First(&rejected, "id = ?", v.UploadID)
	if _, err := f.mux.S3().Stat(ctx, rejected.ObjectKey); rejected.State != model.UploadStateFailed || !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("类型不符的对象应已删除")
	}

	// 本地场景：让客户端走原来的上传接口。
	image, _ := f.scenes.GetByCode("image")
	if _, err := f.scenes.Update(image.ID, FileSceneInput{Name: "图片", Storage: &model.SceneStorage{Backend: "local"}}); err != nil {
		t.Fatal(err)
	}
	if v, err := fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "image", Filename: "b.png", Size: 10, Mime: "image/png", SHA256: shaHex(png)}); err != nil || v.Mode != "proxy" {
		t.Fatalf("本地场景应返回 proxy: %+v %v", v, err)
	}

	// 取消、过期清理、别人的会话。
	v, _ = fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "big", Filename: "c.bin", Size: 6 << 20})
	if _, err := fs.GetDirectUpload(ctx, uid+1, v.UploadID); !errors.Is(err, ErrUploadSession) {
		t.Fatal("别人的会话应不可见")
	}
	if err := fs.AbortDirectUpload(ctx, uid, v.UploadID); err != nil {
		t.Fatal(err)
	}
	v2, _ := fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "big", Filename: "d.bin", Size: 6 << 20})
	f.db.Model(&model.StorageUpload{}).Where("id = ?", v2.UploadID).Update("expires_at", time.Now().Add(-time.Minute))
	if n, err := fs.SweepDirectUploads(ctx); err != nil || n != 1 {
		t.Fatalf("sweep = %d %v", n, err)
	}
	var states []string
	f.db.Model(&model.StorageUpload{}).Where("id IN ?", []string{v.UploadID, v2.UploadID}).Order("state").Pluck("state", &states)
	if len(states) != 2 || states[0] != model.UploadStateAborted || states[1] != model.UploadStateExpired {
		t.Fatalf("states = %v", states)
	}
}
