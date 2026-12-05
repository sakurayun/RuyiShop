package storage

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// newFakeS3 进程内的模拟 S3（不校验签名与 SHA-256，只用来测流程）。
func newFakeS3(t *testing.T, prefix string) *S3Storage {
	t.Helper()
	srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
	t.Cleanup(srv.Close)
	st, err := NewS3(context.Background(), S3Config{Region: "us-east-1", Bucket: "test-bucket", Endpoint: srv.URL,
		PathStyle: true, AccessKeyID: "AKID", SecretAccessKey: "SECRET", Prefix: prefix}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func readAll(t *testing.T) func(io.ReadCloser, error) []byte {
	return func(rc io.ReadCloser, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

// 本地与 S3 两个实现的基本读写语义一致。
func TestBackendsBasic(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]Storage{"local": local, "s3": newFakeS3(t, "root/")} {
		t.Run(name, func(t *testing.T) {
			data := []byte("hello, storage v2 — 0123456789")
			if err := st.Put(ctx, "a/b.txt", bytes.NewReader(data), int64(len(data)), WithContentType("text/plain")); err != nil {
				t.Fatal(err)
			}
			if got := readAll(t)(st.Open(ctx, "a/b.txt")); !bytes.Equal(got, data) {
				t.Fatalf("open = %q", got)
			}
			if got := readAll(t)(st.OpenRange(ctx, "a/b.txt", 7, 7)); string(got) != "storage" {
				t.Fatalf("range = %q", got)
			}
			if got := readAll(t)(st.OpenRange(ctx, "a/b.txt", 20, -1)); !bytes.Equal(got, data[20:]) {
				t.Fatalf("range to end = %q", got)
			}
			info, err := st.Stat(ctx, "a/b.txt")
			if err != nil || info.Size != int64(len(data)) {
				t.Fatalf("stat = %+v %v", info, err)
			}
			// 未知长度
			if err := st.Put(ctx, "a/unknown.bin", strings.NewReader("abc"), -1); err != nil {
				t.Fatal(err)
			}
			if got := readAll(t)(st.Open(ctx, "a/unknown.bin")); string(got) != "abc" {
				t.Fatalf("unknown size = %q", got)
			}
			if _, err := st.Copy(ctx, "a/b.txt", "c/copy.txt"); err != nil {
				t.Fatal(err)
			}
			if got := readAll(t)(st.Open(ctx, "c/copy.txt")); !bytes.Equal(got, data) {
				t.Fatalf("copy = %q", got)
			}
			var keys []string
			if err := st.(Lister).Walk(ctx, "a/", func(o ObjectInfo) error { keys = append(keys, o.Key); return nil }); err != nil {
				t.Fatal(err)
			}
			if len(keys) != 2 {
				t.Fatalf("walk = %v", keys)
			}
			if err := st.Delete(ctx, "a/b.txt"); err != nil {
				t.Fatal(err)
			}
			if err := st.Delete(ctx, "a/b.txt"); err != nil {
				t.Fatalf("删除不存在的对象应成功: %v", err)
			}
			if _, err := st.Open(ctx, "a/b.txt"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing object err = %v", err)
			}
		})
	}
}

// 本地写入给了 SHA-256 时校验内容（与 S3 的行为一致）。
func TestLocalChecksum(t *testing.T) {
	local, _ := NewLocal(t.TempDir())
	ctx := context.Background()
	if err := local.Put(ctx, "x", strings.NewReader("abc"), 3, WithChecksumSHA256(sha([]byte("abd")))); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("mismatch err = %v", err)
	}
	if _, err := local.Stat(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatal("校验不一致时不应留下文件")
	}
	if err := local.Put(ctx, "x", strings.NewReader("abc"), 3, WithChecksumSHA256(sha([]byte("abc")))); err != nil {
		t.Fatal(err)
	}
}

// 直传：单次 PUT 的预签名地址与分片上传。
func TestS3PresignedUploads(t *testing.T) {
	ctx := context.Background()
	st := newFakeS3(t, "")
	data := []byte(strings.Repeat("direct upload ", 100))
	req, err := st.PresignPut(ctx, "up/single.bin", int64(len(data)), time.Minute, WithContentType("application/octet-stream"), WithChecksumSHA256(sha(data)))
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPut || req.Headers["Content-Type"] == "" {
		t.Fatalf("presigned = %+v", req)
	}
	doPut(t, req, data)
	if got := readAll(t)(st.Open(ctx, "up/single.bin")); !bytes.Equal(got, data) {
		t.Fatal("single put content")
	}

	big := bytes.Repeat([]byte("0123456789abcdef"), (5<<20)/16+100) // 第一片至少 5 MiB
	id, err := st.CreateMultipart(ctx, "up/multi.bin", WithContentType("video/mp4"))
	if err != nil {
		t.Fatal(err)
	}
	half := 5 << 20
	for n, chunk := range [][]byte{big[:half], big[half:]} {
		r, err := st.PresignPart(ctx, "up/multi.bin", id, int32(n+1), int64(len(chunk)), sha(chunk), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		doPut(t, r, chunk)
	}
	parts, err := st.ListParts(ctx, "up/multi.bin", id)
	if err != nil || len(parts) != 2 || parts[0].Number != 1 || parts[1].Size != int64(len(big)-half) {
		t.Fatalf("parts = %+v %v", parts, err)
	}
	info, err := st.CompleteMultipart(ctx, "up/multi.bin", id, parts)
	if err != nil || info.Size != int64(len(big)) {
		t.Fatalf("complete = %+v %v", info, err)
	}
	if got := readAll(t)(st.Open(ctx, "up/multi.bin")); !bytes.Equal(got, big) {
		t.Fatal("multipart content")
	}
	// 服务端代传一片 + 取消
	id2, _ := st.CreateMultipart(ctx, "up/abort.bin")
	if _, err := st.UploadPart(ctx, "up/abort.bin", id2, 1, bytes.NewReader(big[:half]), int64(half), sha(big[:half])); err != nil {
		t.Fatal(err)
	}
	if err := st.AbortMultipart(ctx, "up/abort.bin", id2); err != nil {
		t.Fatal(err)
	}
}

func doPut(t *testing.T, r PresignedRequest, body []byte) {
	t.Helper()
	req, _ := http.NewRequest(r.Method, r.URL, bytes.NewReader(body))
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("PUT %d: %s", resp.StatusCode, b)
	}
}

// 分段 Seek 读取器配合 http.ServeContent：Range 206、越界 416、整文件 200。
func TestSeekReaderServeContent(t *testing.T) {
	ctx := context.Background()
	st := newFakeS3(t, "")
	data := make([]byte, 3<<20)
	rand.Read(data)
	if err := st.Put(ctx, "big", bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sr := NewSeekReader(r.Context(), st, "big", int64(len(data)))
		defer sr.Close()
		http.ServeContent(w, r, "big", time.Time{}, sr)
	})
	for _, c := range []struct {
		rng    string
		status int
		want   []byte
	}{
		{"", 200, data},
		{"bytes=100-199", 206, data[100:200]},
		{fmt.Sprintf("bytes=%d-", len(data)-10), 206, data[len(data)-10:]},
		{fmt.Sprintf("bytes=%d-", len(data)+5), 416, nil},
	} {
		req := httptest.NewRequest(http.MethodGet, "/big", nil)
		if c.rng != "" {
			req.Header.Set("Range", c.rng)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Fatalf("%q status = %d", c.rng, rec.Code)
		}
		if c.want != nil && !bytes.Equal(rec.Body.Bytes(), c.want) {
			t.Fatalf("%q body len %d want %d", c.rng, rec.Body.Len(), len(c.want))
		}
	}
}

// CloudFront 签名：罐装策略与通配策略都能用公钥验签；到期时间取整稳定。
func TestCloudFrontSigner(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	cf, err := NewCloudFrontSigner(CloudFrontConfig{Domain: "https://cdn.example.com/", KeyPairID: "K2ABC", PrivateKeyPEM: pemText})
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Unix(2000000000, 0)
	q := dispositionQuery(SignOptions{Disposition: "attachment", Filename: "视频 1.mp4"})
	signed, err := cf.Sign("root/app-blobs/1/abc", q, exp)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(signed)
	if u.Host != "cdn.example.com" || u.Path != "/root/app-blobs/1/abc" || u.Query().Get("Key-Pair-Id") != "K2ABC" ||
		u.Query().Get("Expires") != "2000000000" || !strings.Contains(u.Query().Get("response-content-disposition"), "filename*=UTF-8''") {
		t.Fatalf("signed = %s", signed)
	}
	// 罐装策略的签名对象：{"Statement":[{"Resource":"<去掉签名参数的 URL>","Condition":{"DateLessThan":{"AWS:EpochTime":N}}}]}
	resource := signed[:strings.Index(signed, "&Expires=")]
	if !strings.Contains(signed, "?Expires=") && !strings.Contains(resource, "?") {
		t.Fatalf("unexpected layout: %s", signed)
	}
	policy := fmt.Sprintf(`{"Statement":[{"Resource":"%s","Condition":{"DateLessThan":{"AWS:EpochTime":%d}}}]}`, resource, exp.Unix())
	verifyCF(t, &key.PublicKey, policy, u.Query().Get("Signature"))

	base, query, err := cf.SignPrefix("root/app-blobs/7", exp)
	if err != nil {
		t.Fatal(err)
	}
	if base != "https://cdn.example.com/root/app-blobs/7/" || !strings.Contains(query, "Policy=") {
		t.Fatalf("prefix = %s ? %s", base, query)
	}
	pq, _ := url.ParseQuery(query)
	rawPolicy, err := base64.StdEncoding.DecodeString(cfUnescape(pq.Get("Policy")))
	if err != nil || !strings.Contains(string(rawPolicy), `"Resource":"https://cdn.example.com/root/app-blobs/7/*"`) {
		t.Fatalf("policy = %s %v", rawPolicy, err)
	}
	verifyCF(t, &key.PublicKey, string(rawPolicy), pq.Get("Signature"))

	now := time.Date(2026, 10, 7, 12, 3, 20, 0, time.UTC)
	a := ExpiryOf(now, 10*time.Minute, 5*time.Minute)
	b := ExpiryOf(now.Add(90*time.Second), 10*time.Minute, 5*time.Minute)
	if !a.Equal(b) || a.Before(now.Add(10*time.Minute)) {
		t.Fatalf("quantized expiry %v %v", a, b)
	}
}

// CloudFront 用的 URL 安全 base64：+ → -，= → _，/ → ~。
func cfUnescape(s string) string {
	return strings.NewReplacer("-", "+", "_", "=", "~", "/").Replace(s)
}

func verifyCF(t *testing.T, pub *rsa.PublicKey, policy, sig string) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(cfUnescape(sig))
	if err != nil {
		t.Fatal(err)
	}
	h := sha1.Sum([]byte(policy))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA1, h[:], raw); err != nil {
		t.Fatalf("signature does not verify for policy %s: %v", policy, err)
	}
}

// memRegistry 测试用登记表。
type memRegistry struct {
	mu   sync.Mutex
	rows map[string]ObjectRecord
}

func (r *memRegistry) Lookup(_ context.Context, key string) (ObjectRecord, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.rows[key]
	return rec, ok, nil
}
func (r *memRegistry) Save(_ context.Context, rec ObjectRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows[rec.Key] = rec
	return nil
}
func (r *memRegistry) Remove(_ context.Context, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.rows, key)
	return nil
}

// Mux：没有登记的旧文件读本地；新文件按策略写到 S3 并登记；跨后端复制；删除清登记。
func TestMuxRouting(t *testing.T) {
	ctx := context.Background()
	local, _ := NewLocal(t.TempDir())
	s3 := newFakeS3(t, "p/")
	reg := &memRegistry{rows: map[string]ObjectRecord{}}
	mux := NewMux(local, reg)
	mux.SetBackend(BackendS3, s3)
	mux.SetResolver(func(_ context.Context, sc Scope) Placement {
		if sc.Subsystem == "app-blob" {
			return Placement{Backend: BackendS3, Opts: []PutOption{WithStorageClass("STANDARD")}}
		}
		return Placement{Backend: BackendLocal}
	})

	// 旧文件：直接写在本地、没有登记。
	if err := local.Put(ctx, "2024/01/01/legacy.png", strings.NewReader("legacy"), 6); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t)(mux.Open(ctx, "2024/01/01/legacy.png")); string(got) != "legacy" {
		t.Fatalf("legacy = %q", got)
	}
	// 新的应用补丁文件写到 S3 并登记。
	if err := mux.Put(ctx, "app-blobs/1/hash", strings.NewReader("asset"), 5, WithScope(Scope{OwnerID: 1})); err != nil {
		t.Fatal(err)
	}
	rec := reg.rows["app-blobs/1/hash"]
	if rec.Backend != BackendS3 || rec.Size != 5 || rec.Subsystem != "app-blob" || rec.OwnerID != 1 || rec.StorageClass != "STANDARD" {
		t.Fatalf("record = %+v", rec)
	}
	if _, err := local.Stat(ctx, "app-blobs/1/hash"); !errors.Is(err, ErrNotFound) {
		t.Fatal("不该写到本地")
	}
	if got := readAll(t)(mux.Open(ctx, "app-blobs/1/hash")); string(got) != "asset" {
		t.Fatalf("s3 read = %q", got)
	}
	// 本地临时文件不登记。
	if err := mux.Put(ctx, "app-blobs/tmp/u/0", strings.NewReader("c"), 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.rows["app-blobs/tmp/u/0"]; ok {
		t.Fatal("tmp 不应登记")
	}
	// 跨后端复制：S3 → 本地（files 子系统按策略在本地）。
	if _, err := mux.Copy(ctx, "app-blobs/1/hash", "2026/10/07/copy.bin"); err != nil {
		t.Fatal(err)
	}
	if reg.rows["2026/10/07/copy.bin"].Backend != BackendLocal {
		t.Fatalf("copy record = %+v", reg.rows["2026/10/07/copy.bin"])
	}
	if got := readAll(t)(local.Open(ctx, "2026/10/07/copy.bin")); string(got) != "asset" {
		t.Fatalf("copied = %q", got)
	}
	if err := mux.Delete(ctx, "app-blobs/1/hash"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.rows["app-blobs/1/hash"]; ok {
		t.Fatal("删除后应清掉登记")
	}
	if _, err := s3.Stat(ctx, "app-blobs/1/hash"); !errors.Is(err, ErrNotFound) {
		t.Fatal("S3 上的对象应已删除")
	}
}
