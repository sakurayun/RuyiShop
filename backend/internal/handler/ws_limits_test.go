package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gjwt "github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"

	"github.com/pointshop/backend/internal/config"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/ws"
)

const wsTestSecret = "ws-limits-test-secret-0123456789abcdef"

func wsTestServer(t *testing.T, hub *ws.Hub) string {
	t.Helper()
	if applog.L == nil {
		applog.Init("test")
	}
	gin.SetMode(gin.TestMode)
	h := &WSHandler{jm: jwt.New(config.JWT{Secret: wsTestSecret, AccessTTLMin: 15, RefreshTTLHour: 1}), hub: hub}
	r := gin.New()
	r.GET("/ws", h.Connect)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

// wsTestToken 签一个访问令牌；ttl 可以短到秒级（jwt.Manager 只能按分钟签）。
func wsTestToken(t *testing.T, uid uint, ttl time.Duration) string {
	t.Helper()
	now := time.Now()
	tok, err := gjwt.NewWithClaims(gjwt.SigningMethodHS256, &jwt.Claims{UserID: uid, Username: "u", Type: jwt.TypeAccess,
		RegisteredClaims: gjwt.RegisteredClaims{IssuedAt: gjwt.NewNumericDate(now), ExpiresAt: gjwt.NewNumericDate(now.Add(ttl)),
			Subject: "pointshop"}}).SignedString([]byte(wsTestSecret))
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func wsDial(t *testing.T, url, token string) (*websocket.Conn, int) {
	t.Helper()
	d := websocket.Dialer{HandshakeTimeout: 3 * time.Second, Subprotocols: []string{realtimeProtocol, bearerPrefix + token}}
	conn, resp, err := d.Dial(url, nil)
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, http.StatusSwitchingProtocols
}

func waitCount(hub *ws.Hub, uid uint, want int) int {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hub.Count(uid) == want {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return hub.Count(uid)
}

// NV-57：每用户、全站连接数有上限，超出的握手直接 429（不升级）。
func TestWSConnectionCaps(t *testing.T) {
	hub := ws.NewHubWithLimits(3, 4)
	url := wsTestServer(t, hub)
	tok42 := wsTestToken(t, 42, time.Hour)
	for i := 0; i < 3; i++ {
		if _, code := wsDial(t, url, tok42); code != http.StatusSwitchingProtocols {
			t.Fatalf("conn %d status %d", i, code)
		}
	}
	if _, code := wsDial(t, url, tok42); code != http.StatusTooManyRequests {
		t.Fatalf("per-user cap not enforced: status %d", code)
	}
	if n := waitCount(hub, 42, 3); n != 3 {
		t.Fatalf("hub holds %d connections for user 42", n)
	}
	tok43 := wsTestToken(t, 43, time.Hour)
	if _, code := wsDial(t, url, tok43); code != http.StatusSwitchingProtocols {
		t.Fatalf("other user status %d", code)
	}
	if _, code := wsDial(t, url, tok43); code != http.StatusTooManyRequests {
		t.Fatalf("global cap not enforced: status %d", code)
	}
}

func expectServerClose(t *testing.T, conn *websocket.Conn, code int) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != code {
			t.Fatalf("expected close %d, got %v", code, err)
		}
		return
	}
}

// NV-57：令牌到期时服务端关闭连接；连接断开后名额释放。
func TestWSClosesWhenTokenExpires(t *testing.T) {
	hub := ws.NewHubWithLimits(1, 10)
	url := wsTestServer(t, hub)
	conn, code := wsDial(t, url, wsTestToken(t, 44, 1500*time.Millisecond))
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("status %d", code)
	}
	expectServerClose(t, conn, ws.CloseSessionExpired)
	if n := waitCount(hub, 44, 0); n != 0 {
		t.Fatalf("expired connection still registered: %d", n)
	}
	if _, code := wsDial(t, url, wsTestToken(t, 44, time.Hour)); code != http.StatusSwitchingProtocols {
		t.Fatalf("slot not released after close: status %d", code)
	}
}

// NV-57：会话复核（登出拉黑、改密 / 禁用使 token_version 变化）判定失效的连接被服务端关闭。
func TestWSRevalidatorClosesRevokedSessions(t *testing.T) {
	hub := ws.NewHubWithLimits(5, 10)
	url := wsTestServer(t, hub)
	keep, _ := wsDial(t, url, wsTestToken(t, 46, time.Hour))
	revoked, _ := wsDial(t, url, wsTestToken(t, 45, time.Hour))
	if n := waitCount(hub, 45, 1); n != 1 {
		t.Fatalf("connection not registered: %d", n)
	}
	hub.StartRevalidator(50*time.Millisecond, func(cs []*ws.Client) []*ws.Client {
		var out []*ws.Client
		for _, c := range cs {
			if c.UserID == 45 {
				out = append(out, c)
			}
		}
		return out
	})
	expectServerClose(t, revoked, ws.CloseSessionRevoked)
	if hub.Count(46) != 1 {
		t.Fatal("valid session closed")
	}
	_ = keep
}
