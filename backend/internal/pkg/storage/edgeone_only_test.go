package storage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestEdgeOneNeverSignsCOSDownloads(t *testing.T) {
	cdn, err := NewEdgeOneSigner(EdgeOneConfig{Domain: "assets.example.com", SecretKey: "testSecret123", TTLSeconds: 86400})
	if err != nil {
		t.Fatal(err)
	}
	originCalls := 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { originCalls++; w.WriteHeader(500) }))
	defer origin.Close()
	st, err := NewS3(context.Background(), S3Config{Region: "ap-hongkong", Bucket: "test", Endpoint: origin.URL, AccessKeyID: "test", SecretAccessKey: "test", Prefix: "files"}, cdn)
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []SignOptions{
		{Disposition: "inline", ContentType: "image/png"},
		{Disposition: "attachment", Filename: "工程 文件.zip", ContentType: "application/zip"},
		{ForceS3: true, Disposition: "attachment", Filename: "应用.exe", ContentType: "application/octet-stream"},
	} {
		u, e := st.SignGet(context.Background(), "工程/a.zip", opts)
		if e != nil {
			t.Error(e)
			continue
		}
		parsed, _ := url.Parse(u.URL)
		if u.Via != "edgeone" || parsed.Host != "assets.example.com" || parsed.Query().Get("eo_meta") == "" || parsed.Query().Get("eo_sig") == "" {
			t.Errorf("未使用EdgeOne响应头签名: via=%s host=%s", u.Via, parsed.Host)
		}
	}
	if originCalls != 0 {
		t.Errorf("签发下载地址不应访问源站，实际%d次", originCalls)
	}
}

func TestCOSWithoutCDNRejectsDownloads(t *testing.T) {
	st, err := NewS3(context.Background(), S3Config{Region: "ap-hongkong", Bucket: "test", Endpoint: "https://cos.ap-hongkong.myqcloud.com", AccessKeyID: "test", SecretAccessKey: "test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SignGet(context.Background(), "a.zip", SignOptions{ForceS3: true}); err == nil {
		t.Fatal("COS缺少CDN时仍签发直出地址")
	}
	if r, err := st.Open(context.Background(), "a.zip"); err == nil {
		r.Close()
		t.Fatal("COS 缺少 CDN 时仍读取正文")
	}
}

// 假CDN用于验证服务器读流也必须经CDN，不能回源SDK读取或跟随源站重定向。
type readTestCDN struct{ base string }

func (c readTestCDN) Domain() string                      { return strings.TrimPrefix(c.base, "http://") }
func (c readTestCDN) KeyPairID() string                   { return "" }
func (c readTestCDN) Provider() string                    { return "edgeone" }
func (c readTestCDN) URL(key string, q url.Values) string { return c.base + "/" + key }
func (c readTestCDN) Sign(key string, q url.Values, _ time.Time) (string, error) {
	return c.URL(key, q), nil
}
func (c readTestCDN) SignPrefix(string, time.Time) (string, string, error) {
	return "", "", ErrUnsupported
}

func TestEdgeOneServerReadAndRedirect(t *testing.T) {
	originCalls, cdnCalls := 0, 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { originCalls++; w.Write([]byte("origin")) }))
	defer origin.Close()
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnCalls++
		if strings.HasSuffix(r.URL.Path, "redirect") {
			http.Redirect(w, r, origin.URL, 302)
			return
		}
		if strings.HasSuffix(r.URL.Path, "bad-range") {
			w.Header().Set("Content-Range", "bytes 0-2/6")
			w.WriteHeader(206)
			w.Write([]byte("abc"))
			return
		}
		if r.Header.Get("Range") != "bytes=2-4" {
			t.Errorf("Range丢失: %s", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", "bytes 2-4/6")
		w.WriteHeader(206)
		w.Write([]byte("cde"))
	}))
	defer cdn.Close()
	st, e := NewS3(context.Background(), S3Config{Region: "test", Bucket: "test", Endpoint: origin.URL, AccessKeyID: "test", SecretAccessKey: "test"}, readTestCDN{cdn.URL})
	if e != nil {
		t.Fatal(e)
	}
	r, e := st.OpenRange(context.Background(), "asset", 2, 3)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "cde" || cdnCalls != 1 || originCalls != 0 {
		t.Errorf("未经CDN正确读取: %q cdn=%d origin=%d", b, cdnCalls, originCalls)
	}
	r, e = st.Open(context.Background(), "redirect")
	if e == nil {
		r.Close()
		t.Error("不能跟随COS直出重定向")
	}
	if originCalls != 0 {
		t.Errorf("访问了源站%d次", originCalls)
	}
	if r, err := st.OpenRange(context.Background(), "bad-range", 2, 3); err == nil {
		r.Close()
		t.Fatal("必须拒绝错误的 Content-Range")
	}
}
