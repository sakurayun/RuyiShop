import * as React from "react"
import { streamSSE } from "~/lib/sse"
import {
  asyncTaskApi,
  isTerminal,
  type AsyncTask,
  type AsyncTaskStatus,
} from "~/lib/api/async-task"

/**
 * useAsyncTask
 *
 * 订阅一个后端 AsyncTask 的实时进度。
 *
 * 行为：
 *  1. 初次挂载：拉一次快照；如果已是终态，直接停在那里
 *  2. 否则：连 SSE，自动应用 snapshot / update / done 事件
 *  3. 断流：useAsyncTask 自己内部由 streamSSE 重连最多 5 次；同时降级到每 2s 轮询 GET 接口
 *  4. 卸载：abort SSE，stop 轮询
 *
 * 用法：
 *   const { task, error, reconnecting, cancel } = useAsyncTask(taskId)
 */
export function useAsyncTask(taskId: number | null | undefined) {
  const [task, setTask] = React.useState<AsyncTask | null>(null)
  const [error, setError] = React.useState<string | null>(null)
  const [reconnecting, setReconnecting] = React.useState(false)
  // 累积的 update 文本（最近 N 条用于失败列表 / 调试）
  const [trail, setTrail] = React.useState<string[]>([])

  const stopRef = React.useRef<(() => void) | null>(null)
  const pollRef = React.useRef<ReturnType<typeof setInterval> | null>(null)

  const stopPoll = React.useCallback(() => {
    if (pollRef.current) {
      clearInterval(pollRef.current)
      pollRef.current = null
    }
  }, [])

  React.useEffect(() => {
    if (!taskId) return
    let canceled = false
    setTask(null)
    setError(null)
    setTrail([])

    // 1) 拉一次快照
    asyncTaskApi
      .get(taskId)
      .then((row) => {
        if (canceled) return
        setTask(row)
        if (isTerminal(row.status)) {
          return
        }
        // 2) 接 SSE
        const stop = streamSSE(asyncTaskApi.streamPath(taskId), {
          onEvent: (ev) => {
            if (ev.event === "snapshot" || ev.event === "done") {
              const t = ev.data as AsyncTask
              setTask((prev) => ({ ...(prev ?? ({} as AsyncTask)), ...t }))
              if (ev.event === "done" || (t && isTerminal(t.status as AsyncTaskStatus))) {
                stopPoll()
              }
            } else if (ev.event === "update") {
              const u = ev.data as Partial<AsyncTask> & { status?: AsyncTaskStatus }
              setTask((prev) => prev ? { ...prev, ...u } as AsyncTask : prev)
              if (u.message) {
                setTrail((arr) => {
                  const next = [...arr, u.message!]
                  return next.length > 50 ? next.slice(-50) : next
                })
              }
              setReconnecting(false)
            }
          },
          onReopen: () => setReconnecting(true),
          onError: (err) => {
            if (canceled) return
            // SSE 出错时启动 2s 轮询作为兜底
            setReconnecting(true)
            if (!pollRef.current) {
              pollRef.current = setInterval(async () => {
                try {
                  const row = await asyncTaskApi.get(taskId)
                  setTask(row)
                  setReconnecting(false)
                  if (isTerminal(row.status)) {
                    stopPoll()
                  }
                } catch (e) {
                  setError(e instanceof Error ? e.message : String(e))
                }
              }, 2000)
            }
            void err
          },
        })
        stopRef.current = stop
      })
      .catch((err) => {
        if (canceled) return
        setError(err instanceof Error ? err.message : String(err))
      })

    return () => {
      canceled = true
      stopRef.current?.()
      stopRef.current = null
      stopPoll()
    }
  }, [taskId, stopPoll])

  const cancel = React.useCallback(async () => {
    if (!taskId) return
    try {
      await asyncTaskApi.cancel(taskId)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }, [taskId])

  return { task, error, reconnecting, trail, cancel }
}
