import { apiFetch } from "~/lib/api"
import type { Shipment } from "./mall"

export type DispatchInput = {
  carrier_code: string
  carrier_name?: string
  tracking_number: string
  sender_phone?: string
  receiver_phone?: string
  note?: string
}

export type BatchRefreshInput = {
  order_codes?: string[]
  only_older_than_minutes?: number
  max?: number
}

export type BatchRefreshItem = {
  order_code: string
  ok: boolean
  status?: string
  error?: string
}

export type BatchRefreshReport = {
  total: number
  refreshed: number
  failed: number
  skipped: number
  items: BatchRefreshItem[]
}

// 跨订单物流列表行（管理页用）
export type ShipmentListRow = Shipment & {
  order_status: string
  order_total: string
  order_currency: string
  order_placed_at: string
  buyer_user_id: number
  buyer_username?: string
  buyer_nickname?: string
  buyer_bili_uid?: string
  product_name?: string
  product_id?: number
}

export type ShipmentListResp = {
  items: ShipmentListRow[]
  total: number
  page: number
  size: number
}

export type ImportRow = {
  identifier: string
  carrier_code?: string
  tracking_number: string
  sender_phone?: string
  receiver_phone?: string
  note?: string
}

export type ImportInput = {
  identifier_type: "order_code" | "bili_uid"
  items: ImportRow[]
  auto_refresh?: boolean
}

export type ImportItemReport = {
  identifier: string
  order_code?: string
  ok: boolean
  error?: string
  tracking_number?: string
}

export type ImportReport = {
  total: number
  success: number
  failed: number
  items: ImportItemReport[]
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

export const logisticsApi = {
  // 跨订单物流管理列表
  adminListShipments: (q: {
    status?: string
    carrier_code?: string
    keyword?: string
    page?: number
    size?: number
  } = {}) =>
    apiFetch<ShipmentListResp>(`/api/v1/admin/mall/shipments${qs(q)}`),

  // 批量导入
  adminImport: (input: ImportInput) =>
    apiFetch<ImportReport>(`/api/v1/admin/mall/shipments/import`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  // 用户侧
  get: (code: string) =>
    apiFetch<Shipment>(`/api/v1/mall/orders/${code}/shipment`),
  // phoneTail：可选的收件人手机号后四位（用户在弹窗 / 抽屉补填后重试时带上）。
  userRefresh: (code: string, phoneTail?: string) =>
    apiFetch<Shipment>(`/api/v1/mall/orders/${code}/shipment/refresh`, {
      method: "POST",
      body: phoneTail ? JSON.stringify({ phone_tail: phoneTail }) : undefined,
    }),

  // 管理员
  adminDispatch: (code: string, input: DispatchInput) =>
    apiFetch<Shipment>(`/api/v1/admin/mall/orders/${code}/dispatch`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  adminUpdate: (code: string, input: DispatchInput) =>
    apiFetch<Shipment>(`/api/v1/admin/mall/orders/${code}/shipment`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  adminRefresh: (code: string, phoneTail?: string) =>
    apiFetch<Shipment>(
      `/api/v1/admin/mall/orders/${code}/shipment/refresh`,
      {
        method: "POST",
        body: phoneTail ? JSON.stringify({ phone_tail: phoneTail }) : undefined,
      },
    ),
  adminBatchRefresh: (input: BatchRefreshInput) =>
    apiFetch<BatchRefreshReport>(
      `/api/v1/admin/mall/orders/shipment/refresh-batch`,
      {
        method: "POST",
        body: JSON.stringify(input),
      },
    ),
  adminTest: (input: {
    carrier_code?: string
    tracking_number: string
    sender_phone?: string
    receiver_phone?: string
  }) =>
    apiFetch<Shipment>(`/api/v1/admin/mall/logistics/test`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
}

// === 常见快递公司编码（仅作下拉默认推荐，showapi 支持上百种） ===
export const COMMON_CARRIERS: { code: string; label: string }[] = [
  { code: "auto", label: "自动识别" },
  { code: "shunfeng", label: "顺丰速运" },
  { code: "yuantong", label: "圆通速递" },
  { code: "zhongtong", label: "中通快递" },
  { code: "shentong", label: "申通快递" },
  { code: "yunda", label: "韵达快递" },
  { code: "youzhengguonei", label: "邮政国内" },
  { code: "ems", label: "EMS" },
  { code: "jd", label: "京东物流" },
  { code: "debangkuaidi", label: "德邦快递" },
  { code: "tiantian", label: "天天快递" },
  { code: "huitongkuaidi", label: "百世快递" },
  { code: "jtexpress", label: "极兔速递" },
]

// 后端业务码：物流查询需要收件人手机号后四位（与 backend response.CodeShipmentPhoneRequired 对应）。
// 命中后前端弹窗 / 抽屉让用户补填手机尾号，而非当成普通刷新失败。
export const SHIPMENT_PHONE_REQUIRED_CODE = 4101

export const SHIPMENT_STATUS_LABEL: Record<string, string> = {
  pending: "待发货",
  dispatched: "已发货",
  in_transit: "运输中",
  delivering: "派送中",
  delivered: "已签收",
  exception: "异常",
}
