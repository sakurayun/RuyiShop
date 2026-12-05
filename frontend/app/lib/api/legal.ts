import { apiFetch } from "~/lib/api"

export type LegalDocKey = "terms" | "privacy"

/**
 * 《用户协议》/《隐私政策》：正文在后台「系统设置 → 用户协议与隐私政策」编辑，保存即生效；
 * 网站与桌面应用读的是同一份。
 */
export type LegalDoc = {
  key: LegalDocKey
  title: string
  /** 用户同意的版本：后台保存时选择「发布为新版本」才会变。 */
  version: string
  updated_at?: string
  markdown: string
  html: string
  /** 后台改过（false = 打包的默认正文）。 */
  customized: boolean
}

export type LegalAdminDoc = LegalDoc & {
  default_markdown: string
  updated_by?: number
}

export const legalApi = {
  get(key: LegalDocKey) {
    return apiFetch<LegalDoc>(`/api/v1/legal/${key}`, { auth: false })
  },
  adminGet(key: LegalDocKey) {
    return apiFetch<LegalAdminDoc>(`/api/v1/admin/system/legal/${key}`)
  },
  adminPut(key: LegalDocKey, body: { markdown: string; new_version: boolean }) {
    return apiFetch<LegalAdminDoc>(`/api/v1/admin/system/legal/${key}`, {
      method: "PUT",
      body: JSON.stringify(body),
    })
  },
  preview(markdown: string) {
    return apiFetch<{ html: string }>("/api/v1/admin/system/legal-preview", {
      method: "POST",
      body: JSON.stringify({ markdown }),
    })
  },
}

/** 2026-10-02T10:30:00+08:00 → 2026-10-02 10:30（本地时间）。 */
export function formatLegalTime(iso?: string) {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}
