package middleware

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

// countingRedis 指向一个只记录连接次数的本地监听：查黑名单就会连上来。
func countingRedis(t *testing.T) *atomic.Int32 {
	t.Helper()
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
	return &conns
}

// NV-48：超过 8 KiB 的 Bearer 令牌在查黑名单（Redis EXISTS 整个值）和解析之前就被拒绝。
func TestBearerLengthCapBeforeBlacklistAndParse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	conns := countingRedis(t)
	jm := jwt.New(config.JWT{Secret: "dummy-test-secret-0123456789abcdef", AccessTTLMin: 5, RefreshTTLHour: 1})
	long := strings.Repeat(".", jwt.MaxTokenLen+1)

	chains := map[string]gin.HandlerFunc{
		"AuthRequired":      AuthRequired(jm),
		"OptionalAuth":      OptionalAuth(jm),
		"OAuthOrJWTWithPAT": OAuthOrJWTWithPAT(jm, nil, nil, nil),
	}
	for name, mw := range chains {
		r := gin.New()
		r.GET("/x", mw, func(c *gin.Context) {
			if _, ok := c.Get(CtxUserID); ok {
				t.Errorf("%s: oversized token authenticated", name)
			}
			c.Status(http.StatusNoContent)
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+long)
		r.ServeHTTP(w, req)
		if name == "OptionalAuth" {
			if w.Code != http.StatusNoContent {
				t.Errorf("%s: status %d, want pass-through as anonymous", name, w.Code)
			}
		} else if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, w.Code)
		}
	}
	if n := conns.Load(); n != 0 {
		t.Fatalf("oversized tokens reached the blacklist lookup (%d redis connections)", n)
	}

	// 对照：短的无效令牌仍会查黑名单（证明上面的计数确实能看到 Redis 访问）。
	r := gin.New()
	r.GET("/x", AuthRequired(jm), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer e30.e30.c2ln") // 形状像 JWT 的无效令牌（拆不开的值不会去查黑名单）
	r.ServeHTTP(httptest.NewRecorder(), req)
	if conns.Load() == 0 {
		t.Fatal("control request did not reach redis; the counting listener is not wired")
	}
}

// /oauth/token、/oauth/revoke 的请求体上限。
func TestMaxBodyBytes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/token", MaxBodyBytes(64<<10), func(c *gin.Context) {
		c.String(http.StatusOK, c.PostForm("grant_type"))
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader("grant_type=x&pad="+strings.Repeat("a", 70<<10)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: status %d, want 413", w.Code)
	}

	// 未声明长度（分块）：读超过上限后表单解析失败，拿不到参数。
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/token", strings.NewReader("grant_type=x&pad="+strings.Repeat("a", 70<<10)))
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	if w.Body.String() == "x" {
		t.Fatal("chunked oversized body was parsed")
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/token", strings.NewReader("grant_type=authorization_code"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "authorization_code" {
		t.Fatalf("small body: %d %q", w.Code, w.Body.String())
	}
}
