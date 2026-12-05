import { startTransition, StrictMode } from "react"
import { hydrateRoot } from "react-dom/client"
import { HydratedRouter } from "react-router/dom"

import { initOtel } from "~/lib/otel"

// OpenTelemetry 浏览器端遥测：须在 hydrate 前初始化，
// 以便 patch 全局 fetch/XHR 后再产生请求。VITE_OTEL_ENABLED!=='true' 时为 no-op。
initOtel()

// React Grab：dev 环境下加载，悬停元素 + ⌘C / Ctrl+C 复制组件信息
if (import.meta.env.DEV) {
  import("react-grab")
}

startTransition(() => {
  hydrateRoot(
    document,
    <StrictMode>
      <HydratedRouter />
    </StrictMode>,
  )
})
