import { apiFetch } from "~/lib/api"
import type {
  FormFieldType,
  FormFieldOption,
  FormFieldConfig,
} from "./form-schema"

// 订单内一份表单实例（schema_snapshot 已在下单时刻冻结）
export type OrderFormEntry = {
  id: number
  order_id: number
  order_item_id: number
  schema_id: number
  subject_type: "sku" | "addon_option"
  subject_id: number
  subject_label?: string
  title: string
  is_required: boolean
  status: "pending" | "submitted"
  schema_snapshot: string // JSON
  response: string // JSON
  submitted_at?: string
  sort_order: number
}

export type ParsedSnapshotField = {
  code: string
  label: string
  type: FormFieldType
  placeholder?: string
  help_text?: string
  help_rich?: string
  is_required: boolean
  options?: FormFieldOption[]
  config?: FormFieldConfig
  max_len?: number
  accept_mime?: string
  max_size_kb?: number
}

export type ParsedSnapshot = {
  title: string
  description?: string
  description_rich?: string
  is_required: boolean
  fields: ParsedSnapshotField[]
  attachments?: Array<{
    id: number
    name: string
    url: string
    size_bytes?: number
    content_type?: string
  }>
}

export function parseSnapshot(s?: string): ParsedSnapshot {
  if (!s)
    return { title: "", is_required: false, fields: [], attachments: [] }
  try {
    return JSON.parse(s) as ParsedSnapshot
  } catch {
    return { title: "", is_required: false, fields: [], attachments: [] }
  }
}

export function parseResponse(s?: string): Record<string, unknown> {
  if (!s) return {}
  try {
    return JSON.parse(s) as Record<string, unknown>
  } catch {
    return {}
  }
}

export type OrderFormSummary = {
  id: number
  order_id: number
  order_code: string
  total_required: number
  submitted_required: number
  total_optional: number
  submitted_optional: number
  filled_at?: string | null
}

export const orderFormsApi = {
  list: (orderCode: string) =>
    apiFetch<{ items: OrderFormEntry[]; summary: OrderFormSummary | null }>(
      `/api/v1/mall/orders/${orderCode}/forms`,
    ),
  // 管理员只读
  adminList: (orderCode: string) =>
    apiFetch<{ items: OrderFormEntry[]; summary: OrderFormSummary | null }>(
      `/api/v1/admin/mall/orders/${orderCode}/forms`,
    ),
  summary: (orderCode: string) =>
    apiFetch<OrderFormSummary | null>(
      `/api/v1/mall/orders/${orderCode}/forms/summary`,
    ),
  submit: (
    orderCode: string,
    entryID: number,
    response: Record<string, unknown>,
  ) =>
    apiFetch<{ entry: OrderFormEntry; just_filled: boolean }>(
      `/api/v1/mall/orders/${orderCode}/forms/${entryID}`,
      { method: "PUT", body: JSON.stringify({ response }) },
    ),
}
