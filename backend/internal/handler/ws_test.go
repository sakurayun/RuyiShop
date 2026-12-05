package handler

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/pointshop/backend/internal/config"
)

func TestWSOriginCheckerRejectsUntrustedOrigins(t *testing.T) {
	check := NewWSOriginChecker(config.CORS{
		AllowOrigins:        []string{"https://shop.example.test"},
		AllowOriginPatterns: []string{"http://localhost:*"},
	})

	if !check(&http.Request{Header: http.Header{"Origin": []string{"https://shop.example.test"}}}) {
		t.Fatal("expected exact trusted origin to be accepted")
	}
	if !check(&http.Request{Header: http.Header{"Origin": []string{"http://localhost:5173"}}}) {
		t.Fatal("expected localhost pattern to be accepted")
	}
	if check(&http.Request{Header: http.Header{"Origin": []string{"https://evil.example"}}}) {
		t.Fatal("expected untrusted origin to be rejected")
	}
}

func TestWebSocketTokenComesFromProtocolOnly(t *testing.T) {
	req := &http.Request{
		Header: http.Header{"Sec-Websocket-Protocol": []string{"pointshop.realtime, bearer.test-token"}},
	}
	if got := websocketBearerToken(req); got != "test-token" {
		t.Fatalf("expected protocol bearer token, got %q", got)
	}

	req.URL = mustParseURL(t, "https://shop.example.test/ws?token=legacy")
	if got := websocketBearerToken(req); got != "test-token" {
		t.Fatalf("query token must not override protocol token, got %q", got)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
