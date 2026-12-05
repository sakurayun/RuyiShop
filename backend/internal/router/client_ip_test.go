package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
)

func clientIPOf(t *testing.T, app config.App, remote, xff string) string {
	t.Helper()
	if logger.L == nil {
		logger.Init("dev")
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if err := ConfigureClientIP(r, app); err != nil {
		t.Fatal(err)
	}
	r.GET("/ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	req := httptest.NewRequest(http.MethodGet, "/ip", nil)
	req.RemoteAddr = remote
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Body.String()
}

func TestTrustedProxiesStopXFFSpoofing(t *testing.T) {
	app := config.App{TrustedProxies: []string{"10.0.0.0/8"}}
	// 客户端直连、自带伪造的 XFF：不采信。
	if ip := clientIPOf(t, app, "203.0.113.9:5000", "1.2.3.4"); ip != "203.0.113.9" {
		t.Fatalf("spoofed XFF accepted: %s", ip)
	}
	// 经入口代理：取代理追加的那一跳（客户端伪造的前缀被忽略）。
	if ip := clientIPOf(t, app, "10.1.2.3:5000", "1.2.3.4, 203.0.113.9"); ip != "203.0.113.9" {
		t.Fatalf("via proxy: %s", ip)
	}
	// Cloudflare 平台头。
	app = config.App{TrustedPlatform: "cloudflare"}
	r := gin.New()
	if err := ConfigureClientIP(r, app); err != nil {
		t.Fatal(err)
	}
	if r.TrustedPlatform != gin.PlatformCloudflare {
		t.Fatalf("platform %q", r.TrustedPlatform)
	}
}
