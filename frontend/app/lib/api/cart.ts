import { apiFetch } from "~/lib/api"

export type CartItemDTO = {
  id: number
  user_id: number
  merchant_id: number
  product_id: number
  product_code: string
  sku_id: number
  sku_code: string
  product_name: string
  product_cover: string
  sku_spec_text: string
  qty: number
  currency_id: number
  currency_code: string
  pay_channel?: "wallet" | "offline"
  unit_price_snapshot: string
  line_total_snapshot: string
  available_currency_codes?: string[]
  offline_enabled?: boolean
  offline_currency_code?: string
  checkout_allowed: boolean
  checkout_blocked_reason?: string
  // JSON 字符串：服务端用 jsonb 存
  addon_option_codes: string
  addon_labels: string
  addon_combo_hash: string
  product_type?: "virtual" | "physical"
  created_at: string
  updated_at: string
}

export type AddCartBody = {
  sku_code: string
  qty: number
  currency_code: string
  pay_channel?: "wallet" | "offline"
  addon_option_codes: string[]
  sku_spec_text?: string
  addon_labels?: string[]
}

export const cartApi = {
  list: () => apiFetch<CartItemDTO[]>("/api/v1/me/cart"),
  add: (body: AddCartBody) =>
    apiFetch<CartItemDTO>("/api/v1/me/cart/items", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  setQty: (id: number, qty: number) =>
    apiFetch<CartItemDTO>(`/api/v1/me/cart/items/${id}`, {
      method: "PUT",
      body: JSON.stringify({ qty }),
    }),
  setPayment: (
    id: number,
    body: { currency_code: string; pay_channel: "wallet" | "offline" },
  ) =>
    apiFetch<CartItemDTO>(`/api/v1/me/cart/items/${id}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  setPaymentMany: (body: {
    item_ids: number[]
    currency_code: string
    pay_channel: "wallet" | "offline"
  }) =>
    apiFetch<CartItemDTO[]>("/api/v1/me/cart/payment", {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  remove: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/me/cart/items/${id}`, {
      method: "DELETE",
    }),
  clear: () =>
    apiFetch<{ ok: boolean }>("/api/v1/me/cart", { method: "DELETE" }),
}

// ============ 管理员侧 ============

export type AdminCartUserSummary = {
  user_id: number
  username: string
  nickname: string
  email: string
  item_count: number
  total_qty: number
  updated_at: string
}

export type AdminCartListResp = {
  rows: AdminCartUserSummary[]
  total: number
  page: number
  size: number
}

function qs(o: Record<string, unknown>): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) {
    if (v === undefined || v === null || v === "") continue
    p.set(k, String(v))
  }
  const s = p.toString()
  return s ? `?${s}` : ""
}

export const cartAdminApi = {
  listUsers: (q: {
    page?: number
    size?: number
    user_id?: number
    merchant_id?: number
    keyword?: string
  }) => apiFetch<AdminCartListResp>(`/api/v1/admin/carts${qs(q)}`),
  getUserCart: (userId: number) =>
    apiFetch<CartItemDTO[]>(`/api/v1/admin/carts/users/${userId}`),
  removeItem: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/carts/items/${id}`, {
      method: "DELETE",
    }),
}
