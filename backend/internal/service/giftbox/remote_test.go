package giftbox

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
	"net/http/httptest"
	"os"
	"path/filepath"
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
	"github.com/pointshop/backend/internal/service"
)

func giftTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("gift_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if a, err := admin.DB(); err == nil {
			a.Close()
		}
	})
	if err := db.AutoMigrate(&model.SystemSetting{}, &model.FileScene{}, &model.StorageObject{}, &model.VirtualGiftJob{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// 加密包存 S3：打好的包传上去、删掉本地；一次性 token 换到 CloudFront 签名地址（key 与地址里都没有密码）；
// 下载后保留一会儿再由清理任务删除。
func TestGiftArchiveOnS3(t *testing.T) {
	db := giftTestDB(t)
	ctx := context.Background()
	srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
	t.Cleanup(srv.Close)
	local, _ := storage.NewLocal(t.TempDir())
	mux := storage.NewMux(local, service.NewStorageRegistry(db))
	settings := service.NewStorageSettings(service.NewSettingService(db), mux, config.Storage{})
	settings.SetSecretKey(bytes.Repeat([]byte{5}, 32))
	policy := service.NewStoragePolicy(db, settings, mux)
	mux.SetResolver(policy.Resolver())
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := settings.Save(ctx, service.StorageSettings{
		S3: service.StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "gifts", Endpoint: srv.URL, PathStyle: true,
			AccessKeyID: "AK", SecretAccessKey: "SK"},
		CloudFront: service.StorageCloudFrontSettings{Enabled: true, Domain: "cdn.example.com", KeyPairID: "K1",
			PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))},
		Defaults: service.StorageDefaults{Backend: "s3"},
	}, 1); err != nil {
		t.Fatal(err)
	}
	m := New(db, nil, nil, nil, t.TempDir(), 1)
	m.AttachStorage(mux, policy)

	const password = "SECRETPASSWORD42"
	dir := filepath.Join(m.tmpRoot, "1")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, password+".zip")
	data := []byte("PK encrypted archive bytes")
	os.WriteFile(path, data, 0o644)
	sum := sha256.Sum256(data)
	job := model.VirtualGiftJob{OrderID: 1, OrderCode: "O1", UserID: 9, State: model.VirtualGiftStateReady,
		ArchiveFilename: password + ".zip", ArchiveSize: int64(len(data)), DownloadToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	remote := m.offload(ctx, &job, path, hex.EncodeToString(sum[:]), int64(len(data)))
	if !strings.HasPrefix(remote, remotePrefix+"gift/") || strings.Contains(remote, password) {
		t.Fatalf("archive path = %s", remote)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("本地加密包应已删除")
	}
	db.Model(&job).Update("archive_path", remote)

	if _, _, _, err := m.Consume("tok", 10); !errors.Is(err, ErrForbidden) {
		t.Fatalf("别人不能下载: %v", err)
	}
	_, f, url, err := m.Consume("tok", 9)
	if err != nil || f != nil || !strings.HasPrefix(url, "https://cdn.example.com/gift/") || strings.Contains(url, password) {
		t.Fatalf("consume = %q %v", url, err)
	}
	if _, _, _, err := m.Consume("tok", 9); !errors.Is(err, ErrTokenInvalid) {
		t.Fatal("token 只能用一次")
	}
	objKey := strings.TrimPrefix(remote, remotePrefix)
	m.MarkDownloaded(job.ID)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var j model.VirtualGiftJob
		db.First(&j, job.ID)
		if j.State == model.VirtualGiftStateDownloaded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not marked downloaded")
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.sweepOnce()
	if _, err := mux.S3().Stat(ctx, objKey); err != nil {
		t.Fatal("刚下载的加密包应暂时保留")
	}
	db.Model(&model.VirtualGiftJob{}).Where("id = ?", job.ID).Update("downloaded_at", time.Now().Add(-time.Hour))
	m.sweepOnce()
	if _, err := mux.S3().Stat(ctx, objKey); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("过了保留期应删除")
	}
	var j model.VirtualGiftJob
	db.First(&j, job.ID)
	if j.ArchivePath != "" || j.CleanedAt == nil {
		t.Fatalf("job = %+v", j)
	}
}
