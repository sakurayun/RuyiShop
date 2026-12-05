import { apiFetch } from "~/lib/api"

// ============ 表单 Schema ============

export type FormFieldType =
  | "text"
  | "textarea"
  | "radio"
  | "checkbox"
  | "file"
  // —— 升级新增题型 ——
  | "select"
  | "number"
  | "date"
  | "datetime"
  | "multifile"
  | "email"
  | "phone"
  | "url"
  | "rating"
  | "slider"
  | "section"
  | "divider"

export type FormFieldOption = {
  value: string
  label: string
  /** 选项富文本（可含图片），为空则回退纯文本 label */
  label_rich?: string
}

/** 题型专属参数（存后端 Config jsonb）。 */
export type FormFieldConfig = {
  min?: number
  max?: number
  step?: number
  precision?: number
  ratingMax?: number
  ratingIcon?: "star" | "heart"
  sliderUnit?: string
  multiMax?: number
  dateMode?: string
}

export type FormField = {
  id?: number
  schema_id?: number
  code: string
  label: string
  type: FormFieldType
  placeholder?: string
  help_text?: string
  /** 题目备注富文本 / section 正文（可插图片、附件） */
  help_rich?: string
  is_required: boolean
  options?: FormFieldOption[]
  config?: FormFieldConfig
  max_len?: number
  accept_mime?: string
  max_size_kb?: number
  sort_order: number
}

/** 纯展示题型：不收集答案、不计必填。 */
export const DISPLAY_ONLY_TYPES: FormFieldType[] = ["section", "divider"]
export const OPTION_TYPES: FormFieldType[] = ["radio", "checkbox", "select"]

export function isDisplayOnly(t: FormFieldType): boolean {
  return DISPLAY_ONLY_TYPES.includes(t)
}
export function usesOptions(t: FormFieldType): boolean {
  return OPTION_TYPES.includes(t)
}

export type FormSchemaAttachmentView = {
  id: number
  schema_id: number
  attachment_id: number
  sort_order: number
  name: string
  url: string
  size_bytes: number
  content_type: string
}

// 后端字段行：options/config 为 jsonb 字符串。
export type FormFieldRow = {
  id: number
  schema_id: number
  code: string
  label: string
  type: FormFieldType
  placeholder?: string
  help_text?: string
  help_rich?: string
  is_required: boolean
  options: string // 后端以 jsonb 字符串返回
  config?: string // 后端以 jsonb 字符串返回
  max_len?: number
  accept_mime?: string
  max_size_kb?: number
  sort_order: number
}

export type FormSchemaView = {
  id: number
  subject_type: "sku" | "addon_option"
  subject_id: number
  title: string
  description: string
  description_rich?: string
  is_required: boolean
  sort_order: number
  is_enabled: boolean
  fields: FormFieldRow[]
  attachments: FormSchemaAttachmentView[]
}

export type FormSchemaInput = {
  title: string
  description?: string
  description_rich?: string
  is_required: boolean
  is_enabled?: boolean
  sort_order?: number
  fields: FormField[]
  attachments: number[] // ProductAttachment.id 列表
}

export const formSchemaApi = {
  // SKU 表单
  getSku: (productID: number, skuID: number) =>
    apiFetch<FormSchemaView | null>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}/form`,
    ),
  putSku: (productID: number, skuID: number, input: FormSchemaInput) =>
    apiFetch<FormSchemaView>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}/form`,
      { method: "PUT", body: JSON.stringify(input) },
    ),
  deleteSku: (productID: number, skuID: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/skus/${skuID}/form`,
      { method: "DELETE" },
    ),
  // 增项选项表单
  getAddon: (
    productID: number,
    addonID: number,
    optionID: number,
  ) =>
    apiFetch<FormSchemaView | null>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options/${optionID}/form`,
    ),
  putAddon: (
    productID: number,
    addonID: number,
    optionID: number,
    input: FormSchemaInput,
  ) =>
    apiFetch<FormSchemaView>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options/${optionID}/form`,
      { method: "PUT", body: JSON.stringify(input) },
    ),
  deleteAddon: (
    productID: number,
    addonID: number,
    optionID: number,
  ) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/admin/mall/products/${productID}/addons/${addonID}/options/${optionID}/form`,
      { method: "DELETE" },
    ),
  // 公共预览
  preview: (
    productCode: string,
    skuCode: string | undefined,
    addonOptionCodes: string[],
    shopCode?: string,
  ) => {
    const sp = new URLSearchParams()
    if (skuCode) sp.set("sku_code", skuCode)
    if (addonOptionCodes.length > 0)
      sp.set("addon_option_codes", addonOptionCodes.join(","))
    const qs = sp.toString() ? `?${sp.toString()}` : ""
    const base = shopCode
      ? `/api/v1/mall/merchants/${encodeURIComponent(shopCode)}/products/${encodeURIComponent(productCode)}/forms-preview`
      : `/api/v1/mall/products/${productCode}/forms-preview`
    return apiFetch<FormSchemaView[]>(`${base}${qs}`)
  },
}

// ---- jsonb 解析工具（options / config） ----

export function parseOptionsJSON(raw?: string): FormFieldOption[] {
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw)
    if (Array.isArray(parsed)) return parsed as FormFieldOption[]
  } catch {}
  return []
}

export function parseConfigJSON(raw?: string): FormFieldConfig {
  if (!raw) return {}
  try {
    const parsed = JSON.parse(raw)
    if (parsed && typeof parsed === "object") return parsed as FormFieldConfig
  } catch {}
  return {}
}

/** 后端字段行 → 编辑器可用的 FormField（解析 options/config）。 */
export function rowToField(f: FormFieldRow): FormField {
  return {
    id: f.id,
    schema_id: f.schema_id,
    code: f.code,
    label: f.label ?? "",
    type: f.type,
    placeholder: f.placeholder ?? "",
    help_text: f.help_text ?? "",
    help_rich: f.help_rich ?? "",
    is_required: !!f.is_required,
    options: parseOptionsJSON(f.options),
    config: parseConfigJSON(f.config),
    max_len: f.max_len,
    accept_mime: f.accept_mime,
    max_size_kb: f.max_size_kb,
    sort_order: f.sort_order,
  }
}

// ============ 问卷模板库 ============

export type QuestionnaireTemplateListItem = {
  id: number
  title: string
  description: string
  description_rich?: string
  category: string
  is_enabled: boolean
  sort_order: number
  field_count: number
  created_at?: string
  updated_at?: string
}

export type QuestionnaireTemplateView = {
  id: number
  title: string
  description: string
  description_rich?: string
  category: string
  is_enabled: boolean
  sort_order: number
  fields: FormFieldRow[]
}

export type QuestionnaireTemplateInput = {
  title: string
  description?: string
  description_rich?: string
  category?: string
  is_enabled?: boolean
  sort_order?: number
  fields: FormField[]
}

export const questionnaireTemplateApi = {
  list: (params?: {
    q?: string
    category?: string
    page?: number
    size?: number
  }) => {
    const sp = new URLSearchParams()
    if (params?.q) sp.set("q", params.q)
    if (params?.category) sp.set("category", params.category)
    if (params?.page) sp.set("page", String(params.page))
    if (params?.size) sp.set("size", String(params.size))
    const qs = sp.toString() ? `?${sp.toString()}` : ""
    return apiFetch<{
      items: QuestionnaireTemplateListItem[]
      total: number
      page: number
      size: number
    }>(`/api/v1/mall/questionnaire-templates${qs}`)
  },
  get: (id: number) =>
    apiFetch<QuestionnaireTemplateView>(
      `/api/v1/mall/questionnaire-templates/${id}`,
    ),
  create: (input: QuestionnaireTemplateInput) =>
    apiFetch<QuestionnaireTemplateView>(
      `/api/v1/mall/questionnaire-templates`,
      { method: "POST", body: JSON.stringify(input) },
    ),
  update: (id: number, input: QuestionnaireTemplateInput) =>
    apiFetch<QuestionnaireTemplateView>(
      `/api/v1/mall/questionnaire-templates/${id}`,
      { method: "PUT", body: JSON.stringify(input) },
    ),
  remove: (id: number) =>
    apiFetch<{ ok: boolean }>(
      `/api/v1/mall/questionnaire-templates/${id}`,
      { method: "DELETE" },
    ),
}
