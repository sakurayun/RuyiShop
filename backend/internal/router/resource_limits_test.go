package router

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/handler"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/service"
)

// NV-63：匿名的前端水印登记接口——请求体上限 4 KiB；每 IP 每分钟 30 次（需要 Redis，REDIS_TEST_ADDR 未设置时跳过这一段）；
// 登记记录保留 90 天，过期的由清理任务删除。走完整路由与中间件。
func TestPageWatermarkRegisterLimits(t *testing.T) {
	db := newRouterTestDB(t, "router_pwm")
	svc := service.NewPageWatermark(db)
	d := Deps{
		DB:            db,
		JWT:           jwt.New(config.JWT{Secret: "local-router-limits-test-only-secret", AccessTTLMin: 30, RefreshTTLHour: 1}),
		OAuthSvc:      service.NewOAuth(db, config.OAuth{}),
		ApiTokenSvc:   service.NewApiToken(db),
		PageWatermark: handler.NewPageWatermark(svc, db),
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, d, config.CORS{}, nil, false)

	ip := fmt.Sprintf("10.%d.%d.%d", rand.Intn(250)+1, rand.Intn(250)+1, rand.Intn(250)+1)
	register := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/watermark/page/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = ip + ":40000"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	token := func() string { return fmt.Sprintf("%016x%016x", rand.Uint64(), rand.Uint64()) }

	// 超过 4 KiB 的请求体直接 413，不写库
	big := fmt.Sprintf(`{"token":%q,"guest_id":"g","page":%q}`, token(), strings.Repeat("/p", 3000))
	if code := register(big); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d", code)
	}
	var n int64
	db.Model(&model.PageWatermarkAudit{}).Count(&n)
	if n != 0 {
		t.Fatalf("oversized body wrote %d rows", n)
	}
	if code := register(fmt.Sprintf(`{"token":%q,"guest_id":"g","page":"/mall"}`, token())); code != http.StatusOK {
		t.Fatalf("normal register status = %d", code)
	}

	// 保留期：90 天前的行被清理，近期的保留
	now := time.Now()
	for i, age := range []time.Duration{91 * 24 * time.Hour, 200 * 24 * time.Hour, 89 * 24 * time.Hour} {
		row := model.PageWatermarkAudit{Token: fmt.Sprintf("aged%012d", i), IsGuest: true}
		row.CreatedAt = now.Add(-age)
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := svc.PurgeExpired(context.Background(), now.Add(-service.PageWatermarkRetention))
	if err != nil || deleted != 2 {
		t.Fatalf("purge = %d %v", deleted, err)
	}
	db.Model(&model.PageWatermarkAudit{}).Count(&n)
	if n != 2 {
		t.Fatalf("rows after purge = %d, want 2", n)
	}

	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Log("REDIS_TEST_ADDR unset: per-IP rate limit not exercised")
		return
	}
	c := goredis.NewClient(&goredis.Options{Addr: addr, Password: os.Getenv("REDIS_TEST_PASSWORD")})
	prev := rds.Client
	rds.Client = c
	t.Cleanup(func() {
		c.Del(context.Background(), "pointshop:rl:ip:watermark-page-register:"+ip)
		c.Close()
		rds.Client = prev
	})
	ok := 0
	for i := 0; i < pageWatermarkRegisterPerMinute+5; i++ {
		switch code := register(fmt.Sprintf(`{"token":%q}`, token())); code {
		case http.StatusOK:
			ok++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("register #%d status = %d", i, code)
		}
	}
	if ok != pageWatermarkRegisterPerMinute {
		t.Fatalf("accepted %d registrations in a minute, want %d", ok, pageWatermarkRegisterPerMinute)
	}
}
