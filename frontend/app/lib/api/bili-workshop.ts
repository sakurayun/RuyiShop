import { apiFetch } from "~/lib/api"

export type WorkshopAccount = {
  connected: boolean
  bili_uid: string
  shop_id: string
  shop_name: string
}
export type WorkshopQR = { key: string; image: string; expires_at: number }
export type WorkshopPoll = {
  status: "waiting" | "scanned" | "expired" | "success"
  /** 小店商家门户里的店铺 */
  shops: { merchantId: string; shopName: string }[]
  /** 工坊店铺（只开了工坊、没有小店的账号靠它登录）；旧后端没有 */
  mall_shop_id?: string
  notes?: string[]
}
/** 绑定来源：同一个B站店铺的两套后台，商品目录与订单接口各有一套。 */
export type WorkshopSource = "workshop" | "shop"
export type WorkshopSourceInfo = {
  source: WorkshopSource
  label: string
  catalog: boolean
  catalog_note: string
  order_api: string
  note: string
}
/** 绑定上保存的B站商品展示信息（绑定时从商品列表带入）；旧绑定可能为空。price 单位「分」。 */
export type WorkshopBindingDisplay = {
  item_name?: string
  spec_label?: string
  image?: string
  price?: number
}
export type WorkshopBinding = {
  id: number
  sku_id: number
  shop_id: string
  item_id: string
  external_sku_id: string
  label: string
  source: WorkshopSource
} & WorkshopBindingDisplay
export type WorkshopBindingInput = Pick<
  WorkshopBinding,
  "sku_id" | "item_id" | "external_sku_id" | "label"
> & { source: WorkshopSource; account_id?: number }

/** 账号池条目（超管视角）。不含 Cookie —— 凭据只在服务端使用。 */
export type WorkshopAccountRow = {
  id: number
  merchant_id: number
  merchant_name: string
  shop_id: string
  shop_name: string
  label: string
  bili_uid: string
  is_enabled: boolean
  connected: boolean
  binding_count: number
  /** 小店商家后台的店铺编号（merchantId）与工坊店铺编号；两套后台各一个。 */
  shop_merchant_id: string
  mall_shop_id: string
  /** 最近一次体检（POST /accounts/:id/check）的结果；checked_at 为空表示还没体检过。 */
  checked_at?: string
  workshop_ok: boolean
  shop_ok: boolean
  check_note: string
}

/** 某商品在所有店铺上的一条绑定。 */
export type WorkshopProductBinding = {
  id: number
  account_id: number
  account_label: string
  merchant_id: number
  shop_id: string
  sku_id: number
  sku_code: string
  item_id: string
  external_sku_id: string
  label: string
  source: WorkshopSource
  account_active: boolean
  /** 当前用户能否修改 / 解除：超管全部可以；商家只能动本店B站店铺的绑定（跨店代售由超管配置）。 */
  editable: boolean
} & WorkshopBindingDisplay
/** 绑定编辑器的上下文：可用的B站店铺账号，以及当前用户能否修改（商家员工只读）。 */
export type WorkshopBindContext = {
  can_edit: boolean
  accounts: WorkshopAccountRow[]
}
/** 订单号反查出的一行规格；resolved=false 表示没能定位到规格ID。 */
export type WorkshopOrderLine = {
  item_id: string
  sku_id: string
  name: string
  label: string
  qty: number
  source: WorkshopSource
  resolved: boolean
}
/** 商城SKU及其规格文案（超管绑定页下拉框用）。 */
export type MallSkuOption = {
  id: number
  code: string
  label: string
  status: string
}
/** 一个B站商品全部规格 → 商城SKU 的对照表；sku_id=0 表示不绑定（会解除旧绑定）。 */
export type WorkshopItemBindInput = {
  account_id: number
  source: WorkshopSource
  item_id: string
  /** 读不到商品详情时的商品名兜底；读得到时以B站为准。 */
  item_name?: string
  rows: {
    external_sku_id: string
    sku_id: number
    label?: string
    spec_label?: string
    image?: string
    price?: number
  }[]
}
export type WorkshopSample = {
  itemsId: string
  skuId: string
  itemsName: string
  skuNum: number
}
export type WorkshopRedemption = {
  id: number
  external_order_id: string
  merchant_id: number
  buyer_user_id: number
  buyer_username?: string
  buyer_nickname?: string
  product_id: number
  product_code: string
  product_name: string
  order_id: number
  order_code: string
  order_status: string
  item_id: string
  external_sku_id: string
  source: WorkshopSource
  qty: number
  created_at: string
  /** 非空：B站订单已退款，商城订单已被自动关闭、授权已撤销 */
  revoked_at?: string
  revoke_reason?: string
  /** B站买家 UID / 昵称 / 头像（旧记录可能暂缺，退款巡检时补齐） */
  bili_mid?: string
  bili_name?: string
  bili_face?: string
  /** 兑换的B站商品与规格（「商品名 · 规格」），取自命中的绑定；旧记录为空 */
  external_label?: string
}
export type WorkshopRedemptionPage = {
  items: WorkshopRedemption[]
  total: number
  page: number
  size: number
}
export type WorkshopRedemptionQuery = {
  keyword?: string
  page?: number
  size?: number
}
const redemptionQS = (q: WorkshopRedemptionQuery) => {
  const p = new URLSearchParams()
  if (q.keyword) p.set("keyword", q.keyword)
  if (q.page) p.set("page", String(q.page))
  if (q.size) p.set("size", String(q.size))
  const s = p.toString()
  return s ? `?${s}` : ""
}
/** 工坊商品列表项。price / discount_price 单位是「分」，后端已统一归一。 */
export type WorkshopItemSummary = {
  item_id: string
  name: string
  cate_id: number
  cate_name: string
  cover: string
  price: number
  discount_price: number
  stock: number
  sku_count: number
  multi_sku: boolean
  on_sale: boolean
  /** 小店列表才有：状态文案、总销量、全部规格（列表项直接带规格，不必再查详情） */
  status_text?: string
  sales?: number
  skus?: WorkshopItemSku[]
}
export type WorkshopItemPage = {
  items: WorkshopItemSummary[]
  total: number
  page: number
  size: number
  on_sale_total: number
  draft_total: number
  off_sale_total: number
  all_total: number
}
export type WorkshopItemSpec = {
  spec_id: string
  spec_name: string
  value_id: string
  value_name: string
}
export type WorkshopItemSku = {
  item_id: string
  sku_id: string
  label: string
  price: number
  discount_price: number
  stock: number
  frozen_stock: number
  sold_count: number
  image: string
  on_sale: boolean
  specs: WorkshopItemSpec[]
}
export type WorkshopItemComment = {
  id: string
  nickname: string
  avatar: string
  content: string
  images: string[]
  score: number
  sku_label: string
  created_at: string
}
export type WorkshopItemDetail = {
  item_id: string
  name: string
  description: string
  cate_id: number
  cate_name: string
  cover: string
  main_images: string[]
  detail_images: string[]
  price: number
  discount_price: number
  stock: number
  sale_num: string
  fav_count: number
  tags: string[]
  delivery_notes: string[]
  shop_name: string
  on_sale: boolean
  comment_count: number
  comments: WorkshopItemComment[]
  skus: WorkshopItemSku[]
}
export type WorkshopImportPreview = {
  detail: WorkshopItemDetail
  suggested_code: string
  code_taken: boolean
  bound_sku_ids: string[]
}
export type WorkshopImportInput = {
  item_id: string
  source?: WorkshopSource
  // 没有 code：商品编码由后端生成（bw-<B站商品ID>，占用时随机），见 preview.suggested_code。
  name?: string
  category_id?: number | null
  product_type?: "physical" | "virtual"
  currency_code: string
  price_source?: "origin" | "discount"
  price_rate?: string
  sku_status?: "active" | "hidden"
  sync_stock?: boolean
  sync_images?: boolean
  sync_detail?: boolean
  auto_bind?: boolean
}
export type WorkshopImportResult = {
  product_id: number
  product_code: string
  axis_count: number
  sku_count: number
  media_count: number
  bound_count: number
  warnings: string[]
}
export type WorkshopItemQuery = {
  source?: WorkshopSource
  /** 工坊：tab=1 在售 / 2 草稿 / 3 下架 */
  tab?: number
  sub_tab?: number
  /** 小店：1 = 出售中，0 = 不限（不传时后端默认 1） */
  status?: number
  /** 小店：按商品名搜索 */
  q?: string
  page?: number
  size?: number
}
const itemQS = (q: WorkshopItemQuery) => {
  const p = new URLSearchParams()
  if (q.source) p.set("source", q.source)
  if (q.status !== undefined) p.set("status", String(q.status))
  if (q.q) p.set("q", q.q)
  if (q.tab) p.set("tab", String(q.tab))
  if (q.sub_tab) p.set("sub_tab", String(q.sub_tab))
  if (q.page) p.set("page", String(q.page))
  if (q.size) p.set("size", String(q.size))
  const s = p.toString()
  return s ? `?${s}` : ""
}
/** 分 → 带两位小数的元，用于展示B站价格。 */
export const formatWorkshopFen = (fen: number) => (fen / 100).toFixed(2)

/** Cookie 粘贴登录前的体检结果。 */
export type WorkshopCookieCheck = {
  bili_uid: string
  shops: { merchantId: string; shopName: string }[]
  mall_shop_id: string
  current_shop_id: string
  order_api_ok: boolean
  item_api_ok: boolean
  notes: string[]
}

type WorkshopItemDetailOpts = { source?: WorkshopSource; sku_ids?: string[] }
const itemDetailQS = (opts: WorkshopItemDetailOpts) => {
  const p = new URLSearchParams()
  if (opts.source) p.set("source", opts.source)
  if (opts.sku_ids?.length) p.set("sku_ids", opts.sku_ids.join(","))
  const s = p.toString()
  return s ? `?${s}` : ""
}

const root = "/api/v1/admin/bili-workshop"
const superRoot = "/api/v1/admin/bili-workshop/super"
const post = (body: unknown = {}) => ({
  method: "POST",
  body: JSON.stringify(body),
})
export const workshopApi = {
  account: (id: number) => apiFetch<WorkshopAccount>(`${root}/merchants/${id}`),
  qr: (id: number) =>
    apiFetch<WorkshopQR>(`${root}/merchants/${id}/qr`, post()),
  poll: (id: number, key: string) =>
    apiFetch<WorkshopPoll>(`${root}/merchants/${id}/poll`, post({ key })),
  select: (id: number, key: string, shop_id: string) =>
    apiFetch(`${root}/merchants/${id}/select`, post({ key, shop_id })),
  disconnect: (id: number) =>
    apiFetch(`${root}/merchants/${id}`, { method: "DELETE" }),
  inspectCookie: (id: number, cookie: string) =>
    apiFetch<WorkshopCookieCheck>(
      `${root}/merchants/${id}/cookie/inspect`,
      post({ cookie })
    ),
  saveCookie: (id: number, cookie: string, shop_id: string) =>
    apiFetch(`${root}/merchants/${id}/cookie`, {
      method: "PUT",
      body: JSON.stringify({ cookie, shop_id }),
    }),
  probe: (id: number) => apiFetch(`${root}/merchants/${id}/probe`, post()),
  sample: (id: number, order_id: string) =>
    apiFetch<WorkshopSample[]>(
      `${root}/merchants/${id}/sample`,
      post({ order_id })
    ),
  // ===== 超管专属：跨商家账号池与绑定 =====
  adminAccounts: () => apiFetch<WorkshopAccountRow[]>(`${superRoot}/accounts`),
  adminUpdateAccount: (
    id: number,
    body: { label?: string; is_enabled?: boolean }
  ) =>
    apiFetch(`${superRoot}/accounts/${id}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  adminDeleteAccount: (id: number) =>
    apiFetch(`${superRoot}/accounts/${id}`, { method: "DELETE" }),
  adminProductBindings: (productID: number) =>
    apiFetch<WorkshopProductBinding[]>(
      `${superRoot}/products/${productID}/bindings`
    ),
  adminBind: (productID: number, body: WorkshopBindingInput) =>
    apiFetch(`${superRoot}/products/${productID}/bindings`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  adminUnbind: (bindingID: number) =>
    apiFetch(`${superRoot}/bindings/${bindingID}`, { method: "DELETE" }),
  /** 立即跑一轮B站订单退款巡检（平时后台每小时自动跑）。 */
  adminRefundSweep: () =>
    apiFetch<{ checked: number; revoked: number; skipped: number }>(
      `${superRoot}/refund-sweep`,
      post()
    ),
  adminAccountItems: (accountID: number, q: WorkshopItemQuery = {}) =>
    apiFetch<WorkshopItemPage>(
      `${superRoot}/accounts/${accountID}/items${itemQS(q)}`
    ),
  /** 小店商品没有详情接口：带上已知规格编号（sku_ids）可精确查到，否则后端逐页翻商品列表。 */
  adminAccountItem: (
    accountID: number,
    itemID: string,
    opts: WorkshopItemDetailOpts = {}
  ) =>
    apiFetch<WorkshopItemDetail>(
      `${superRoot}/accounts/${accountID}/items/${encodeURIComponent(itemID)}${itemDetailQS(opts)}`
    ),
  /** 体检店铺账号：工坊、小店两套后台的接口各自是否可用（小店会话失效时会自动重新选店）。 */
  adminCheckAccount: (id: number) =>
    apiFetch<WorkshopAccountRow>(`${superRoot}/accounts/${id}/check`, post()),
  adminOrderLines: (accountID: number, order_id: string) =>
    apiFetch<WorkshopOrderLine[]>(
      `${superRoot}/accounts/${accountID}/order-lines`,
      post({ order_id })
    ),
  adminMallSkus: (productID: number) =>
    apiFetch<MallSkuOption[]>(`${superRoot}/products/${productID}/skus`),
  adminBindItem: (productID: number, body: WorkshopItemBindInput) =>
    apiFetch<{ bound: number }>(
      `${superRoot}/products/${productID}/bindings/item`,
      { method: "PUT", body: JSON.stringify(body) }
    ),
  sources: (id: number) =>
    apiFetch<WorkshopSourceInfo[]>(`${root}/merchants/${id}/sources`),
  items: (id: number, q: WorkshopItemQuery = {}) =>
    apiFetch<WorkshopItemPage>(`${root}/merchants/${id}/items${itemQS(q)}`),
  item: (id: number, itemID: string, source: WorkshopSource = "workshop") =>
    apiFetch<WorkshopItemDetail>(
      `${root}/merchants/${id}/items/${encodeURIComponent(itemID)}?source=${source}`
    ),
  importPreview: (
    id: number,
    itemID: string,
    source: WorkshopSource = "workshop"
  ) =>
    apiFetch<WorkshopImportPreview>(
      `${root}/merchants/${id}/items/${encodeURIComponent(itemID)}/import-preview?source=${source}`
    ),
  importItem: (id: number, body: WorkshopImportInput) =>
    apiFetch<WorkshopImportResult>(
      `${root}/merchants/${id}/import`,
      post(body)
    ),
  availability: (code: string) =>
    apiFetch<{ enabled: boolean; sku_ids: number[]; start_at: string | null; server_time: string }>(
      `/api/v1/mall/products/${encodeURIComponent(code)}/workshop`
    ),
  redeem: (code: string, order_id: string, address_id: number) =>
    apiFetch<{ code: string; status: string; notice?: string }>(
      `/api/v1/mall/products/${encodeURIComponent(code)}/workshop/redeem`,
      post({ order_id, address_id })
    ),
  myRedemptions: (q: WorkshopRedemptionQuery = {}) =>
    apiFetch<WorkshopRedemptionPage>(
      `/api/v1/me/workshop-redemptions${redemptionQS(q)}`
    ),
  merchantRedemptions: (id: number, q: WorkshopRedemptionQuery = {}) =>
    apiFetch<WorkshopRedemptionPage>(
      `${root}/merchants/${id}/redemptions${redemptionQS(q)}`
    ),
  /** 全局兑换：只输订单号，在商城接入的全部B站店铺里查单。 */
  redeemAny: (body: WorkshopRedeemAnyInput) =>
    apiFetch<WorkshopRedeemAnyResult>(
      "/api/v1/mall/workshop/redeem",
      post(body)
    ),
  redeemStatus: () =>
    apiFetch<WorkshopRedeemStatus>("/api/v1/me/workshop-redeem-status"),
  adminRedeemStats: () =>
    apiFetch<WorkshopRedeemStats>(`${superRoot}/redeem/stats`),
  adminRedeemAttempts: (q: WorkshopRedeemAttemptQuery = {}) =>
    apiFetch<Paged<WorkshopRedeemAttempt>>(
      `${superRoot}/redeem/attempts${qs(q)}`
    ),
  adminRedeemGuards: (q: WorkshopRedeemGuardQuery = {}) =>
    apiFetch<Paged<WorkshopRedeemGuard>>(`${superRoot}/redeem/guards${qs(q)}`),
  adminRedeemReset: (userID: number, note: string) =>
    apiFetch<WorkshopRedeemGuard>(
      `${superRoot}/redeem/guards/${userID}/reset`,
      post({ note })
    ),
  adminRedeemBlock: (userID: number, note: string) =>
    apiFetch<WorkshopRedeemGuard>(
      `${superRoot}/redeem/guards/${userID}/block`,
      post({ note })
    ),
  /** 订单兑换管理：全局兑换记录（带当前筛选范围的汇总）。 */
  adminRedemptions: (q: AdminRedemptionQuery = {}) =>
    apiFetch<AdminRedemptionPage>(`${superRoot}/redemptions${qs(q)}`),
  /** 单条兑换的完整流程。 */
  adminRedemption: (id: number) =>
    apiFetch<AdminRedemptionDetail>(`${superRoot}/redemptions/${id}`),
  /** 每个商城商品已有的B站绑定数（浏览商城商品时标出已绑定的）。 */
  adminBindingCounts: () =>
    apiFetch<WorkshopBindingCount[]>(`${superRoot}/binding-counts`),
}

export type WorkshopBindingCount = {
  product_id: number
  merchant_id: number
  /** 绑定的B站规格数 */
  bindings: number
  /** 涉及的B站店铺账号数 */
  accounts: number
}

// ===== 订单兑换管理（超管） =====

export type AdminRedemptionQuery = {
  keyword?: string
  source?: WorkshopSource | ""
  /** valid 有效 / revoked 已退款撤销 */
  status?: "valid" | "revoked" | ""
  merchant_id?: number
  account_id?: number
  page?: number
  size?: number
}
export type AdminRedemptionRow = {
  id: number
  external_order_id: string
  created_at: string
  source: WorkshopSource
  qty: number
  item_id: string
  external_sku_id: string
  external_label: string
  merchant_id: number
  merchant_name: string
  account_id: number
  account_label: string
  shop_id: string
  buyer_user_id: number
  buyer_username: string
  buyer_nickname: string
  bili_mid: string
  bili_name: string
  bili_face: string
  product_id: number
  product_code: string
  product_name: string
  product_cover: string
  order_id: number
  order_code: string
  order_status: string
  sku_spec_text: string
  /** 这个B站订单号被提交兑换的次数（含失败） */
  attempts: number
  refund_checked_at?: string
  revoked_at?: string
  revoke_reason?: string
}
export type AdminRedemptionSummary = {
  total: number
  qty: number
  revoked: number
  shop: number
  workshop: number
}
export type AdminRedemptionPage = Paged<AdminRedemptionRow> & {
  summary: AdminRedemptionSummary
}
export type AdminRedemptionDetail = {
  redemption: AdminRedemptionRow
  attempts: WorkshopRedeemAttempt[]
  account?: {
    id: number
    label: string
    shop_name: string
    shop_id: string
    shop_merchant_id: string
    mall_shop_id: string
    merchant_name: string
    is_enabled: boolean
    connected: boolean
  }
  binding: {
    exists: boolean
    item_name: string
    spec_label: string
    image: string
    price: number
    sku_id: number
    sku_code: string
    source: string
  }
  order?: {
    code: string
    status: string
    pay_channel: string
    placed_at: string
    paid_at?: string
    closed_at?: string
    items: { sku_code: string; sku_spec_text: string; qty: number }[]
  }
  grants: {
    permanent: boolean
    seconds: number
    effective_at: string
    revoked_at?: string
    suspended_at?: string
  }[]
}

// ===== 全局兑换 / 兑换防刷 =====

export type WorkshopRedeemAnyInput = {
  /** B站订单号 */
  order_id: string
  address_id?: number
  /** 实物商品补选收货地址后，带上首次返回的商品 code 再提交 */
  product_code?: string
}
export type WorkshopRedeemAnyResult = {
  order?: { id: number; code: string; status: string }
  product?: {
    id: number
    code: string
    name: string
    cover_url: string
    product_type: string
  }
  /** 这张订单之前已由本人兑换 */
  already: boolean
  /** 实物商品：需选择收货地址后再提交 */
  need_address: boolean
  /** 兑换成功但要告诉用户的事 */
  notice?: string
}
export type WorkshopRedeemStatus = {
  blocked: boolean
  failures: number
  max_failures: number
  remaining: number
}
export type WorkshopRedeemCounts = {
  attempts: number
  successes: number
  failures: number
  blocked: number
}
export type WorkshopRedeemStats = {
  today: WorkshopRedeemCounts
  last_7_days: WorkshopRedeemCounts
  all: WorkshopRedeemCounts
  blocked_users: number
  failing_users: number
  max_failures: number
  global_entries: number
}
export type WorkshopRedeemResult =
  | "success"
  | "failed"
  | "error"
  | "blocked"
  | "need_address"
  | "reset"
  | "block"
export type WorkshopRedeemAttempt = {
  id: number
  created_at: string
  user_id: number
  username: string
  nickname: string
  external_order_id: string
  entry: "global" | "product" | "admin"
  product_id: number
  product_code: string
  product_name: string
  result: WorkshopRedeemResult
  counted: boolean
  failures: number
  message: string
  order_id: number
  order_code: string
  client_id: string
  ip: string
  duration_ms: number
  operator_id: number
  operator_username: string
}
export type WorkshopRedeemGuard = {
  user_id: number
  username: string
  nickname: string
  failures: number
  first_failure_at?: string
  last_failure_at?: string
  blocked: boolean
  blocked_at?: string
  reset_by: number
  reset_username: string
  reset_at?: string
  note: string
  updated_at: string
  attempts: number
  successes: number
}
export type Paged<T> = { items: T[]; total: number; page: number; size: number }
export type WorkshopRedeemAttemptQuery = {
  keyword?: string
  result?: string
  entry?: string
  user_id?: number
  page?: number
  size?: number
}
export type WorkshopRedeemGuardQuery = {
  keyword?: string
  status?: "blocked" | "failing" | ""
  page?: number
  size?: number
}
const qs = (q: Record<string, string | number | undefined>) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(q)) {
    if (v !== undefined && v !== "" && v !== 0) p.set(k, String(v))
  }
  const s = p.toString()
  return s ? `?${s}` : ""
}

/**
 * WorkshopBindApi 一个商城商品的B站绑定编辑器（ProductBindEditor）用到的全部接口。
 * - super：走 /super，可用任意商家的店铺账号、改任意绑定（跨店代售）。
 * - merchant：走 /products/:id/bind，店主 / 管理员只能用本店登记的B站店铺；超管配置的跨店绑定只读，员工只读。
 */
export type WorkshopBindApi = {
  /** react-query 键前缀，保存后整体失效。 */
  key: readonly unknown[]
  context: () => Promise<WorkshopBindContext>
  bindings: () => Promise<WorkshopProductBinding[]>
  mallSkus: () => Promise<MallSkuOption[]>
  bindItem: (body: WorkshopItemBindInput) => Promise<{ bound: number }>
  unbind: (bindingID: number) => Promise<unknown>
  accountItems: (
    accountID: number,
    q?: WorkshopItemQuery
  ) => Promise<WorkshopItemPage>
  accountItem: (
    accountID: number,
    itemID: string,
    opts?: WorkshopItemDetailOpts
  ) => Promise<WorkshopItemDetail>
  orderLines: (
    accountID: number,
    order_id: string
  ) => Promise<WorkshopOrderLine[]>
  checkAccount: (accountID: number) => Promise<WorkshopAccountRow>
}

export type WorkshopBindScope = "super" | "merchant"

export function workshopBindApi(
  scope: WorkshopBindScope,
  productID: number
): WorkshopBindApi {
  if (scope === "super")
    return {
      key: ["bili-workshop", "admin"],
      context: async () => ({
        can_edit: true,
        accounts: await workshopApi.adminAccounts(),
      }),
      bindings: () => workshopApi.adminProductBindings(productID),
      mallSkus: () => workshopApi.adminMallSkus(productID),
      bindItem: (body) => workshopApi.adminBindItem(productID, body),
      unbind: (bindingID) => workshopApi.adminUnbind(bindingID),
      accountItems: (accountID, q) =>
        workshopApi.adminAccountItems(accountID, q),
      accountItem: (accountID, itemID, opts) =>
        workshopApi.adminAccountItem(accountID, itemID, opts),
      orderLines: (accountID, order_id) =>
        workshopApi.adminOrderLines(accountID, order_id),
      checkAccount: (accountID) => workshopApi.adminCheckAccount(accountID),
    }
  const base = `${root}/products/${productID}/bind`
  return {
    key: ["bili-workshop", "bind", productID],
    context: () => apiFetch<WorkshopBindContext>(base),
    bindings: () => apiFetch<WorkshopProductBinding[]>(`${base}/bindings`),
    mallSkus: () => apiFetch<MallSkuOption[]>(`${base}/skus`),
    bindItem: (body) =>
      apiFetch<{ bound: number }>(`${base}/item`, {
        method: "PUT",
        body: JSON.stringify(body),
      }),
    unbind: (bindingID) =>
      apiFetch(`${base}/bindings/${bindingID}`, { method: "DELETE" }),
    accountItems: (accountID, q = {}) =>
      apiFetch<WorkshopItemPage>(
        `${base}/accounts/${accountID}/items${itemQS(q)}`
      ),
    accountItem: (accountID, itemID, opts = {}) =>
      apiFetch<WorkshopItemDetail>(
        `${base}/accounts/${accountID}/items/${encodeURIComponent(itemID)}${itemDetailQS(opts)}`
      ),
    orderLines: (accountID, order_id) =>
      apiFetch<WorkshopOrderLine[]>(
        `${base}/accounts/${accountID}/order-lines`,
        post({ order_id })
      ),
    checkAccount: (accountID) =>
      apiFetch<WorkshopAccountRow>(
        `${base}/accounts/${accountID}/check`,
        post()
      ),
  }
}
