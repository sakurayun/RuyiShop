package handler

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/pkg/jwt"
	rds "github.com/pointshop/backend/internal/redis"
)

// NV-48：/ws、/files/:ref 的可选登录与应用更新接口在查黑名单和解析之前拒绝超长令牌。
func TestHandlerBearerLengthCap(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			c.Close()
		}
	}()
	prev := rds.Client
	rds.Client = goredis.NewClient(&goredis.Options{Addr: ln.Addr().String(), DialTimeout: 300 * time.Millisecond,
		ReadTimeout: 300 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() {
		rds.Client.Close()
		rds.Client = prev
		ln.Close()
	})

	jm := jwt.New(config.JWT{Secret: "dummy-test-secret-0123456789abcdef", AccessTTLMin: 5, RefreshTTLHour: 1})
	long := strings.Repeat(".", jwt.MaxTokenLen+1)

	// /ws：令牌放在 Sec-WebSocket-Protocol。
	ws := NewWS(jm)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/ws", nil)
	c.Request.Header.Set("Sec-WebSocket-Protocol", bearerPrefix+long)
	ws.Connect(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("ws: status %d, want 401", w.Code)
	}

	// /files/:ref 的可选登录。
	fh := &FileHandler{jm: jm}
	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/files/x", nil)
	c.Request.Header.Set("Authorization", "Bearer "+long)
	if uid := fh.bindOptionalBearer(c); uid != 0 {
		t.Fatalf("files: oversized token bound uid %d", uid)
	}

	// 应用授权 / 更新接口。
	ah := &MallAppHandler{jwt: jm}
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/apps/x/license", nil)
	c.Request.Header.Set("Authorization", "Bearer "+long)
	if _, _, ok := ah.parseUpdaterAuth(c); ok || w.Code != http.StatusUnauthorized {
		t.Fatalf("updater: ok=%v status=%d, want 401", ok, w.Code)
	}

	if n := conns.Load(); n != 0 {
		t.Fatalf("oversized tokens reached the blacklist lookup (%d redis connections)", n)
	}

	// 对照：短的无效令牌会查黑名单。
	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/files/x", nil)
	c.Request.Header.Set("Authorization", "Bearer e30.e30.c2ln") // 形状像 JWT 的无效令牌（拆不开的值不会去查黑名单）
	fh.bindOptionalBearer(c)
	if conns.Load() == 0 {
		t.Fatal("control request did not reach redis; the counting listener is not wired")
	}
}
