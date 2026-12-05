import { apiFetch } from "~/lib/api"

/** 后台概览（GET /admin/dashboard）。只有计数与排行，不涉及金额。 */
export type DashboardView = {
  scope: "global" | "merchant"
  merchant_id?: number
  merchant_name?: string
  /** 排行与「本期」的统计天数；0 = 全部 */
  days: number
  generated_at: string
  /** 仅全局 */
  platform?: {
    users: number
    users_new: number
    merchants: number
    merchants_enabled: number
    accounts: number
    accounts_connected: number
  }
  products: {
    total: number
    listed: number
    draft: number
    pending_review: number
    delisted: number
  }
  orders: {
    paid: number
    paid_today: number
    period: number
    pending: number
    by_status: Record<string, number>
  }
  redemptions: {
    total: number
    today: number
    period: number
    period_qty: number
    revoked: number
    buyers: number
    shop: number
    workshop: number
  }
  attempts: {
    today: number
    today_success: number
    today_failed: number
    blocked: number
  }
  trend: {
    date: string
    redemptions: number
    orders: number
  }[]
  top_products: {
    product_id: number
    code: string
    name: string
    cover_url: string
    merchant_name: string
    redemptions: number
    qty: number
  }[]
  /** 仅全局 */
  top_merchants?: {
    merchant_id: number
    name: string
    redemptions: number
    orders: number
  }[]
  top_shops: {
    account_id: number
    label: string
    merchant_name: string
    redemptions: number
    qty: number
  }[]
  recent: {
    id: number
    external_order_id: string
    created_at: string
    product_name: string
    merchant_name: string
    buyer: string
    bili_name: string
    source: "workshop" | "shop"
    qty: number
    revoked: boolean
  }[]
}

export type DashboardDays = 0 | 7 | 30 | 90

export const dashboardApi = {
  /** scope=merchant 时店铺取当前店铺（X-Merchant-Id）；全局视图仅超管。 */
  get: (scope: "global" | "merchant", days: DashboardDays) =>
    apiFetch<DashboardView>(
      `/api/v1/admin/dashboard?scope=${scope}&days=${days}`
    ),
}

