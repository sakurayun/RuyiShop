package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// CSP 要单独放行媒体：后台预览视频用 blob: 地址，文件签名直链在 CDN 域名上；只靠 default-src 'self' 时 <video> 会被拦。
func TestSecurityHeadersAllowMedia(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SecurityHeaders())
	r.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	csp := w.Header().Get("Content-Security-Policy")
	var media string
	for _, d := range strings.Split(csp, ";") {
		if d = strings.TrimSpace(d); strings.HasPrefix(d, "media-src ") {
			media = d
		}
	}
	for _, want := range []string{"'self'", "blob:", "https:"} {
		if !strings.Contains(media, want) {
			t.Fatalf("media-src %q lacks %s (csp: %s)", media, want, csp)
		}
	}
}
