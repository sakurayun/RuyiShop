package storage

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCOSLive 仅在显式提供测试凭据时运行，所有写入位于独立临时前缀并清理。
func TestCOSLive(t *testing.T) {
	if os.Getenv("COS_TEST_BUCKET") == "" {
		t.Skip("未提供 COS 集成测试配置")
	}
	ctx := context.Background()
	cdn, err := NewEdgeOneSigner(EdgeOneConfig{Domain: os.Getenv("COS_TEST_CDN_DOMAIN"), SecretKey: os.Getenv("COS_TEST_CDN_KEY"), TTLSeconds: 86400})
	if err != nil {
		t.Fatal("COS 测试必须配置 EdgeOne", err)
	}
	s, err := NewS3(ctx, S3Config{Region: "ap-hongkong", Bucket: os.Getenv("COS_TEST_BUCKET"), Endpoint: "https://cos.ap-hongkong.myqcloud.com", AccessKeyID: os.Getenv("COS_TEST_ID"), SecretAccessKey: os.Getenv("COS_TEST_KEY"), Prefix: "files/tmp/cos-migration-test-" + time.Now().Format("20060102150405")}, cdn)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("COS migration verification 中文")
	key := "中文 a.txt"
	defer s.Delete(ctx, key)
	if err = s.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), WithContentType("text/plain"), WithChecksumSHA256(sha(payload))); err != nil {
		t.Fatal("Put", err)
	}
	info, err := s.Stat(ctx, key)
	if err != nil || info.Size != int64(len(payload)) {
		t.Fatal("Stat", info, err)
	}
	u, err := s.SignGet(ctx, key, SignOptions{TTL: time.Minute, Disposition: "attachment", Filename: "中文.txt", ContentType: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.Get(u.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || !bytes.Equal(b, payload) {
		t.Fatal("签名下载", r.StatusCode)
	}
	if u.Via != "edgeone" || r.Header.Get("X-Download-Via") != "edgeone" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") || r.Header.Get("Content-Type") != "text/plain" {
		t.Fatal("EdgeOne 下载响应头不符合约定")
	}
	pre, err := s.PresignPut(ctx, key, int64(len(payload)), time.Minute, WithChecksumSHA256(sha(payload)))
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(pre.Method, pre.URL, bytes.NewReader(payload))
	for k, v := range pre.Headers {
		req.Header.Set(k, v)
	}
	r, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode/100 != 2 {
		t.Fatalf("直传 %d %s", r.StatusCode, b)
	}
	upload, err := s.CreateMultipart(ctx, key)
	if err != nil {
		t.Fatal("CreateMultipart", err)
	}
	defer s.AbortMultipart(ctx, key, upload)
	p, err := s.UploadPart(ctx, key, upload, 1, bytes.NewReader(payload), int64(len(payload)), sha(payload))
	if err != nil {
		t.Fatal("UploadPart", err)
	}
	if _, err = s.CompleteMultipart(ctx, key, upload, []Part{p}); err != nil {
		t.Fatal("CompleteMultipart", err)
	}
	rc, err := s.OpenRange(ctx, key, 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(b, payload[:3]) {
		t.Fatal("Range 不匹配")
	}
}
