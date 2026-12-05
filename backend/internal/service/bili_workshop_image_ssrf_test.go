package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pointshop/backend/internal/pkg/httpx"
)

// redirectRT 对白名单主机的第一跳返回 302 到 target，其余请求原样转发给默认 Transport。
type redirectRT struct {
	target string
}

func (rt redirectRT) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Hostname(), "hdslb.com") {
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{rt.target}},
			Body: http.NoBody, Request: r}, nil
	}
	return http.DefaultTransport.RoundTrip(r)
}

// NV-47：B 站图片转存的每一跳重定向都要重新校验图片主机白名单，不能被白名单主机 302 到内网。
func TestWorkshopImageRedirectRevalidatesAllowlist(t *testing.T) {
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("\x89PNG\r\n\x1a\n"))
	}))
	defer internal.Close()

	for _, target := range []string{internal.URL + "/latest/meta-data", "http://i0.hdslb.com/downgrade.png", "https://evil.example/a.png"} {
		c := newWorkshopClient()
		c.imageHTTP.Transport = redirectRT{target: target}
		_, _, err := c.image(context.Background(), "https://i0.hdslb.com/bfs/mall/a.png")
		if err == nil {
			t.Fatalf("redirect to %s must be refused", target)
		}
		if strings.Contains(err.Error(), "HTTP") || strings.Contains(err.Error(), "image/") {
			t.Fatalf("error must not leak the redirect target's status / type: %v", err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("internal server received %d requests, want 0", n)
	}

	// 白名单内的重定向仍然允许。
	if err := workshopImageRedirect(httptest.NewRequest("GET", "https://i1.hdslb.com/b.png", nil), nil); err != nil {
		t.Fatalf("allowlisted redirect refused: %v", err)
	}
}

// 图片客户端在拨号时拒绝环回 / 内网地址（httpx.NewSafeClient）。
func TestWorkshopImageClientBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("loopback server must not be reached")
	}))
	defer srv.Close()
	c := newWorkshopClient()
	resp, err := c.imageHTTP.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("image client reached a loopback address")
	}
	if !errors.Is(err, httpx.ErrBlockedAddress) {
		t.Fatalf("want ErrBlockedAddress, got %v", err)
	}
}
