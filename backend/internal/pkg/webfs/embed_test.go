package webfs

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// firstLargeJS 在嵌入产物里找一个够大的 JS chunk；本地没构建前端时跳过。
func firstLargeJS(t *testing.T) (string, []byte) {
	t.Helper()
	if !HasContent() {
		t.Skip("dist 为空（未构建前端）")
	}
	root, _ := sub()
	var name string
	var raw []byte
	_ = fs.WalkDir(root, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name != "" || !strings.HasSuffix(p, ".js") {
			return nil
		}
		b, _ := fs.ReadFile(root, p)
		if len(b) > 8*1024 {
			name, raw = p, b
		}
		return nil
	})
	if name == "" {
		t.Skip("没有足够大的 JS 产物")
	}
	return name, raw
}

func TestMountSPAGzipsAssets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	name, raw := firstLargeJS(t)
	r := gin.New()
	MountSPA(r)

	req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("code=%d encoding=%q", w.Code, w.Header().Get("Content-Encoding"))
	}
	if w.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("headers %+v", w.Header())
	}
	if w.Body.Len() >= len(raw) {
		t.Fatalf("gzip not smaller: %d >= %d", w.Body.Len(), len(raw))
	}
	zr, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if !bytes.Equal(got, raw) {
		t.Fatal("decompressed body differs from original")
	}

	// 不接受 gzip 的客户端拿原文。
	req = httptest.NewRequest(http.MethodGet, "/"+name, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), raw) {
		t.Fatal("plain request should get identity body")
	}
}

func TestWantsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"gzip, deflate, br": true,
		"br":                false,
		"gzip;q=0":          false,
		"":                  false,
	} {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Request.Header.Set("Accept-Encoding", header)
		if got := wantsGzip(c); got != want {
			t.Fatalf("%q: got %v want %v", header, got, want)
		}
	}
}
