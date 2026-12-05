package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/service"
)

// NV-09：OAuth 访问令牌与个人访问令牌的请求上下文都带委托标记，网页登录不带。
func TestTokenContextsMarkDelegated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/api/v1/x", nil)
		return c
	}

	web := newCtx()
	web.Set(CtxUserID, uint(1))
	if service.IsDelegated(web.Request.Context()) {
		t.Fatal("web session must not be delegated")
	}

	oauth := newCtx()
	setOAuthContext(oauth, "pso_x", &service.OAuthAccess{UserID: 1, ClientID: "c", Scopes: []string{"user:update"}})
	if !service.IsDelegated(oauth.Request.Context()) {
		t.Fatal("oauth access token request must be delegated")
	}

	pat := newCtx()
	SetPATContext(pat, "psk_x", &service.ApiTokenAccess{UserID: 1, TokenID: 2, Scopes: []string{"mall:product:write"}})
	if !service.IsDelegated(pat.Request.Context()) {
		t.Fatal("personal access token request must be delegated")
	}

	// 没有 Request 的上下文（单测里手工构造）不应 panic。
	bare, _ := gin.CreateTestContext(httptest.NewRecorder())
	MarkDelegated(bare)
}
