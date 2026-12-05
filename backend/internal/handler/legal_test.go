package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/legal"
	"github.com/pointshop/backend/internal/service"
)

// 没有后台配置（settings 为 nil）时正文为空：200，markdown / html 为空串，empty=true，版本为空串。
func TestLegalDocServesDefaults(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewLegal(service.NewLegal(nil))
	r := gin.New()
	r.GET("/api/v1/legal/:doc", h.Get)
	for _, key := range legal.Keys {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/legal/"+key, nil))
		var body struct {
			Code int                  `json:"code"`
			Data service.LegalDocView `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK || body.Code != 0 {
			t.Fatalf("%s: status=%d err=%v", key, w.Code, err)
		}
		if body.Data.Version != "" || body.Data.HTML != "" || body.Data.Markdown != "" || !body.Data.Empty || body.Data.Customized || body.Data.Title == "" {
			t.Fatalf("%s: %+v", key, body.Data.Title)
		}
		if w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s: edits must show at once, got Cache-Control %q", key, w.Header().Get("Cache-Control"))
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/legal/nope", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown doc: %d", w.Code)
	}
}
