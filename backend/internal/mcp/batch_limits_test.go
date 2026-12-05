package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func batchBody(n int, method string) []byte {
	msgs := make([]map[string]any, n)
	for i := range msgs {
		msgs[i] = map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": method}
	}
	b, _ := json.Marshal(msgs)
	return b
}

func postBatch(t *testing.T, s *Server, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/mcp", s.handle)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

// NV-58：批量请求超过上限整批拒绝，一条都不执行。
func TestMCPBatchTooLargeRejected(t *testing.T) {
	var charged int
	prev := chargeMessage
	chargeMessage = func(*gin.Context) bool { charged++; return true }
	t.Cleanup(func() { chargeMessage = prev })
	s := &Server{byName: map[string]*Tool{}}

	w := postBatch(t, s, batchBody(mcpMaxBatch+1, "ping"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	var resp rpcResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error == nil || resp.Error.Code != codeInvalidRequest {
		t.Fatalf("expected -32600, got %s", w.Body.String())
	}
	if charged != 0 {
		t.Fatalf("rejected batch charged %d messages", charged)
	}

	w = postBatch(t, s, batchBody(mcpMaxBatch, "ping"))
	var out []rpcResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out) != mcpMaxBatch {
		t.Fatalf("batch at limit: %d %s", w.Code, w.Body.String())
	}
}

// NV-58：每条消息都计入限流（第 1 条由路由上的 RateLimitByUser 计）；超限的消息回错误、不执行。
func TestMCPBatchChargesEveryMessage(t *testing.T) {
	budget := 3
	var charged int
	prev := chargeMessage
	chargeMessage = func(*gin.Context) bool { charged++; budget--; return budget >= 0 }
	t.Cleanup(func() { chargeMessage = prev })
	s := &Server{byName: map[string]*Tool{}}

	w := postBatch(t, s, batchBody(6, "ping"))
	var out []rpcResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out) != 6 {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	if charged != 5 {
		t.Fatalf("charged %d messages, want 5", charged)
	}
	for i, r := range out {
		limited := r.Error != nil && r.Error.Code == codeRateLimited
		if (i >= 4) != limited {
			t.Fatalf("message %d: limited=%v (%+v)", i, limited, r.Error)
		}
	}
}

// NV-58：响应总大小封顶；超出后其余消息返回错误而不执行。
func TestMCPBatchResponseSizeCap(t *testing.T) {
	prevCharge, prevMax := chargeMessage, mcpMaxResponseBytes
	chargeMessage = func(*gin.Context) bool { return true }
	t.Cleanup(func() { chargeMessage, mcpMaxResponseBytes = prevCharge, prevMax })
	s := &Server{byName: map[string]*Tool{}}

	one := postBatch(t, s, batchBody(1, "initialize"))
	single := one.Body.Len()
	mcpMaxResponseBytes = single*3 + 16

	w := postBatch(t, s, batchBody(10, "initialize"))
	if w.Body.Len() > mcpMaxResponseBytes+1 {
		t.Fatalf("response %d bytes exceeds cap %d", w.Body.Len(), mcpMaxResponseBytes)
	}
	var out []rpcResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out) != 10 {
		t.Fatalf("status %d body %.200s", w.Code, w.Body.String())
	}
	tooLarge := 0
	for _, r := range out {
		if r.Error != nil && r.Error.Code == codeResponseTooLarge {
			tooLarge++
		}
	}
	if tooLarge == 0 || out[0].Error != nil {
		t.Fatalf("expected leading results then size errors, got %d errors", tooLarge)
	}
}
