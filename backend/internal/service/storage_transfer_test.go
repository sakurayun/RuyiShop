package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// setTransferConcurrency 直接写保存的并发参数（后台已不再提供修改接口）。
func setTransferConcurrency(t *testing.T, r *StorageReplicationService, n int) {
	t.Helper()
	if e := r.settings.Set(context.Background(), transferRuntimeKey, COSTransferRuntime{Concurrency: n}, 1, "COS 后台转存并发"); e != nil {
		t.Fatal(e)
	}
}

// replicaRows 按状态 / key 前缀列出副本任务（与复制进度排序无关，只看结果）。
func replicaRows(t *testing.T, f *storageFixture, state, keyPrefix string) []model.StorageReplica {
	t.Helper()
	var rows []model.StorageReplica
	q := f.db.Model(&model.StorageReplica{})
	if state != "" {
		q = q.Where("state = ?", state)
	}
	if keyPrefix != "" {
		q = q.Where("key LIKE ?", keyPrefix+"%")
	}
	if e := q.Order("id").Find(&rows).Error; e != nil {
		t.Fatal(e)
	}
	return rows
}

func TestCOSTransferRuntimeDefault(t *testing.T) {
	_, r, _ := replicaFixture(t)
	ctx := context.Background()
	cfg, err := r.transferRuntime(ctx)
	if err != nil || cfg.Concurrency != 1 {
		t.Fatalf("默认并发应为1: %+v %v", cfg, err)
	}
	setTransferConcurrency(t, r, 2)
	if cfg, _ = r.transferRuntime(ctx); cfg.Concurrency != 2 {
		t.Fatal("保存的并发未生效")
	}
	setTransferConcurrency(t, r, 9)
	if _, err = r.transferRuntime(ctx); err == nil {
		t.Fatal("接受了非法并发 9")
	}
}

// 两个实例共享槽位，运行状态必须在传输尚未完成时即可查询。
func TestCOSTransferConcurrencyAndVisibleProgress(t *testing.T) {
	f, r, c := replicaFixture(t)
	ctx := context.Background()
	origin, _ := url.Parse(f.s3URL)
	proxy := httputil.NewSingleHostReverseProxy(origin)
	entered := make(chan string, 8)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == "PUT" && strings.Contains(q.URL.Path, "/replica/") {
			entered <- q.URL.Path
			select {
			case <-release:
			case <-q.Context().Done():
				return
			}
		}
		proxy.ServeHTTP(w, q)
	}))
	defer srv.Close()
	defer close(release)
	c.Endpoint = srv.URL
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	setTransferConcurrency(t, r, 2)
	for i := 0; i < 3; i++ {
		if e := f.mux.Put(ctx, fmt.Sprintf("file-%d", i), strings.NewReader("data"), 4); e != nil {
			t.Fatal(e)
		}
	}
	done := make(chan error, 2)
	go func() { done <- r.stepSlot(ctx, 0) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("首文件未开始")
	}
	other := NewStorageReplication(f.db, NewSettingService(f.db), f.mux, []byte(strings.Repeat("k", 32)))
	go func() { done <- other.stepSlot(ctx, 1) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("并发第二文件未开始")
	}
	if e := other.stepSlot(ctx, 0); e != nil {
		t.Fatal(e)
	}
	if e := other.stepSlot(ctx, 2); e != nil {
		t.Fatal(e)
	}
	select {
	case key := <-entered:
		t.Fatalf("超并发或重复复制 %s", key)
	default:
	}
	if rows := replicaRows(t, f, "transferring", "file"); len(rows) != 2 {
		t.Fatalf("运行状态不可见: %+v", rows)
	}
	// 请求仍被目标阻塞时，周期心跳也必须发布已读取字节。
	deadline := time.Now().Add(8 * time.Second)
	for {
		rows := replicaRows(t, f, "transferring", "file")
		if len(rows) == 2 && rows[0].TransferredBytes == 4 && rows[1].TransferredBytes == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("在途字节未刷新 %+v", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}
	status, _ := r.Status(ctx)
	if status.Transferring != 2 || status.CaughtUp {
		t.Fatalf("运行统计错误 %+v", status)
	}
	setTransferConcurrency(t, r, 1)
	// 放行在途文件；下调不强行中止，也不允许闲置的高槽位再次开始。
	release <- struct{}{}
	release <- struct{}{}
	for i := 0; i < 2; i++ {
		select {
		case e := <-done:
			if e != nil {
				t.Fatal(e)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("传输未结束")
		}
	}
	if e := r.stepSlot(ctx, 1); e != nil {
		t.Fatal(e)
	}
	if rows := replicaRows(t, f, "pending", ""); len(rows) != 1 {
		t.Fatalf("下调后仍启动额外文件 %+v", rows)
	}
	rows := replicaRows(t, f, "synced", "file-")
	if len(rows) != 2 || rows[0].TransferredBytes != 4 || rows[0].VerifiedBytes != 4 {
		t.Fatalf("完成进度错误 %+v", rows)
	}
}

func TestCOSTransferRecovery(t *testing.T) {
	f, r, _ := replicaFixture(t)
	ctx := context.Background()
	if e := f.mux.Put(ctx, "literal%_name", strings.NewReader("data"), 4); e != nil {
		t.Fatal(e)
	}
	// 模拟进程退出遗留的传输状态，数据库连接释放锁后可继续。
	if e := f.db.Model(&model.StorageReplica{}).Where("key = ?", "literal%_name").Updates(map[string]any{"state": "verifying", "transferred_bytes": 4}).Error; e != nil {
		t.Fatal(e)
	}
	runReplicaSteps(t, r, 1)
	if rows := replicaRows(t, f, "synced", ""); len(rows) != 1 || rows[0].Key != "literal%_name" || rows[0].VerifiedBytes != 4 {
		t.Fatalf("恢复失败 %+v", rows)
	}
}

// 回读校验尚未完成时不能展示成功，也不能扩大灰度。
func TestCOSTransferVerificationVisible(t *testing.T) {
	f, r, c := replicaFixture(t)
	ctx := context.Background()
	origin, _ := url.Parse(f.s3URL)
	proxy := httputil.NewSingleHostReverseProxy(origin)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == "GET" && strings.Contains(q.URL.Path, "/replica/") {
			entered <- struct{}{}
			select {
			case <-release:
			case <-q.Context().Done():
				return
			}
		}
		proxy.ServeHTTP(w, q)
	}))
	defer srv.Close()
	defer close(release)
	c.Endpoint = srv.URL
	if _, e := r.Save(ctx, c, 1); e != nil {
		t.Fatal(e)
	}
	if e := f.mux.Put(ctx, "verify", strings.NewReader("data"), 4); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- r.Step(ctx) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("未进入校验")
	}
	if rows := replicaRows(t, f, "verifying", ""); len(rows) != 1 || rows[0].TransferredBytes != 4 || rows[0].VerifiedBytes != 0 {
		t.Fatalf("校验阶段进度错误 %+v", rows)
	}
	s, _ := r.Status(ctx)
	if s.Verifying != 1 || s.CaughtUp {
		t.Fatalf("提前显示完成 %+v", s)
	}
	c.GrayPercent = 1
	if _, e := r.Save(ctx, c, 1); e == nil {
		t.Fatal("校验中允许扩大灰度")
	}
	release <- struct{}{}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestCOSTransferDownscaleDrainsHigherSlots(t *testing.T) {
	f, r, _ := replicaFixture(t)
	ctx := context.Background()
	if e := f.mux.Put(ctx, "queued", strings.NewReader("data"), 4); e != nil {
		t.Fatal(e)
	}
	// 模拟配置从2降至1后，槽位1尚有在途传输。
	tx := f.db.Begin()
	defer tx.Rollback()
	if e := tx.Exec("SELECT pg_advisory_xact_lock(?)", replicaLock+1).Error; e != nil {
		t.Fatal(e)
	}
	if e := r.Step(ctx); e != nil {
		t.Fatal(e)
	}
	if rows := replicaRows(t, f, "pending", ""); len(rows) != 1 {
		t.Fatal("高槽位未排空时不应再开始传输")
	}
	tx.Rollback()
	runReplicaSteps(t, r, 1)
	if rows := replicaRows(t, f, "synced", ""); len(rows) != 1 {
		t.Fatal("高槽位完成后未恢复处理")
	}
}
