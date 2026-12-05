import { apiFetch } from "~/lib/api"
import type { Paginated } from "./types"
import type { RecipientTarget } from "./announcements"

export type Notification = {
  id: number
  user_id: number
  category: string
  title: string
  content: string
  link_url?: string
  payload?: string
  read_at?: string | null
  source?: string
  created_at: string
  updated_at: string
}

export type NotificationTemplate = {
  id: number
  code: string
  title: string
  content: string
  category: string
  enabled: boolean
  created_at: string
  updated_at: string
}

export type NotificationSendInput = {
  target: RecipientTarget
  title?: string
  content?: string
  link_url?: string
  category?: string
  payload?: string
  template?: string
  vars?: Record<string, string>
}

export type TemplateInput = {
  code: string
  title: string
  content: string
  category?: string
  enabled?: boolean
}

function toQuery(q: Record<string, unknown>): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(q)) {
    if (v === undefined || v === null || v === "") continue
    sp.set(k, String(v))
  }
  const s = sp.toString()
  return s ? `?${s}` : ""
}

export const notificationsApi = {
  send(input: NotificationSendInput) {
    return apiFetch<{ sent: number }>("/api/v1/notifications/send", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  mine(q: { page?: number; size?: number; category?: string; only_unread?: boolean } = {}) {
    return apiFetch<Paginated<Notification>>(`/api/v1/me/notifications${toQuery(q)}`)
  },
  unreadCount() {
    return apiFetch<{ unread: number }>(`/api/v1/me/notifications/unread-count`)
  },
  markRead(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/me/notifications/${id}/read`, {
      method: "POST",
    })
  },
  markAllRead() {
    return apiFetch<{ ok: boolean }>(`/api/v1/me/notifications/read-all`, {
      method: "POST",
    })
  },
  remove(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/me/notifications/${id}`, {
      method: "DELETE",
    })
  },

  // 模板管理
  templates: {
    list(q?: string) {
      return apiFetch<{ items: NotificationTemplate[] }>(
        `/api/v1/notification-templates${q ? `?q=${encodeURIComponent(q)}` : ""}`,
      )
    },
    create(input: TemplateInput) {
      return apiFetch<NotificationTemplate>("/api/v1/notification-templates", {
        method: "POST",
        body: JSON.stringify(input),
      })
    },
    update(id: number, input: TemplateInput) {
      return apiFetch<NotificationTemplate>(`/api/v1/notification-templates/${id}`, {
        method: "PUT",
        body: JSON.stringify(input),
      })
    },
    remove(id: number) {
      return apiFetch<{ ok: boolean }>(`/api/v1/notification-templates/${id}`, {
        method: "DELETE",
      })
    },
  },
}
