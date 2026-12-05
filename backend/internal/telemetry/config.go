package telemetry

import (
	"strings"

	"github.com/pointshop/backend/internal/config"
)

// MaskedTokenSentinel 是 GET 回显 token 时的占位符：非空 token 一律替换成它。
// 前端把它当作「已设置、保持不变」；PUT 时收到它 → 保留库里现值，收到 "" → 清空，收到其它 → 更新。
const MaskedTokenSentinel = "__TELEMETRY_TOKEN_SET__"

// SignalTarget 单信号（traces/metrics/logs）的端点覆盖。Override=false 时继承公共端点。
type SignalTarget struct {
	Override bool   `json:"override"`
	Endpoint string `json:"endpoint"`
	Protocol string `json:"protocol"` // grpc | http
	Insecure bool   `json:"insecure"`
	Token    string `json:"token"`
}

// Config 运行时可热更新的遥测配置，持久化于 system_settings（key=telemetry.config）。
type Config struct {
	Enabled     bool    `json:"enabled"`
	ServiceName string  `json:"service_name"`
	Endpoint    string  `json:"endpoint"` // 公共端点 host:port（无 scheme）
	Protocol    string  `json:"protocol"` // grpc | http
	Insecure    bool    `json:"insecure"`
	Token       string  `json:"token"` // 公共 Bearer token
	SampleRatio float64 `json:"sample_ratio"`

	Traces  bool `json:"traces"`
	Metrics bool `json:"metrics"`
	Logs    bool `json:"logs"`

	CaptureBodies   bool `json:"capture_bodies"`
	CaptureMaxBytes int  `json:"capture_max_bytes"`

	BrowserCollectorHTTP string `json:"browser_collector_http"`

	// per-signal 覆盖（空/Override=false 则继承公共）
	TracesTarget  SignalTarget `json:"traces_target"`
	MetricsTarget SignalTarget `json:"metrics_target"`
	LogsTarget    SignalTarget `json:"logs_target"`
}

// Defaults 返回一份合理默认（用于 DB 无记录且无文件种子时）。整体默认关闭；三信号默认开。
func Defaults() Config {
	return Config{
		Enabled:         false,
		ServiceName:     "pointshop-api",
		Protocol:        "grpc",
		Insecure:        true,
		SampleRatio:     1.0,
		Traces:          true,
		Metrics:         true,
		Logs:            true,
		CaptureBodies:   false,
		CaptureMaxBytes: 8192,
	}
}

// ApplyDefaults 只补字符串/数值空缺，不动布尔（布尔零值有语义，默认值由 Defaults 提供）。
func (c *Config) ApplyDefaults() {
	if strings.TrimSpace(c.ServiceName) == "" {
		c.ServiceName = "pointshop-api"
	}
	if strings.TrimSpace(c.Protocol) == "" {
		c.Protocol = "grpc"
	}
	if c.SampleRatio <= 0 || c.SampleRatio > 1 {
		c.SampleRatio = 1.0
	}
	if c.CaptureMaxBytes <= 0 {
		c.CaptureMaxBytes = 8192
	}
}

// FromBootstrap 把文件/env 的旧 config.Telemetry 转成运行时 Config（首启迁移种子）。
func FromBootstrap(t config.Telemetry) Config {
	c := Config{
		Enabled:              t.Enabled,
		ServiceName:          t.ServiceName,
		Endpoint:             t.Endpoint,
		Protocol:             t.Protocol,
		Insecure:             t.Insecure,
		Token:                t.Token,
		SampleRatio:          t.SampleRatio,
		Traces:               t.Traces,
		Metrics:              t.Metrics,
		Logs:                 t.Logs,
		CaptureBodies:        t.CaptureBodies,
		CaptureMaxBytes:      t.CaptureMaxBytes,
		BrowserCollectorHTTP: t.BrowserCollectorHTTP,
	}
	c.ApplyDefaults()
	return c
}

func normalizeProtocol(p string) string {
	if strings.EqualFold(strings.TrimSpace(p), "http") {
		return "http"
	}
	return "grpc"
}

// resolved 单信号生效参数。
type resolved struct {
	endpoint string
	protocol string
	insecure bool
	headers  map[string]string
}

// resolveSignal 计算某信号的生效端点/协议/鉴权头（Override 时用覆盖值，否则继承公共）。
func (c *Config) resolveSignal(t SignalTarget) resolved {
	endpoint, protocol, insecure, token := c.Endpoint, c.Protocol, c.Insecure, c.Token
	if t.Override {
		if strings.TrimSpace(t.Endpoint) != "" {
			endpoint = t.Endpoint
		}
		if strings.TrimSpace(t.Protocol) != "" {
			protocol = t.Protocol
		}
		insecure = t.Insecure
		if strings.TrimSpace(t.Token) != "" {
			token = t.Token
		}
	}
	h := map[string]string{}
	if tok := strings.TrimSpace(token); tok != "" {
		h["Authorization"] = "Bearer " + tok
	}
	return resolved{
		endpoint: cleanEndpoint(endpoint),
		protocol: normalizeProtocol(protocol),
		insecure: insecure,
		headers:  h,
	}
}

// MaskTokens 返回 token 打码后的副本（用于 GET 回显）。
func MaskTokens(c Config) Config {
	c.Token = maskTok(c.Token)
	c.TracesTarget.Token = maskTok(c.TracesTarget.Token)
	c.MetricsTarget.Token = maskTok(c.MetricsTarget.Token)
	c.LogsTarget.Token = maskTok(c.LogsTarget.Token)
	return c
}

func maskTok(s string) string {
	if strings.TrimSpace(s) != "" {
		return MaskedTokenSentinel
	}
	return ""
}

// MergeTokens 把 in 里的打码占位符还原成 stored 里的真实 token（PUT/Test 前调用）。
// 占位符 → 保持原值；"" → 清空；其它 → 更新。
func MergeTokens(in, stored *Config) {
	in.Token = resolveTok(in.Token, stored.Token)
	in.TracesTarget.Token = resolveTok(in.TracesTarget.Token, stored.TracesTarget.Token)
	in.MetricsTarget.Token = resolveTok(in.MetricsTarget.Token, stored.MetricsTarget.Token)
	in.LogsTarget.Token = resolveTok(in.LogsTarget.Token, stored.LogsTarget.Token)
}

func resolveTok(in, stored string) string {
	if in == MaskedTokenSentinel {
		return stored
	}
	return in
}
