package storage

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// 内网读写与公网签名必须独立，不能签名后替换 Host。
func TestS3PublicEndpoint(t *testing.T) {
	ctx := context.Background()
	internal := newFakeS3(t, "root")
	cfg := internal.cfg
	cfg.PublicEndpoint = "https://objects.example.com/"
	st, err := NewS3(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(ctx, "中文 a.txt", strings.NewReader("hello"), 5); err != nil {
		t.Fatal(err)
	}
	if got := string(readAll(t)(st.Open(ctx, "中文 a.txt"))); got != "hello" {
		t.Fatal(got)
	}
	get, err := st.SignGet(ctx, "中文 a.txt", SignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	put, err := st.PresignPut(ctx, "中文 a.txt", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	part, err := st.PresignPart(ctx, "中文 a.txt", "upload-id", 1, 5, "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{get.URL, put.URL, part.URL} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if u.Host != "objects.example.com" || u.Path != "/test-bucket/root/中文 a.txt" || u.Query().Get("X-Amz-Signature") == "" {
			t.Fatalf("公网签名地址错误: %s", raw)
		}
	}
	if st.Fingerprint() == internal.Fingerprint() {
		t.Fatal("公网入口变化必须重新验证直传校验能力")
	}
	// 按最终公网 Host 重新计算签名，防止实现退化成签名后替换域名。
	u, _ := url.Parse(get.URL)
	q := u.Query()
	wantSignature := q.Get("X-Amz-Signature")
	signedAt, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	if err != nil {
		t.Fatal(err)
	}
	q.Del("X-Amz-Signature")
	u.RawQuery = q.Encode()
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resigned, _, err := v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true }).PresignHTTP(ctx,
		aws.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}, req,
		"UNSIGNED-PAYLOAD", "s3", cfg.Region, signedAt)
	if err != nil {
		t.Fatal(err)
	}
	verified, _ := url.Parse(resigned)
	if verified.Query().Get("X-Amz-Signature") != wantSignature {
		t.Fatal("签名没有覆盖公网 Host")
	}
}
