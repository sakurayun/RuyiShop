// OpenTelemetry 浏览器端遥测初始化。
//
// 数据经后端同源反代 POST /otel/v1/traces 转发到 SigNoz/Collector，无需 CORS。
// 默认关闭（VITE_OTEL_ENABLED !== 'true'），避免 dev 噪声与生产误采。
//
// 依赖版本（实际安装，2026-07）：
//   @opentelemetry/api                        1.9.1
//   @opentelemetry/sdk-trace-web              2.9.0   (v2 函数式 resource + spanProcessors 构造参数)
//   @opentelemetry/context-zone               2.9.0
//   @opentelemetry/exporter-trace-otlp-http   0.220.0
//   @opentelemetry/resources                  2.9.0   (resourceFromAttributes，非 new Resource())
//   @opentelemetry/semantic-conventions       1.41.1  (ATTR_DEPLOYMENT_ENVIRONMENT_NAME)
//   @opentelemetry/auto-instrumentations-web  0.65.0
//   @opentelemetry/instrumentation            0.220.0
//   @opentelemetry/core                       2.9.0   (W3CTraceContextPropagator)
import { W3CTraceContextPropagator } from "@opentelemetry/core"
import { ZoneContextManager } from "@opentelemetry/context-zone"
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http"
import { resourceFromAttributes } from "@opentelemetry/resources"
import {
  BatchSpanProcessor,
  WebTracerProvider,
} from "@opentelemetry/sdk-trace-web"
import {
  ATTR_DEPLOYMENT_ENVIRONMENT_NAME,
  ATTR_SERVICE_NAME,
} from "@opentelemetry/semantic-conventions"
import { registerInstrumentations } from "@opentelemetry/instrumentation"
import { getWebAutoInstrumentations } from "@opentelemetry/auto-instrumentations-web"

// 模块级幂等 flag：防止 hydrate / HMR 重复初始化。
let initialized = false

export function initOtel(): void {
  if (import.meta.env.VITE_OTEL_ENABLED !== "true") return
  if (initialized) return
  initialized = true

  const resource = resourceFromAttributes({
    [ATTR_SERVICE_NAME]: "pointshop-web",
    [ATTR_DEPLOYMENT_ENVIRONMENT_NAME]: import.meta.env.MODE,
  })

  const exporter = new OTLPTraceExporter({
    url: import.meta.env.VITE_OTEL_TRACES_URL ?? "/otel/v1/traces",
  })

  // sdk-trace-web v2：resource 与 spanProcessors 走构造参数，
  // 不再用旧版 provider.addSpanProcessor(...)。
  const provider = new WebTracerProvider({
    resource,
    spanProcessors: [new BatchSpanProcessor(exporter)],
  })

  provider.register({
    contextManager: new ZoneContextManager(),
    propagator: new W3CTraceContextPropagator(),
  })

  // 自动埋点：document-load / fetch / xhr / user-interaction。
  // propagateTraceHeaderCorsUrls: [/.*/] 保证向后端 API 注入 traceparent，做前后端串联。
  registerInstrumentations({
    instrumentations: [
      getWebAutoInstrumentations({
        "@opentelemetry/instrumentation-fetch": {
          propagateTraceHeaderCorsUrls: [/.*/],
          clearTimingResources: true,
        },
        "@opentelemetry/instrumentation-xml-http-request": {
          propagateTraceHeaderCorsUrls: [/.*/],
        },
      }),
    ],
  })
}
