package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// NV-22：单次 PUT 直传时客户端声明的 SHA-256 不能当成跨用户的内容身份。
// gofakes3 不校验签名里的 x-amz-checksum-sha256，还把客户端带来的值原样存下、在 HEAD 里返回——正是「不校验、会回显的兼容存储」；
// 这里没跑过测试连接（没有「存储会校验」的结论），完成时一律回读（有结论时的行为见 storage_checksum_trust_test.go）。
//   - 声明 A 的哈希、实际传 B：完成时回读发现不符 → ErrUploadSHA256，会话 failed，不落文件行，对象删除；
//     （修复前：直接落库并复用 A 的对象，上传者拿到别人的文件）
//   - 内容真的一致的单次 PUT 仍然去重；
//   - 已有未确认的行时，新的（已确认的）上传不复用它的对象；
//   - 存量去重只合并已确认的行，且只在同一后端内合并。
func TestSinglePutDedupRequiresVerifiedHash(t *testing.T) {
	db := newFileScopeDB(t)
	ctx := context.Background()

	srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
	t.Cleanup(srv.Close)
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mux := storage.NewMux(local, service.NewStorageRegistry(db))
	settings := service.NewStorageSettings(service.NewSettingService(db), mux, config.Storage{})
	settings.SetSecretKey(bytes.Repeat([]byte{7}, 32))
	policy := service.NewStoragePolicy(db, settings, mux)
	mux.SetResolver(policy.Resolver())
	if _, err := settings.Save(ctx, service.StorageSettings{
		S3: service.StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "assets", Endpoint: srv.URL, PathStyle: true,
			AccessKeyID: "AKIDTEST", SecretAccessKey: "test-only-secret", Prefix: "ps"},
		Defaults: service.StorageDefaults{Backend: "s3", SinglePutMax: 1 << 20, PartSize: 5 << 20},
	}, 1); err != nil {
		t.Fatal(err)
	}
	policy.Invalidate()
	files := service.NewFile(db, mux, service.NewFileScene(db))
	files.AttachStorage(mux, policy)
	s3 := mux.S3()
	if s3 == nil {
		t.Fatal("s3 backend not configured")
	}

	users := map[string]uint{}
	for _, who := range []string{"victim", "attacker", "other"} {
		u := model.User{Username: "dedup-" + who, Nickname: who, Email: "dedup-" + who + "@test.local", Status: model.UserStatusActive}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		users[who] = u.ID
	}
	png := func(tag byte) []byte {
		return append(append([]byte{}, scopeTinyPNG...), bytes.Repeat([]byte{tag}, 64)...)
	}
	hexSum := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	countFiles := func() int64 {
		var n int64
		if err := db.Model(&model.File{}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	// singlePut 开始单次 PUT 直传（声明 declared），把 body 传到签名地址，再完成。
	singlePut := func(who string, declared string, body []byte) (string, *service.DirectUploadView, error) {
		t.Helper()
		v, err := files.InitDirectUpload(ctx, users[who], service.DirectUploadInput{Scene: "avatar", Filename: who + ".png",
			Size: int64(len(body)), Mime: "image/png", SHA256: declared})
		if err != nil || v.Mode != "single" {
			t.Fatalf("init = %+v %v", v, err)
		}
		req, _ := http.NewRequest(http.MethodPut, v.URL, bytes.NewReader(body))
		for k, val := range v.Headers {
			req.Header.Set(k, val)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("presigned PUT: %d (the fake store is expected to accept any body)", resp.StatusCode)
		}
		done, err := files.CompleteDirectUpload(ctx, users[who], v.UploadID)
		return v.UploadID, done, err
	}
	session := func(id string) model.StorageUpload {
		t.Helper()
		var u model.StorageUpload
		if err := db.First(&u, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	gone := func(key string) bool {
		_, err := s3.Stat(ctx, key)
		return errors.Is(err, storage.ErrNotFound)
	}
	readKey := func(key string) []byte {
		t.Helper()
		rc, err := mux.Open(ctx, key)
		if err != nil {
			t.Fatalf("open %s: %v", key, err)
		}
		defer rc.Close()
		b, _ := io.ReadAll(rc)
		return b
	}

	pngA, pngB := png('A'), png('B')
	victim, err := files.UploadBytes(ctx, "avatar", "victim.png", pngA, users["victim"], "test")
	if err != nil {
		t.Fatal(err)
	}
	if !victim.SHA256Verified {
		t.Fatal("server-hashed upload not marked verified")
	}

	t.Run("mismatched single PUT is rejected", func(t *testing.T) {
		before := countFiles()
		id, done, err := singlePut("attacker", hexSum(pngA), pngB)
		if !errors.Is(err, service.ErrUploadSHA256) {
			t.Fatalf("complete = %+v err=%v, want ErrUploadSHA256", done, err)
		}
		if countFiles() != before {
			t.Fatal("rejected upload created a file row")
		}
		u := session(id)
		if u.State != model.UploadStateFailed || u.ResultFileID != 0 {
			t.Fatalf("session state %q result %d, want failed", u.State, u.ResultFileID)
		}
		if !gone(u.ObjectKey) {
			t.Fatal("rejected object still in the store")
		}
		var shared int64
		db.Model(&model.File{}).Where("storage_key = ? AND owner_id = ?", victim.StorageKey, users["attacker"]).Count(&shared)
		if shared != 0 {
			t.Fatal("attacker row points at the victim's object")
		}
	})

	t.Run("matching single PUT still dedups", func(t *testing.T) {
		id, done, err := singlePut("other", hexSum(pngA), pngA)
		if err != nil || done.File == nil {
			t.Fatalf("complete = %+v %v", done, err)
		}
		var row model.File
		if err := db.First(&row, done.File.ID).Error; err != nil {
			t.Fatal(err)
		}
		if row.StorageKey != victim.StorageKey || !row.SHA256Verified {
			t.Fatalf("row key %q verified %v, want shared key %q and verified", row.StorageKey, row.SHA256Verified, victim.StorageKey)
		}
		u := session(id)
		if u.State != model.UploadStateDone || u.SHA256Actual != hexSum(pngA) {
			t.Fatalf("session %q sha256_actual %q", u.State, u.SHA256Actual)
		}
		if !gone(u.ObjectKey) {
			t.Fatal("deduplicated upload object not deleted")
		}
	})

	// 直接放一个对象并登记（模拟旧数据），返回 key。
	seq := 0
	putObject := func(backend string, data []byte) string {
		t.Helper()
		seq++
		key := fmt.Sprintf("files/test/seed-%d.png", seq)
		if backend == storage.BackendS3 {
			if err := s3.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatal(err)
			}
			if err := mux.Register(ctx, storage.ObjectRecord{Key: key, Backend: storage.BackendS3, Size: int64(len(data)),
				Subsystem: storage.SubsystemFiles, Scene: "avatar"}); err != nil {
				t.Fatal(err)
			}
		} else if err := local.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatal(err)
		}
		return key
	}
	seedRow := func(key, sum string, size int, verified bool, owner uint) model.File {
		t.Helper()
		seq++
		row := model.File{PublicID: fmt.Sprintf("dedupseed%023d", seq), SceneCode: "avatar", StorageKey: key, Filename: "seed.png",
			Mime: "image/png", Size: int64(size), SHA256: sum, SHA256Verified: verified, OwnerID: owner, OwnerType: "test"}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}

	t.Run("verified upload does not reuse an unverified object", func(t *testing.T) {
		pngC, pngD := png('C'), png('D')
		// 旧的单次 PUT 行：记的是 D 的哈希，对象里实际是 C。
		bad := seedRow(putObject(storage.BackendS3, pngC), hexSum(pngD), len(pngD), false, users["attacker"])
		row, err := files.UploadBytes(ctx, "avatar", "d.png", pngD, users["victim"], "test")
		if err != nil {
			t.Fatal(err)
		}
		if row.StorageKey == bad.StorageKey {
			t.Fatal("verified upload reused the unverified row's object")
		}
		if got := readKey(row.StorageKey); !bytes.Equal(got, pngD) {
			t.Fatal("new file does not serve its own bytes")
		}
	})

	t.Run("sweep merges only verified rows on the same backend", func(t *testing.T) {
		dupKey := putObject(storage.BackendS3, pngA)
		dup := seedRow(dupKey, hexSum(pngA), len(pngA), true, users["other"])
		localKey := putObject(storage.BackendLocal, pngA)
		onLocal := seedRow(localKey, hexSum(pngA), len(pngA), true, users["other"])
		badKey := putObject(storage.BackendS3, pngB)
		unverified := seedRow(badKey, hexSum(pngA), len(pngA), false, users["attacker"])

		rep, err := files.SweepDuplicateBlobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		reload := func(f model.File) model.File {
			var r model.File
			if err := db.First(&r, f.ID).Error; err != nil {
				t.Fatal(err)
			}
			return r
		}
		if got := reload(dup); got.StorageKey != victim.StorageKey {
			t.Fatalf("verified s3 duplicate key %q, want %q", got.StorageKey, victim.StorageKey)
		}
		if !gone(dupKey) {
			t.Fatal("merged duplicate object not deleted")
		}
		if got := reload(onLocal); got.StorageKey != localKey {
			t.Fatalf("local-backend row repointed to %q", got.StorageKey)
		}
		if got := reload(unverified); got.StorageKey != badKey {
			t.Fatalf("unverified row repointed to %q", got.StorageKey)
		}
		if !bytes.Equal(readKey(localKey), pngA) || !bytes.Equal(readKey(badKey), pngB) {
			t.Fatal("objects of untouched rows were deleted")
		}
		if rep.FilesRepointed != 1 {
			t.Fatalf("repointed %d rows, want 1 (%+v)", rep.FilesRepointed, rep)
		}
	})
}
