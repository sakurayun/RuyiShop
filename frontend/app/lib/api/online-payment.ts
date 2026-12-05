import { apiFetch } from "~/lib/api"

export type GatewayOption = { id: number; name: string; pay_types: string }
export type Gateway = GatewayOption & {
  base_url: string
  pid: string
  site_url: string
  is_enabled: boolean
}
export type GatewayInput = Omit<Gateway, "id"> & { key: string }
export type Allocation = {
  id: number
  order_code: string
  merchant_id: number
  amount: string
  status: string
  created_at: string
}
export type OnlinePayment = {
  code: string
  amount: string
  status: string
  gateway_name: string
  pay_type: string
  trade_no?: string
  pay_url?: string
  allocations: Allocation[]
}
export type ShopPaymentConfig = {
  config: { authorized: boolean; enabled: boolean; gateway_ids: string }
  gateways: GatewayOption[]
}
export type OrderPaymentRecord = {
  payment_code: string
  payment_status: string
  gateway_name: string
  trade_no: string
  allocation: Allocation
  events: { id: number; kind: string; message: string; created_at: string }[]
}
const body = (value: unknown) => JSON.stringify(value)
const mall = "/api/v1/mall"
const admin = "/api/v1/admin/mall"
export const onlinePaymentApi = {
  access: () => apiFetch<{ allowed: boolean }>(`${mall}/online-payment/access`),
  settings: () => apiFetch<{ beta_mode: boolean }>(`${admin}/online-payment/settings`),
  saveSettings: (beta_mode: boolean) =>
    apiFetch<{ beta_mode: boolean }>(`${admin}/online-payment/settings`, {
      method: "PUT",
      body: body({ beta_mode }),
    }),
  options: (ids: number[]) =>
    apiFetch<GatewayOption[]>(
      `${mall}/online-payment/options?merchant_ids=${ids.join(",")}`
    ),
  create: (data: {
    item_ids: number[]
    gateway_id: number
    pay_type: string
    address_id?: number
    request_id: string
  }) =>
    apiFetch<OnlinePayment>(`${mall}/online-payments`, {
      method: "POST",
      body: body(data),
    }),
  get: (code: string) =>
    apiFetch<OnlinePayment>(
      `${mall}/online-payments/${encodeURIComponent(code)}`
    ),
  refresh: (code: string) =>
    apiFetch<OnlinePayment>(
      `${mall}/online-payments/${encodeURIComponent(code)}/refresh`,
      { method: "POST" }
    ),
  cancel: (code: string) =>
    apiFetch(`${mall}/online-payments/${encodeURIComponent(code)}/cancel`, {
      method: "POST",
    }),
  order: (code: string) =>
    apiFetch<OrderPaymentRecord | null>(
      `${mall}/orders/${encodeURIComponent(code)}/online-payment`
    ),
  gateways: () => apiFetch<Gateway[]>(`${admin}/payment-gateways`),
  saveGateway: (id: number | null, data: GatewayInput) =>
    apiFetch<Gateway>(`${admin}/payment-gateways${id ? `/${id}` : ""}`, {
      method: id ? "PUT" : "POST",
      body: body(data),
    }),
  shop: () => apiFetch<ShopPaymentConfig>(`${admin}/shop/online-payment`),
  saveShop: (enabled: boolean, gateway_ids: number[]) =>
    apiFetch(`${admin}/shop/online-payment`, {
      method: "PUT",
      body: body({ enabled, gateway_ids }),
    }),
  authorize: (mid: number, authorized: boolean) =>
    apiFetch(`${admin}/merchants/${mid}/online-payment`, {
      method: "PUT",
      body: body({ authorized }),
    }),
  settlements: (page: number) =>
    apiFetch<{ rows: Allocation[]; total: number; payable_amount: string }>(
      `${admin}/shop/online-payment/settlements?page=${page}`
    ),
}
export const paymentTypeName: Record<string, string> = {
  alipay: "支付宝",
  wxpay: "微信支付",
  qqpay: "QQ 钱包",
  tenpay: "财付通",
}
export const paymentStatusName: Record<string, string> = {
  pending: "待付款",
  paid: "已付款",
  payable: "待结算",
  cancelled: "已取消",
  review: "待核对",
}
