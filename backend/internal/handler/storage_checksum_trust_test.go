package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// NV-22（用户决定）：单次 PUT 直传完成时，只有当前 S3 设置经「测试连接」确认存储会拒绝与校验值不符的写入
// （服务端 SDK 写入与网页直传用的预签名 PUT 都拒绝），才信任 HEAD 报的 SHA-256、不回读；结论按 S3 设置指纹落库，
// 改了设置自动作废。模拟存储是 gofakes3（不校验，并把客户端带来的 x-amz-checksum-sha256 原样存下、在 HEAD 里返回），
// 外面包一层可以按开关校验 PUT 正文、去掉 HEAD 校验值、记录 GET 的 checksumStore。

// checksumStore 包在 gofakes3 外面的模拟存储。
type checksumStore struct {
	inner http.Handler

	mu sync.Mutex
	// enforceSDK / enforcePresigned：PUT 带 x-amz-checksum-sha256 时按它校验正文，不一致返回 400 BadDigest（AWS S3 的行为）。
	// 预签名请求（URL 里带 X-Amz-Signature）与 SDK 请求分开开关。
	enforceSDK, enforcePresigned bool
	// stripHeadChecksum HEAD 不返回 x-amz-checksum-sha256（存储不报整对象校验值）。
	stripHeadChecksum bool
	gets              []storeGet
}

type storeGet struct{ path, rng string }

func (s *checksumStore) set(f func(s *checksumStore)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *checksumStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	enforce := s.enforceSDK
	if r.URL.Query().Get("X-Amz-Signature") != "" {
		enforce = s.enforcePresigned
	}
	strip := s.stripHeadChecksum
	if r.Method == http.MethodGet {
		s.gets = append(s.gets, storeGet{path: r.URL.Path, rng: r.Header.Get("Range")})
	}
	s.mu.Unlock()

	if want := r.Header.Get("X-Amz-Checksum-Sha256"); r.Method == http.MethodPut && want != "" && enforce {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(body)
		if base64.StdEncoding.EncodeToString(sum[:]) != want {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>`+
				`<Error><Code>BadDigest</Code><Message>The SHA256 you specified did not match the calculated checksum.</Message></Error>`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if r.Method == http.MethodHead && strip {
		w = &stripChecksumWriter{ResponseWriter: w}
		defer w.(*stripChecksumWriter).strip() // HEAD 常常不显式 WriteHeader，响应头在处理函数返回后才发出
	}
	s.inner.ServeHTTP(w, r)
}

// stripChecksumWriter 响应头发出之前去掉校验值。
type stripChecksumWriter struct{ http.ResponseWriter }

func (w *stripChecksumWriter) strip() { w.Header().Del("X-Amz-Checksum-Sha256") }

func (w *stripChecksumWriter) WriteHeader(code int) {
	w.strip()
	w.ResponseWriter.WriteHeader(code)
}

func (w *stripChecksumWriter) Write(b []byte) (int, error) {
	w.strip()
	return w.ResponseWriter.Write(b)
}

// reads 上次 resetGets 以来对 key 的 GET：全量读取（= 回读）的次数，以及按范围读取的范围
// （读文件头判断类型 bytes=0-511、探图片尺寸 bytes=0-1048575，都是原有的、与回读无关）。
func (s *checksumStore) reads(key string) (full int, ranges []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.gets {
		if !strings.HasSuffix(g.path, "/"+key) {
			continue
		}
		if g.rng == "" {
			full++
		} else {
			ranges = append(ranges, g.rng)
		}
	}
	return
}

func (s *checksumStore) resetGets() { s.set(func(s *checksumStore) { s.gets = nil }) }

type checksumTrustFixture struct {
	ctx      context.Context
	db       *gorm.DB
	store    *checksumStore
	url      string
	mux      *storage.Mux
	settings *service.StorageSettingsService
	policy   *service.StoragePolicyService
	files    *service.FileService
	uid      uint
}

const checksumTrustSecret = "test-only-secret-not-real"

func newChecksumTrustFixture(t *testing.T) *checksumTrustFixture {
	t.Helper()
	db := newFileScopeDB(t)
	store := &checksumStore{inner: gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server()}
	srv := httptest.NewServer(store)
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
	fx := &checksumTrustFixture{ctx: context.Background(), db: db, store: store, url: srv.URL, mux: mux,
		settings: settings, policy: policy}
	fx.save(t, "ps")
	fx.files = service.NewFile(db, mux, service.NewFileScene(db))
	fx.files.AttachStorage(mux, policy)
	u := model.User{Username: "checksum-trust", Nickname: "checksum", Email: "checksum-trust@test.local", Status: model.UserStatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	fx.uid = u.ID
	return fx
}

func (fx *checksumTrustFixture) s3Settings(prefix string) service.StorageSettings {
	return service.StorageSettings{
		S3: service.StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "assets", Endpoint: fx.url, PathStyle: true,
			AccessKeyID: "AKIDTEST", SecretAccessKey: checksumTrustSecret, Prefix: prefix},
		Defaults: service.StorageDefaults{Backend: "s3", SinglePutMax: 1 << 20, PartSize: 5 << 20},
	}
}

// save 保存并生效一组 S3 设置（根前缀不同 = 设置变了，指纹跟着变）。
func (fx *checksumTrustFixture) save(t *testing.T, prefix string) {
	t.Helper()
	if _, err := fx.settings.Save(fx.ctx, fx.s3Settings(prefix), 1); err != nil {
		t.Fatal(err)
	}
	fx.policy.Invalidate()
	if fx.mux.S3() == nil {
		t.Fatal("s3 backend not configured")
	}
}

// connTest 像后台「测试连接」一样用页面上的设置跑测试，返回「写入校验 SHA-256」一项。
func (fx *checksumTrustFixture) connTest(t *testing.T, prefix string) (service.StorageTestResult, []service.StorageTestResult) {
	t.Helper()
	cand, err := fx.settings.Candidate(fx.ctx, fx.s3Settings(prefix))
	if err != nil {
		t.Fatal(err)
	}
	results := fx.settings.TestStorage(fx.ctx, cand, fx.uid)
	for _, r := range results {
		if r.Check == "写入校验 SHA-256" {
			return r, results
		}
	}
	t.Fatalf("no checksum check in %+v", results)
	return service.StorageTestResult{}, nil
}

// probe 库里的结论原文。
func (fx *checksumTrustFixture) probe(t *testing.T) (map[string]any, string) {
	t.Helper()
	var row model.SystemSetting
	if err := fx.db.Where("key = ?", model.SettingKeyStorageChecksumProbe).First(&row).Error; err != nil {
		t.Fatalf("checksum probe not recorded: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(row.Value), &m); err != nil {
		t.Fatal(err)
	}
	return m, row.Value
}

func (fx *checksumTrustFixture) trust(t *testing.T) string {
	t.Helper()
	v, err := fx.settings.View(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return v.ChecksumTrust.State
}

func trustPNG(tag byte) []byte {
	return append(append([]byte{}, scopeTinyPNG...), bytes.Repeat([]byte{tag}, 64)...)
}

func trustSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

type singlePutResult struct {
	session model.StorageUpload
	view    *service.DirectUploadView
	err     error
	// full / ranges 完成时对上传对象的全量 GET 次数（= 回读）与按范围读取的范围。
	full   int
	ranges []string
	// headSHA 完成之前 HEAD 报的 SHA-256。
	headSHA string
}

// singlePut 开始单次 PUT 直传（声明 declared），把 body 传到签名地址（要求存储收下），再完成。
func (fx *checksumTrustFixture) singlePut(t *testing.T, declared string, body []byte) singlePutResult {
	t.Helper()
	v, err := fx.files.InitDirectUpload(fx.ctx, fx.uid, service.DirectUploadInput{Scene: "avatar", Filename: "a.png",
		Size: int64(len(body)), Mime: "image/png", SHA256: declared})
	if err != nil || v.Mode != "single" {
		t.Fatalf("init = %+v %v", v, err)
	}
	if status := presignedPut(t, v, body); status != http.StatusOK {
		t.Fatalf("presigned PUT: %d", status)
	}
	var res singlePutResult
	key := fx.sessionOf(t, v.UploadID).ObjectKey
	info, err := fx.mux.S3().Stat(fx.ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	res.headSHA = info.ChecksumSHA256
	fx.store.resetGets()
	res.view, res.err = fx.files.CompleteDirectUpload(fx.ctx, fx.uid, v.UploadID)
	res.full, res.ranges = fx.store.reads(key)
	res.session = fx.sessionOf(t, v.UploadID)
	return res
}

func (fx *checksumTrustFixture) sessionOf(t *testing.T, id string) model.StorageUpload {
	t.Helper()
	var u model.StorageUpload
	if err := fx.db.First(&u, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func presignedPut(t *testing.T, v *service.DirectUploadView, body []byte) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, v.URL, bytes.NewReader(body))
	for k, val := range v.Headers {
		req.Header.Set(k, val)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (fx *checksumTrustFixture) gone(key string) bool {
	_, err := fx.mux.S3().Stat(fx.ctx, key)
	return errors.Is(err, storage.ErrNotFound)
}

// 没确认 / 改过设置：回读核对（HEAD 照抄声明值也拦得住）；确认会校验：信任 HEAD，不回读，仍记为已确认。
func TestSinglePutTrustsHeadOnlyAfterConfirmedEnforcement(t *testing.T) {
	fx := newChecksumTrustFixture(t)
	pngA, pngB := trustPNG('A'), trustPNG('B')

	// 没测过：HEAD 照抄声明的哈希，回读发现不符 → 拒绝。
	t.Run("unconfirmed store: read-back rejects a mismatch HEAD echoes", func(t *testing.T) {
		if got := fx.trust(t); got != service.ChecksumTrustUntested {
			t.Fatalf("trust = %q, want untested", got)
		}
		res := fx.singlePut(t, trustSum(pngA), pngB)
		if res.headSHA != trustSum(pngA) {
			t.Fatalf("premise: the fake store should echo the declared checksum in HEAD, got %q", res.headSHA)
		}
		if !errors.Is(res.err, service.ErrUploadSHA256) {
			t.Fatalf("complete = %+v err=%v, want ErrUploadSHA256", res.view, res.err)
		}
		if res.full == 0 {
			t.Fatal("no read-back GET on an unconfirmed store")
		}
		if res.session.State != model.UploadStateFailed || res.session.ResultFileID != 0 || !fx.gone(res.session.ObjectKey) {
			t.Fatalf("session %q result %d; object should be deleted", res.session.State, res.session.ResultFileID)
		}
	})

	// 测试连接确认存储会校验（两条写入路径都拒绝）→ 结论按指纹落库，不含密钥。
	fx.store.set(func(s *checksumStore) { s.enforceSDK, s.enforcePresigned = true, true })
	if r, all := fx.connTest(t, "ps"); r.Level != "ok" {
		t.Fatalf("checksum check = %+v (all: %+v)", r, all)
	}
	m, raw := fx.probe(t)
	if m["fingerprint"] != fx.mux.S3().Fingerprint() || m["enforcing"] != true {
		t.Fatalf("probe = %s, backend fingerprint %s", raw, fx.mux.S3().Fingerprint())
	}
	if strings.Contains(raw, checksumTrustSecret) {
		t.Fatal("probe record contains the S3 secret")
	}
	if got := fx.trust(t); got != service.ChecksumTrustEnforcing {
		t.Fatalf("trust = %q, want enforcing", got)
	}

	t.Run("confirmed enforcing store: no read-back, verified", func(t *testing.T) {
		pngC := trustPNG('C')
		res := fx.singlePut(t, trustSum(pngC), pngC)
		if res.err != nil || res.view.File == nil {
			t.Fatalf("complete = %+v %v", res.view, res.err)
		}
		if res.full != 0 {
			t.Fatalf("read-back GETs = %d, want 0 when enforcement is confirmed", res.full)
		}
		for _, rng := range res.ranges {
			if rng != "bytes=0-511" && rng != "bytes=0-1048575" {
				t.Fatalf("unexpected ranged GET %q (only the type sniff and the image-size probe are expected)", rng)
			}
		}
		var row model.File
		if err := fx.db.First(&row, res.view.File.ID).Error; err != nil {
			t.Fatal(err)
		}
		if !row.SHA256Verified || row.SHA256 != trustSum(pngC) || res.session.SHA256Actual != trustSum(pngC) {
			t.Fatalf("row verified=%v sha=%s session sha256_actual=%s", row.SHA256Verified, row.SHA256, res.session.SHA256Actual)
		}
		// 确认过的存储真的会拒绝不符的预签名 PUT（所以不需要回读）。
		v, err := fx.files.InitDirectUpload(fx.ctx, fx.uid, service.DirectUploadInput{Scene: "avatar", Filename: "x.png",
			Size: int64(len(pngA)), Mime: "image/png", SHA256: trustSum(pngA)})
		if err != nil {
			t.Fatal(err)
		}
		if status := presignedPut(t, v, pngB); status != http.StatusBadRequest {
			t.Fatalf("enforcing store accepted a mismatched presigned PUT: %d", status)
		}
	})

	t.Run("confirmed store without a HEAD checksum: read-back", func(t *testing.T) {
		fx.store.set(func(s *checksumStore) { s.stripHeadChecksum = true })
		defer fx.store.set(func(s *checksumStore) { s.stripHeadChecksum = false })
		pngD := trustPNG('D')
		res := fx.singlePut(t, trustSum(pngD), pngD)
		if res.headSHA != "" {
			t.Fatalf("premise: HEAD checksum should be stripped, got %q", res.headSHA)
		}
		if res.err != nil || res.view.File == nil || res.full == 0 {
			t.Fatalf("complete = %+v %v, read-back GETs %d (want > 0)", res.view, res.err, res.full)
		}
	})

	// 改了 S3 设置（这里换根前缀）：之前的结论不再适用，回读；新设置指向的存储不校验时，不符的上传照样被拦下。
	t.Run("settings change invalidates the confirmation", func(t *testing.T) {
		fx.save(t, "ps2")
		if got := fx.trust(t); got != service.ChecksumTrustStale {
			t.Fatalf("trust after settings change = %q, want stale", got)
		}
		pngE := trustPNG('E')
		res := fx.singlePut(t, trustSum(pngE), pngE)
		if res.err != nil || res.view.File == nil || res.full == 0 {
			t.Fatalf("complete = %+v %v, read-back GETs %d (want > 0)", res.view, res.err, res.full)
		}
		fx.store.set(func(s *checksumStore) { s.enforceSDK, s.enforcePresigned = false, false })
		res = fx.singlePut(t, trustSum(pngA), pngB)
		if res.headSHA != trustSum(pngA) || !errors.Is(res.err, service.ErrUploadSHA256) || res.full == 0 {
			t.Fatalf("mismatch after settings change: head=%q err=%v read-back GETs %d", res.headSHA, res.err, res.full)
		}
	})
}

// 测试连接：两条写入路径都拒绝才记「会校验」；只拒绝一条或都不拒绝（gofakes3）→ 提示、记为不校验，单次直传照常回读。
func TestConnectionTestRecordsChecksumEnforcement(t *testing.T) {
	fx := newChecksumTrustFixture(t)

	cases := []struct {
		name                    string
		sdk, presigned          bool
		level                   string
		serverPut, presignedPut string
		enforcing               bool
	}{
		{name: "echoing store (gofakes3)", level: "warn", serverPut: "accepted", presignedPut: "accepted"},
		{name: "SDK writes checked, presigned PUT not", sdk: true, level: "warn", serverPut: "rejected", presignedPut: "accepted"},
		{name: "presigned PUT checked, SDK writes not", presigned: true, level: "warn", serverPut: "accepted", presignedPut: "rejected"},
		{name: "both checked", sdk: true, presigned: true, level: "ok", serverPut: "rejected", presignedPut: "rejected", enforcing: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx.store.set(func(s *checksumStore) { s.enforceSDK, s.enforcePresigned = c.sdk, c.presigned })
			r, all := fx.connTest(t, "ps")
			if r.Level != c.level {
				t.Fatalf("checksum check = %+v, want level %s (all: %+v)", r, c.level, all)
			}
			for _, other := range all {
				if other.Level == "fail" {
					t.Fatalf("unexpected failure: %+v", other)
				}
			}
			m, raw := fx.probe(t)
			if m["fingerprint"] != fx.mux.S3().Fingerprint() || m["enforcing"] != c.enforcing ||
				m["server_put"] != c.serverPut || m["presigned_put"] != c.presignedPut {
				t.Fatalf("probe = %s", raw)
			}
			if strings.Contains(raw, checksumTrustSecret) {
				t.Fatal("probe record contains the S3 secret")
			}
			want := service.ChecksumTrustNotEnforcing
			if c.enforcing {
				want = service.ChecksumTrustEnforcing
			}
			if got := fx.trust(t); got != want {
				t.Fatalf("trust = %q, want %q", got, want)
			}
			// 测试对象（含两个故意写错的）都已清理。
			n := 0
			_ = fx.mux.S3().Walk(fx.ctx, "tmp/_conntest/", func(storage.ObjectInfo) error { n++; return nil })
			if n != 0 {
				t.Fatalf("%d test objects left behind", n)
			}
		})
	}

	// 不校验的存储测完之后：没有任何可信结论，HEAD 照抄声明值的不符上传仍被回读拦下。
	t.Run("not-enforcing result is not trusted", func(t *testing.T) {
		fx.store.set(func(s *checksumStore) { s.enforceSDK, s.enforcePresigned = false, false })
		if r, _ := fx.connTest(t, "ps"); r.Level != "warn" {
			t.Fatalf("checksum check = %+v", r)
		}
		pngA, pngB := trustPNG('A'), trustPNG('B')
		res := fx.singlePut(t, trustSum(pngA), pngB)
		if res.headSHA != trustSum(pngA) || !errors.Is(res.err, service.ErrUploadSHA256) || res.full == 0 {
			t.Fatalf("head=%q err=%v read-back GETs %d", res.headSHA, res.err, res.full)
		}
	})

	// 后台接口：测试连接的返回与设置页读取都带当前设置的校验信任状态；测的是没保存的另一组设置时，当前设置不再算确认过。
	t.Run("admin API reports the trust state", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		fx.store.set(func(s *checksumStore) { s.enforceSDK, s.enforcePresigned = true, true })
		h := NewStorageAdmin(fx.settings, fx.policy, service.NewFileScene(fx.db), nil)
		call := func(method string, fn gin.HandlerFunc, body any) map[string]any {
			t.Helper()
			raw, _ := json.Marshal(body)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(method, "/", bytes.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(middleware.CtxUserID, fx.uid)
			fn(c)
			if w.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
			}
			var env struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			return env.Data
		}
		state := func(data map[string]any) any {
			ct, _ := data["checksum_trust"].(map[string]any)
			return ct["state"]
		}
		page := fx.s3Settings("ps")
		page.S3.SecretAccessKey = service.SecretUnchanged
		if got := state(call(http.MethodPost, h.TestSettings, page)); got != service.ChecksumTrustEnforcing {
			t.Fatalf("test response checksum_trust = %v", got)
		}
		if got := state(call(http.MethodGet, h.GetSettings, nil)); got != service.ChecksumTrustEnforcing {
			t.Fatalf("settings view checksum_trust = %v", got)
		}
		other := fx.s3Settings("unsaved-prefix")
		other.S3.SecretAccessKey = service.SecretUnchanged
		if got := state(call(http.MethodPost, h.TestSettings, other)); got != service.ChecksumTrustStale {
			t.Fatalf("after testing unsaved settings checksum_trust = %v, want stale", got)
		}
		fx.save(t, "unsaved-prefix")
		if got := state(call(http.MethodGet, h.GetSettings, nil)); got != service.ChecksumTrustEnforcing {
			t.Fatalf("after saving the tested settings checksum_trust = %v, want enforcing", got)
		}
	})
}
