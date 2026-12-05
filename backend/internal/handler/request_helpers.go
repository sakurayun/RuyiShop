package handler

import (
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// requestAPIBase 本次请求的外部访问地址（协议 + 主机，尊重反向代理的 X-Forwarded-*）。
func requestAPIBase(c *gin.Context) string {
	proto := firstForwarded(c.GetHeader("X-Forwarded-Proto"))
	if proto == "" {
		if c.Request.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	host := firstForwarded(c.GetHeader("X-Forwarded-Host"))
	if host == "" {
		host = c.Request.Host
	}
	return proto + "://" + host
}

func firstForwarded(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

// requestDrainMax 最多替客户端读掉多少没用到的请求体。
const requestDrainMax = 64 << 10

// drainRequestBody 读完并丢弃（剩下的）请求体，最多 64 KB。客户端常给不需要请求体的 POST 带一个（例如 `{}`），
// 不读就回复的话，带 Connection: close 的请求在服务端关连接时，内核发现接收缓冲区里还有没读的数据会直接发 RST
// （Go 不替要关闭的连接读剩下的请求体），客户端可能连已经发出的响应都收不到。
func drainRequestBody(c *gin.Context) {
	if c.Request == nil || c.Request.Body == nil || c.Request.Body == http.NoBody {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(c.Request.Body, requestDrainMax))
}
