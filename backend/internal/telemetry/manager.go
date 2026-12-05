package telemetry

import (
	"context"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/pkg/version"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	logglobal "go.opentelemetry.io/otel/log/global"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Manager 管理 OTel provider 的生命周期并支持热重载。启动时把 rotating trace provider
// 注册为全局（一次），之后 Reload 只原子替换内部 provider —— otelgin/gorm 无需重启即切换。
type Manager struct {
	env      string
	rotating *rotatingTracerProvider

	mu      sync.Mutex
	cfg     Config
	traceTP *sdktrace.TracerProvider
	meterMP *sdkmetric.MeterProvider
	logLP   *sdklog.LoggerProvider

	// 供中间件/反代免锁读取的实时快照
	captureOn    atomic.Bool
	captureBytes atomic.Int64
	enabledFlag  atomic.Bool
	browserURL   atomic.Pointer[url.URL]
	lastErr      atomic.Pointer[string]
}

// NewManager 注册全局 rotating TracerProvider + 传播器 + 错误处理器（仅一次）。
func NewManager(env string) *Manager {
	m := &Manager{env: env, rotating: newRotatingTracerProvider()}
	otel.SetTracerProvider(m.rotating)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		s := err.Error()
		m.lastErr.Store(&s)
		logger.L.Warn("otel", "err", err)
	}))
	m.captureBytes.Store(8192)
	return m
}

// Start 首次装配（等价于 Reload，但语义上用于启动）。
func (m *Manager) Start(ctx context.Context, cfg Config) error { return m.apply(ctx, cfg) }

// Reload 热重载：按新配置重建内部 provider 并原子替换，旧的 flush+shutdown。
func (m *Manager) Reload(ctx context.Context, cfg Config) error { return m.apply(ctx, cfg) }

func (m *Manager) apply(ctx context.Context, cfg Config) error {
	cfg.ApplyDefaults()
	// 环境变量 token 覆盖（运维用；仅当配置里没填 token 时兜底）
	if env := strings.TrimSpace(os.Getenv("TELEMETRY_TOKEN")); env != "" && strings.TrimSpace(cfg.Token) == "" {
		cfg.Token = env
	}

	res, err := m.buildResource(cfg)
	if err != nil {
		return err
	}

	// 先构建新 provider（失败则不动现状）
	var newTraceTP *sdktrace.TracerProvider
	var newMP *sdkmetric.MeterProvider
	var newLP *sdklog.LoggerProvider
	if cfg.Enabled && cfg.Traces {
		if newTraceTP, err = m.buildTraceTP(ctx, cfg, res); err != nil {
			return err
		}
	}
	if cfg.Enabled && cfg.Metrics {
		if newMP, err = m.buildMeterMP(ctx, cfg, res); err != nil {
			shutdownAll(context.Background(), newTraceTP, nil, nil)
			return err
		}
	}
	if cfg.Enabled && cfg.Logs {
		if newLP, err = m.buildLogLP(ctx, cfg, res); err != nil {
			shutdownAll(context.Background(), newTraceTP, newMP, nil)
			return err
		}
	}

	m.mu.Lock()
	oldTraceTP, oldMP, oldLP := m.traceTP, m.meterMP, m.logLP

	// traces：换内部（nil → noop）
	if newTraceTP != nil {
		m.rotating.set(newTraceTP)
	} else {
		m.rotating.set(nil)
	}
	m.traceTP = newTraceTP

	// metrics：显式绑定新 MP 给 runtime（避开全局一次性绑定陷阱）
	if newMP != nil {
		otel.SetMeterProvider(newMP)
		_ = runtime.Start(runtime.WithMeterProvider(newMP), runtime.WithMinimumReadMemStatsInterval(time.Second))
	} else {
		otel.SetMeterProvider(metricnoop.NewMeterProvider())
	}
	m.meterMP = newMP

	// logs：换 logger sink
	if newLP != nil {
		logglobal.SetLoggerProvider(newLP)
		logger.AttachOTel(newLP)
	} else {
		logger.DetachOTel()
	}
	m.logLP = newLP

	m.cfg = cfg
	m.captureOn.Store(cfg.Enabled && cfg.CaptureBodies)
	m.captureBytes.Store(int64(cfg.CaptureMaxBytes))
	m.enabledFlag.Store(cfg.Enabled)
	if u := parseBrowserURL(cfg.BrowserCollectorHTTP); u != nil && cfg.Enabled {
		m.browserURL.Store(u)
	} else {
		m.browserURL.Store(nil)
	}
	m.lastErr.Store(nil)
	m.mu.Unlock()

	// 旧 provider flush + shutdown（同步，带超时，确保缓冲数据发出）
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shutdownAll(sctx, oldTraceTP, oldMP, oldLP)

	if cfg.Enabled {
		logger.L.Info("telemetry applied",
			"service", cfg.ServiceName, "endpoint", cfg.Endpoint, "protocol", cfg.Protocol,
			"traces", cfg.Traces, "metrics", cfg.Metrics, "logs", cfg.Logs, "capture", cfg.CaptureBodies)
	} else {
		logger.L.Info("telemetry disabled")
	}
	return nil
}

// Shutdown 进程退出时 flush 所有 provider。
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	tp, mp, lp := m.traceTP, m.meterMP, m.logLP
	m.mu.Unlock()
	shutdownAll(ctx, tp, mp, lp)
	return nil
}

// ---- 中间件/反代用的实时读取 ----

func (m *Manager) Enabled() bool           { return m.enabledFlag.Load() }
func (m *Manager) CaptureEnabled() bool    { return m.captureOn.Load() }
func (m *Manager) CaptureMaxBytes() int    { return int(m.captureBytes.Load()) }
func (m *Manager) BrowserTarget() *url.URL { return m.browserURL.Load() }

// Snapshot 返回当前配置副本（token 打码）。
func (m *Manager) Snapshot() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return MaskTokens(m.cfg)
}

// ---- 运行时状态（供设置页展示）----

type SignalEndpoint struct {
	Signal   string `json:"signal"`
	Endpoint string `json:"endpoint"`
	Protocol string `json:"protocol"`
}

type Status struct {
	Enabled     bool             `json:"enabled"`
	ServiceName string           `json:"service_name"`
	Effective   []SignalEndpoint `json:"effective"`
	LastError   string           `json:"last_error,omitempty"`
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	st := Status{Enabled: cfg.Enabled, ServiceName: cfg.ServiceName}
	if cfg.Traces {
		r := cfg.resolveSignal(cfg.TracesTarget)
		st.Effective = append(st.Effective, SignalEndpoint{"traces", r.endpoint, r.protocol})
	}
	if cfg.Metrics {
		r := cfg.resolveSignal(cfg.MetricsTarget)
		st.Effective = append(st.Effective, SignalEndpoint{"metrics", r.endpoint, r.protocol})
	}
	if cfg.Logs {
		r := cfg.resolveSignal(cfg.LogsTarget)
		st.Effective = append(st.Effective, SignalEndpoint{"logs", r.endpoint, r.protocol})
	}
	if p := m.lastErr.Load(); p != nil {
		st.LastError = *p
	}
	return st
}

// ---- 测试连接 ----

type SignalResult struct {
	Signal    string `json:"signal"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
}

// Test 用给定配置对各已开启信号做一次同步导出探测（不落库、不影响现网 provider）。
func (m *Manager) Test(ctx context.Context, cfg Config) []SignalResult {
	cfg.ApplyDefaults()
	if env := strings.TrimSpace(os.Getenv("TELEMETRY_TOKEN")); env != "" && strings.TrimSpace(cfg.Token) == "" {
		cfg.Token = env
	}
	res, err := m.buildResource(cfg)
	if err != nil {
		return []SignalResult{{Signal: "resource", OK: false, Error: err.Error()}}
	}
	var out []SignalResult
	if cfg.Traces {
		out = append(out, timedProbe("traces", func(c context.Context) error { return probeTrace(c, cfg, res) }))
	}
	if cfg.Metrics {
		out = append(out, timedProbe("metrics", func(c context.Context) error { return probeMetric(c, cfg, res) }))
	}
	if cfg.Logs {
		out = append(out, timedProbe("logs", func(c context.Context) error { return probeLog(c, cfg, res) }))
	}
	if len(out) == 0 {
		out = append(out, SignalResult{Signal: "(none)", OK: false, Error: "未开启任何信号"})
	}
	return out
}

func timedProbe(signal string, fn func(context.Context) error) SignalResult {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	start := time.Now()
	err := fn(ctx)
	r := SignalResult{Signal: signal, OK: err == nil, LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

func probeTrace(ctx context.Context, cfg Config, res *resource.Resource) error {
	r := cfg.resolveSignal(cfg.TracesTarget)
	exp, err := newTraceExporter(ctx, r.protocol, r.endpoint, r.insecure, r.headers)
	if err != nil {
		return err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithSyncer(exp))
	_, span := tp.Tracer("telemetry-selftest").Start(ctx, "connection-test")
	span.End()
	ferr := tp.ForceFlush(ctx)
	_ = tp.Shutdown(context.Background())
	return ferr
}

func probeMetric(ctx context.Context, cfg Config, res *resource.Resource) error {
	r := cfg.resolveSignal(cfg.MetricsTarget)
	exp, err := newMetricExporter(ctx, r.protocol, r.endpoint, r.insecure, r.headers)
	if err != nil {
		return err
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)))
	ctr, _ := mp.Meter("telemetry-selftest").Int64Counter("telemetry.connection_test")
	ctr.Add(ctx, 1)
	ferr := mp.ForceFlush(ctx)
	_ = mp.Shutdown(context.Background())
	return ferr
}

func probeLog(ctx context.Context, cfg Config, res *resource.Resource) error {
	r := cfg.resolveSignal(cfg.LogsTarget)
	exp, err := newLogExporter(ctx, r.protocol, r.endpoint, r.insecure, r.headers)
	if err != nil {
		return err
	}
	lp := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewSimpleProcessor(exp)))
	var rec otellog.Record
	rec.SetTimestamp(time.Now())
	rec.SetSeverity(otellog.SeverityInfo)
	rec.SetBody(otellog.StringValue("telemetry connection test"))
	lp.Logger("telemetry-selftest").Emit(ctx, rec)
	ferr := lp.ForceFlush(ctx)
	_ = lp.Shutdown(context.Background())
	return ferr
}

// ---- 内部构建 ----

func (m *Manager) buildResource(cfg Config) (*resource.Resource, error) {
	host, _ := os.Hostname()
	attrs := []attribute.KeyValue{
		attribute.String("service.name", cfg.ServiceName),
		attribute.String("service.version", version.Version()),
		attribute.String("deployment.environment", m.env),
	}
	if host != "" {
		attrs = append(attrs, attribute.String("host.name", host))
	}
	return resource.Merge(resource.Default(), resource.NewSchemaless(attrs...))
}

func (m *Manager) buildTraceTP(ctx context.Context, cfg Config, res *resource.Resource) (*sdktrace.TracerProvider, error) {
	r := cfg.resolveSignal(cfg.TracesTarget)
	exp, err := newTraceExporter(ctx, r.protocol, r.endpoint, r.insecure, r.headers)
	if err != nil {
		return nil, err
	}
	return sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithBatcher(exp),
		sdktrace.WithSampler(sampler(cfg.SampleRatio)),
	), nil
}

func (m *Manager) buildMeterMP(ctx context.Context, cfg Config, res *resource.Resource) (*sdkmetric.MeterProvider, error) {
	r := cfg.resolveSignal(cfg.MetricsTarget)
	exp, err := newMetricExporter(ctx, r.protocol, r.endpoint, r.insecure, r.headers)
	if err != nil {
		return nil, err
	}
	return sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)),
	), nil
}

func (m *Manager) buildLogLP(ctx context.Context, cfg Config, res *resource.Resource) (*sdklog.LoggerProvider, error) {
	r := cfg.resolveSignal(cfg.LogsTarget)
	exp, err := newLogExporter(ctx, r.protocol, r.endpoint, r.insecure, r.headers)
	if err != nil {
		return nil, err
	}
	return sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exp)),
	), nil
}

// ---- helper ----

func shutdownAll(ctx context.Context, tp *sdktrace.TracerProvider, mp *sdkmetric.MeterProvider, lp *sdklog.LoggerProvider) {
	if tp != nil {
		_ = tp.Shutdown(ctx)
	}
	if mp != nil {
		_ = mp.Shutdown(ctx)
	}
	if lp != nil {
		_ = lp.Shutdown(ctx)
	}
}

func parseBrowserURL(s string) *url.URL {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}
