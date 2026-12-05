import { apiFetch } from "~/lib/api"

// ===== 类型 =====

/** scope 视图：rbac 节点与个人数据范围统一结构。 */
export type OAuthScopeView = {
  code: string
  name: string
  group: string
  description: string
  kind: "rbac" | "personal"
}

/** OAuth 应用（client_secret 永不下发）。 */
export type OAuthClient = {
  id: number
  client_id: string
  name: string
  description: string
  logo_url: string
  redirect_uris: string[]
  scope_codes: string[]
  scopes: OAuthScopeView[]
  status: number
  grant_count: number
  product_id?: number
  product_name?: string
  is_public?: boolean
  created_at: string
  updated_at: string
}

export type OAuthClientInput = {
  name: string
  description: string
  logo_url: string
  redirect_uris: string[]
  scope_codes: string[]
  status: number
}

/** 创建 / 重置密钥时一次性返回的明文 secret。 */
export type OAuthClientSecret = {
  client: OAuthClient
  secret: string
}

/** 授权记录视图。 */
export type OAuthGrant = {
  id: number
  client_id: string
  client_name: string
  client_logo: string
  client_description: string
  user_id: number
  username?: string
  user_nickname?: string
  scopes: OAuthScopeView[]
  expires_at: string | null
  status: number
  active_token_count: number
  last_used_at: string | null
  created_at: string
}

/** 令牌视图（不含明文）。 */
export type OAuthToken = {
  id: number
  user_agent: string
  ip: string
  access_expires_at: string
  refresh_expires_at: string
  revoked: boolean
  last_used_at: string | null
  created_at: string
}

/** 设备（一次登录会话）。刷新令牌沿用同一会话，退出 / 撤销后保留为登录历史。 */
export type OAuthDevice = {
  id: number
  grant_id: number
  /** 客户端上报的设备标识 / 名称，未上报时为空。 */
  device_id: string
  device_name: string
  user_agent: string
  ip: string
  first_ip: string
  active: boolean
  created_at: string
  last_used_at: string | null
  expires_at: string
  ended_at: string | null
  /** user | admin | logout | grant | replaced；空表示未结束（或自然过期）。 */
  end_reason: string
  /** 客户端心跳在线（最近一次心跳在 2.5 分钟内）。 */
  online: boolean
  last_seen_at: string | null
  online_since: string | null
  app_version: string
}

/** 授权数据预览：meta 供页面渲染概览卡，preview 为第三方视角的数据快照。 */
export type OAuthGrantPreview = {
  meta: {
    client_name: string
    client_logo: string
    is_public: boolean
    user_id: number
    username: string
    user_nickname: string
    granted_at: string
    expires_at: string | null
    active_token_count: number
    scopes: OAuthScopeView[]
  }
  /** 第三方客户端实际可见的数据，原样以 JSON 呈现。 */
  preview: Record<string, unknown>
}

/** 授权同意页所需信息。 */
export type OAuthAuthorizeInfo = {
  client: {
    name: string
    description: string
    logo_url: string
  }
  scopes: OAuthScopeView[]
  existing_grant: {
    scope_codes: string[]
    expires_at: string | null
  } | null
  redirect_uri: string
  state: string
  max_devices: number
  /** 在线设备数（不含本设备 device_id 对应的旧会话）。 */
  active_token_count: number
  grant_id?: number
  devices: OAuthDevice[]
}

/** 应用程序商品「登录与授权」面板。 */
export type ProductOAuth = {
  bound: boolean
  product_id: number
  oauth_max_devices: number
  grant_to_all_registered: boolean
  client_id?: string
  client_pk?: number
  name?: string
  redirect_uris: string[]
  scope_codes: string[]
  scopes?: OAuthScopeView[]
  is_public: boolean
  status?: number
}

export type ProductOAuthInput = {
  oauth_max_devices?: number
  grant_to_all_registered?: boolean
  redirect_uris?: string[]
  scope_codes?: string[]
}

export type OAuthAuthorizeQuery = {
  client_id: string
  redirect_uri: string
  scope?: string
  state?: string
  device_id?: string
}

export type OAuthApproveInput = {
  client_id: string
  redirect_uri: string
  state: string
  scopes: string[]
  duration_days: number
  code_challenge?: string
  code_challenge_method?: string
  approved: boolean
  device_id?: string
}

const OAUTH_CLIENT_ENABLED = 1
const OAUTH_CLIENT_DISABLED = 0
export const oauthClientStatus = {
  enabled: OAUTH_CLIENT_ENABLED,
  disabled: OAUTH_CLIENT_DISABLED,
}

// ===== API =====

export const oauthApi = {
  /** 可申请的 scope 目录（RBAC 节点 + 个人数据范围）。 */
  scopes() {
    return apiFetch<{ items: OAuthScopeView[] }>("/api/v1/oauth/scopes")
  },

  // ---- owner 后台：应用管理 ----
  listClients() {
    return apiFetch<{ items: OAuthClient[] }>("/api/v1/oauth/clients")
  },
  getClient(id: number) {
    return apiFetch<OAuthClient>(`/api/v1/oauth/clients/${id}`)
  },
  createClient(input: OAuthClientInput) {
    return apiFetch<OAuthClientSecret>("/api/v1/oauth/clients", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  updateClient(id: number, input: OAuthClientInput) {
    return apiFetch<OAuthClient>(`/api/v1/oauth/clients/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  deleteClient(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/oauth/clients/${id}`, {
      method: "DELETE",
    })
  },
  regenerateSecret(id: number) {
    return apiFetch<OAuthClientSecret>(`/api/v1/oauth/clients/${id}/secret`, {
      method: "POST",
    })
  },
  clientGrants(id: number) {
    return apiFetch<{ items: OAuthGrant[] }>(
      `/api/v1/oauth/clients/${id}/grants`,
    )
  },

  // ---- 应用程序商品：登录与授权（C1：product id 在路径） ----
  getProductOAuth(productID: number) {
    return apiFetch<ProductOAuth>(
      `/api/v1/admin/mall/products/${productID}/oauth`,
    )
  },
  createProductOAuth(productID: number) {
    return apiFetch<ProductOAuth>(
      `/api/v1/admin/mall/products/${productID}/oauth`,
      { method: "POST" },
    )
  },
  updateProductOAuth(productID: number, input: ProductOAuthInput) {
    return apiFetch<ProductOAuth>(
      `/api/v1/admin/mall/products/${productID}/oauth`,
      { method: "PUT", body: JSON.stringify(input) },
    )
  },

  // ---- owner 后台：授权记录 ----
  allGrants(q: { client_id?: string; user_id?: number } = {}) {
    const sp = new URLSearchParams()
    if (q.client_id) sp.set("client_id", q.client_id)
    if (q.user_id) sp.set("user_id", String(q.user_id))
    const qs = sp.toString()
    return apiFetch<{ items: OAuthGrant[] }>(
      `/api/v1/oauth/grants${qs ? `?${qs}` : ""}`,
    )
  },
  revokeGrant(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/oauth/grants/${id}`, {
      method: "DELETE",
    })
  },

  // ---- 授权流程 ----
  authorizeInfo(q: OAuthAuthorizeQuery) {
    const sp = new URLSearchParams()
    sp.set("client_id", q.client_id)
    sp.set("redirect_uri", q.redirect_uri)
    if (q.scope) sp.set("scope", q.scope)
    if (q.state) sp.set("state", q.state)
    if (q.device_id) sp.set("device_id", q.device_id)
    return apiFetch<OAuthAuthorizeInfo>(
      `/api/v1/oauth/authorize/info?${sp.toString()}`,
    )
  },
  approve(input: OAuthApproveInput) {
    return apiFetch<{ redirect: string }>("/api/v1/oauth/authorize", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },

  // ---- 用户自助：我授权的应用 ----
  myGrants() {
    return apiFetch<{ items: OAuthGrant[] }>("/api/v1/oauth/my/grants")
  },
  updateMyGrant(id: number, scopes: string[]) {
    return apiFetch<OAuthGrant>(`/api/v1/oauth/my/grants/${id}`, {
      method: "PUT",
      body: JSON.stringify({ scopes }),
    })
  },
  revokeMyGrant(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/oauth/my/grants/${id}`, {
      method: "DELETE",
    })
  },
  myGrantTokens(id: number) {
    return apiFetch<{ items: OAuthToken[] }>(
      `/api/v1/oauth/my/grants/${id}/tokens`,
    )
  },
  previewGrant(id: number) {
    return apiFetch<OAuthGrantPreview>(`/api/v1/oauth/grants/${id}/preview`)
  },
  revokeMyToken(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/oauth/my/tokens/${id}`, {
      method: "DELETE",
    })
  },
  /** 某授权下的设备；history=true 时含已退出的登录历史。 */
  myGrantSessions(id: number, history = false) {
    return apiFetch<{ items: OAuthDevice[] }>(
      `/api/v1/oauth/my/grants/${id}/sessions${history ? "?history=1" : ""}`,
    )
  },
  revokeMySession(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/oauth/my/sessions/${id}`, {
      method: "DELETE",
    })
  },
}
