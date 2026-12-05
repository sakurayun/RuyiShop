package service

import (
	"context"
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// putCountingStorage 数一个后端实际收到了几次写入。
type putCountingStorage struct {
	storage.Storage
	mu   sync.Mutex
	puts int
}

func (c *putCountingStorage) Put(ctx context.Context, key string, r io.Reader, size int64, opts ...storage.PutOption) error {
	c.mu.Lock()
	c.puts++
	c.mu.Unlock()
	return c.Storage.Put(ctx, key, r, size, opts...)
}

func (c *putCountingStorage) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.puts
}

// 按内容寻址的对象：同样的内容已经登记在 S3 上时不再上传（S3 按写入次数计费），只刷新登记时间，
// 对账因此不会把刚被重新引用的对象当成没人用的清掉；内容不同、或登记已被对账清掉时照常上传。
func TestBlobStoreSkipsStoredContent(t *testing.T) {
	db := newSchemaTestDB(t)
	if err := db.AutoMigrate(&model.StorageObject{}, &model.ProductAppManifest{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
	t.Cleanup(srv.Close)
	s3, err := storage.NewS3(context.Background(), storage.S3Config{Region: "us-east-1", Bucket: "blobs", Endpoint: srv.URL,
		PathStyle: true, AccessKeyID: "AK", SecretAccessKey: "SK"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	counted := &putCountingStorage{Storage: s3}
	local, _ := storage.NewLocal(t.TempDir())
	mux := storage.NewMux(local, NewStorageRegistry(db))
	mux.SetBackend(storage.BackendS3, counted)
	resolver := func(_ context.Context, sc storage.Scope) storage.Placement {
		if sc.Subsystem == storage.SubsystemAppManifest {
			return storage.Placement{Backend: storage.BackendS3}
		}
		return storage.Placement{Backend: storage.BackendLocal}
	}
	mux.SetResolver(resolver)
	blobs := NewBlobStore(mux, resolver)
	sweeper := NewStorageMigration(db, mux, nil, blobs)
	ctx := context.Background()

	data := []byte(`{"version":7,"scenes":[]}`)
	key := appManifestKey(1, data)
	put := func(d []byte, wantPuts int, why string) {
		t.Helper()
		if err := blobs.Put(ctx, storage.SubsystemAppManifest, key, d, "application/gzip", 1); err != nil {
			t.Fatal(err)
		}
		if got := counted.count(); got != wantPuts {
			t.Fatalf("%s：S3 写入 %d 次，应为 %d 次", why, got, wantPuts)
		}
	}
	setRegisteredAt := func(at time.Time) {
		t.Helper()
		if err := db.Model(&model.StorageObject{}).Where("key = ?", key).Update("updated_at", at).Error; err != nil {
			t.Fatal(err)
		}
	}
	sweep := func() {
		t.Helper()
		if _, err := sweeper.ReconcileOrphans(ctx, orphanGrace, false); err != nil {
			t.Fatal(err)
		}
	}
	registered := func() bool {
		var n int64
		db.Model(&model.StorageObject{}).Where("key = ?", key).Count(&n)
		return n > 0
	}

	put(data, 1, "第一次写")

	// 登记已经超过宽限期（没有行引用，下一轮对账就会清掉）时又要写同样的内容：不上传，登记时间刷新，对账跳过它。
	setRegisteredAt(time.Now().Add(-orphanGrace - time.Hour))
	put(data, 1, "同样的内容")
	sweep()
	if !registered() {
		t.Fatal("刷新过登记时间的对象不应被对账清掉")
	}
	rc, err := mux.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != string(data) {
		t.Fatalf("对象内容 = %q", got)
	}

	// 同一个 key 下内容不同（不会发生，但不能因为 key 相同就跳过）：照常上传。
	put([]byte("other"), 2, "内容不同")

	// 登记被对账清掉以后再写：照常上传。
	setRegisteredAt(time.Now().Add(-orphanGrace - time.Hour))
	sweep()
	if registered() {
		t.Fatal("过了宽限期、没有引用的对象应被对账清掉")
	}
	put(data, 3, "登记已清掉")
	if !registered() {
		t.Fatal("重新写入后应重新登记")
	}
}
