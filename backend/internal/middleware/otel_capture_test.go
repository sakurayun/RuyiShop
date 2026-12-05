package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/pointshop/backend/internal/pkg/response"
)

const testPAT = "psk_TESTONLY_plaintext_pat_value"

// NV-05：创建 PAT 的返回体形状 {code,msg,data:{token:{…},plain:"psk_…"}}，脱敏后不能再含明文；
// 统一响应体的数字 code 保留。
func TestRedactResponseBodyDropsPATPlaintext(t *testing.T) {
	body := `{"code":0,"msg":"ok","data":{"token":{"id":7,"name":"ci","prefix":"psk_TEST"},"plain":"` + testPAT + `"}}`
	out := redactResponseBody("application/json; charset=utf-8", body)
	if strings.Contains(out, testPAT) {
		t.Fatalf("plaintext PAT survived redaction: %s", out)
	}
	if !strings.Contains(out, `"code":0`) {
		t.Fatalf("envelope code should be kept: %s", out)
	}
	// 截断（非法 JSON）时走正则兜底，被截断的值同样要抹掉；开头的数字业务码保留。
	truncated := body[:len(body)-10]
	out = redactResponseBody("application/json", truncated)
	if strings.Contains(out, "psk_TESTONLY") {
		t.Fatalf("truncated body leaks PAT: %s", out)
	}
	if !strings.HasPrefix(out, `{"code":0,`) {
		t.Fatalf("envelope code should be kept in the fallback path: %s", out)
	}
	// 兜底路径里，信封以外的数字型敏感值（如数字验证码）同样要抹掉。
	numeric := `{"code":40001,"msg":"x","data":{"otp":918273,"code":564738,"note":"tru`
	out = redactResponseBody("application/json", numeric)
	if strings.Contains(out, "918273") || strings.Contains(out, "564738") {
		t.Fatalf("numeric secret leaked in truncated response: %s", out)
	}
	if !strings.HasPrefix(out, `{"code":40001,`) {
		t.Fatalf("envelope error code should be kept: %s", out)
	}
}

// 表单体解析出错（截断在 %XX 中间、带分号）时不能退回 JSON 正则——那样 a=b 形式的凭据会原样留下。
func TestRedactFormBodyOnParseError(t *testing.T) {
	for _, form := range []string{
		"grant_type=authorization_code&code=TESTONLY-authcode&client_secret=TESTONLY-cs&redirect_uri=x%2",
		"grant_type=refresh_token&refresh_token=TESTONLY-rt;x=1&client_secret=TESTONLY-cs&code=TESTONLY-authcode",
	} {
		out := redactBody("application/x-www-form-urlencoded", form)
		for _, m := range []string{"TESTONLY-authcode", "TESTONLY-cs", "TESTONLY-rt"} {
			if strings.Contains(out, m) {
				t.Fatalf("form body with parse error leaks %s: %s", m, out)
			}
		}
		if !strings.Contains(out, "grant_type=") {
			t.Fatalf("parseable non-secret fields should be kept: %s", out)
		}
	}
}

// 一次性凭据的常见字段名：精确匹配（不误伤 currency_code / order_code）。
func TestRedactBodyExactSecretKeys(t *testing.T) {
	const marker = "TESTONLY-one-time-secret"
	for _, key := range []string{"plain", "token", "secret", "code", "code_verifier", "ticket", "login_ticket",
		"password", "access_token", "refresh_token", "redeem_code", "qrcode_key", "app_code", "private_key"} {
		out := redactBody("application/json", `{"`+key+`":"`+marker+`","currency_code":"CNY","order_code":"PO-1"}`)
		if strings.Contains(out, marker) {
			t.Errorf("key %q not redacted: %s", key, out)
		}
		if !strings.Contains(out, `"currency_code":"CNY"`) || !strings.Contains(out, `"order_code":"PO-1"`) {
			t.Errorf("key %q: non-secret *_code fields must be kept: %s", key, out)
		}
	}
	// 请求体里数字型验证码也要抹掉（只有返回体最外层的数字 code 是错误码）。
	if out := redactBody("application/json", `{"phone":"138","code":123456}`); strings.Contains(out, "123456") {
		t.Fatalf("numeric sms code leaked from request body: %s", out)
	}
	// OAuth 换令牌（form）：code / code_verifier / client_secret 都不能留下。
	form := "grant_type=authorization_code&code=TESTONLY-authcode&code_verifier=TESTONLY-verifier&client_secret=TESTONLY-cs&client_id=psc_x"
	out := redactBody("application/x-www-form-urlencoded", form)
	for _, m := range []string{"TESTONLY-authcode", "TESTONLY-verifier", "TESTONLY-cs"} {
		if strings.Contains(out, m) {
			t.Fatalf("form body leaks %s: %s", m, out)
		}
	}
	if !strings.Contains(out, "client_id=psc_x") {
		t.Fatalf("client_id should be kept: %s", out)
	}
}

// 端到端：挂上 CaptureHTTP（采集开启）跑一个「创建 PAT」形状的接口，检查导出的 span 属性。
func TestCaptureHTTPDoesNotRecordPATPlaintext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	run := func(t *testing.T, optOut bool) map[attribute.Key]attribute.Value {
		t.Helper()
		sr := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
		r := gin.New()
		r.Use(func(c *gin.Context) { // 代替 otelgin：给请求挂一个正在记录的 span
			ctx, span := tp.Tracer("test").Start(c.Request.Context(), "req")
			c.Request = c.Request.WithContext(ctx)
			c.Next()
			span.End()
		})
		r.Use(captureHTTP(func() (bool, int) { return true, 8192 }))
		handlers := []gin.HandlerFunc{func(c *gin.Context) {
			response.OK(c, gin.H{"token": gin.H{"id": 7, "name": "ci"}, "plain": testPAT})
		}}
		if optOut {
			handlers = append([]gin.HandlerFunc{NoBodyCapture()}, handlers...)
		}
		r.POST("/api/v1/me/api-tokens", handlers...)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/me/api-tokens", strings.NewReader(`{"name":"ci","scopes":["mall:shop"]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer TESTONLY-web-jwt")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), testPAT) {
			t.Fatalf("handler response broken: %d", w.Code)
		}
		spans := sr.Ended()
		if len(spans) != 1 {
			t.Fatalf("spans = %d", len(spans))
		}
		attrs := map[attribute.Key]attribute.Value{}
		for _, kv := range spans[0].Attributes() {
			attrs[kv.Key] = kv.Value
			if strings.Contains(kv.Value.Emit(), testPAT) || strings.Contains(kv.Value.Emit(), "TESTONLY-web-jwt") {
				t.Fatalf("span attribute %s carries a secret", kv.Key)
			}
		}
		return attrs
	}

	t.Run("key-redaction", func(t *testing.T) {
		attrs := run(t, false)
		if _, ok := attrs["http.response.body"]; !ok {
			t.Fatal("response body should still be captured (redacted) without opt-out")
		}
	})
	t.Run("route-opt-out", func(t *testing.T) {
		attrs := run(t, true)
		if _, ok := attrs["http.response.body"]; ok {
			t.Fatal("opted-out route must not record the response body")
		}
		if _, ok := attrs["http.request.body"]; ok {
			t.Fatal("opted-out route must not record the request body")
		}
		if v, ok := attrs["http.body.capture_skipped"]; !ok || !v.AsBool() {
			t.Fatal("expected http.body.capture_skipped=true")
		}
	})
}
