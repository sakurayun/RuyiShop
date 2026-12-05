import { apiFetch } from "~/lib/api"

// ============ 类型 ============

export type UserAddress = {
  id: number
  user_id: number
  recipient_name: string
  phone: string
  province: string
  city: string
  district?: string
  street?: string
  detail: string
  raw_address?: string
  is_default: boolean
  label_id?: number | null
  used_at?: string | null
  created_at: string
  updated_at: string
}

export type UserAddressLabel = {
  id: number
  user_id: number
  name: string
  color: string
  created_at: string
  updated_at: string
}

export type AddressInput = {
  recipient_name: string
  phone: string
  province: string
  city: string
  district?: string
  street?: string
  detail: string
  raw_address?: string
  is_default?: boolean
  label_id?: number | null
}

export type LabelInput = { name: string; color: string }

export type ParsedAddress = {
  name: string
  phone: string
  province: string
  city: string
  district: string
  street: string
  detail: string
  address: string
  raw_address: string
}

export type AddressChangeStatus =
  | "pending"
  | "approved"
  | "rejected"
  | "canceled"

export type AddressChangeRequest = {
  id: number
  order_id: number
  order_code: string
  merchant_id: number
  requested_by: number
  status: AddressChangeStatus
  old_recipient_name: string
  old_phone: string
  old_province: string
  old_city: string
  old_district: string
  old_street: string
  old_detail: string
  new_recipient_name: string
  new_phone: string
  new_province: string
  new_city: string
  new_district: string
  new_street: string
  new_detail: string
  reason: string
  reviewed_by?: number | null
  reviewed_at?: string | null
  review_note?: string
  created_at: string
  updated_at: string
}

export type AddressChangeInput = {
  new_recipient_name: string
  new_phone: string
  new_province: string
  new_city: string
  new_district?: string
  new_street?: string
  new_detail: string
  reason: string
  source_address_id?: number
}

// ============ API ============

export const addressApi = {
  list: () => apiFetch<UserAddress[]>("/api/v1/me/addresses"),
  create: (input: AddressInput) =>
    apiFetch<UserAddress>("/api/v1/me/addresses", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (id: number, input: AddressInput) =>
    apiFetch<UserAddress>(`/api/v1/me/addresses/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  remove: (id: number) =>
    apiFetch<{ deleted: boolean }>(`/api/v1/me/addresses/${id}`, {
      method: "DELETE",
    }),
  setDefault: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/me/addresses/${id}/default`, {
      method: "POST",
    }),
  parse: (raw: string) =>
    apiFetch<ParsedAddress>("/api/v1/me/addresses/parse", {
      method: "POST",
      body: JSON.stringify({ raw }),
    }),
}

export const addressLabelApi = {
  list: () => apiFetch<UserAddressLabel[]>("/api/v1/me/address-labels"),
  create: (input: LabelInput) =>
    apiFetch<UserAddressLabel>("/api/v1/me/address-labels", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (id: number, input: LabelInput) =>
    apiFetch<UserAddressLabel>(`/api/v1/me/address-labels/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  remove: (id: number) =>
    apiFetch<{ deleted: boolean }>(`/api/v1/me/address-labels/${id}`, {
      method: "DELETE",
    }),
}

export const addressChangeApi = {
  myList: (orderCode: string) =>
    apiFetch<AddressChangeRequest[]>(
      `/api/v1/mall/orders/${orderCode}/address-changes`,
    ),
  create: (orderCode: string, input: AddressChangeInput) =>
    apiFetch<AddressChangeRequest>(
      `/api/v1/mall/orders/${orderCode}/address-changes`,
      { method: "POST", body: JSON.stringify(input) },
    ),
  cancel: (orderCode: string, id: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/mall/orders/${orderCode}/address-changes/${id}/cancel`,
      { method: "POST" },
    ),
  /** 未关联地址的实体订单首次补录（无需审批）。 */
  setInitial: (orderCode: string, addressId: number) =>
    apiFetch<{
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
    }>(`/api/v1/mall/orders/${orderCode}/address`, {
      method: "PUT",
      body: JSON.stringify({ address_id: addressId }),
    }),
  adminList: (orderCode: string) =>
    apiFetch<AddressChangeRequest[]>(
      `/api/v1/admin/mall/orders/${orderCode}/address-changes`,
    ),
  approve: (orderCode: string, id: number, note?: string) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/orders/${orderCode}/address-changes/${id}/approve`,
      { method: "POST", body: JSON.stringify({ note: note ?? "" }) },
    ),
  reject: (orderCode: string, id: number, note?: string) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/orders/${orderCode}/address-changes/${id}/reject`,
      { method: "POST", body: JSON.stringify({ note: note ?? "" }) },
    ),
}

export const ADDRESS_LABEL_PRESET_COLORS = [
  "#ef4444",
  "#f59e0b",
  "#10b981",
  "#06b6d4",
  "#3b82f6",
  "#8b5cf6",
  "#ec4899",
  "#64748b",
] as const
