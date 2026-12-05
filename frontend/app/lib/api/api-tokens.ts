import { apiFetch } from "~/lib/api"

/** 个人访问令牌（商家后台「AI 助手（MCP）」）：接到 MCP 客户端 / 脚本上，以自己的身份调用商城。 */

export type ApiTokenStatus = "active" | "expired" | "revoked" | "stale"

export type ApiToken = {
  id: number
  name: string
  /** 末 4 位 */
  hint: string
  scopes: string[]
  /** active / expired / revoked / stale（改过密码，已失效） */
  status: ApiTokenStatus
  expires_at?: string | null
  last_used_at?: string | null
  last_used_ip?: string
  revoked_at?: string | null
  created_at: string
}

export type ApiTokenScopeOption = {
  code: string
  name: string
  desc: string
  group: string
  /** 当前用户能不能授予 */
  available: boolean
}

export type ApiTokenList = {
  items: ApiToken[]
  scopes: ApiTokenScopeOption[]
  expiry_days: number[]
  max: number
}

export type McpCatalog = {
  endpoint: string
  server_name: string
  protocol_version: string
  tools: Array<{
    name: string
    title: string
    summary: string
    scope: string
    read_only: boolean
    destructive: boolean
    super_only: boolean
  }>
  prompts: Array<{ name: string; title: string; description: string }>
  resources: Array<{ uri: string; title: string; description: string }>
}

export const apiTokenApi = {
  list: () => apiFetch<ApiTokenList>("/api/v1/me/api-tokens"),
  /** 返回令牌和明文（明文只这一次）。 */
  create: (body: { name: string; scopes: string[]; expires_in_days: number }) =>
    apiFetch<{ token: ApiToken; plain: string }>("/api/v1/me/api-tokens", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  revoke: (id: number) =>
    apiFetch<{ ok: boolean }>(`/api/v1/me/api-tokens/${id}`, { method: "DELETE" }),
  catalog: () => apiFetch<McpCatalog>("/api/v1/me/mcp/catalog"),
}
