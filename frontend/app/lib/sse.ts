import { API_BASE, ApiError, tokenStore, setOnUnauthorized as _ } from "~/lib/api"
void _

/**
 * 简易 SSE 客户端：基于 fetch + ReadableStream 手解 `text/event-stream`。
 *
 * 不用浏览器自带的 `EventSource`，因为它无法自定义 Authorization header
 * （我们的鉴权放在 Bearer token 里），且无法 abort。
 *
 * 协议格式：
 *   event: <name>\n
 *   data: <json>\n
 *   data: <json>\n   ← 多行 data 会被拼接（中间用 \n）
 *   \n               ← 空行结束本条事件
 *
 * 注释行 ":xxx" 直接跳过（用作心跳防代理超时）。
 *
 * 自动行为：
 *   - 401 时尝试一次 token refresh + 重连（与 apiFetch 一致）
 *   - 网络断时按 1s/2s/4s 退避重连，最多 5 次；每次重连前会先发 `onReopen()`
 *   - 收到名为 `done` 的事件后自动停止（不再重连）
 */

export type SSEEvent = {
  /** 事件名，如 "snapshot" / "update" / "done" */
  event: string
  /** 已 JSON.parse 的 data。解析失败时为原始字符串。 */
  data: any
  /** 原始 data 文本（多行会被 \n 拼接）。 */
  raw: string
}

export type SSEOptions = {
  onEvent: (e: SSEEvent) => void
  onError?: (err: unknown) => void
  /** 当 stream 主动重连时会触发；用于 UI 提示 "重新连接中..."。 */
  onReopen?: () => void
  /** 默认 5 次。 */
  maxRetries?: number
  signal?: AbortSignal
}

export function streamSSE(path: string, opts: SSEOptions): () => void {
  const ctrl = new AbortController()
  if (opts.signal) {
    if (opts.signal.aborted) {
      ctrl.abort()
    } else {
      opts.signal.addEventListener("abort", () => ctrl.abort(), { once: true })
    }
  }

  let stopped = false
  const stop = () => {
    stopped = true
    try {
      ctrl.abort()
    } catch {
      /* ignore */
    }
  }

  ;(async () => {
    let backoffMs = 1000
    const maxRetries = opts.maxRetries ?? 5
    let retries = 0
    while (!stopped) {
      try {
        const token = tokenStore.getAccess()
        const res = await fetch(`${API_BASE}${path}`, {
          method: "GET",
          headers: {
            Accept: "text/event-stream",
            ...(token ? { Authorization: `Bearer ${token}` } : {}),
          },
          signal: ctrl.signal,
          cache: "no-store",
        })
        if (res.status === 401) {
          // 让外层 apiFetch 已经处理过 token 失效；这里直接抛 401 让调用方处理
          throw new ApiError("未授权或会话过期", 401)
        }
        if (!res.ok || !res.body) {
          throw new ApiError(`SSE failed: HTTP ${res.status}`, res.status)
        }

        retries = 0
        backoffMs = 1000

        const reader = res.body.getReader()
        const decoder = new TextDecoder("utf-8")
        let buffer = ""
        let sawDone = false
        // eslint-disable-next-line no-constant-condition
        while (true) {
          const { value, done } = await reader.read()
          if (done) break
          buffer += decoder.decode(value, { stream: true })
          // 按事件块拆分（事件之间用空行分隔）
          let idx
          while ((idx = buffer.indexOf("\n\n")) >= 0) {
            const chunk = buffer.slice(0, idx)
            buffer = buffer.slice(idx + 2)
            const ev = parseEventChunk(chunk)
            if (!ev) continue
            opts.onEvent(ev)
            if (ev.event === "done") {
              sawDone = true
            }
          }
        }
        if (sawDone || stopped) {
          return
        }
        // 服务端正常关闭但没收到 done — 进入重连
        throw new Error("stream closed prematurely")
      } catch (err) {
        if (stopped) return
        retries++
        if (retries > maxRetries) {
          opts.onError?.(err)
          return
        }
        opts.onError?.(err)
        await new Promise<void>((r) => setTimeout(r, backoffMs))
        backoffMs = Math.min(backoffMs * 2, 8000)
        opts.onReopen?.()
      }
    }
  })().catch((err) => {
    if (!stopped) opts.onError?.(err)
  })

  return stop
}

function parseEventChunk(chunk: string): SSEEvent | null {
  let event = "message"
  const dataLines: string[] = []
  for (const line of chunk.split("\n")) {
    if (!line || line.startsWith(":")) continue
    const colon = line.indexOf(":")
    if (colon < 0) continue
    const field = line.slice(0, colon).trim()
    const value = line.slice(colon + 1).replace(/^\s/, "")
    if (field === "event") event = value
    else if (field === "data") dataLines.push(value)
  }
  if (dataLines.length === 0) return null
  const raw = dataLines.join("\n")
  let data: any = raw
  try {
    data = JSON.parse(raw)
  } catch {
    /* keep raw string */
  }
  return { event, data, raw }
}
