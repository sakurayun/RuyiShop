import { apiFetch } from "~/lib/api"

export type AsyncTaskStatus =
  | "pending"
  | "running"
  | "success"
  | "failed"
  | "canceled"

export type AsyncTask<TPayload = unknown, TResult = unknown> = {
  id: number
  code: string
  payload?: TPayload
  status: AsyncTaskStatus
  progress: number
  stage: string
  message: string
  result?: TResult
  operator_id: number
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export const asyncTaskApi = {
  get: (id: number) => apiFetch<AsyncTask>(`/api/v1/admin/tasks/${id}`),
  list: (q: { code?: string; status?: AsyncTaskStatus; page?: number; size?: number } = {}) => {
    const sp = new URLSearchParams()
    if (q.code) sp.set("code", q.code)
    if (q.status) sp.set("status", q.status)
    if (q.page) sp.set("page", String(q.page))
    if (q.size) sp.set("size", String(q.size))
    const qs = sp.toString()
    return apiFetch<{ items: AsyncTask[]; total: number }>(
      `/api/v1/admin/tasks${qs ? "?" + qs : ""}`,
    )
  },
  cancel: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/tasks/${id}/cancel`, {
      method: "POST",
    }),
  /** SSE 路径（仅返回字符串，由 streamSSE 拼前缀）。 */
  streamPath: (id: number) => `/api/v1/admin/tasks/${id}/stream`,
}

export function isTerminal(s: AsyncTaskStatus): boolean {
  return s === "success" || s === "failed" || s === "canceled"
}
