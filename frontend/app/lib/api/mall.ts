import { API_BASE, apiFetch } from "~/lib/api"
import type { Paginated } from "./types"

// ==================== 类型 ====================

export type Currency = {
  id: number
  code: string
  name: string
  symbol: string
  decimal_places: number
  is_enabled: boolean
  sort_order: number
  default_validity_days?: number | null
}

export type ExpiringSoonView = {
  amount: string
  expires_at: string | null
  batches: number
}

export type BalanceView = {
  currency_id: number
  currency_code: string
  currency_name: string
  symbol: string
  decimal_places: number
  balance: string
  frozen: string
  expiring_soon?: ExpiringSoonView | null
}

export type CurrencyLedger = {
  id: number
  user_id: number
  currency_id: number
  kind: string
  change: string
  balance_after: string
  frozen_after: string
  ref_type: string
  ref_id: string
  memo?: string
  operator_user_id?: number
  created_at: string
}

export type PointBatchView = {
  id: number
  user_id: number
  currency_id: number
  currency_code: string
  granted_amount: string
  remaining_amount: string
  granted_at: string
  expires_at: string | null
  status: "active" | "exhausted" | "expired"
  source_ref_type?: string
  source_ref_id?: string
  source_ledger_id?: number
  memo?: string
}

export type Merchant = {
  id: number
  code: string
  name: string
  logo_url?: string
  description?: string
  contact_info?: string
  is_enabled: boolean
  /** 前台隐藏：照常营业，但不出现在店铺列表 / 大厅 / 搜索 / 分类里（有链接仍能打开） */
  is_hidden?: boolean
  sort_order: number
}

export type OfflineTradePhrase = {
  id: number
  merchant_id: number
  body: string
  is_default: boolean
  sort_order: number
}

export type MerchantMember = {
  id: number
  merchant_id: number
  user_id: number
  role: "owner" | "admin" | "staff"
  permissions?: string
  /** 列表接口附带的用户信息（用户被删时为空串） */
  username?: string
  nickname?: string
  avatar?: string
}

export type ProductCategory = {
  id: number
  parent_id: number | null
  code: string
  name: string
  icon_url?: string
  sort_order: number
  is_enabled: boolean
  /** 仅超管可选：店铺成员给商品选分类（新建 / 换分类 / B站导入）时不能选它；只管自己，不连带子分类。 */
  super_only?: boolean
  /** 直接挂在该分类下的商品数；只有超管调后台列表时才有。 */
  product_count?: number
}

export type Product = {
  id: number
  merchant_id: number
  code: string
  name: string
  subtitle?: string
  category_id?: number | null
  product_type?: "virtual" | "physical"
  cover_url?: string
  /** 封面图原始宽高，由后端从 files 表回填；0 表示未知（外链或老数据未 backfill）。
   *  用于前端在图片加载完成前按 aspect-ratio 预留占位高度，避免瀑布流 reflow。 */
  cover_width?: number
  cover_height?: number
  brief?: string
  detail_md?: string
  delivery_note?: string
  /** pending_review：已提交上架审核，等待平台超管处理（前台不可见、不可购买）。 */
  status: "draft" | "listed" | "delisted" | "pending_review"
  /** 后台列表 / 详情附带：最近一次上架申请（审核中、驳回原因）。 */
  listing_review?: ListingReview | null
  /** 后台列表附带（未上架的商品）：离上架还差几项。 */
  readiness?: ReadinessSummary
  /** 上架但不展示：与 status 正交。true 时不出现在列表/搜索/分类里，
   *  但拿到链接仍可打开、可下单、可走专用渠道兑换。 */
  is_hidden?: boolean
  sort_order: number
  /** 每人限购件数（同一商品所有规格合计；赠送不算），0 = 不限 */
  per_user_limit?: number
  /** 仅在B站购买：绑定了B站商品时付费规格不能在商城下单，商品页只给B站购买二维码 */
  bili_only?: boolean
  workshop_redeem_start_at?: string | null
  created_by_user_id?: number
  spec_snapshot?: string
  // 公共列表附带：最低基础价格（跨可见 SKU 与启用价目的最小值）。
  min_price?: string
  min_price_currency?: string
  min_price_symbol?: string
  /** 公共列表附带：可售库存合计 = Σ(stock_total - stock_reserved) over 非 hidden SKU */
  available_stock?: number
  /** 公共列表附带：商品级封面/画廊图（最多 5 张，按 sort_order 升序）。
   *  移动端 /shop 卡片用于封面轮播；为空数组时无图可显示。
   *  PC 端瀑布流仍以 cover_url 单图为主。 */
  cover_urls?: string[]
  /** 划线原价（可选，未来后端补字段时启用）。 */
  original_price?: string
  original_price_currency?: string
  /** 由 model.Base 注入；移动端 /shop 用来判定"新品"徽章（30 天内）。 */
  created_at?: string
  merchant_code?: string
  merchant_name?: string
  merchant_logo_url?: string
}

export type SpecAxis = {
  id: number
  product_id: number
  code: string
  name: string
  description?: string
  sort_order: number
  is_required: boolean
  is_enabled: boolean
  /** 'text'(默认卡片) | 'color'(无边框圆形色块) | 'duration'(插件许可证有效期) */
  display_mode?: "text" | "color" | "duration"
}

export type SpecOption = {
  id: number
  axis_id: number
  code: string
  label: string
  description?: string
  swatch_url?: string
  /** 当所属轴 display_mode='color' 时使用，#RRGGBB / #RRGGBBAA */
  color_hex?: string
  sort_order: number
  is_enabled: boolean
  validity_permanent?: boolean
  validity_days?: number
  validity_hours?: number
  validity_minutes?: number
  validity_seconds?: number
}

export function formatSpecValidity(input: {
  validity_permanent?: boolean
  validity_days?: number
  validity_hours?: number
  validity_minutes?: number
  validity_seconds?: number
}): string {
  if (input.validity_permanent) return "永久有效"
  const parts: string[] = []
  if ((input.validity_days ?? 0) > 0) parts.push(`${input.validity_days}天`)
  if ((input.validity_hours ?? 0) > 0) parts.push(`${input.validity_hours}小时`)
  if ((input.validity_minutes ?? 0) > 0)
    parts.push(`${input.validity_minutes}分`)
  if ((input.validity_seconds ?? 0) > 0)
    parts.push(`${input.validity_seconds}秒`)
  return parts.length > 0 ? parts.join("") : "永久有效"
}

// 编码由后端生成（opt1、opt2…），新建与修改都不传。
export type SpecOptionWrite = {
  label?: string
  description?: string
  swatch_url?: string
  color_hex?: string
  sort_order?: number
  validity_permanent?: boolean
  validity_days?: number
  validity_hours?: number
  validity_minutes?: number
  validity_seconds?: number
}

export type SkuOption = {
  id: number
  sku_id: number
  axis_id: number
  option_id?: number | null
}

export type SkuPrice = {
  id: number
  sku_id: number
  currency_id: number
  price: string
  compare_at_price?: string
  is_enabled: boolean
  // publicFull 聚合接口会附带：currency_code 由 currency_id 关联得到。
  currency_code?: string
}

export type Sku = {
  id: number
  product_id: number
  code: string
  combo_hash: string
  status: "active" | "sold_out" | "hidden"
  stock_total: number
  stock_reserved: number
  stock_version: number
  safety_stock: number
  weight_gram?: number
  memo?: string
  extra_meta?: string
  /** SKU 自定义封面（用户选中此 SKU 时优先替换商品封面/轮播首图） */
  cover_url?: string
  offline_enabled?: boolean
  offline_currency_id?: number | null
  offline_phrase_id?: number | null
  /** 公开聚合附带：绑定币种 code；未开启或绑定价失效时为空 */
  offline_currency_code?: string
}

export type SkuView = Sku & {
  options: SkuOption[]
  prices: SkuPrice[]
  /** 该 SKU 的轮播图列表（scope=sku，按 sort_order 排序） */
  media_urls?: string[]
  /** 规格选项名，如「黑色 / L」；没有规格时为空，展示时回退到编码 */
  spec_label?: string
}

/** 买家侧可见 SKU：上架或售罄。hidden 即使被接口误带回也不应渲染。 */
export function isPublicSku(
  sku: { status?: string } | null | undefined
): boolean {
  return sku?.status === "active" || sku?.status === "sold_out"
}

export type Addon = {
  id: number
  product_id: number
  code: string
  name: string
  description?: string
  select_mode: "single" | "multi"
  is_required: boolean
  min_pick?: number | null
  max_pick?: number | null
  sort_order: number
  is_enabled: boolean
  /** 'text' | 'color' 同 SpecAxis */
  display_mode?: "text" | "color"
}

export type AddonOption = {
  id: number
  addon_id: number
  code: string
  label: string
  price_delta_mode: "fixed" | "multiplier"
  price_delta_amount?: string
  price_delta_rate?: string
  stock?: number | null
  applicable_sku_ids?: string
  is_enabled: boolean
  sort_order: number
  /** 当所属 Addon display_mode='color' 时使用 */
  color_hex?: string
  /** 选中此选项时是否替换轮播/详情图 */
  replaces_media?: boolean
  /** 该选项关联的轮播图列表 */
  media_urls?: string[]
  /** 选项独立封面（列表小卡片用；空回落到 media_urls[0]） */
  cover_url?: string
}

export type AddonGroupView = {
  ID: number
  ProductID: number
  Code: string
  Name: string
  Description: string
  select_mode: "single" | "multi"
  is_required: boolean
  min_pick?: number | null
  max_pick?: number | null
  display_mode?: "text" | "color"
  Options: Array<{
    id: number
    code: string
    label: string
    price_delta_mode: "fixed" | "multiplier"
    price_delta_amount: string
    price_delta_rate?: string
    stock?: number | null
    applicable_sku_ids?: string
    color_hex?: string
    replaces_media?: boolean
    media_urls?: string[]
    cover_url?: string
  }>
}

export type Violation = { code: string; message: string }
export type AddonBreakdown = {
  addon_code: string
  option_code: string
  mode: "fixed" | "multiplier"
  delta_amount: string
  delta_rate?: string
}

export type PreviewResult = {
  valid: boolean
  currency_code: string
  decimal_places: number
  unit_base_price: string
  addon_breakdown: AddonBreakdown[]
  unit_addon_amount: string
  unit_price_final: string
  line_total: string
  violations: Violation[]
}

export type Order = {
  id: number
  code: string
  merchant_id: number
  product_id: number
  buyer_user_id: number
  assignee_user_id?: number
  currency_id: number
  currency_code: string
  subtotal: string
  addon_amount: string
  total_amount: string
  status:
    | "pending_ops"
    | "quoted"
    | "pending_pay"
    | "pending_form"
    | "in_progress"
    | "pending_accept"
    | "completed"
    | "closed"
  note?: string
  /** 订单来源：空 = 普通自助下单；gift_batch = 批量派发礼物订单；gift = 店铺 / 超管赠送的商品 */
  source?: "" | "gift_batch" | "bili_workshop" | "gift"
  batch_task_id?: number
  placed_at: string
  paid_at?: string
  closed_at?: string
  pay_channel?: "wallet" | "offline" | "online"
  offline_phrase_snapshot?: string
  merchant_code?: string
  merchant_name?: string
  merchant_logo_url?: string
}

// 列表行：附 product_type + shipment 摘要（来自 LEFT JOIN）
export type OrderListRow = Order & {
  product_type?: "virtual" | "physical"
  shipment_status?:
    | "pending"
    | "dispatched"
    | "in_transit"
    | "delivering"
    | "delivered"
    | "exception"
    | null
  carrier_name?: string | null
  carrier_code?: string | null
  tracking_number?: string | null
  last_event_text?: string | null
  last_event_time?: string | null
  /** 是否已关联收货地址（OrderAddress 一对一） */
  has_address?: boolean
  /** 收货信息摘要：列表用，has_address=false 时为空 */
  ship_recipient?: string
  ship_phone?: string
  ship_region?: string
  ship_detail?: string
  // 买家概要（管理后台列表用）
  buyer_username?: string
  buyer_nickname?: string
  buyer_avatar?: string
  buyer_bili_uid?: string
  // 商品概要（管理后台列表用）：第一条订单项的下单快照名称 / 规格，主商品当前封面，订单项条数与总件数
  item_name?: string
  item_spec?: string
  item_lines?: number
  item_qty?: number
  item_cover_url?: string
  // 运营信息（管理后台列表）：来源、B站兑换、应用授权
  channel?: OrderChannel
  redeem_external_id?: string
  redeem_revoked?: boolean
  app_grant?: "active" | "suspended" | "revoked"
}

/** 订单来源。 */
export type OrderChannel =
  | "purchase"
  | "free_claim"
  | "redeem_workshop"
  | "redeem_shop"
  | "gift"
  | "gift_batch"

/** 商家后台订单列表的运营筛选。 */
export type AdminOrderFilters = {
  product_type?: "virtual" | "physical"
  channel?: "purchase" | "free_claim" | "redeem" | "gift"
}

/** 店铺订单的运营概况（GET /admin/mall/orders 的 ops_summary）。 */
export type OrderOpsSummary = {
  total: number
  paid: number
  virtual: number
  physical: number
  purchase: number
  free_claim: number
  redeemed: number
  redeem_shop: number
  gift: number
}

/** 管理后台订单详情的运营信息（详情接口的 ops）。 */
export type OrderOps = {
  channel: OrderChannel
  paid: boolean
  redemption?: {
    external_order_id: string
    source: string
    account_label: string
    external_label: string
    qty: number
    bili_name?: string
    created_at: string
    /** B站实际付款时间；历史或上游缺失时为空，不使用兑换时间代替。 */
    purchased_at?: string | null
    /** B站资金退款实际完成时间，不是商城巡检/撤权时间。 */
    refunded_at?: string | null
    attempts: number
    refund_checked_at?: string
    revoked_at?: string
    revoke_reason?: string
  }
  grants: { permanent: boolean; seconds: number; effective_at: string; revoked_at?: string; suspended_at?: string }[]
}

/** 订单买家概要（管理后台订单详情接口附带）。 */
export type OrderBuyer = {
  id: number
  username?: string
  nickname?: string
  avatar?: string
  bili_uid?: string
}

export type OrderItem = {
  id: number
  order_id: number
  sku_id: number
  sku_code: string
  product_name: string
  sku_spec_text?: string
  /** 订单项封面：优先 SKU 自定义封面，回退商品封面（仅订单详情接口返回） */
  cover_url?: string
  /** 该订单项所属商品类型（virtual / physical）；仅订单详情接口返回。
   *  同一订单可同时含两类（后台批量派发的礼物订单），前端据此分别渲染虚拟礼物 / 物流。 */
  product_type?: "virtual" | "physical"
  qty: number
  unit_base_price: string
  unit_addon_amount: string
  unit_price_final: string
  line_total: string
  offline_phrase_snapshot?: string
}

export type OrderItemAddon = {
  id: number
  order_item_id: number
  addon_id: number
  addon_option_id: number
  addon_name: string
  option_label: string
  delta_mode: "fixed" | "multiplier"
  delta_amount: string
  delta_rate_snapshot?: string
}

export type ShipmentEvent = { time: string; context: string }

export type ShipmentStatusValue =
  | "pending"
  | "dispatched"
  | "in_transit"
  | "delivering"
  | "delivered"
  | "exception"

export type Shipment = {
  id: number
  order_id: number
  order_code: string
  carrier_code: string
  carrier_name?: string
  tracking_number: string
  sender_phone?: string
  receiver_phone?: string
  /** 已锁定的收件人手机号后四位，用于顺丰等需手机号的快递查询。 */
  phone_tail?: string
  status: ShipmentStatusValue
  remote_status?: number
  remote_ret_code?: number
  remote_msg?: string
  logo?: string
  tel?: string
  last_event_time?: string
  last_event_text?: string
  events: string // JSON 字符串
  dispatched_at?: string
  refreshed_at?: string
  completed_at?: string
  note?: string
  created_at: string
  updated_at: string
}

export type OrderAddressSnapshot = {
  id: number
  order_id: number
  order_code: string
  recipient_name: string
  phone: string
  province: string
  city: string
  district?: string
  street?: string
  detail: string
  source_address_id?: number
  created_at: string
  updated_at: string
}

export type OrderDetail = Order & {
  items: Array<OrderItem & { addons: OrderItemAddon[] }>
  product_type?: "virtual" | "physical"
  product_name?: string
  shipment?: Shipment | null
  address?: OrderAddressSnapshot | null
  /** 礼物订单：当前是否可自助改址（任务/收件人改址策略 + 截止时间） */
  gift_address_editable?: boolean
  gift_address_deadline?: string
  /** 订单含 Deck 插件分类商品：网页不提供下载，请到 VtubeDeck 打开 */
  deck_plugin_client_delivery?: boolean
  /** 订单含应用程序分类商品：许可证与安装包走 AppDeliveryPanel，不走加密礼包 */
  application_delivery?: boolean
  /** 赠送订单（source = gift）：谁送的、时长、到期 / 撤销 */
  gift?: ProductGift | null
  /** 买家概要：只有管理后台的订单详情接口返回 */
  buyer?: OrderBuyer | null
  /** 运营信息：只有管理后台的订单详情接口返回 */
  ops?: OrderOps | null
}

// 解析 Shipment.events
export function parseShipmentEvents(s?: Shipment | null): ShipmentEvent[] {
  if (!s || !s.events) return []
  try {
    const arr = JSON.parse(s.events)
    if (Array.isArray(arr)) return arr as ShipmentEvent[]
  } catch {}
  return []
}

const ORDER_STATUS_LABEL: Record<Order["status"], string> = {
  pending_ops: "待报价",
  quoted: "已报价",
  pending_pay: "待支付",
  pending_form: "待填表",
  in_progress: "履约中",
  pending_accept: "待验收",
  completed: "已完成",
  closed: "已关闭",
}

/**
 * deriveDisplayStatus 根据订单 status + product_type + shipment_status 派生
 * 用户更友好的展示文案。例如 in_progress 的 physical 订单：
 *   - 没有 shipment   → "待发货"
 *   - dispatched      → "已发货"
 *   - in_transit      → "运输中"
 *   - delivering      → "派送中"
 *   - delivered/已完成 → "已完成"
 *
 * 未进入履约的状态（待支付/待填表/报价）必须保留原 status，不能用物流态覆盖。
 * 线下交易实体单创建时是 pending_pay 且没有 shipment，否则会被误显示成「待发货」。
 */
export function deriveDisplayStatus(o: {
  status: Order["status"]
  product_type?: "virtual" | "physical"
  shipment_status?: ShipmentStatusValue | null
}): { label: string; tone: "muted" | "info" | "warn" | "success" | "danger" } {
  if (o.status === "completed") {
    return { label: "已完成", tone: "success" }
  }
  if (o.status === "closed") {
    return { label: "已关闭", tone: "muted" }
  }
  if (
    o.status === "pending_pay" ||
    o.status === "quoted" ||
    o.status === "pending_ops" ||
    o.status === "pending_form"
  ) {
    const tone = o.status === "pending_ops" ? "muted" : "warn"
    return { label: ORDER_STATUS_LABEL[o.status], tone }
  }
  if (o.product_type === "physical") {
    if (!o.shipment_status) return { label: "待发货", tone: "warn" }
    switch (o.shipment_status) {
      case "dispatched":
        return { label: "已发货", tone: "info" }
      case "in_transit":
        return { label: "运输中", tone: "info" }
      case "delivering":
        return { label: "派送中", tone: "warn" }
      case "delivered":
        return { label: "已签收", tone: "success" }
      case "exception":
        return { label: "物流异常", tone: "danger" }
      case "pending":
        return { label: "待发货", tone: "warn" }
    }
  }
  return { label: ORDER_STATUS_LABEL[o.status], tone: "muted" }
}

// ==================== 工具 ====================

function qs(o: Record<string, unknown>): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) {
    if (v === undefined || v === null || v === "") continue
    sp.set(k, String(v))
  }
  const s = sp.toString()
  return s ? `?${s}` : ""
}

// ==================== 币种 ====================

export type AdminAdjustInput = {
  currency_code: string
  change: string
  delta_frozen?: string
  kind?: "adjust" | "recharge" | "refund" | "spend"
  ref_id?: string
  memo?: string
  expires_at?: string
  validity_days?: number
}

export type PendingPointsView = {
  amount: string
  count: number
}

export type UserWalletSummary = {
  user: {
    id: number
    username: string
    email?: string
    nickname?: string
    avatar?: string
    bili_uid?: string
    status: number
    created_at?: string
  }
  balances: BalanceView[]
  recent_ledger: CurrencyLedger[]
  /** 待领取：bili_uid 上挂着的 BiliPendingGrant 总额，需绑定 B 站 UID 才能领 */
  pending_claim: PendingPointsView
  /** 待分配：周期 BiliPayoutItem 已匹配到该用户但管理员未发放的总额 */
  pending_allocate: PendingPointsView
}

export const currencyApi = {
  listEnabled: () => apiFetch<Currency[]>("/api/v1/currencies"),
  myBalances: () => apiFetch<BalanceView[]>("/api/v1/me/balances"),
  myLedger: (
    q: { currency_code?: string; page?: number; size?: number } = {}
  ) => apiFetch<Paginated<CurrencyLedger>>(`/api/v1/me/ledger${qs(q)}`),
  myPointBatches: (
    q: {
      currency_code?: string
      status?: "active" | "exhausted" | "expired"
      page?: number
      size?: number
    } = {}
  ) => apiFetch<Paginated<PointBatchView>>(`/api/v1/me/point-batches${qs(q)}`),
  myExpiringSoon: (q: { currency_code?: string; days?: number } = {}) =>
    apiFetch<{
      summary: ExpiringSoonView | null
      batches: PointBatchView[]
    }>(`/api/v1/me/expiring-soon${qs(q)}`),
  adminList: () => apiFetch<Currency[]>("/api/v1/admin/currencies"),
  adminCreate: (input: Partial<Currency>) =>
    apiFetch<Currency>("/api/v1/admin/currencies", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  adminUpdate: (id: number, input: Partial<Currency>) =>
    apiFetch<Currency>(`/api/v1/admin/currencies/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  adminDelete: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/currencies/${id}`, {
      method: "DELETE",
    }),

  // 单用户钱包后台
  adminUserSummary: (userID: number) =>
    apiFetch<UserWalletSummary>(`/api/v1/admin/users/${userID}/wallet/summary`),
  adminUserLedger: (
    userID: number,
    q: {
      currency_code?: string
      kind?: string
      page?: number
      size?: number
    } = {}
  ) =>
    apiFetch<Paginated<CurrencyLedger>>(
      `/api/v1/admin/users/${userID}/wallet/ledger${qs(q)}`
    ),
  adminUserBatches: (
    userID: number,
    q: {
      currency_code?: string
      status?: "active" | "exhausted" | "expired"
      page?: number
      size?: number
    } = {}
  ) =>
    apiFetch<Paginated<PointBatchView>>(
      `/api/v1/admin/users/${userID}/wallet/batches${qs(q)}`
    ),
  adminAdjustBalance: (userID: number, body: AdminAdjustInput) =>
    apiFetch<CurrencyLedger>(`/api/v1/admin/users/${userID}/balances/adjust`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  adminRunPointExpireSweep: () =>
    apiFetch<{ batches_expired: number; amount_reclaim: string }>(
      `/api/v1/admin/maintenance/point-expire-sweep`,
      { method: "POST" }
    ),
  /** 管理员手动过期单个积分批次。仅 active 批次可用。 */
  adminExpirePointBatch: (batchID: number, reason?: string) =>
    apiFetch<PointBatchView>(`/api/v1/admin/point-batches/${batchID}/expire`, {
      method: "POST",
      body: JSON.stringify({ reason: reason ?? "" }),
    }),
}

// ==================== 商家 ====================

export type MerchantInput = {
  code?: string
  name?: string
  logo_url?: string
  description?: string
  contact_info?: string
  is_enabled?: boolean
  sort_order?: number
}

export type MerchantCreateInput = MerchantInput & {
  owner_user_id: number
}

/** 商品绑定的一个B站商品（B站购买）。 */
export type BiliBuyItem = {
  /** workshop 工坊 | shop 小店 */
  source: "workshop" | "shop"
  item_id: string
  name: string
  /** B站购买页（手机 / B站 App 打开），二维码就是它 */
  url: string
}

/** B站购买二维码（PNG）的地址：<img src> 直接用。 */
export function biliBuyQrURL(
  code: string,
  shopCode: string | undefined,
  itemID: string
) {
  return `${API_BASE}${publicProductURL(code, shopCode, "/bili-qr")}?item=${encodeURIComponent(itemID)}`
}

function publicProductURL(code: string, shopCode?: string, suffix = "") {
  const c = encodeURIComponent(code)
  if (shopCode) {
    return `/api/v1/mall/merchants/${encodeURIComponent(shopCode)}/products/${c}${suffix}`
  }
  return `/api/v1/mall/products/${c}${suffix}`
}

export const merchantApi = {
  publicShop: () => apiFetch<Merchant>("/api/v1/mall/shop"),
  publicList: (q: { sort_seed?: string } = {}) =>
    apiFetch<Merchant[]>(`/api/v1/mall/merchants${qs(q)}`),
  /** 按 id 点名查（含前台隐藏的店铺）：购物车按商品所属店铺显示店名。 */
  publicByIds: (ids: number[]) =>
    apiFetch<Merchant[]>(
      `/api/v1/mall/merchants?ids=${ids.map(String).join(",")}`
    ),
  publicGet: (code: string) =>
    apiFetch<Merchant>(`/api/v1/mall/merchants/${encodeURIComponent(code)}`),
  adminList: (q: { page?: number; size?: number; q?: string } = {}) =>
    apiFetch<Paginated<Merchant>>(`/api/v1/admin/mall/merchants${qs(q)}`),
  adminCreate: (input: MerchantCreateInput) =>
    apiFetch<Merchant>("/api/v1/admin/mall/merchants", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  adminGet: (id: number) =>
    apiFetch<Merchant>(`/api/v1/admin/mall/merchants/${id}`),
  adminUpdate: (id: number, input: MerchantInput) =>
    apiFetch<Merchant>(`/api/v1/admin/mall/merchants/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  adminSetEnabled: (id: number, enabled: boolean) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/merchants/${id}/enabled`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    }),
  adminSetHidden: (id: number, hidden: boolean) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/merchants/${id}/hidden`, {
      method: "PUT",
      body: JSON.stringify({ hidden }),
    }),
  adminGetShop: () => apiFetch<Merchant>("/api/v1/admin/mall/shop"),
  adminUpdateShop: (input: MerchantInput) =>
    apiFetch<Merchant>("/api/v1/admin/mall/shop", {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  listOfflinePhrases: () =>
    apiFetch<OfflineTradePhrase[]>("/api/v1/admin/mall/shop/offline-phrases"),
  createOfflinePhrase: (body: { body: string; is_default?: boolean }) =>
    apiFetch<OfflineTradePhrase>("/api/v1/admin/mall/shop/offline-phrases", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateOfflinePhrase: (
    id: number,
    body: { body?: string; is_default?: boolean }
  ) =>
    apiFetch<OfflineTradePhrase>(
      `/api/v1/admin/mall/shop/offline-phrases/${id}`,
      { method: "PATCH", body: JSON.stringify(body) }
    ),
  deleteOfflinePhrase: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/shop/offline-phrases/${id}`, {
      method: "DELETE",
    }),
  listMembers: (merchantId?: number) =>
    merchantId
      ? apiFetch<MerchantMember[]>(
          `/api/v1/admin/mall/merchants/${merchantId}/members`
        )
      : apiFetch<MerchantMember[]>(`/api/v1/admin/mall/shop/members`),
  /** user_id 与 username 二选一；成员已存在时按新 role 更新（即改角色）。 */
  addMember: (
    body: { user_id?: number; username?: string; role: string },
    merchantId?: number
  ) =>
    apiFetch<MerchantMember>(
      merchantId
        ? `/api/v1/admin/mall/merchants/${merchantId}/members`
        : `/api/v1/admin/mall/shop/members`,
      { method: "POST", body: JSON.stringify(body) }
    ),
  removeMember: (uid: number, merchantId?: number) =>
    apiFetch<{ ok: boolean }>(
      merchantId
        ? `/api/v1/admin/mall/merchants/${merchantId}/members/${uid}`
        : `/api/v1/admin/mall/shop/members/${uid}`,
      { method: "DELETE" }
    ),
}

// ==================== 商品 ====================

export type ProductInput = {
  merchant_id?: number
  // 没有 code：商品编码由后端生成，创建后不能改。
  name?: string
  subtitle?: string
  /** 0 表示清空分类；undefined 表示不修改 */
  category_id?: number | null
  product_type?: "virtual" | "physical"
  cover_url?: string
  brief?: string
  detail_md?: string
  delivery_note?: string
  sort_order?: number
  /** undefined 表示不修改，避免没带这个字段的调用方悄悄取消隐藏 */
  is_hidden?: boolean
  /** 每人限购件数，0 = 不限；undefined 表示不修改 */
  per_user_limit?: number
  /** 仅在B站购买；undefined 表示不修改 */
  bili_only?: boolean
  workshop_redeem_start_at?: string | null
  set_workshop_redeem_start_at?: boolean
}

/** 当前用户与一件商品：每人限购、已买件数、已有的规格。 */
export type PurchaseStatus = {
  per_user_limit: number
  bought: number
  /** 还能买几件；不限购时为 null */
  remaining: number | null
  /** 已付款、未关闭的订单里有的规格（含赠送） */
  owned_sku_ids: number[]
}

// ===== 商品上架审核 =====

export type ListingReviewStatus = "pending" | "approved" | "rejected" | "withdrawn"

export type ListingReview = {
  id: number
  product_id: number
  merchant_id: number
  submitted_by: number
  prev_status: Product["status"]
  status: ListingReviewStatus
  note: string
  review_note: string
  reviewed_by?: number | null
  reviewed_at?: string | null
  withdrawn_at?: string | null
  created_at: string
  updated_at: string
}

export type ListingReviewRow = ListingReview & {
  product_code: string
  product_name: string
  product_type: string
  cover_url: string
  product_status: Product["status"]
  merchant_code: string
  merchant_name: string
  submitter_name: string
  reviewer_name: string
}

// ===== 上架清单（就绪度）=====

export type ReadinessLevel = "blocker" | "warning" | "ok"
/** 清单项所在的商品页 tab。 */
export type ReadinessSection = "basic" | "specs" | "delivery"
/** SKU 不可售的原因：未在售 / 库存为 0 / 没有启用的价格 / 规格不完整。 */
export type SkuUnsellableReason = "status" | "stock" | "price" | "spec"

export type ReadinessItem = {
  key: string
  level: ReadinessLevel
  title: string
  detail?: string
  section: ReadinessSection
  /** 商品页里的锚点（data-anchor），「去处理」滚动到这里。 */
  anchor?: string
  /** 「去处理」按钮文案 */
  action?: string
  /** 相关 SKU id（哪些 SKU 买不了） */
  targets?: number[]
  /** 能修好这一项的 MCP 工具 */
  tools?: string[]
  /** 超管可以跳过这一项「仍然上架」 */
  forcible?: boolean
}

export type SkuVerdict = {
  sku_id: number
  code: string
  spec?: string
  sellable: boolean
  reasons?: SkuUnsellableReason[]
}

export type ProductReadiness = {
  product_id: number
  status: Product["status"]
  kind:
    | "application"
    | "deck_plugin"
    | "virtual"
    | "physical"
  /** 没有 blocker：可以提交上架（超管：直接上架） */
  can_submit: boolean
  /** 只剩可跳过的 blocker：超管可以「仍然上架」 */
  can_force: boolean
  blockers: number
  warnings: number
  sellable_skus: number
  total_skus: number
  skus: SkuVerdict[]
  items: ReadinessItem[]
}

export type ReadinessSummary = {
  blockers: number
  warnings: number
  can_submit: boolean
  /** 第一项 blocker 的标题 */
  first?: string
}

/** 后端「上架检查没通过」的业务码：ApiError.data 是完整的 ProductReadiness。 */
export const CODE_LISTING_BLOCKED = 42201

export const SKU_REASON_LABEL: Record<SkuUnsellableReason, string> = {
  status: "未在售",
  stock: "库存为 0",
  price: "没有启用的价格",
  spec: "规格不完整",
}

export const LISTING_REVIEW_LABEL: Record<ListingReviewStatus, string> = {
  pending: "待审核",
  approved: "已通过",
  rejected: "已驳回",
  withdrawn: "已撤回",
}

export const listingReviewApi = {
  list: (q: { status?: string; q?: string; page?: number; size?: number } = {}) =>
    apiFetch<Paginated<ListingReviewRow>>(
      `/api/v1/admin/mall/listing-reviews${qs(q)}`
    ),
  get: (id: number) =>
    apiFetch<ListingReviewRow>(`/api/v1/admin/mall/listing-reviews/${id}`),
  /** force：超管「仍然通过」，跳过可跳过的上架检查（可售 SKU、封面）。 */
  approve: (id: number, note?: string, force?: boolean) =>
    apiFetch<ListingReview>(`/api/v1/admin/mall/listing-reviews/${id}/approve`, {
      method: "POST",
      body: JSON.stringify({ note: note ?? "", force: !!force }),
    }),
  reject: (id: number, note: string) =>
    apiFetch<ListingReview>(`/api/v1/admin/mall/listing-reviews/${id}/reject`, {
      method: "POST",
      body: JSON.stringify({ note }),
    }),
}

// ===== 商品赠送（店铺所有者 / 管理员、超管）=====

export type GiftUser = { id: number; username: string; nickname: string; avatar?: string }

export type ProductGift = {
  id: number
  order_id: number
  order_code: string
  merchant_id: number
  product_id: number
  sku_id: number
  user_id: number
  granted_by: number
  permanent: boolean
  duration_seconds: number
  expires_at?: string | null
  note: string
  revoked_at?: string | null
  revoked_by?: number | null
  revoke_reason: string
  expired_at?: string | null
  created_at: string
  status: "active" | "expired" | "revoked"
  product_name: string
  sku_code: string
  sku_spec_text: string
  recipient: GiftUser
  granter?: GiftUser | null
  revoker?: GiftUser | null
}

export type GiftInput = {
  user_id: number
  sku_id?: number
  permanent: boolean
  days?: number
  hours?: number
  note?: string
}

export const GIFT_STATUS_LABEL: Record<ProductGift["status"], string> = {
  active: "生效中",
  expired: "已到期",
  revoked: "已撤销",
}

export const productGiftApi = {
  list: (productID: number) =>
    apiFetch<ProductGift[]>(`/api/v1/admin/mall/products/${productID}/gifts`),
  searchUsers: (productID: number, q: string) =>
    apiFetch<GiftUser[]>(
      `/api/v1/admin/mall/products/${productID}/gifts/users?q=${encodeURIComponent(q)}`
    ),
  create: (productID: number, input: GiftInput) =>
    apiFetch<ProductGift>(`/api/v1/admin/mall/products/${productID}/gifts`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  revoke: (productID: number, giftID: number, reason: string) =>
    apiFetch<ProductGift>(
      `/api/v1/admin/mall/products/${productID}/gifts/${giftID}/revoke`,
      { method: "POST", body: JSON.stringify({ reason }) }
    ),
}

export const productApi = {
  publicList: (
    q: {
      sort_seed?: string
      merchant_id?: number
      merchant_code?: string
      category_id?: number
      category_code?: string
      q?: string
      page?: number
      size?: number
    } = {}
  ) => apiFetch<Paginated<Product>>(`/api/v1/mall/products${qs(q)}`),
  publicGet: (code: string, shopCode?: string) =>
    apiFetch<Product>(publicProductURL(code, shopCode)),
  publicGetByID: (id: number) =>
    apiFetch<Product>(`/api/v1/mall/products/by-id/${id}`),
  publicFull: (code: string, shopCode?: string) =>
    apiFetch<{
      product: Product
      merchant?: Merchant
      axes: Array<SpecAxis & { options: SpecOption[] }>
      skus: Array<
        SkuView & { prices: Array<SkuPrice & { currency_code: string }> }
      >
      currencies: Currency[]
      media: ProductMedia[]
      attributes: ProductAttribute[]
      delivery_steps: ProductDeliveryStep[]
      /** SKU 维度媒体（scope=sku），按 sku_id 索引 */
      media_by_sku?: Record<number, ProductMedia[]>
      /** 加价选项维度媒体（scope=addon_option），按 addon_option_id 索引 */
      media_by_addon_option?: Record<number, ProductMedia[]>
      /** 规格选项维度媒体（scope=spec_option），按 spec_option_id 索引；移动端按"颜色/尺寸"轴选项卡片渲染 */
      media_by_spec_option?: Record<number, ProductMedia[]>
      plugin_updates?: ProductPluginUpdate[]
      app_releases?: PublicAppRelease[]
      /** 已绑定的B站购买入口，不受B站在售状态影响 */
      bili_buy?: BiliBuyItem[]
      /** 是否以B站购买替代商城付款；本体可同时显示两种入口 */
      bili_only: boolean
    }>(publicProductURL(code, shopCode, "/full")),
  /** 需登录：当前用户的每人限购与已有规格（商品页「已达限购」）。 */
  myPurchase: (code: string, shopCode?: string) =>
    apiFetch<PurchaseStatus>(publicProductURL(code, shopCode, "/my-purchase")),
  adminList: (
    q: {
      merchant_id?: number
      category_id?: number
      status?: string
      q?: string
      page?: number
      size?: number
    } = {}
  ) => apiFetch<Paginated<Product>>(`/api/v1/admin/mall/products${qs(q)}`),
  adminGet: (id: number) =>
    apiFetch<Product>(`/api/v1/admin/mall/products/${id}`),
  adminCreate: (input: ProductInput) =>
    apiFetch<Product>("/api/v1/admin/mall/products", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  adminUpdate: (id: number, input: ProductInput) =>
    apiFetch<Product>(`/api/v1/admin/mall/products/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  adminSetHidden: (id: number, is_hidden: boolean) =>
    apiFetch<{ ok: boolean; is_hidden: boolean }>(
      `/api/v1/admin/mall/products/${id}/hidden`,
      { method: "PUT", body: JSON.stringify({ is_hidden }) }
    ),
  /** 超管直接生效；商家「上架」= 提交上架审核（返回 status=pending_review 与申请）。
   *  上架检查没通过时抛 ApiError(code=CODE_LISTING_BLOCKED, data=ProductReadiness)。
   *  force 只对超管生效：跳过可跳过的检查（可售 SKU、封面）。 */
  adminSetStatus: (
    id: number,
    status: Exclude<Product["status"], "pending_review">,
    note?: string,
    force?: boolean
  ) =>
    apiFetch<{
      ok: boolean
      status: Product["status"]
      review?: ListingReview | null
    }>(`/api/v1/admin/mall/products/${id}/status`, {
      method: "PUT",
      body: JSON.stringify({ status, note, force: !!force }),
    }),
  /** 上架清单：还差什么、每个 SKU 能不能卖。 */
  adminReadiness: (id: number) =>
    apiFetch<ProductReadiness>(`/api/v1/admin/mall/products/${id}/readiness`),
  adminListingReview: (id: number) =>
    apiFetch<ListingReview | null>(
      `/api/v1/admin/mall/products/${id}/listing-review`
    ),
  adminWithdrawListing: (id: number) =>
    apiFetch<ListingReview>(
      `/api/v1/admin/mall/products/${id}/listing-review/withdraw`,
      { method: "POST" }
    ),
  adminDelete: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/products/${id}`, {
      method: "DELETE",
    }),
}

// ==================== 商品分类 ====================

export type CategoryInput = {
  parent_id?: number | null
  code?: string
  name?: string
  icon_url?: string
  sort_order?: number
  super_only?: boolean
}

export const categoryApi = {
  publicList: (q: { merchant_id?: number } = {}) =>
    apiFetch<ProductCategory[]>(`/api/v1/mall/categories${qs(q)}`),
  adminList: () => apiFetch<ProductCategory[]>(`/api/v1/admin/mall/categories`),
  adminCreate: (body: CategoryInput) =>
    apiFetch<ProductCategory>(`/api/v1/admin/mall/categories`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  adminUpdate: (id: number, body: CategoryInput) =>
    apiFetch<ProductCategory>(`/api/v1/admin/mall/categories/${id}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  adminSetStatus: (id: number, enabled: boolean) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/categories/${id}/status`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    }),
  adminDelete: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/categories/${id}`, {
      method: "DELETE",
    }),
  /** 设置「仅超管可选」；includeChildren 时整支（自身 + 全部子孙）一起设。 */
  adminSetSuperOnly: (id: number, superOnly: boolean, includeChildren = false) =>
    apiFetch<{ updated: number }>(
      `/api/v1/admin/mall/categories/${id}/super-only`,
      {
        method: "PUT",
        body: JSON.stringify({
          super_only: superOnly,
          include_children: includeChildren,
        }),
      }
    ),
  /** 按 ids 顺序重排同一父级下的全部子分类（拖动排序）。 */
  adminReorder: (parentId: number | null, ids: number[]) =>
    apiFetch<{ ok: boolean }>(`/api/v1/admin/mall/categories/reorder`, {
      method: "POST",
      body: JSON.stringify({ parent_id: parentId, ids }),
    }),
}

// ==================== 规格 ====================

export const specApi = {
  listAxes: (productID: number) =>
    apiFetch<SpecAxis[]>(`/api/v1/admin/mall/products/${productID}/spec-axes`),
  addAxis: (
    productID: number,
    // 编码由后端生成（spec1、spec2…）
    body: {
      name: string
      description?: string
      sort_order?: number
      is_required?: boolean
      display_mode?: "text" | "color" | "duration"
    }
  ) =>
    apiFetch<SpecAxis>(`/api/v1/admin/mall/products/${productID}/spec-axes`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateAxis: (
    productID: number,
    axisID: number,
    body: {
      name?: string
      description?: string
      sort_order?: number
      is_required?: boolean
      display_mode?: "text" | "color" | "duration"
    }
  ) =>
    apiFetch<SpecAxis>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  setAxisEnabled: (productID: number, axisID: number, enabled: boolean) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}/enabled`,
      { method: "PUT", body: JSON.stringify({ enabled }) }
    ),
  deleteAxis: (productID: number, axisID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}`,
      { method: "DELETE" }
    ),
  listOptions: (productID: number, axisID: number) =>
    apiFetch<SpecOption[]>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}/options`
    ),
  addOption: (productID: number, axisID: number, body: SpecOptionWrite) =>
    apiFetch<SpecOption>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}/options`,
      { method: "POST", body: JSON.stringify(body) }
    ),
  updateOption: (
    productID: number,
    axisID: number,
    optionID: number,
    body: SpecOptionWrite
  ) =>
    apiFetch<SpecOption>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}/options/${optionID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteOption: (productID: number, axisID: number, optionID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/spec-axes/${axisID}/options/${optionID}`,
      { method: "DELETE" }
    ),
}

// ==================== SKU ====================

export const skuApi = {
  list: (productID: number) =>
    apiFetch<SkuView[]>(`/api/v1/admin/mall/products/${productID}/skus`),
  /** 生成（补齐）SKU：按规格组合补上缺的；没有规格时建一个默认 SKU。
   *  defaults 给出时新 SKU 直接用这些值（价格启用）；dry_run 只返回将新建几个。 */
  rebuild: (productID: number, opts: RebuildOptions = {}) =>
    apiFetch<RebuildResult>(
      `/api/v1/admin/mall/products/${productID}/skus/rebuild`,
      { method: "POST", body: JSON.stringify(opts) }
    ),
  /** 逐行改价格 / 库存 / 状态 / 备注；价格按币种合并（没给的币种不动）。 */
  bulkUpdate: (productID: number, rows: SkuRowUpdate[]) =>
    apiFetch<BulkSkuResult>(
      `/api/v1/admin/mall/products/${productID}/skus/bulk`,
      { method: "PUT", body: JSON.stringify({ rows }) }
    ),
  create: (
    productID: number,
    // SKU 编码由后端生成
    body: {
      status?: string
      stock_total?: number
      safety_stock?: number
      options: Array<{ axis_id: number; option_id?: number | null }>
      cover_url?: string
      media_urls?: string[]
    }
  ) =>
    apiFetch<SkuView>(`/api/v1/admin/mall/products/${productID}/skus`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  update: (
    productID: number,
    skuID: number,
    body: {
      code?: string
      status?: string
      stock_total?: number
      safety_stock?: number
      memo?: string
      extra_meta?: string
      cover_url?: string
      media_urls?: string[]
    }
  ) =>
    apiFetch<SkuView>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  setStock: (productID: number, skuID: number, stockTotal: number) =>
    apiFetch<SkuView>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}/stock`,
      {
        method: "PUT",
        body: JSON.stringify({ stock_total: stockTotal }),
      }
    ),
  setPrices: (
    productID: number,
    skuID: number,
    prices: Array<{
      currency_code: string
      price: string
      compare_at_price?: string
      is_enabled?: boolean
    }>
  ) =>
    apiFetch<SkuPrice[]>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}/prices`,
      { method: "PUT", body: JSON.stringify({ prices }) }
    ),
  setOfflineTrade: (
    productID: number,
    skuID: number,
    body: {
      enabled: boolean
      currency_code?: string
      phrase_id?: number
      new_phrase?: { body: string; is_default?: boolean }
    }
  ) =>
    apiFetch<SkuView>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}/offline-trade`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  remove: (productID: number, skuID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}`,
      { method: "DELETE" }
    ),
  bulkSetStatus: (
    productID: number,
    skuIDs: number[],
    status: "active" | "hidden"
  ) =>
    apiFetch<BulkSkuResult>(
      `/api/v1/admin/mall/products/${productID}/skus/bulk-status`,
      { method: "PUT", body: JSON.stringify({ sku_ids: skuIDs, status }) }
    ),
  bulkSetStock: (
    productID: number,
    skuIDs: number[],
    mode: "set" | "delta",
    value: number
  ) =>
    apiFetch<BulkSkuResult>(
      `/api/v1/admin/mall/products/${productID}/skus/bulk-stock`,
      { method: "PUT", body: JSON.stringify({ sku_ids: skuIDs, mode, value }) }
    ),
  bulkSetPrices: (
    productID: number,
    skuIDs: number[],
    currencies: Array<{
      currency_code: string
      price: string
      compare_at_price?: string
      is_enabled?: boolean
    }>
  ) =>
    apiFetch<BulkSkuResult>(
      `/api/v1/admin/mall/products/${productID}/skus/bulk-prices`,
      { method: "PUT", body: JSON.stringify({ sku_ids: skuIDs, currencies }) }
    ),
}

export type BulkSkuResult = {
  success: number[]
  failed: Array<{ sku_id: number; reason: string }>
}

export type SkuPriceInput = {
  currency_code: string
  price: string
  compare_at_price?: string
  is_enabled?: boolean
}

export type RebuildOptions = {
  dry_run?: boolean
  defaults?: {
    /** active = 直接在售（默认），hidden = 先不卖 */
    status?: "active" | "hidden"
    stock_total?: number
    prices?: SkuPriceInput[]
  }
}

export type RebuildResult = {
  created: number
  skipped: number
  priced: number
  created_ids: number[]
  would_create: number
  dry_run?: boolean
}

export type SkuRowUpdate = {
  sku_id: number
  status?: Sku["status"]
  stock_total?: number
  stock_delta?: number
  memo?: string
  prices?: SkuPriceInput[]
}

// ==================== 增项 ====================

export const addonApi = {
  publicListByCode: (productCode: string, shopCode?: string) =>
    apiFetch<AddonGroupView[]>(
      publicProductURL(productCode, shopCode, "/addons")
    ),
  adminList: (productID: number) =>
    apiFetch<Addon[]>(`/api/v1/admin/mall/products/${productID}/addons`),
  addAddon: (
    productID: number,
    // 编码由后端生成（addon1、addon2…）
    body: {
      name: string
      description?: string
      select_mode?: "single" | "multi"
      is_required?: boolean
      min_pick?: number | null
      max_pick?: number | null
      sort_order?: number
      display_mode?: "text" | "color"
    }
  ) =>
    apiFetch<Addon>(`/api/v1/admin/mall/products/${productID}/addons`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateAddon: (productID: number, addonID: number, body: Partial<Addon>) =>
    apiFetch<Addon>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteAddon: (productID: number, addonID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}`,
      { method: "DELETE" }
    ),
  listOptions: (productID: number, addonID: number) =>
    apiFetch<AddonOption[]>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options`
    ),
  addOption: (
    productID: number,
    addonID: number,
    // 编码由后端生成（opt1、opt2…），购物车与订单按它引用选项
    body: {
      label: string
      price_delta_mode: "fixed" | "multiplier"
      price_delta_amount?: string
      price_delta_rate?: string
      sort_order?: number
      color_hex?: string
      replaces_media?: boolean
      media_urls?: string[]
      cover_url?: string
    }
  ) =>
    apiFetch<AddonOption>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options`,
      { method: "POST", body: JSON.stringify(body) }
    ),
  updateOption: (
    productID: number,
    addonID: number,
    optionID: number,
    body: Partial<AddonOption>
  ) =>
    apiFetch<AddonOption>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options/${optionID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteOption: (productID: number, addonID: number, optionID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options/${optionID}`,
      { method: "DELETE" }
    ),
}

// ==================== 内容区（媒体 / 参数 / 交付 / 附件） ====================

export type ProductMedia = {
  id: number
  product_id: number
  kind: "cover" | "gallery" | "video"
  url: string
  sort_order: number
  scope?: "product" | "sku" | "addon_option" | "spec_option"
  sku_id?: number | null
  addon_option_id?: number | null
  spec_option_id?: number | null
}

export type MediaInput = {
  kind: ProductMedia["kind"]
  url: string
  sort_order?: number
  scope?: ProductMedia["scope"]
  sku_id?: number | null
  addon_option_id?: number | null
  spec_option_id?: number | null
}

export type ProductAttribute = {
  id: number
  product_id: number
  name: string
  value: string
  group?: string
  sort_order: number
}

export type ProductDeliveryStep = {
  id: number
  product_id: number
  step_no: number
  title: string
  description?: string
  expected_hours?: number | null
  owner_role?: string
}

export type ProductAttachment = {
  id: number
  product_id: number
  sku_id?: number | null
  name: string
  url: string
  size_bytes?: number
  content_type?: string
  requires_purchase: boolean
  sort_order: number
  scope?: "attachment" | "virtual_gift"
  /** 上传时的文件夹相对路径（不含文件名）；空字符串 = 根目录。 */
  relative_path?: string
}

export const contentApi = {
  // 媒体
  listMedia: (productID: number) =>
    apiFetch<ProductMedia[]>(`/api/v1/admin/mall/products/${productID}/media`),
  addMedia: (productID: number, body: MediaInput) =>
    apiFetch<ProductMedia>(`/api/v1/admin/mall/products/${productID}/media`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateMedia: (
    productID: number,
    mediaID: number,
    body: Partial<MediaInput>
  ) =>
    apiFetch<ProductMedia>(
      `/api/v1/admin/mall/products/${productID}/media/${mediaID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteMedia: (productID: number, mediaID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/media/${mediaID}`,
      { method: "DELETE" }
    ),

  // 参数
  listAttributes: (productID: number) =>
    apiFetch<ProductAttribute[]>(
      `/api/v1/admin/mall/products/${productID}/attributes`
    ),
  addAttribute: (
    productID: number,
    body: {
      name: string
      value: string
      group?: string
      sort_order?: number
    }
  ) =>
    apiFetch<ProductAttribute>(
      `/api/v1/admin/mall/products/${productID}/attributes`,
      { method: "POST", body: JSON.stringify(body) }
    ),
  updateAttribute: (
    productID: number,
    attrID: number,
    body: Partial<ProductAttribute>
  ) =>
    apiFetch<ProductAttribute>(
      `/api/v1/admin/mall/products/${productID}/attributes/${attrID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteAttribute: (productID: number, attrID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/attributes/${attrID}`,
      { method: "DELETE" }
    ),

  // 交付流程
  listSteps: (productID: number) =>
    apiFetch<ProductDeliveryStep[]>(
      `/api/v1/admin/mall/products/${productID}/delivery-steps`
    ),
  addStep: (
    productID: number,
    body: {
      step_no: number
      title: string
      description?: string
      expected_hours?: number | null
      owner_role?: string
    }
  ) =>
    apiFetch<ProductDeliveryStep>(
      `/api/v1/admin/mall/products/${productID}/delivery-steps`,
      { method: "POST", body: JSON.stringify(body) }
    ),
  updateStep: (
    productID: number,
    stepID: number,
    body: Partial<ProductDeliveryStep>
  ) =>
    apiFetch<ProductDeliveryStep>(
      `/api/v1/admin/mall/products/${productID}/delivery-steps/${stepID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteStep: (productID: number, stepID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/delivery-steps/${stepID}`,
      { method: "DELETE" }
    ),

  // 附件
  listAttachments: (productID: number) =>
    apiFetch<ProductAttachment[]>(
      `/api/v1/admin/mall/products/${productID}/attachments`
    ),
  addAttachment: (
    productID: number,
    body: {
      name: string
      url: string
      sku_id?: number | null
      size_bytes?: number
      content_type?: string
      requires_purchase?: boolean
      sort_order?: number
      /** "attachment"（默认） / "virtual_gift"（不限格式 + 加密包下载通道） */
      scope?: "attachment" | "virtual_gift"
      /** 文件夹拖拽上传时的相对目录（不含文件名），打包 ZIP 时按此还原结构。 */
      relative_path?: string
    }
  ) =>
    apiFetch<ProductAttachment>(
      `/api/v1/admin/mall/products/${productID}/attachments`,
      { method: "POST", body: JSON.stringify(body) }
    ),
  updateAttachment: (
    productID: number,
    attID: number,
    body: Partial<ProductAttachment>
  ) =>
    apiFetch<ProductAttachment>(
      `/api/v1/admin/mall/products/${productID}/attachments/${attID}`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  deleteAttachment: (productID: number, attID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/attachments/${attID}`,
      { method: "DELETE" }
    ),
}

export type DeckPluginRelease = {
  id: number
  product_id: number
  plugin_id: string
  plugin_id_md5: string
  version: string
  file_id: number
  file_md5: string
  file_sha256?: string
  signature: string
  is_latest: boolean
  original_filename?: string
  readme_md?: string
  uploaded_at?: string
}

export type ProductPluginUpdate = {
  version: string
  uploaded_at: string
  readme_md: string
  is_latest: boolean
}

export type DeckPluginList = {
  plugin_id?: string
  items: DeckPluginRelease[]
}

export const deckPluginApi = {
  list: (productID: number) =>
    apiFetch<DeckPluginList>(
      `/api/v1/admin/mall/products/${productID}/deck-plugin`
    ),
  upload: (productID: number, file: File) => {
    const fd = new FormData()
    fd.set("file", file)
    return apiFetch<DeckPluginList>(
      `/api/v1/admin/mall/products/${productID}/deck-plugin`,
      { method: "POST", body: fd }
    )
  },
  remove: (productID: number, version: string) =>
    apiFetch<DeckPluginList>(
      `/api/v1/admin/mall/products/${productID}/deck-plugin?version=${encodeURIComponent(version)}`,
      { method: "DELETE" }
    ),
  syncCover: (productID: number) =>
    apiFetch<DeckPluginList>(
      `/api/v1/admin/mall/products/${productID}/deck-plugin/cover`,
      { method: "POST" }
    ),
}

export type AppAssetKind = "installer" | "updater"
export type AppReleaseStatus = "draft" | "published"
/** stable 正式版 | beta 测试版（测试版用户也会收到更新的正式版；网页下载与 Tauri 更新只看正式版） */
export type AppReleaseChannel = "stable" | "beta"

/** 增量补丁清单摘要：清单由 Unity 发布工具上传，后台只查看 */
export type AppManifest = {
  id: number
  target: string
  arch: string
  aot_id: string
  file_count: number
  total_size: number
  hot_count: number
  hot_size: number
  /** 与同平台上一个版本的 AOT 部分相同：客户端只需下载热更文件 */
  hot_only: boolean
  created_at: string
}

export type AppAsset = {
  id: number
  release_id: number
  target: string
  arch: string
  kind: AppAssetKind
  /** 同一平台下的并行版本：空 = 增量包（不含显卡 SDK），rtx30/40/50 = 对应代数的完整包 */
  variant: string
  file_id: number
  signature?: string
  original_filename: string
  sha256: string
  size: number
  created_at: string
}

export type AppRelease = {
  id: number
  product_id: number
  version: string
  notes: string
  pub_date: string
  status: AppReleaseStatus
  channel: AppReleaseChannel
  is_latest: boolean
  /** 永久保留：旧包自动清理跳过这个版本，也不占保留名额。 */
  pinned: boolean
  assets: AppAsset[]
  manifests: AppManifest[]
  created_at: string
}

/** 应用的旧包清理设置：每个平台、每种包保留最近几个已发布版本；关掉自动清理后只能手动清理。 */
export type AppRetention = { keep_releases: number; auto_prune: boolean }

/** 计划清理的一个包：安装包 / 更新包（asset）或 Unity 热更清单（manifest）。 */
export type AppPruneItem = {
  type: "asset" | "manifest"
  id: number
  release_id: number
  version: string
  channel: AppReleaseChannel
  target: string
  arch: string
  kind?: AppAssetKind
  variant?: string
  filename?: string
  size: number
}

export type AppPrunePreview = {
  settings: AppRetention
  items: AppPruneItem[]
  assets: number
  manifests: number
  /** 安装包 / 更新包文件总大小（热更清单释放多少取决于文件去重，不计入）。 */
  bytes: number
}

export type AppPruneResult = { assets: number; manifests: number; files: number; bytes: number }

export type AppReleaseList = {
  product_code: string
  endpoint?: string
  items: AppRelease[]
}

export type PublicAppRelease = {
  version: string
  notes: string
  pub_date: string
  is_latest: boolean
  platforms: string[]
}

export type BuyerAppLicense = {
  product_id: number
  product_code: string
  product_name: string
  /** application：应用程序（许可证 + 检查更新地址） */
  kind?: "application"
  token: string
  endpoint: string
  permanent?: boolean
  active?: boolean
  /** revoked：商家在后台撤销了这笔订单的授权。 */
  status?: "none" | "active" | "expired" | "revoked"
  expires_at?: string | null
}

export type BuyerAppAsset = {
  id: number
  product_id: number
  product_code: string
  version: string
  target: string
  arch: string
  kind: AppAssetKind
  /** 见 AppAsset.variant：网页下载给的是含 SDK 的完整包，按显卡代数分开 */
  variant: string
  original_filename: string
  size: number
  sha256: string
  is_latest: boolean
}

export type BuyerAppBundle = {
  licenses: BuyerAppLicense[]
  assets: BuyerAppAsset[]
}

/** 商品页「下载安装包」：有有效授权即可（订单 / 默认发放 / 后台手动发放），不要求订单。 */
export type EntitledAppBundle = {
  entitled: boolean
  license?: {
    product_code: string
    product_name: string
    purchased: boolean
    active: boolean
    permanent: boolean
    status: "none" | "active" | "expired"
    expires_at?: string | null
  }
  /** 桌面端检查更新的地址模板。 */
  endpoint?: string
  assets: BuyerAppAsset[]
}

export const appReleaseApi = {
  list: (productID: number) =>
    apiFetch<AppReleaseList>(
      `/api/v1/admin/mall/products/${productID}/app-releases`
    ),
  create: (
    productID: number,
    input: {
      version: string
      notes?: string
      status?: AppReleaseStatus
      channel?: AppReleaseChannel
    }
  ) =>
    apiFetch<AppReleaseList>(
      `/api/v1/admin/mall/products/${productID}/app-releases`,
      { method: "POST", body: JSON.stringify(input) }
    ),
  update: (
    productID: number,
    releaseId: number,
    input: {
      notes?: string
      status?: AppReleaseStatus
      channel?: AppReleaseChannel
      pinned?: boolean
    }
  ) =>
    apiFetch<AppReleaseList>(
      `/api/v1/admin/mall/products/${productID}/app-releases/${releaseId}`,
      { method: "PUT", body: JSON.stringify(input) }
    ),
  retention: (productID: number) =>
    apiFetch<AppRetention>(`/api/v1/admin/mall/products/${productID}/app-retention`),
  updateRetention: (productID: number, input: AppRetention) =>
    apiFetch<AppRetention>(`/api/v1/admin/mall/products/${productID}/app-retention`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  prunePreview: (productID: number) =>
    apiFetch<AppPrunePreview>(`/api/v1/admin/mall/products/${productID}/app-retention/preview`),
  pruneNow: (productID: number) =>
    apiFetch<AppPruneResult>(`/api/v1/admin/mall/products/${productID}/app-retention/prune`, {
      method: "POST",
    }),
  remove: (productID: number, releaseId: number) =>
    apiFetch<AppReleaseList>(
      `/api/v1/admin/mall/products/${productID}/app-releases/${releaseId}`,
      { method: "DELETE" }
    ),
  addAsset: (
    productID: number,
    releaseId: number,
    input: {
      file_id: number
      target: string
      arch: string
      kind: AppAssetKind
      variant?: string
      signature?: string
    }
  ) =>
    apiFetch<AppReleaseList>(
      `/api/v1/admin/mall/products/${productID}/app-releases/${releaseId}/assets`,
      { method: "POST", body: JSON.stringify(input) }
    ),
  removeAsset: (productID: number, assetId: number) =>
    apiFetch<AppReleaseList>(
      `/api/v1/admin/mall/products/${productID}/app-assets/${assetId}`,
      { method: "DELETE" }
    ),
  buyerBundle: (orderCode: string) =>
    apiFetch<BuyerAppBundle>(`/api/v1/mall/orders/${orderCode}/apps`),
  buyerDownloadURL: (orderCode: string, assetId: number) =>
    `/api/v1/mall/orders/${orderCode}/apps/assets/${assetId}/download`,
  /** 换一条短期签名直链，交给浏览器自己下（安装包动辄 1GB，不能读进内存） */
  buyerDownloadLink: (orderCode: string, assetId: number) =>
    apiFetch<{ url: string }>(
      `/api/v1/mall/orders/${orderCode}/apps/assets/${assetId}/link`,
      { method: "POST", cache: "no-store" }
    ),
  /** 当前用户在该应用上的授权与可下载的安装包（没有授权时 entitled=false）。 */
  entitledInstallers: (productCode: string) =>
    apiFetch<EntitledAppBundle>(
      `/api/v1/mall/apps/${encodeURIComponent(productCode)}/installers`
    ),
  entitledInstallerLink: (productCode: string, assetId: number) =>
    apiFetch<{ url: string }>(
      `/api/v1/mall/apps/${encodeURIComponent(productCode)}/installers/${assetId}/link`,
      { method: "POST", cache: "no-store" }
    ),
}

// ==================== 应用授权发放（后台） ====================

export type AppGrantUser = {
  id: number
  username: string
  nickname: string
  avatar: string
}

/** 某用户对本商品的累计授权 */
export type AppEntitlementRow = {
  user: AppGrantUser
  permanent: boolean
  active: boolean
  starts_at?: string | null
  expires_at?: string | null
  total_seconds: number
  grant_count: number
  /** 被管理员撤销、可以恢复的订单授权笔数（不计入 grant_count）。 */
  suspended_count: number
  updated_at: string
}

export type AppGrantRefType =
  | "order"
  | "grant_all"
  | "manual"
  | "legacy"
  | "invite"
  | "invitee"
  | "redeem_code"

/** 一笔授权入账流水 */
export type AppGrantRow = {
  id: number
  ref_type: AppGrantRefType
  order_id?: number
  order_code?: string
  permanent: boolean
  seconds: number
  effective_at: string
  revoked_at?: string | null
  note?: string
  operator?: AppGrantUser | null
  created_at: string
  /** 管理员撤销了这笔订单授权（可恢复）；revoked_at 则是订单关闭带来的吊销。 */
  suspended_at?: string | null
  suspended_by?: AppGrantUser | null
  suspend_note?: string
}

export type AppManualGrantInput = {
  user_id: number
  permanent: boolean
  days: number
  hours: number
  note?: string
}

export const appEntitlementApi = {
  list: (
    productID: number,
    q: { q?: string; page?: number; size?: number } = {}
  ) => {
    const sp = new URLSearchParams()
    if (q.q) sp.set("q", q.q)
    if (q.page) sp.set("page", String(q.page))
    if (q.size) sp.set("size", String(q.size))
    const qs = sp.toString()
    return apiFetch<Paginated<AppEntitlementRow>>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements${qs ? `?${qs}` : ""}`
    )
  },
  grants: (productID: number, userID: number) =>
    apiFetch<AppGrantRow[]>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements/${userID}/grants`
    ),
  searchUsers: (productID: number, q: string) =>
    apiFetch<AppGrantUser[]>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements/users?q=${encodeURIComponent(q)}`
    ),
  grant: (productID: number, input: AppManualGrantInput) =>
    apiFetch<AppEntitlementRow>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements/grants`,
      { method: "POST", body: JSON.stringify(input) }
    ),
  revoke: (productID: number, grantID: number) =>
    apiFetch<AppEntitlementRow>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements/grants/${grantID}`,
      { method: "DELETE" }
    ),
  /** 撤销一笔通过下单获得的授权（可恢复，订单本身不变）。 */
  suspend: (productID: number, grantID: number, note?: string) =>
    apiFetch<AppEntitlementRow>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements/grants/${grantID}/suspend`,
      { method: "POST", body: JSON.stringify({ note: note ?? "" }) }
    ),
  restore: (productID: number, grantID: number) =>
    apiFetch<AppEntitlementRow>(
      `/api/v1/admin/mall/products/${productID}/app-entitlements/grants/${grantID}/restore`,
      { method: "POST" }
    ),
}

// ==================== Q&A + 评价 ====================

export type ProductQA = {
  id: number
  product_id: number
  question_by_user_id: number
  question_text: string
  question_at: string
  answer_by_user_id?: number
  answer_text?: string
  answer_at?: string
  is_public: boolean
  sort_order: number
}

export type ProductReview = {
  id: number
  product_id: number
  sku_id?: number | null
  // 公开列表不返回订单 ID；匿名评价也不返回评价人 ID。
  order_id?: number | null
  reviewer_user_id?: number
  rating: number
  content: string
  media: string
  reply_by_user_id?: number
  reply_text?: string
  reply_at?: string
  is_anonymous: boolean
  review_status: "published" | "pending" | "hidden"
  created_at?: string
}

export const qaApi = {
  // 公共
  publicListQA: (
    code: string,
    q: { page?: number; size?: number } = {},
    shopCode?: string
  ) =>
    apiFetch<Paginated<ProductQA>>(
      `${publicProductURL(code, shopCode, "/qa")}${qs(q)}`
    ),
  publicListReviews: (
    code: string,
    q: { rating?: number; sku_id?: number; page?: number; size?: number } = {},
    shopCode?: string
  ) =>
    apiFetch<Paginated<ProductReview>>(
      `${publicProductURL(code, shopCode, "/reviews")}${qs(q)}`
    ),
  submitReview: (
    code: string,
    body: {
      sku_id?: number
      order_id?: number
      rating: number
      content: string
      media?: string
      is_anonymous?: boolean
    },
    shopCode?: string
  ) =>
    apiFetch<ProductReview>(publicProductURL(code, shopCode, "/reviews"), {
      method: "POST",
      body: JSON.stringify(body),
    }),
  // Admin: FAQ 维护（管理员预设）
  adminListFAQ: (productID: number) =>
    apiFetch<ProductQA[]>(`/api/v1/admin/mall/products/${productID}/qa`),
  adminCreateFAQ: (
    productID: number,
    body: {
      question_text: string
      answer_text: string
      is_public?: boolean
      sort_order?: number
    }
  ) =>
    apiFetch<ProductQA>(`/api/v1/admin/mall/products/${productID}/qa`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  adminUpdateFAQ: (
    productID: number,
    qaID: number,
    body: {
      question_text?: string
      answer_text?: string
      is_public?: boolean
      sort_order?: number
    }
  ) =>
    apiFetch<ProductQA>(`/api/v1/admin/mall/products/${productID}/qa/${qaID}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  adminDeleteQA: (productID: number, qaID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/qa/${qaID}`,
      { method: "DELETE" }
    ),
  adminReply: (
    productID: number,
    reviewID: number,
    body: { reply_text: string }
  ) =>
    apiFetch<ProductReview>(
      `/api/v1/admin/mall/products/${productID}/reviews/${reviewID}/reply`,
      { method: "POST", body: JSON.stringify(body) }
    ),
}

// ==================== 订单 ====================

export type PreviewInput = {
  sku_code: string
  qty: number
  addon_option_codes: string[]
  currency_code: string
  pay_channel?: "wallet" | "offline"
}

export type CreateOrderInput = PreviewInput & {
  note?: string
  address_id?: number
}

async function readOrderDetail(path: string): Promise<OrderDetail> {
  const raw = await apiFetch<{
    order: Order
    items: Array<OrderItem & { addons: OrderItemAddon[] }>
    product_type?: "virtual" | "physical"
    product_name?: string
    shipment?: Shipment | null
    address?: OrderAddressSnapshot | null
    gift_address_editable?: boolean
    gift_address_deadline?: string
    deck_plugin_client_delivery?: boolean
    application_delivery?: boolean
    gift?: ProductGift | null
    buyer?: OrderBuyer | null
    ops?: OrderOps | null
    merchant_code?: string
    merchant_name?: string
    merchant_logo_url?: string
  }>(path)
  return {
    ...raw.order,
    items: raw.items ?? [],
    product_type: raw.product_type,
    product_name: raw.product_name,
    shipment: raw.shipment ?? null,
    address: raw.address ?? null,
    gift_address_editable: raw.gift_address_editable,
    gift_address_deadline: raw.gift_address_deadline,
    deck_plugin_client_delivery: raw.deck_plugin_client_delivery,
    application_delivery: raw.application_delivery,
    gift: raw.gift ?? null,
    buyer: raw.buyer ?? null,
    ops: raw.ops ?? null,
    merchant_code: raw.merchant_code ?? raw.order.merchant_code,
    merchant_name: raw.merchant_name ?? raw.order.merchant_name,
    merchant_logo_url: raw.merchant_logo_url ?? raw.order.merchant_logo_url,
  }
}

// 订单可下载素材（虚拟礼物）。
export type OrderAssetItem = {
  id: number
  product_id: number
  sku_id?: number | null
  name: string
  size_bytes: number
  content_type?: string
  sort_order: number
}

export type OrderAssetsResult = {
  paid: boolean
  items: OrderAssetItem[]
}

// 附件下载代理：返回鉴权代理 URL；下载请走 fetchAuthorized 触发，再用 blob 触发原生下载。
export const attachmentApi = {
  downloadURL: (id: number) => `/api/v1/mall/attachments/${id}/download`,
}

// === 虚拟礼物·一次性加密包 ===
//
// 流程：prepare → 轮询 status → state=ready 时一次性返回 {key, token, filename}
// → fetchAuthorized(downloadURL(token)) 取 blob → triggerBrowserDownload(blob, filename)
// 用户保存的文件名（去掉 .zip 扩展）就是 AES-256 解压密码，密钥仅出现一次。

export type GiftJobState =
  | "queued"
  | "processing"
  | "ready"
  | "downloaded"
  | "failed"
  | "expired"

export type GiftStatus = {
  state: GiftJobState
  total_files?: number
  processed_files?: number
  /** 仅在 queued/processing 阶段非空：当前正在加密的附件文件名 */
  current_file?: string
  filename?: string
  /** 仅 state=ready 且首次返回时存在 */
  key?: string
  /** 仅 state=ready 且首次返回时存在；用于 download 接口 */
  token?: string
  error?: string
}

export const giftApi = {
  prepare: (orderCode: string) =>
    apiFetch<{ job_id: number; expires_at: string }>(
      `/api/v1/mall/orders/${orderCode}/gift/prepare`,
      { method: "POST" }
    ),
  status: (orderCode: string, jobId: number) =>
    apiFetch<GiftStatus>(
      `/api/v1/mall/orders/${orderCode}/gift/status?job=${jobId}`
    ),
  downloadURL: (token: string) =>
    `/api/v1/mall/gift/download?token=${encodeURIComponent(token)}`,
}

// === 虚拟礼物·水印解析（管理员） ===

export type GiftWatermarkPayload = {
  uid: number
  u?: string // username/nickname 嵌入时的快照
  oc: string // order_code
  oid?: number
  jid: number
  aid: number
  ts: string // ISO timestamp
  n: string // nonce
  v: number
}

export type GiftFreqHit = {
  audit_id: string
  user_id: number
  username: string
  bili_uid?: string
  file_id: number
  scene_code: string
  extra?: Record<string, unknown>
  key_id: number
  provider: string
  access_ip?: string
  user_agent?: string
  at: string
}

/** 视频 pHash 签名命中：在普通命中之上多了匹配率字段。 */
export type GiftVideoHit = GiftFreqHit & {
  matched_frames: number
  total_frames: number
  match_pct: number
  /** 音频 Chromaprint 相似度（0-100）；-1 表示未启用 / 无音轨 */
  audio_match_pct?: number
  /** 触发命中的主路径："video" / "audio" / "both" */
  match_source?: "video" | "audio" | "both"
}

/** PRNU-lite 噪声互相关命中（极强抗 JPEG / 模糊 / 加噪）。 */
export type GiftPRNUHit = GiftFreqHit & {
  correlation: number
  peak_advantage: number
  confidence_level: "low" | "medium" | "high"
}

/** ORB 特征点签名命中（仅 gocv 启用时；强抗几何变形）。 */
export type GiftFeatureHit = GiftFreqHit & {
  matched: number
  total: number
  match_pct: number
  confidence_level: "low" | "medium" | "high"
}

/** 图像 4×4 区域 pHash 命中（截图+拼接 / 局部重组识别）。 */
export type GiftRegionalHit = GiftFreqHit & {
  grid_n: number
  matched: number
  total: number
  match_pct: number
  /** 长度 = grid_n*grid_n，true=该格匹配（来自原图），false=不匹配（疑似拼接） */
  match_mask: boolean[]
  hamming_min: number
  hamming_mean: number
  /** 命中时的最佳朝向（0/90/180/270） */
  rotation_deg?: number
  /** 25-79% 匹配视为可疑拼接：识别到了用户但确实是合成 / 局部截图 */
  suspected_splice: boolean
}

export type GiftDecodedView = {
  found: boolean
  payload?: GiftWatermarkPayload
  /** 1=明文 trailer（无签名） / 2=带 HMAC 签名 */
  trailer_version?: number
  /** 文件里是否包含签名字段 */
  signature_present?: boolean
  /** 用当前服务器密钥重算 HMAC 后是否一致；false 且 signature_present=true 即"被篡改/伪造/密钥已轮换" */
  signature_valid?: boolean
  // 只有验签通过、且订单在本人可管理店铺内时才返回；只给 ID 与昵称。
  user?: {
    id: number
    nickname?: string
  }
  order?: {
    id: number
    code: string
    status: string
    product_id: number
  }
  job?: {
    id: number
    state: string
    order_code?: string
    user_id: number
    total_files: number
  }
  hits_by_sha?: number
  note?: string
  /** 上传里有没有可用的图片字节（前端按文件类型决定上传策略） */
  freq_attempted?: boolean
  /** 频域盲水印命中的审计行（图片专属，剪裁/转码后大概率仍可解出） */
  freq_hits?: GiftFreqHit[]
  /** 视频整段上传且 ffmpeg 可用 */
  video_attempted?: boolean
  /** 视频 pHash 签名 fuzzy 匹配命中 */
  video_hits?: GiftVideoHit[]
  /** 图片 4×4 区域 pHash 校验已尝试 */
  regional_attempted?: boolean
  /** 图片局部 pHash 命中（含"伪造区域 mask"，可视化） */
  regional_hits?: GiftRegionalHit[]
  /** PRNU 噪声互相关已尝试 */
  prnu_attempted?: boolean
  /** PRNU 命中（最高相关）；未命中为 null/undefined */
  prnu_hit?: GiftPRNUHit
  /** ORB 特征点签名已尝试 */
  feature_attempted?: boolean
  /** 特征点签名命中 */
  feature_hits?: GiftFeatureHit[]
}

export type GiftDecodeCapabilities = {
  video_backend_available: boolean
  audio_backend_available: boolean
  align_backend_available: boolean
  /** ORB 特征点签名（与 align 共用 gocv tag） */
  feature_backend_available: boolean
  max_image_bytes: number
  max_video_bytes: number
  max_tail_bytes: number
}

export const giftAuditApi = {
  capabilities: () =>
    apiFetch<GiftDecodeCapabilities>("/api/v1/admin/virtual-gift/capabilities"),
  /**
   * decode 提交"可解析样本"给后端：
   *   - 若上传 image（推荐用于 ≤25MB 图片）：后端会同时解 trailer + 频域盲水印。
   *   - 若上传 tail（任意类型大文件）：后端仅解 trailer；前端用 file.slice(-65536) 即可。
   * 同时可附带 sha256 用于审计表反查。
   */
  decode: async (opts: {
    tail?: Blob
    image?: Blob
    video?: Blob
    sha256?: string
    payloadJson?: string
  }) => {
    const fd = new FormData()
    if (opts.video) fd.set("video", opts.video, "video.bin")
    if (opts.image) fd.set("image", opts.image, "image.bin")
    if (opts.tail) fd.set("tail", opts.tail, "tail.bin")
    if (opts.sha256) fd.set("sha256", opts.sha256)
    if (opts.payloadJson) fd.set("payload_json", opts.payloadJson)
    return apiFetch<GiftDecodedView>("/api/v1/admin/virtual-gift/decode", {
      method: "POST",
      body: fd,
    })
  },
}

export const orderApi = {
  preview: (input: PreviewInput) =>
    apiFetch<PreviewResult>("/api/v1/mall/orders/preview", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  create: (input: CreateOrderInput) =>
    apiFetch<{ order: Order; preview: PreviewResult }>("/api/v1/mall/orders", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  createBatch: (input: {
    items: Array<{
      sku_code: string
      qty: number
      addon_option_codes: string[]
    }>
    currency_code: string
    pay_channel?: "wallet" | "offline"
    address_id?: number
    note?: string
  }) =>
    apiFetch<{ order: Order; previews: PreviewResult[] }>(
      "/api/v1/mall/orders/batch",
      {
        method: "POST",
        body: JSON.stringify(input),
      }
    ),
  myList: (
    q: {
      status?: string
      product_type?: "virtual" | "physical"
      shipment_status?: string
      page?: number
      size?: number
    } = {}
  ) =>
    apiFetch<Paginated<OrderListRow>>(`/api/v1/me/orders${qs(q)}`).then(
      (r) => ({ ...r, items: r.items ?? [] })
    ),
  adminList: (
    q: {
      merchant_id?: number
      status?: string
      product_type?: AdminOrderFilters["product_type"]
      shipment_status?: string
      channel?: AdminOrderFilters["channel"]
      page?: number
      size?: number
    } = {}
  ) =>
    apiFetch<
      Paginated<OrderListRow> & {
        status_counts?: Record<string, number>
        /** 店铺订单的运营概况（不随列表筛选变化）；旧后端没有 */
        ops_summary?: OrderOpsSummary
      }
    >(`/api/v1/admin/mall/orders${qs(q)}`),
  adminSetStatus: (code: string, status: Order["status"]) =>
    apiFetch<Order>(`/api/v1/admin/mall/orders/${code}/status`, {
      method: "PUT",
      body: JSON.stringify({ status }),
    }),
  get: (code: string): Promise<OrderDetail> =>
    readOrderDetail(`/api/v1/mall/orders/${code}`),
  listAssets: (code: string) =>
    apiFetch<OrderAssetsResult>(`/api/v1/mall/orders/${code}/assets`).then(
      (r) => ({ paid: !!r?.paid, items: r?.items ?? [] })
    ),
  adminGet: (code: string): Promise<OrderDetail> =>
    readOrderDetail(`/api/v1/admin/mall/orders/${code}`),
  // 礼物订单专属：截止时间前用户直接改址（无审批，可多次）
  giftSetAddress: (
    code: string,
    body: {
      new_recipient_name: string
      new_phone: string
      new_province?: string
      new_city?: string
      new_district?: string
      new_street?: string
      new_detail: string
    }
  ) =>
    apiFetch<OrderAddressSnapshot>(`/api/v1/mall/orders/${code}/gift-address`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  // 管理员后台直接修改订单收货地址（仅此订单生效，无需审批）
  adminSetAddress: (
    code: string,
    body: {
      new_recipient_name: string
      new_phone: string
      new_detail: string
      new_province?: string
      new_city?: string
      new_district?: string
      new_street?: string
    }
  ) =>
    apiFetch<OrderAddressSnapshot>(
      `/api/v1/admin/mall/orders/${code}/address`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  // 导出 CSV：用 fetch + Bearer，再生成 Blob 触发下载
  async exportCSV(
    q: {
      merchant_id?: number
      status?: string
      shipment_status?: string
    } & Partial<AdminOrderFilters> = {}
  ): Promise<void> {
    const { API_BASE, tokenStore } = await import("~/lib/api")
    const sp = new URLSearchParams()
    if (q.merchant_id) sp.set("merchant_id", String(q.merchant_id))
    if (q.status) sp.set("status", q.status)
    if (q.product_type) sp.set("product_type", q.product_type)
    if (q.shipment_status) sp.set("shipment_status", q.shipment_status)
    if (q.channel) sp.set("channel", q.channel)
    const url = `${API_BASE}/api/v1/admin/mall/orders/export.csv${
      sp.toString() ? "?" + sp.toString() : ""
    }`
    const token = tokenStore.getAccess()
    const res = await fetch(url, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    })
    if (!res.ok) throw new Error(`export failed: ${res.status}`)
    const blob = await res.blob()
    const a = document.createElement("a")
    const dlURL = URL.createObjectURL(blob)
    a.href = dlURL
    a.download =
      res.headers.get("Content-Disposition")?.match(/filename="(.+?)"/)?.[1] ??
      "orders.csv"
    a.click()
    URL.revokeObjectURL(dlURL)
  },
}
