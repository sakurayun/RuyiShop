package middleware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/pointshop/backend/internal/logger"
)

func TestConcurrencyGate(t *testing.T) {
	ctx := context.Background()
	g := NewConcurrencyGate(2, 1, 50*time.Millisecond)

	r1, err := g.Acquire(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	// 同一用户第二个：立即按用户拒绝
	if _, err := g.Acquire(ctx, 1); !errors.Is(err, ErrGateUserBusy) {
		t.Fatalf("second slot for same user err = %v", err)
	}
	r2, err := g.Acquire(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	// 全站已满：等待超时后拒绝，且不占用户名额
	start := time.Now()
	if _, err := g.Acquire(ctx, 3); !errors.Is(err, ErrGateBusy) || time.Since(start) < 40*time.Millisecond {
		t.Fatalf("global full err = %v after %v", err, time.Since(start))
	}
	// 排队中有名额空出来就拿到
	done := make(chan error, 1)
	go func() {
		rel, err := g.Acquire(ctx, 3)
		if err == nil {
			rel()
		}
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	r1()
	r1() // 重复释放无副作用
	if err := <-done; err != nil {
		t.Fatalf("queued acquire err = %v", err)
	}
	r2()
	// 全部释放后同一用户又可以拿
	r3, err := g.Acquire(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	r3()
	if len(g.slots) != 0 || len(g.inUse) != 0 {
		t.Fatalf("leaked slots=%d users=%v", len(g.slots), g.inUse)
	}

	// 中间件：每用户超限 429，全站繁忙 503
	gin.SetMode(gin.TestMode)
	mg := NewConcurrencyGate(1, 1, 0)
	hold, _ := mg.Acquire(ctx, 7)
	r := gin.New()
	r.GET("/x", func(c *gin.Context) { c.Set(CtxUserID, uint(7)); c.Next() }, mg.Middleware(), func(c *gin.Context) { c.Status(200) })
	r.GET("/y", func(c *gin.Context) { c.Set(CtxUserID, uint(8)); c.Next() }, mg.Middleware(), func(c *gin.Context) { c.Status(200) })
	for path, want := range map[string]int{"/x": http.StatusTooManyRequests, "/y": http.StatusServiceUnavailable} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("%s = %d, want %d", path, w.Code, want)
		}
	}
	hold()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/y", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("after release = %d", w.Code)
	}
}

// NV-53：otelgin 把 c.Request 换成副本，handler 解析 multipart 落盘的临时文件 net/http 不会删。
// 全局 MultipartCleanup 在请求结束后删掉它们（handler 正常返回、提前拒绝、panic 都一样）。
func TestMultipartCleanupRemovesSpilledTempFiles(t *testing.T) {
	tmp := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, tmp)
	}
	if !strings.EqualFold(filepath.Clean(os.TempDir()), filepath.Clean(tmp)) {
		t.Skipf("os.TempDir() = %s, cannot redirect", os.TempDir())
	}
	logger.Init("test") // Recover 记日志要用
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.MaxMultipartMemory = 1 << 10 // 超过 1 KiB 的文件段落盘
	r.Use(Recover(), MultipartCleanup())
	r.Use(otelgin.Middleware("test"))
	r.POST("/form", func(c *gin.Context) {
		_ = c.PostForm("grant_type") // 像 /oauth/token 一样先解析表单，再拒绝
		c.String(http.StatusUnauthorized, "nope")
	})
	r.POST("/file", func(c *gin.Context) {
		fh, err := c.FormFile("file")
		if err != nil {
			c.String(http.StatusBadRequest, err.Error())
			return
		}
		f, _ := fh.Open()
		n, _ := io.Copy(io.Discard, f)
		_ = f.Close()
		if n != 64<<10 {
			c.String(http.StatusInternalServerError, "short read")
			return
		}
		c.String(http.StatusOK, "ok")
	})
	r.POST("/panic", func(c *gin.Context) {
		_ = c.PostForm("x")
		panic("boom")
	})
	srv := httptest.NewServer(r)
	defer srv.Close()

	for path, want := range map[string]int{"/form": 401, "/file": 200, "/panic": 500} {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("grant_type", "client_credentials")
		part, _ := mw.CreateFormFile("file", "big.bin")
		_, _ = part.Write(bytes.Repeat([]byte("x"), 64<<10))
		_ = mw.Close()
		resp, err := http.Post(srv.URL+path, mw.FormDataContentType(), &body)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s status = %d, want %d", path, resp.StatusCode, want)
		}
		left, _ := filepath.Glob(filepath.Join(tmp, "multipart-*"))
		if len(left) != 0 {
			t.Fatalf("%s left temp files: %v", path, left)
		}
	}
}
