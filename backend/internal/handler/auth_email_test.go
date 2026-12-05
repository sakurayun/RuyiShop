package handler

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/mailcode"
	"github.com/pointshop/backend/internal/service"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmailHTTPContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := service.NewAuth(nil, nil)
	h := NewAuth(svc, nil)
	r := gin.New()
	r.GET("/config", h.EmailConfig)
	r.POST("/send", h.SendEmailCode)
	r.POST("/register", h.RegisterEmail)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/config", "", 200},
		{"POST", "/send", `{"email":"bad"}`, 400},
		{"POST", "/send", `{"email":"test@example.com"}`, 400},
		{"POST", "/register", `{`, 400},
		{"POST", "/register", `{"email":"test@example.com","username":"owl_test","code":"123456","password":"test-password","agree_terms":true}`, 400},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s got %d: %s", tc.path, w.Code, w.Body.String())
		}
	}
	h.SetSMTP(mailcode.Config{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender", From: "sender@example.com", Password: "do-not-expose"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/config", nil))
	var body struct {
		Data struct {
			Enabled bool `json:"email_register_enabled"`
			Resend  int  `json:"resend_seconds"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Data.Enabled || body.Data.Resend != 60 || strings.Contains(w.Body.String(), "do-not-expose") || strings.Contains(w.Body.String(), "smtp.example.com") {
		t.Fatal("invalid public configuration")
	}
}
