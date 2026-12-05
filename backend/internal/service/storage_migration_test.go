package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

func newMigrationFixture(t *testing.T) (*storageFixture, *FileService, *BlobStore, *StorageMigrationService) {
	t.Helper()
	f := newStorageFixture(t, config.Storage{})
	if err := f.db.AutoMigrate(&model.ProductAppManifest{}); err != nil {
		t.Fatal(err)
	}
	fs := NewFile(f.db, f.mux, f.scenes)
	fs.AttachStorage(f.mux, f.policy)
	blobs := NewBlobStore(f.mux, f.policy.Resolver())
	return f, fs, blobs, NewStorageMigration(f.db, f.mux, f.policy, blobs)
}

func waitJob(t *testing.T, m *StorageMigrationService, id uint) model.StorageMigrationJob {
	t.Helper()
	m.Wait(id)
	var job model.StorageMigrationJob
	if err := m.db.First(&job, id).Error; err != nil {
		t.Fatal(err)
	}
	return job
}

// 一键迁移：本地文件（有引用的）与数据库里的内容迁到 S3，读取照常；重复执行没有新内容；删除本地副本后照样能读。
func TestStorageMigration(t *testing.T) {
	f, fs, blobs, m := newMigrationFixture(t)
	ctx := context.Background()

	// 迁移前：都在本地 / 数据库。
	png := testPNG(t, 30, 20)
	a, err := fs.StoreOwnedBytes(ctx, "image", "a.png", png, 7, "test")
	if err != nil {
		t.Fatal(err)
	}
	other := testPNG(t, 31, 21)
	b, err := fs.StoreOwnedBytes(ctx, "image", "b.png", other, 7, "test")
	if err != nil {
		t.Fatal(err)
	}
	asset := []byte("app blob content")
	assetKey := appBlobKey(5, ContentHash(asset))
	if err := f.local.Put(ctx, assetKey, bytes.NewReader(asset), int64(len(asset))); err != nil {
		t.Fatal(err)
	}
	f.local.Put(ctx, "image/2026/orphan.bin", bytes.NewReader([]byte("nobody uses me")), 14)
	f.local.Put(ctx, "tmp/scratch", bytes.NewReader([]byte("tmp")), 3)
	// 数据库里的补丁清单（gzip 字节列）。
	gz := []byte("manifest-gz-bytes")
	man := model.ProductAppManifest{ReleaseID: 1, ProductID: 5, Target: "windows", Arch: "x86_64", ManifestGZ: gz, Signature: "sig",
		FileCount: 1, TotalSize: 1}
	if err := f.db.Create(&man).Error; err != nil {
		t.Fatal(err)
	}

	// 默认改成 S3 后迁移。
	if _, err := f.settings.Save(ctx, f.s3Settings("s3"), 1); err != nil {
		t.Fatal(err)
	}
	est, err := m.Estimate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var localN, dbN int64
	for _, e := range est.Local {
		localN += e.Count
	}
	for _, e := range est.DB {
		dbN += e.Count
	}
	if localN != 4 || dbN != 1 {
		t.Fatalf("estimate local %d db %d: %+v", localN, dbN, est)
	}
	job, err := m.Start(ctx, model.MigrationKindLocalToS3, MigrationOptions{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, model.MigrationKindLocalToS3, MigrationOptions{}, 1); !errors.Is(err, ErrMigrationBusy) {
		t.Fatalf("同时只能有一个任务: %v", err)
	}
	done := waitJob(t, m, job.ID)
	if done.State != model.MigrationStateDone || done.Done != 4 || done.Skipped != 1 || done.Failed != 0 || done.Total != 5 {
		t.Fatalf("job = %+v", done)
	}
	for _, key := range []string{a.StorageKey, b.StorageKey, assetKey} {
		if name, _, _, _ := f.mux.Locate(ctx, key); name != storage.BackendS3 {
			t.Fatalf("%s 应在 S3，实际 %s", key, name)
		}
	}
	if name, _, _, _ := f.mux.Locate(ctx, "image/2026/orphan.bin"); name != storage.BackendLocal {
		t.Fatal("没有引用的本地文件不应迁移")
	}
	// 数据库：写回 key、清空字节列，读出来与原来一致。
	var gotMan model.ProductAppManifest
	f.db.First(&gotMan, man.ID)
	if len(gotMan.ManifestGZ) != 0 || gotMan.ManifestKey != appManifestKey(5, gz) || gotMan.ManifestSize != int64(len(gz)) {
		t.Fatalf("manifest = key %q size %d inline %d", gotMan.ManifestKey, gotMan.ManifestSize, len(gotMan.ManifestGZ))
	}
	if data, err := blobs.Load(ctx, gotMan.ManifestGZ, gotMan.ManifestKey); err != nil || !bytes.Equal(data, gz) {
		t.Fatalf("manifest read back: %v", err)
	}
	// 文件服务照常读到（来自 S3）。
	_, _, rc, err := fs.Open(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, png) {
		t.Fatal("迁移后读到的内容不一致")
	}

	// 再执行一次：没有新内容。
	again, err := m.Start(ctx, model.MigrationKindLocalToS3, MigrationOptions{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m, again.ID); j.Done != 0 || j.Failed != 0 {
		t.Fatalf("rerun = %+v", j)
	}

	// 删除本地副本：S3 上核对过的删掉；之后照样能读。
	del, err := m.Start(ctx, model.MigrationKindDeleteLocal, MigrationOptions{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m, del.ID); j.State != model.MigrationStateDone || j.Done != 3 {
		t.Fatalf("delete local = %+v", j)
	}
	if _, err := f.local.Stat(ctx, a.StorageKey); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("本地副本应已删除")
	}
	if _, _, rc, err := fs.Open(ctx, b.ID); err != nil {
		t.Fatal(err)
	} else {
		rc.Close()
	}
	ov, err := m.Overview(ctx)
	if err != nil || ov.Current != nil || !ov.VacuumHint || len(ov.Recent) != 3 {
		t.Fatalf("overview = %+v %v", ov, err)
	}
}

// 暂停 / 继续：暂停后停在中间，继续后从游标处接着迁完；结束的任务不能再暂停。
func TestStorageMigrationPauseResume(t *testing.T) {
	f, fs, _, m := newMigrationFixture(t)
	ctx := context.Background()
	var files []*model.File
	for i := 0; i < 5; i++ {
		data := make([]byte, 300<<10)
		rand.Read(data)
		fl, err := fs.StoreOwnedBytes(ctx, "image", "x.bin", data, 7, "test")
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, fl)
	}
	if _, err := f.settings.Save(ctx, f.s3Settings("s3"), 1); err != nil {
		t.Fatal(err)
	}
	job, err := m.Start(ctx, model.MigrationKindLocalToS3, MigrationOptions{Sources: []string{"local"}, MaxMBps: 1, Concurrency: 1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if err := m.Pause(ctx, job.ID, 1); err != nil {
		t.Fatal(err)
	}
	paused := waitJob(t, m, job.ID)
	if paused.State != model.MigrationStatePaused || paused.Done >= 5 {
		t.Fatalf("paused = %+v", paused)
	}
	if err := m.Resume(ctx, job.ID, 1); err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, m, job.ID)
	if done.State != model.MigrationStateDone || done.Done+done.Skipped < 5 || done.Failed != 0 {
		t.Fatalf("resumed = %+v", done)
	}
	for _, fl := range files {
		if name, _, _, _ := f.mux.Locate(ctx, fl.StorageKey); name != storage.BackendS3 {
			t.Fatalf("%s 应在 S3", fl.StorageKey)
		}
	}
	if err := m.Pause(ctx, job.ID, 1); !errors.Is(err, ErrMigrationState) {
		t.Fatalf("结束的任务不能暂停: %v", err)
	}
}

// 对账：S3 上没有引用、登记超过宽限期的内容寻址对象被删掉；有引用的、刚写入的保留。
func TestStorageReconcileOrphans(t *testing.T) {
	f, _, blobs, m := newMigrationFixture(t)
	ctx := context.Background()
	if _, err := f.settings.Save(ctx, f.s3Settings("s3"), 1); err != nil {
		t.Fatal(err)
	}
	put := func(key string, data []byte) {
		if err := blobs.Put(ctx, storage.SubsystemAppManifest, key, data, "application/gzip", 5); err != nil {
			t.Fatal(err)
		}
	}
	orphan, kept, fresh := appManifestKey(5, []byte("a")), appManifestKey(5, []byte("b")), appManifestKey(5, []byte("c"))
	put(orphan, []byte("gz-a"))
	put(kept, []byte("gz-b"))
	put(fresh, []byte("gz-c"))
	if err := f.db.Create(&model.ProductAppManifest{ReleaseID: 2, ProductID: 5, Target: "windows", Arch: "x86_64", ManifestGZ: []byte{},
		ManifestKey: kept, ManifestSize: 4, Signature: "sig"}).Error; err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	f.db.Model(&model.StorageObject{}).Where("key IN ?", []string{orphan, kept}).Update("updated_at", old)

	dry, err := m.ReconcileOrphans(ctx, orphanGrace, true)
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, r := range dry {
		n += r.Count
	}
	if n != 1 {
		t.Fatalf("dry run = %+v", dry)
	}
	if _, err := m.ReconcileOrphans(ctx, orphanGrace, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mux.S3().Stat(ctx, orphan); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("没有引用的对象应已删除")
	}
	for _, k := range []string{kept, fresh} {
		if _, err := f.mux.S3().Stat(ctx, k); err != nil {
			t.Fatalf("%s 应保留: %v", k, err)
		}
	}
}
