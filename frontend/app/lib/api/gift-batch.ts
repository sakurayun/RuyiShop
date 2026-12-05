import { apiFetch } from "~/lib/api"

// 批量派发礼物订单 —— 管理端 API 客户端。

export type GiftBatchStatus = "draft" | "published"

export type GiftBatchTask = {
  id: number
  name: string
  note?: string
  merchant_id: number
  status: GiftBatchStatus
  allow_address_change: boolean
  address_change_deadline?: string | null
  created_by_user_id: number
  published_at?: string | null
  recipient_count: number
  order_count: number
  created_at: string
  updated_at: string
}

// 列表行附商家名
export type GiftBatchTaskRow = GiftBatchTask & {
  merchant_name?: string
}

export type GiftBatchItem = {
  id: number
  task_id: number
  recipient_id: number
  product_id: number
  sku_id: number
  qty: number
  product_name: string
  sku_code: string
  sku_spec_text?: string
  order_item_id?: number
}

export type GiftBatchRecipient = {
  id: number
  task_id: number
  /** 按平台用户添加的成员为空（发布前不记账号的 B 站 UID），用 user_id 标识 */
  bili_uid: string
  nickname?: string
  avatar?: string
  user_id: number
  recipient_name?: string
  phone?: string
  address?: string
  allow_address_change_override?: boolean | null
  address_deadline_override?: string | null
  order_id?: number
  order_code?: string
  created_at: string
  updated_at: string
}

/** 名单成员的标识：B 站 UID，按平台用户添加的显示用户 ID。 */
export function recipientIdLabel(r: Pick<GiftBatchRecipient, "bili_uid" | "user_id">): string {
  return r.bili_uid ? `UID ${r.bili_uid}` : `用户 #${r.user_id}`
}

/** 名单成员的显示名：昵称，没有时用标识。 */
export function recipientDisplayName(
  r: Pick<GiftBatchRecipient, "nickname" | "bili_uid" | "user_id">,
): string {
  return r.nickname || (r.bili_uid ? `B站 ${r.bili_uid}` : `用户 #${r.user_id}`)
}

export type GiftBatchRecipientDetail = GiftBatchRecipient & {
  items: GiftBatchItem[]
}

export type GiftBatchDetail = {
  task: GiftBatchTask
  recipients: GiftBatchRecipientDetail[]
}

export type GiftBatchImportReport = {
  imported: number
  skipped: number
  created_users: number
  errors: string[]
  /** 后端检测到重复 bili_uid，本次未入库；前端弹窗二次确认后带 confirm=true 重发即可 */
  requires_confirm?: boolean
  /** 与该任务已存在重复的 bili_uid 列表，requires_confirm=true 时回填 */
  duplicates?: string[]
}

// 名单成员输入（手填 / Excel 解析 / B 站回馈中奖名单导入的统一结构）
// user_id 与 bili_uid 二选一：传 user_id 由后端反查 bili_uid+nickname+avatar
export type RecipientInput = {
  user_id?: number
  bili_uid?: string
  nickname?: string
  avatar?: string
  recipient_name?: string
  phone?: string
  address?: string
}

export type Paginated<T> = {
  items: T[]
  total: number
  page: number
  size: number
}

export type CreateTaskBody = {
  name: string
  note?: string
  merchant_id: number
  allow_address_change: boolean
  address_change_deadline?: string | null
}

export type UpdateRecipientBody = {
  recipient_name: string
  phone: string
  address: string
  allow_address_change_override?: boolean | null
  address_deadline_override?: string | null
}

const BASE = "/api/v1/admin/mall/gift-batches"

export const giftBatchApi = {
  listTasks: (q: { status?: string; merchant_id?: number; page?: number; size?: number } = {}) => {
    const sp = new URLSearchParams()
    if (q.status) sp.set("status", q.status)
    if (q.merchant_id) sp.set("merchant_id", String(q.merchant_id))
    if (q.page) sp.set("page", String(q.page))
    if (q.size) sp.set("size", String(q.size))
    const suffix = sp.toString() ? `?${sp}` : ""
    return apiFetch<Paginated<GiftBatchTaskRow>>(`${BASE}${suffix}`).then((r) => ({
      ...r,
      items: r.items ?? [],
    }))
  },

  createTask: (body: CreateTaskBody) =>
    apiFetch<GiftBatchTask>(BASE, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  getTask: (id: number) =>
    apiFetch<GiftBatchDetail>(`${BASE}/${id}`).then((r) => ({
      ...r,
      recipients: r.recipients ?? [],
    })),

  updateTask: (id: number, body: CreateTaskBody) =>
    apiFetch<GiftBatchTask>(`${BASE}/${id}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),

  deleteTask: (id: number) =>
    apiFetch<{ ok: boolean }>(`${BASE}/${id}`, { method: "DELETE" }),

  importRecipients: (
    id: number,
    recipients: RecipientInput[],
    confirm = false,
  ) =>
    apiFetch<GiftBatchImportReport>(`${BASE}/${id}/recipients`, {
      method: "POST",
      body: JSON.stringify({ recipients, confirm }),
    }),

  updateRecipient: (id: number, rid: number, body: UpdateRecipientBody) =>
    apiFetch<GiftBatchRecipient>(`${BASE}/${id}/recipients/${rid}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),

  removeRecipient: (id: number, rid: number) =>
    apiFetch<{ ok: boolean }>(`${BASE}/${id}/recipients/${rid}`, {
      method: "DELETE",
    }),

  addItems: (
    id: number,
    body: {
      recipient_ids: number[]
      items: Array<{ sku_code: string; qty: number }>
    },
  ) =>
    apiFetch<{ added: number }>(`${BASE}/${id}/items`, {
      method: "POST",
      body: JSON.stringify(body),
    }),

  updateItemQty: (id: number, itemId: number, qty: number) =>
    apiFetch<{ ok: boolean }>(`${BASE}/${id}/items/${itemId}`, {
      method: "PUT",
      body: JSON.stringify({ qty }),
    }),

  removeItem: (id: number, itemId: number) =>
    apiFetch<{ ok: boolean }>(`${BASE}/${id}/items/${itemId}`, {
      method: "DELETE",
    }),

  publish: (id: number) =>
    apiFetch<{ recipient_count: number; order_count: number }>(
      `${BASE}/${id}/publish`,
      { method: "POST", body: "{}" },
    ),
}
