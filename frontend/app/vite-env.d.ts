/// <reference types="vite/client" />

interface ImportMetaEnv {
  /**
   * 是否启用 OpenTelemetry 浏览器端遥测。构建时注入。
   * 仅当值严格等于 "true" 时启用；默认关闭。
   */
  readonly VITE_OTEL_ENABLED?: string
  /**
   * OTLP traces 上报地址。默认走后端同源反代 "/otel/v1/traces"。
   */
  readonly VITE_OTEL_TRACES_URL?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}
