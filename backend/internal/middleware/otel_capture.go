package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// CaptureHTTP 在 otelgin 之后运行，把 /api/* 请求的「真实来源 IP + 请求头 + 请求体 + 返回体」
// 写进当前 span。为兼顾安全与成本：
//   - 仅处理 /api/* 路径，跳过 SSE(/stream 或 Accept: text/event-stream)；
//   - 请求/响应体仅对文本类 content-type(json / form / text) 记录，跳过 multipart/二进制/文件下载；
//   - 敏感 header 与 body 字段（Authorization/Cookie/password/token 等）脱敏为 [REDACTED]；
//   - 单条 body 截断到 maxBytes，超出标记 http.{request,response}.body.truncated=true。
//
// 只有在 telemetry 启用（span 正在记录）时才生效；否则快速放行。
// 返回体会带一次性凭据的路由（PAT 明文、OAuth 令牌、登录票据……）挂 NoBodyCapture，整段 body 都不记。
func CaptureHTTP(mgr *telemetry.Manager) gin.HandlerFunc {
	return captureHTTP(func() (bool, int) {
		if mgr == nil {
			return false, 0
		}
		return mgr.CaptureEnabled(), mgr.CaptureMaxBytes()
	})
}

// ctxNoBodyCapture 由 NoBodyCapture 写入 gin.Context：本次请求不记录请求体与返回体。
const ctxNoBodyCapture = "otel_no_body_capture"

// NoBodyCapture 路由级 opt-out：请求或返回体里有一次性凭据的接口（创建 PAT、OAuth 换令牌、应用内登录 / 续登、
// 网页登录与刷新等）不把 body 写进 span——即使字段名脱敏漏了某个键也不会外泄。请求 / 响应头仍照常（脱敏）记录。
func NoBodyCapture() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(ctxNoBodyCapture, true)
		c.Next()
	}
}

func captureHTTP(settings func() (enabled bool, maxBytes int)) gin.HandlerFunc {
	return func(c *gin.Context) {
		// span 不在记录（遥测禁用/未采样）或未开启内容捕获 → 快速放行
		span := trace.SpanFromContext(c.Request.Context())
		if !span.IsRecording() {
			c.Next()
			return
		}
		enabled, maxBytes := settings()
		if !enabled {
			c.Next()
			return
		}
		if maxBytes <= 0 {
			maxBytes = 8192
		}
		p := c.Request.URL.Path
		if !strings.HasPrefix(p, "/api/") {
			c.Next()
			return
		}
		if strings.HasSuffix(p, "/stream") ||
			strings.Contains(c.GetHeader("Accept"), "text/event-stream") {
			c.Next()
			return
		}

		// 真实来源 IP（经 gin 可信代理链校正，优于 otelgin 默认的 RemoteAddr）+ 请求头（脱敏）
		span.SetAttributes(attribute.String("client.address", c.ClientIP()))
		recordHeaders(span, "http.request.header.", c.Request.Header)

		// 请求体：仅文本类才 tee-on-read（避免把文件上传/二进制读进内存）
		var reqBuf *bytes.Buffer
		if c.Request.Body != nil && shouldCaptureBody(c.ContentType()) {
			reqBuf = &bytes.Buffer{}
			c.Request.Body = &teeReadCloser{src: c.Request.Body, buf: reqBuf, max: maxBytes}
		}

		// 响应体：包装 ResponseWriter，边写边 tee 到限长缓冲
		cw := &respCapture{ResponseWriter: c.Writer, buf: &bytes.Buffer{}, max: maxBytes}
		c.Writer = cw

		c.Next()

		if c.GetBool(ctxNoBodyCapture) {
			span.SetAttributes(attribute.Bool("http.body.capture_skipped", true))
			recordHeaders(span, "http.response.header.", cw.Header())
			return
		}
		if reqBuf != nil && reqBuf.Len() > 0 {
			body := redactBody(c.ContentType(), reqBuf.String())
			span.SetAttributes(attribute.String("http.request.body", body))
			if reqBuf.Len() >= maxBytes {
				span.SetAttributes(attribute.Bool("http.request.body.truncated", true))
			}
		}
		// 响应头（脱敏，主要为 Set-Cookie）+ 响应体（仅文本类）
		recordHeaders(span, "http.response.header.", cw.Header())
		if cw.buf.Len() > 0 && shouldCaptureBody(cw.Header().Get("Content-Type")) {
			body := redactResponseBody(cw.Header().Get("Content-Type"), cw.buf.String())
			span.SetAttributes(attribute.String("http.response.body", body))
			if cw.Size() > cw.buf.Len() {
				span.SetAttributes(attribute.Bool("http.response.body.truncated", true))
			}
		}
	}
}

// teeReadCloser 在下游读取请求体时，把前 max 字节旁路复制一份到 buf。
type teeReadCloser struct {
	src io.ReadCloser
	buf *bytes.Buffer
	max int
}

func (t *teeReadCloser) Read(p []byte) (int, error) {
	n, err := t.src.Read(p)
	if n > 0 && t.buf.Len() < t.max {
		room := t.max - t.buf.Len()
		if room > n {
			room = n
		}
		t.buf.Write(p[:room])
	}
	return n, err
}

func (t *teeReadCloser) Close() error { return t.src.Close() }

// respCapture 包装 gin.ResponseWriter，边写响应边把前 max 字节复制到 buf。
type respCapture struct {
	gin.ResponseWriter
	buf *bytes.Buffer
	max int
}

func (w *respCapture) tee(b []byte) {
	if w.buf.Len() >= w.max {
		return
	}
	room := w.max - w.buf.Len()
	if room > len(b) {
		room = len(b)
	}
	w.buf.Write(b[:room])
}

func (w *respCapture) Write(b []byte) (int, error) {
	w.tee(b)
	return w.ResponseWriter.Write(b)
}

func (w *respCapture) WriteString(s string) (int, error) {
	w.tee([]byte(s))
	return w.ResponseWriter.WriteString(s)
}

// Unwrap 让 http.ResponseController 穿过这层包装（下载接口按响应设置写超时要用）。
func (w *respCapture) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ==== 脱敏 ====

// sensitiveSubstrings：header / body 字段名（小写）含这些子串即脱敏。
// 刻意不含裸 "code"（会误伤 currency_code / order_code），裸 code 走下面的精确匹配。
var sensitiveSubstrings = []string{
	"authorization", "cookie", "password", "passwd", "pwd",
	"secret", "token", "apikey", "api_key", "api-key", "credential", "session",
	"private_key", "privatekey", "app_code", "appcode", "app_key", "appkey",
}

// sensitiveExactKeys：字段名（小写）完全等于这些值即脱敏。这些名字单独出现时多半是一次性凭据：
// PAT 明文（plain）、授权码 / 短信验证码 / 兑换码（code、codes）、PKCE（code_verifier）、登录票据（ticket）等。
// 例外：最外层统一响应体 {code,msg,data} 里数字型的 code 是业务错误码，保留（见 redactJSON）。
var sensitiveExactKeys = map[string]bool{
	"plain": true, "token": true, "secret": true, "code": true, "codes": true, "code_verifier": true,
	"ticket": true, "login_ticket": true, "password": true, "access_token": true, "refresh_token": true,
	"redeem_code": true, "invite_code": true, "sms_code": true, "verify_code": true, "otp": true,
	"captcha_verify_param": true, "qrcode_key": true,
}

func isSensitiveKey(k string) bool {
	lk := strings.ToLower(k)
	if sensitiveExactKeys[lk] {
		return true
	}
	for _, s := range sensitiveSubstrings {
		if strings.Contains(lk, s) {
			return true
		}
	}
	return false
}

func recordHeaders(span trace.Span, prefix string, h http.Header) {
	for k, vs := range h {
		val := strings.Join(vs, ",")
		if isSensitiveKey(k) {
			val = "[REDACTED]"
		}
		span.SetAttributes(attribute.String(prefix+strings.ToLower(k), val))
	}
}

func normalizeCT(ct string) string {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return ct
}

func shouldCaptureBody(ct string) bool {
	ct = normalizeCT(ct)
	switch {
	case ct == "application/json", ct == "application/x-www-form-urlencoded":
		return true
	case strings.HasSuffix(ct, "+json"):
		return true
	case strings.HasPrefix(ct, "text/") && ct != "text/event-stream":
		return true
	}
	return false
}

// sensitiveJSONRe 兜底：截断 / 非严格 JSON 解析失败时，按与 isSensitiveKey 相同的键名规则抹掉值
// （字符串、数组、数字，包括被截断、没有收尾引号的值）。
var sensitiveJSONRe = buildSensitiveJSONRe()

// envelopeCodeRe 统一响应体开头的数字业务码 {"code":<n>：返回体走兜底时跳过这一段，其余位置的值照样抹。
var envelopeCodeRe = regexp.MustCompile(`^\s*\{\s*"code"\s*:\s*-?[0-9]+`)

func buildSensitiveJSONRe() *regexp.Regexp {
	subs := make([]string, 0, len(sensitiveSubstrings))
	for _, s := range sensitiveSubstrings {
		subs = append(subs, regexp.QuoteMeta(s))
	}
	exact := make([]string, 0, len(sensitiveExactKeys))
	for k := range sensitiveExactKeys {
		exact = append(exact, regexp.QuoteMeta(k))
	}
	key := `"(?:[^"\\]*(?:` + strings.Join(subs, "|") + `)[^"\\]*|` + strings.Join(exact, "|") + `)"`
	val := `"(?:[^"\\]|\\.)*(?:"|$)|\[[^\]]*(?:\]|$)|-?[0-9][0-9.eE+-]*`
	return regexp.MustCompile(`(?i)(` + key + `\s*:\s*)(?:` + val + `)`)
}

// redactBody 对请求体脱敏（按 content-type；解析失败时退回正则兜底）。
func redactBody(ct, s string) string { return redactText(ct, s, false) }

// redactResponseBody 对返回体脱敏：规则同 redactBody，但保留最外层统一响应体 {code,msg,data} 的数字 code（业务错误码）。
func redactResponseBody(ct, s string) string { return redactText(ct, s, true) }

func redactText(ct, s string, response bool) string {
	switch nct := normalizeCT(ct); {
	case nct == "application/x-www-form-urlencoded":
		// 出错时（截断在 %XX 中间、带分号等）ParseQuery 仍返回能解析的键值，解析不了的那一对直接丢掉。
		// 照样按键名脱敏后输出，不退回下面的 JSON 正则：它认不出 a=b 形式，会把 code / client_secret 原样留下。
		vals, _ := url.ParseQuery(s)
		for k := range vals {
			if isSensitiveKey(k) {
				vals[k] = []string{"[REDACTED]"}
			}
		}
		return vals.Encode()
	case nct == "application/json" || strings.HasSuffix(nct, "+json"):
		var v any
		if json.Unmarshal([]byte(s), &v) == nil {
			redactJSON(v, response)
			if b, err := json.Marshal(v); err == nil {
				return string(b)
			}
		}
	}
	if response {
		if loc := envelopeCodeRe.FindStringIndex(s); loc != nil {
			return s[:loc[1]] + sensitiveJSONRe.ReplaceAllString(s[loc[1]:], `$1"[REDACTED]"`)
		}
	}
	return sensitiveJSONRe.ReplaceAllString(s, `$1"[REDACTED]"`)
}

// redactJSON 原地脱敏。keepEnvelopeCode 只作用于最外层：数字型 code 是统一响应体的业务错误码，保留。
func redactJSON(v any, keepEnvelopeCode bool) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if isSensitiveKey(k) {
				if _, num := val.(float64); num && keepEnvelopeCode && strings.EqualFold(k, "code") {
					continue
				}
				t[k] = "[REDACTED]"
				continue
			}
			redactJSON(val, false)
		}
	case []any:
		for _, item := range t {
			redactJSON(item, false)
		}
	}
}
