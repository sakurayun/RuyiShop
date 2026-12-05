package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

func replicaFixture(t *testing.T) (*storageFixture, *StorageReplicationService, COSReplicationSettings) {
	t.Helper()
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	if e := f.db.AutoMigrate(&model.StorageReplica{}, &model.StorageReplicaScan{}); e != nil {
		t.Fatal(e)
	}
	cfg := f.settings.Current()
	cfg.S3 = StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "source", Endpoint: f.s3URL, PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test"}
	cfg.Defaults.Backend = "s3"
	if _, e := f.settings.Save(ctx, cfg, 1); e != nil {
		t.Fatal(e)
	}
	r := NewStorageReplication(f.db, NewSettingService(f.db), f.mux, []byte(strings.Repeat("k", 32)))
	c := COSReplicationSettings{Enabled: true, Region: "us-east-1", Bucket: "replica", Endpoint: f.s3URL, PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test"}
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	return f, r, c
}

func runReplicaSteps(t *testing.T, r *StorageReplicationService, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if e := r.Step(context.Background()); e != nil {
			t.Fatal(e)
		}
	}
}

// 历史对象未经过登记，同样扫描；重建服务实例仍沿用持久游标与已完成副本。
func TestCOSReplicationHistoricalRestartAndLock(t *testing.T) {
	f, r, _ := replicaFixture(t)
	ctx := context.Background()
	for i := 0; i < 103; i++ {
		if e := f.mux.S3().Put(ctx, fmt.Sprintf("history/%03d", i), strings.NewReader("data"), 4); e != nil {
			t.Fatal(e)
		}
	}
	runReplicaSteps(t, r, 1)
	st, e := r.Status(ctx)
	if e != nil || st.ScanComplete || st.Pending != 100 {
		t.Fatalf("分页状态错误: %+v %v", st, e)
	}
	tx := f.db.Begin()
	var held bool
	if e := tx.Raw("SELECT pg_try_advisory_xact_lock(?)", replicaLock).Scan(&held).Error; e != nil || !held {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	blocked, _ := r.Status(ctx)
	if blocked.Synced != 0 {
		t.Fatal("锁被占用时仍执行了复制")
	}
	tx.Rollback()
	r = NewStorageReplication(f.db, NewSettingService(f.db), f.mux, []byte(strings.Repeat("k", 32)))
	runReplicaSteps(t, r, 105)
	st, e = r.Status(ctx)
	if e != nil || !st.CaughtUp || st.Synced != 103 {
		t.Fatalf("重启补齐失败: %+v %v", st, e)
	}
}

// 目标 404 不能被当成源已删除，否则会漏文件并错误显示追平。
func TestCOSReplicationDestinationFailureAndRetry(t *testing.T) {
	f, r, c := replicaFixture(t)
	ctx := context.Background()
	origin, _ := url.Parse(f.s3URL)
	proxy := httputil.NewSingleHostReverseProxy(origin)
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if fail.Load() {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(404)
			fmt.Fprint(w, "<Error><Code>NoSuchBucket</Code><Message>missing bucket</Message></Error>")
			return
		}
		proxy.ServeHTTP(w, q)
	}))
	defer srv.Close()
	c.Endpoint = srv.URL
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	// 历史扫描有 SourceVersion，用来覆盖目标失败后被永远跳过的回归。
	if e := f.mux.S3().Put(ctx, "historical", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 2)
	st, _ := r.Status(ctx)
	if st.Failed != 1 || st.CaughtUp {
		t.Fatalf("目标失败却标记追平: %+v", st)
	}
	fail.Store(false)
	if e := r.Retry(ctx); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	st, _ = r.Status(ctx)
	if !st.CaughtUp || st.Synced != 1 {
		t.Fatalf("重试失败: %+v", st)
	}
}

func TestCOSReplicationRollbackWhilePending(t *testing.T) {
	f, r, c := replicaFixture(t)
	ctx := context.Background()
	user := storage.WithReader(ctx, 99)
	if e := f.mux.Put(ctx, "x", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 2)
	c.GrayUsers = []uint{99}
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	other := NewStorageReplication(f.db, NewSettingService(f.db), f.mux, []byte(strings.Repeat("k", 32)))
	if e := other.Load(ctx); e != nil {
		t.Fatal(e)
	}
	if !other.Cohort(user) {
		t.Fatal("用户未进入灰度")
	}
	if e := f.mux.Put(ctx, "x", strings.NewReader("y"), 1); e != nil {
		t.Fatal(e)
	}
	c.GrayUsers = nil
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatalf("有积压时必须允许缩小灰度: %v", e)
	}
	if other.Cohort(user) {
		t.Fatal("另一个实例未立即遵守回退")
	}
}

// 上传进行中再次写同名文件，旧复制任务不得确认较新的 Generation。
func TestCOSReplicationOverwriteDuringCopy(t *testing.T) {
	f, r, c := replicaFixture(t)
	ctx := context.Background()
	origin, _ := url.Parse(f.s3URL)
	proxy := httputil.NewSingleHostReverseProxy(origin)
	var overwrite atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodPut && overwrite.CompareAndSwap(false, true) {
			if e := f.mux.Put(ctx, "race", strings.NewReader("new"), 3); e != nil {
				t.Error(e)
			}
		}
		proxy.ServeHTTP(w, q)
	}))
	defer srv.Close()
	c.Endpoint = srv.URL
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	if e := f.mux.Put(ctx, "race", strings.NewReader("old"), 3); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	st, _ := r.Status(ctx)
	if st.CaughtUp || st.Pending != 1 {
		t.Fatalf("旧任务确认了新内容: %+v", st)
	}
	runReplicaSteps(t, r, 1)
	st, _ = r.Status(ctx)
	if !st.CaughtUp {
		t.Fatalf("新版本未补齐: %+v", st)
	}
	_, _, dst := r.snapshot()
	rc, e := dst.Open(ctx, "race")
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "new" {
		t.Fatal(string(b))
	}
}

type corruptReplica struct{ storage.Storage }

func (s corruptReplica) Put(ctx context.Context, key string, r io.Reader, size int64, opts ...storage.PutOption) error {
	io.Copy(io.Discard, r)
	return s.Storage.Put(ctx, key, strings.NewReader("bad"), 3, opts...)
}

func TestCOSReplicaVerificationRejectsCorruption(t *testing.T) {
	src, _ := storage.NewLocal(t.TempDir())
	dst, _ := storage.NewLocal(t.TempDir())
	ctx := context.Background()
	if e := src.Put(ctx, "x", strings.NewReader("abc"), 3); e != nil {
		t.Fatal(e)
	}
	_, _, e := copyVerified(ctx, src, corruptReplica{dst}, "x")
	if !errors.Is(e, storage.ErrChecksumMismatch) {
		t.Fatalf("未拒绝损坏副本: %v", e)
	}
	_, _, e = copyVerified(ctx, src, dst, "missing")
	if !errors.Is(e, errReplicaSourceMissing) {
		t.Fatal(e)
	}
}

func TestCOSReplicationNewUploadsHavePriority(t *testing.T) {
	f, r, _ := replicaFixture(t)
	ctx := context.Background()
	if e := f.mux.S3().Put(ctx, "historical", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	if e := f.mux.Put(ctx, "new", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	var jobs []model.StorageReplica
	f.db.Order("key").Find(&jobs)
	for _, j := range jobs {
		if j.Key == "new" && j.State != "synced" {
			t.Fatal("新增上传没有优先复制")
		}
	}
}

func TestCOSReplicationTargetChangeUsesFreshConfig(t *testing.T) {
	f, stale, c := replicaFixture(t)
	ctx := context.Background()
	fresh := NewStorageReplication(f.db, NewSettingService(f.db), f.mux, []byte(strings.Repeat("k", 32)))
	c.Bucket = "replica-new"
	if _, e := fresh.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	// 模拟另一个节点仍持有旧缓存的登记器。
	f.mux.Registry().(*StorageRegistry).replication = stale
	if e := f.mux.Put(ctx, "new-target", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	_, target, _ := fresh.snapshot()
	var count int64
	f.db.Model(&model.StorageReplica{}).Where("target = ? AND key = ? AND state = 'pending'", target, "new-target").Count(&count)
	if count != 1 {
		t.Fatal("上传被登记到旧的 COS 目标")
	}
}

func TestCOSReplicationDirectCompletionAndMetadata(t *testing.T) {
	f, r, _ := replicaFixture(t)
	ctx := context.Background()
	if e := f.mux.S3().Put(ctx, "direct", strings.NewReader("abc"), 3, func(o *storage.PutOptions) {
		o.ContentType = "text/plain"
		o.CacheControl = "private,max-age=60"
		o.ContentDisposition = "attachment"
		o.Metadata = map[string]string{"origin": "direct"}
	}); e != nil {
		t.Fatal(e)
	}
	// 与客户端直传完成相同的登记入口。
	if e := f.mux.Register(ctx, storage.ObjectRecord{Key: "direct", Backend: storage.BackendS3, Size: 3}); e != nil {
		t.Fatal(e)
	}
	if _, e := f.mux.Copy(ctx, "direct", "copied"); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 3)
	st, e := r.Status(ctx)
	if e != nil || !st.CaughtUp || st.Synced != 2 {
		t.Fatalf("直传或复制漏入队: %+v %v", st, e)
	}
	_, _, dst := r.snapshot()
	info, e := dst.Stat(ctx, "direct")
	// gofakes3 不保留 Cache-Control，协议头由 storage 包的 HTTP 回归单独验证。
	if e != nil || info.ContentType != "text/plain" || info.Metadata["origin"] != "direct" || info.ContentDisposition != "attachment" {
		t.Fatalf("元数据丢失: %+v %v", info, e)
	}
}

func TestCOSReplicationReturningTargetRequiresFreshScan(t *testing.T) {
	f, r, c := replicaFixture(t)
	ctx := context.Background()
	if e := f.mux.Put(ctx, "old", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 2)
	original := c
	c.Bucket = "second"
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	if e := f.mux.Put(ctx, "new", strings.NewReader("x"), 1); e != nil {
		t.Fatal(e)
	}
	original.GrayPercent = 100
	if _, e := r.Save(ctx, original, 1); e == nil {
		t.Fatal("切回旧目标错误复用了追平结果")
	}
	original.GrayPercent = 0
	if _, e := r.Save(ctx, original, 1); e != nil {
		t.Fatal(e)
	}
	status, _ := r.Status(ctx)
	if status.CaughtUp || status.ScanComplete {
		t.Fatal("切回旧目标未重新扫描")
	}
	runReplicaSteps(t, r, 4)
	status, _ = r.Status(ctx)
	if !status.CaughtUp || status.Synced != 2 {
		t.Fatalf("新批次未补齐: %+v", status)
	}
}

func TestCOSReplicationHistoryNotStarved(t *testing.T) {
	f, r, _ := replicaFixture(t)
	ctx := context.Background()
	if e := f.mux.S3().Put(ctx, "history", strings.NewReader("h"), 1); e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	for i := 0; i < 5; i++ {
		if e := f.mux.Put(ctx, fmt.Sprintf("new%d", i), strings.NewReader("n"), 1); e != nil {
			t.Fatal(e)
		}
		runReplicaSteps(t, r, 1)
	}
	var rows []model.StorageReplica
	f.db.Where("key = 'history' AND state = 'synced'").Find(&rows)
	if len(rows) != 1 {
		t.Fatal("持续新增导致历史文件饥饿")
	}
}

func TestCOSReplicationLifecycle(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	if err := f.db.AutoMigrate(&model.StorageReplica{}, &model.StorageReplicaScan{}); err != nil {
		t.Fatal(err)
	}
	cfg := f.settings.Current()
	cfg.S3 = StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "source", Endpoint: f.s3URL, PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test"}
	cfg.Defaults.Backend = "s3"
	if _, err := f.settings.Save(ctx, cfg, 1); err != nil {
		t.Fatal(err)
	}
	r := NewStorageReplication(f.db, NewSettingService(f.db), f.mux, []byte(strings.Repeat("k", 32)))
	replica := COSReplicationSettings{Enabled: true, Region: "us-east-1", Bucket: "replica", Endpoint: f.s3URL, PathStyle: true, AccessKeyID: "test", SecretAccessKey: "test"}
	if _, err := r.Save(ctx, replica, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.mux.Put(ctx, "old.txt", strings.NewReader("old"), 3); err != nil {
		t.Fatal(err)
	}
	replica.GrayPercent = 100
	if _, err := r.Save(ctx, replica, 1); err == nil {
		t.Fatal("未追平不应允许灰度")
	}
	for i := 0; i < 8; i++ {
		if err := r.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	status, err := r.Status(ctx)
	if err != nil || !status.CaughtUp {
		t.Fatalf("未追平: %+v %v", status, err)
	}
	if _, err := r.Save(ctx, replica, 1); err != nil {
		t.Fatal(err)
	}
	userCtx := storage.WithReader(ctx, 7)
	name, _, _, err := f.mux.LocateRead(userCtx, "old.txt")
	if err != nil || name != "cos" {
		t.Fatalf("灰度未读取COS: %s %v", name, err)
	}
	name, _, _, _ = f.mux.Locate(ctx, "old.txt")
	if name != "s3" {
		t.Fatal("主存储被改变")
	}
	if err := f.mux.Put(ctx, "old.txt", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}
	name, _, _, _ = f.mux.LocateRead(userCtx, "old.txt")
	if name != "s3" {
		t.Fatal("未同步的新版本读取了旧副本")
	}
	if err := r.Step(ctx); err != nil {
		t.Fatal(err)
	}
	rc, err := f.mux.Open(userCtx, "old.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "new" {
		t.Fatalf("读取错误: %s", data)
	}
	if err := f.mux.Delete(ctx, "old.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mux.Open(userCtx, "old.txt"); err == nil {
		t.Fatal("删除后仍可读取副本")
	}
}
