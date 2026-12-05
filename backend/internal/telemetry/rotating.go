package telemetry

import (
	"context"
	"sync/atomic"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"
)

// rotatingTracerProvider 是注册为 OTel 全局的「稳定门面」：内部真实 TracerProvider 可原子替换。
//
// 为什么需要它：otelgin / gorm otel plugin 在初始化时会向全局 provider 取一次 Tracer 并持有；
// 若之后 otel.SetTracerProvider(new) 二次替换，这些已持有的 tracer 不会更新。让全局始终是本门面、
// 只替换其内部 provider，即可让所有已建 instrumentation 的 span 随热重载切到新 exporter。
//
// 实现 trace.TracerProvider 需内嵌 embedded.TracerProvider（OTel 前向兼容约定）。
type rotatingTracerProvider struct {
	embedded.TracerProvider
	inner atomic.Pointer[innerTP]
}

type innerTP struct{ tp trace.TracerProvider }

func newRotatingTracerProvider() *rotatingTracerProvider {
	r := &rotatingTracerProvider{}
	r.inner.Store(&innerTP{tp: noop.NewTracerProvider()})
	return r
}

// set 原子替换内部 provider；传 nil 时退回 noop（禁用态）。
func (r *rotatingTracerProvider) set(tp trace.TracerProvider) {
	if tp == nil {
		tp = noop.NewTracerProvider()
	}
	r.inner.Store(&innerTP{tp: tp})
}

func (r *rotatingTracerProvider) current() trace.TracerProvider {
	return r.inner.Load().tp
}

func (r *rotatingTracerProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return &rotatingTracer{parent: r, name: name, opts: opts}
}

type rotatingTracer struct {
	embedded.Tracer
	parent *rotatingTracerProvider
	name   string
	opts   []trace.TracerOption
}

// Start 每次都向当前内部 provider 取同名 tracer（provider 内部按 name 缓存，开销可忽略）后开 span。
func (t *rotatingTracer) Start(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return t.parent.current().Tracer(t.name, t.opts...).Start(ctx, spanName, opts...)
}
