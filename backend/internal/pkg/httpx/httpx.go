// Package httpx 提供带 OpenTelemetry 出网追踪的 http.Client 工厂。
//
// 各 service 原先各自 new &http.Client{Timeout: X}，缺乏统一出网埋点。改用本工厂后，
// 每个出网请求都会经 otelhttp.NewTransport 生成 client span，并在请求带活动 ctx
// （http.NewRequestWithContext）时注入 traceparent，实现「请求/守护任务 → 出网调用」的链路串联。
package httpx

import (
	"errors"
	"net"
	"net/http"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// NewClient 返回 Transport 经 otelhttp 包装的 http.Client。
// timeout<=0 表示不设整体超时（沿用调用方原语义，如自更新下载依赖 ctx 控制）。
// otelhttp 在 telemetry 未初始化时使用全局 no-op TracerProvider，不产生任何开销与副作用。
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: otelhttp.NewTransport(http.DefaultTransport),
	}
}

// ErrBlockedAddress 表示目标地址落在被禁止的网段（内网/环回/链路本地等）。
var ErrBlockedAddress = errors.New("blocked non-public address")

// isBlockedIP 判定 IP 是否属于禁止访问的范围：环回、私有、链路本地（含云元数据
// 169.254.169.254）、未指定、多播等。用于防 SSRF 打内网 / 云元数据。
func isBlockedIP(ip net.IP) bool {
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

// NewSafeClient 返回一个用于「下载不可信来源 URL」的 http.Client：
//   - 只允许连接解析后为公网 IP 的目标（在 dial 阶段用 Control 校验，因此对
//     重定向的每一跳、以及 DNS rebinding 都生效）；
//   - 限制最多跟随 3 次重定向。
//
// 适用于抓取 B 站动态图片等由外部内容决定 URL 的场景，防止 SSRF 打内网/云元数据端点。
func NewSafeClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	dialer.Control = func(network, address string, c syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil || isBlockedIP(ip) {
			return ErrBlockedAddress
		}
		return nil
	}
	base := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: otelhttp.NewTransport(base),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}
