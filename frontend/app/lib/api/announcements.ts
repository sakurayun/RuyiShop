import { apiFetch } from "~/lib/api"
import type { Paginated } from "./types"

export type RecipientTarget = {
  all?: boolean
  user_ids?: number[]
  role_ids?: number[]
  group_ids?: number[]
}

export type Announcement = {
  id: number
  title: string
  content: string
  priority: number // 0 普通 / 1 重要 / 2 紧急
  pinned: boolean
  force_popup: boolean
  publish_at: string
  expire_at?: string | null
  status: number // 0 草稿 / 1 已发布 / 2 撤回
  target_all: boolean
  target_users?: { id: number; username: string; nickname?: string }[]
  target_roles?: { id: number; code: string; name: string }[]
  target_groups?: { id: number; code: string; name: string }[]
  created_by: number
  created_at: string
  updated_at: string
}

export type AnnouncementMine = Announcement & {
  is_read: boolean
  read_at?: string | null
}

export type AnnouncementInput = {
  title: string
  content: string
  priority?: number
  pinned?: boolean
  force_popup?: boolean
  publish_at?: string
  expire_at?: string | null
  status?: number
  target: RecipientTarget
}

export type AnnouncementListQuery = {
  page?: number
  size?: number
  q?: string
  status?: number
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

export const announcementsApi = {
  // 后台
  list(q: AnnouncementListQuery = {}) {
    return apiFetch<Paginated<Announcement>>(`/api/v1/announcements${toQuery(q)}`)
  },
  get(id: number) {
    return apiFetch<Announcement>(`/api/v1/announcements/${id}`)
  },
  create(input: AnnouncementInput) {
    return apiFetch<Announcement>("/api/v1/announcements", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  update(id: number, input: AnnouncementInput) {
    return apiFetch<Announcement>(`/api/v1/announcements/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  publish(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/announcements/${id}/publish`, {
      method: "POST",
    })
  },
  withdraw(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/announcements/${id}/withdraw`, {
      method: "POST",
    })
  },
  remove(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/announcements/${id}`, {
      method: "DELETE",
    })
  },

  // 当前用户
  mine(q: { page?: number; size?: number; only_unread?: boolean } = {}) {
    return apiFetch<Paginated<AnnouncementMine>>(`/api/v1/me/announcements${toQuery(q)}`)
  },
  popups() {
    return apiFetch<{ items: AnnouncementMine[] }>(`/api/v1/me/announcements/popups`)
  },
  unreadCount() {
    return apiFetch<{ unread: number }>(`/api/v1/me/announcements/unread-count`)
  },
  markRead(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/me/announcements/${id}/read`, {
      method: "POST",
    })
  },
}
