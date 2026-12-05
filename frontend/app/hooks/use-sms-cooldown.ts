import * as React from "react"
import { ApiError } from "~/lib/api"

// 与后端同一手机号的发送间隔（smsSendInterval）保持一致。
export function useSmsCooldown(seconds = 120) {
  const [left, setLeft] = React.useState(0)
  const [sending, setSending] = React.useState(false)

  React.useEffect(() => {
    if (left <= 0) return
    const t = window.setTimeout(() => setLeft((n) => n - 1), 1000)
    return () => window.clearTimeout(t)
  }, [left])

  const send = React.useCallback(
    async (fn: () => Promise<void>) => {
      if (sending || left > 0) return
      setSending(true)
      try {
        await fn()
        setLeft(seconds)
      } catch (err) {
        // 被限流时按服务端返回的剩余秒数倒计时，避免按钮可点但必然失败。
        const wait =
          err instanceof ApiError && err.status === 429
            ? Number((err.data as { retry_after?: unknown })?.retry_after)
            : 0
        if (wait > 0) setLeft(Math.ceil(wait))
        throw err
      } finally {
        setSending(false)
      }
    },
    [left, seconds, sending],
  )

  return { left, sending, send, busy: sending || left > 0 }
}
