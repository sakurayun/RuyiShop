package handler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// 应用（OAuth 令牌）只能用上传接口传头像；其它场景在碰到存储之前就被拒绝。
func TestFileUploadViaOAuthOnlyAvatar(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("scene", "mall-attachment")
	fw, _ := mw.CreateFormFile("file", "a.zip")
	_, _ = fw.Write([]byte("PK"))
	_ = mw.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/files", &body)
	c.Request.Header.Set("Content-Type", mw.FormDataContentType())
	c.Set(middleware.CtxIsOAuth, true)
	(&FileHandler{}).Upload(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestWriteNativeErrDeviceLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeNativeErr(c, &service.NativeDeviceLimitError{Ticket: "pso_lt_x", MaxDevices: 2, Devices: []service.NativeDeviceView{{ID: 7, DeviceName: "家里"}}})
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d", w.Code)
	}
	var got struct {
		Code int `json:"code"`
		Data struct {
			Ticket  string `json:"login_ticket"`
			Max     int    `json:"max_devices"`
			Devices []struct {
				ID uint `json:"id"`
			} `json:"devices"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Code != response.CodeDeviceLimit || got.Data.Ticket != "pso_lt_x" || got.Data.Max != 2 || len(got.Data.Devices) != 1 || got.Data.Devices[0].ID != 7 {
		t.Fatalf("body %s", w.Body.String())
	}
}

func TestWriteLoginErrLocked(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeNativeErr(c, &service.LoginLockedError{RetryAfter: 120})
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "120" {
		t.Fatalf("status=%d retry=%q", w.Code, w.Header().Get("Retry-After"))
	}
	var got response.Body
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.Code != response.CodeLoginLocked {
		t.Fatalf("code=%d", got.Code)
	}

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	writeNativeErr(c, service.ErrOAuthNativeDisabled)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusForbidden || got.Code != response.CodeNativeLoginDisabled {
		t.Fatalf("disabled: status=%d code=%d", w.Code, got.Code)
	}
}
