package response

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/logger"
)

// 给普通用户（买家、桌面端用户、访客）的错误文案兜底：很多接口把 err.Error() 原样当 msg 返回，
// 数据库 / 网络 / 文件路径 / S3 / 第三方接口的原文会带出库地址、服务器路径、别人的用户 ID、店主的手机号等。
// 这里在出口统一拦一道：看起来是技术原文的换成通用说法并附一个编号，原文按编号写进日志。
// 经过后台权限校验的请求（平台权限、超管、商家后台）照常返回原文，方便排查。

// StaffKey 请求已通过后台的权限校验（见 MarkStaff）。
const StaffKey = "response.staff"

// MarkStaff 由权限中间件在校验通过后调用：这个请求的错误原文可以直接返回。
func MarkStaff(c *gin.Context) { c.Set(StaffKey, true) }

// technicalMarkers 出现在 msg 里就说明是技术原文（不区分大小写）。
var technicalMarkers = []string{
	"sqlstate", "pq:", "pgx", "pgconn", "sql:", "gorm", "record not found", "duplicate key", "violates",
	"dial tcp", "dial udp", "connection refused", "connection reset", "broken pipe", "no such host", "i/o timeout",
	"deadline exceeded", "context canceled", "no such file", "is a directory", "open /", "open c:", "/src/data",
	"operation error", "api error", "requestid", "hostid", "accessdenied", "nosuchkey", "invalidaccesskeyid",
	"x509:", "tls:", "eof", "invalid character", "cannot unmarshal", "json:", "error:field validation", "key: '",
	"storage:", "gzip:", "flate:", "runtime error", "nil pointer", "goroutine", "is not configured",
	"http://", "https://", "status code", "sdkerror", "showapi", "127.0.0.1", "localhost",
}

// bindingMarkers 请求体格式 / 字段校验的原文（gin binding、encoding/json）。
var bindingMarkers = []string{"error:field validation", "key: '", "cannot unmarshal", "invalid character", "json:"}

// UserSafeMessage 给这个请求返回的 msg：普通用户看到技术原文时换成通用说法（原文按编号记日志）。
func UserSafeMessage(c *gin.Context, status int, msg string) string {
	if c == nil || c.GetBool(StaffKey) || !looksInternal(status, msg) {
		return msg
	}
	ref := newRef()
	if logger.L != nil {
		path := ""
		if c.Request != nil && c.Request.URL != nil {
			path = c.Request.Method + " " + c.Request.URL.Path
		}
		logger.L.WarnContext(c.Request.Context(), "hidden error message", "ref", ref, "status", status, "path", path, "msg", msg)
	}
	lower := strings.ToLower(msg)
	switch {
	case status >= 500:
		return "服务暂时出错，请稍后再试（编号 " + ref + "）"
	case containsAny(lower, bindingMarkers):
		return "提交的内容格式不对，请检查后重试（编号 " + ref + "）"
	default:
		return "操作没有成功，请稍后再试（编号 " + ref + "）"
	}
}

// LooksTechnical msg 是不是数据库 / 网络 / 文件 / 第三方接口这类技术原文（业务层判断「是不是用户的错」时用）。
func LooksTechnical(msg string) bool {
	return containsAny(strings.ToLower(msg), technicalMarkers)
}

// looksInternal 4xx：带技术原文才算；5xx：带技术原文，或者没有一个汉字（"internal error"、"queue full" 这类英文内部说法）。
func looksInternal(status int, msg string) bool {
	if msg == "" {
		return false
	}
	if containsAny(strings.ToLower(msg), technicalMarkers) {
		return true
	}
	return status >= 500 && !hasHan(msg)
}

func containsAny(s string, subs []string) bool {
	for _, m := range subs {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func newRef() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return strings.ToUpper(hex.EncodeToString(b[:]))
}
