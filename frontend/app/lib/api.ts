// 默认空字符串 = 同源（生产单二进制部署：SPA 与 API 由同一个 Go 进程 serve）。
// dev 模式（vite dev server :5173 ↔ go server :8080）通过 vite.config.ts 里的
// server.proxy 把 /api /ws /swagger /healthz 转发到 :8080，所以 dev 也走相对路径。
// 跨域部署（前后端独立域名）需要在打包前注入 window.__API_BASE__。
import { readStoredMerchantId } from "./current-merchant"

export const API_BASE =
  (typeof window !== "undefined" && (window as any).__API_BASE__) || ""

const ACCESS_KEY = "ps_access_token"
const REFRESH_KEY = "ps_refresh_token"

// token 持久化在 localStorage：跨标签页、跨浏览器重启都保留登录态，
// 避免频繁要求用户重新登录。退出登录时手动 clear()。
// 同时清理历史残留在 sessionStorage 的 token，避免新旧并存导致行为异常。
export const tokenStore = {
  getAccess(): string | null {
    if (typeof window === "undefined") return null
    return (
      window.localStorage.getItem(ACCESS_KEY) ||
      window.sessionStorage.getItem(ACCESS_KEY)
    )
  },
  getRefresh(): string | null {
    if (typeof window === "undefined") return null
    return (
      window.localStorage.getItem(REFRESH_KEY) ||
      window.sessionStorage.getItem(REFRESH_KEY)
    )
  },
  set(access: string, refresh: string) {
    if (typeof window === "undefined") return
    window.localStorage.setItem(ACCESS_KEY, access)
    window.localStorage.setItem(REFRESH_KEY, refresh)
    window.sessionStorage.removeItem(ACCESS_KEY)
    window.sessionStorage.removeItem(REFRESH_KEY)
  },
  clear() {
    if (typeof window === "undefined") return
    window.localStorage.removeItem(ACCESS_KEY)
    window.localStorage.removeItem(REFRESH_KEY)
    window.sessionStorage.removeItem(ACCESS_KEY)
    window.sessionStorage.removeItem(REFRESH_KEY)
  },
}

export class ApiError extends Error {
  status: number
  /** 后端 { code, msg } 响应包里的业务码，用于区分同一 HTTP 状态下的不同错误。 */
  code?: number
  /** 失败响应里附带的 data（如限流的 retry_after）。 */
  data?: unknown
  constructor(message: string, status: number, code?: number, data?: unknown) {
    super(message)
    this.status = status
    this.code = code
    this.data = data
  }
}

export type ApiResponse<T> = {
  code: number
  message?: string
  data?: T
}

// Endpoints that must never trigger an auto-refresh attempt — refreshing them
// either makes no sense (login/register) or would loop (the refresh route itself).
const NO_REFRESH_PATHS = [
  "/api/v1/auth/login",
  "/api/v1/auth/sms/send",
  "/api/v1/auth/sms/login",
  "/api/v1/auth/register",
  "/api/v1/auth/refresh",
  "/api/v1/auth/password/reset",
  "/api/v1/auth/bili/status",
  "/api/v1/auth/bili/code",
  "/api/v1/auth/bili/poll",
]

let refreshPromise: Promise<string> | null = null
let onUnauthorized: (() => void) | null = null

export function setOnUnauthorized(fn: (() => void) | null) {
  onUnauthorized = fn
}

async function refreshAccessToken(): Promise<string> {
  const refresh = tokenStore.getRefresh()
  if (!refresh) throw new ApiError("missing refresh token", 401)
  // 15 秒还没回来就放弃这次（网络问题，不算登录失效）：刷新期间持有跨标签页的锁，不能无限等。
  const ctrl = new AbortController()
  const timer = setTimeout(() => ctrl.abort(), 15_000)
  let res: Response
  try {
    res = await fetch(`${API_BASE}/api/v1/auth/refresh`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ refresh_token: refresh }),
      signal: ctrl.signal,
    })
  } finally {
    clearTimeout(timer)
  }
  let body: ApiResponse<{
    access_token: string
    refresh_token: string
  }> | null = null
  try {
    body = (await res.json()) as ApiResponse<{
      access_token: string
      refresh_token: string
    }>
  } catch {
    /* ignore */
  }
  if (
    !res.ok ||
    (body && body.code !== 0 && body.code !== 200) ||
    !body?.data
  ) {
    throw new ApiError(body?.message || "refresh failed", res.status || 401)
  }
  tokenStore.set(body.data.access_token, body.data.refresh_token)
  return body.data.access_token
}

// refreshRejected 服务器明确拒绝了这次刷新（refresh token 失效 / 被吊销 / 账号停用）：只有这时才算登录失效、可以登出。
// 网络错误、超时、服务暂时不可用（5xx / 429）都不算——保留登录状态，这次请求失败，之后再试。
export function refreshRejected(err: unknown): boolean {
  return err instanceof ApiError && (err.status === 400 || err.status === 401 || err.status === 403)
}

const REFRESH_LOCK = "pointshop.token-refresh"

// withRefreshLock 跨标签页串行刷新（Web Locks）：refresh token 换一次就作废，两个标签页同时拿同一个去换，
// 后到的会被拒绝、进而被当成登录失效把用户登出。不支持 Web Locks 的浏览器退回原来的做法。
function withRefreshLock<T>(fn: () => Promise<T>): Promise<T> {
  const locks =
    typeof navigator !== "undefined" && "locks" in navigator
      ? (navigator as Navigator & { locks?: LockManager }).locks
      : undefined
  if (!locks?.request) return fn()
  return locks.request(REFRESH_LOCK, fn) as Promise<T>
}

function ensureRefresh(): Promise<string> {
  if (!refreshPromise) {
    const startRefresh = tokenStore.getRefresh()
    refreshPromise = withRefreshLock(async () => {
      // 排队期间别的标签页已经刷新过：直接用它存下的新令牌，不再拿旧的（已作废的）refresh token 去换。
      const current = tokenStore.getRefresh()
      const access = tokenStore.getAccess()
      if (startRefresh && current && current !== startRefresh && access) return access
      return refreshAccessToken()
    }).finally(() => {
      refreshPromise = null
    })
  }
  return refreshPromise
}

// refreshSession 给实时连接等不经过 apiFetch 的地方用：刷新 access token（与 apiFetch 共用排队与去重）。
// 失败时不清登录状态，由调用方按 refreshRejected 决定怎么办。
export function refreshSession(): Promise<string> {
  return ensureRefresh()
}

async function doFetch(
  path: string,
  init: RequestInit & { auth?: boolean },
  overrideToken?: string
): Promise<Response> {
  const headers = new Headers(init.headers)
  const isFormData =
    typeof FormData !== "undefined" && init.body instanceof FormData
  if (init.body && !isFormData && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json")
  }
  if (init.auth !== false) {
    const token = overrideToken ?? tokenStore.getAccess()
    if (token) headers.set("Authorization", `Bearer ${token}`)
  }
  if (!headers.has("X-Merchant-Id")) {
    const merchantId = readStoredMerchantId()
    if (merchantId) headers.set("X-Merchant-Id", String(merchantId))
  }
  return fetch(`${API_BASE}${path}`, { ...init, headers })
}

// apiPathOf 绝对 URL 指向本站 API 时返回去掉 API_BASE 的 path，否则返回 null（外链 / CDN 签名地址）。
// API_BASE 为空（同源部署）时按 origin 比较：不能用 startsWith("")，那样任何外链都会被当成本站。
export function apiPathOf(url: string): string | null {
  if (API_BASE) return url.startsWith(API_BASE) ? url.slice(API_BASE.length) : null
  if (typeof window === "undefined") return null
  try {
    const u = new URL(url, window.location.href)
    return u.origin === window.location.origin
      ? `${u.pathname}${u.search}${u.hash}`
      : null
  } catch {
    return null
  }
}

// fetchAuthorized 给二进制资源（图片 / 附件）用的轻量授权 fetch。
// 与 apiFetch 不同：返回原始 Response，不解析 JSON 体；401 时同样会尝试刷新一次 token 重发。
// 用 path（以 / 开头，不含 origin）；绝对 URL 只有指向本站 API 时才带 Authorization / X-Merchant-Id，
// 外链与 CDN 签名地址原样 fetch，不带任何凭据。
export async function fetchAuthorized(
  path: string,
  init: RequestInit & { auth?: boolean } = {}
): Promise<Response> {
  let p = path
  if (/^https?:\/\//i.test(path)) {
    const local = apiPathOf(path)
    if (local === null) return fetch(path, init)
    p = local
  }
  let res = await doFetch(p, init)
  if (
    res.status === 401 &&
    init.auth !== false &&
    !NO_REFRESH_PATHS.includes(p) &&
    !!tokenStore.getRefresh()
  ) {
    try {
      const fresh = await ensureRefresh()
      res = await doFetch(p, init, fresh)
    } catch (err) {
      if (refreshRejected(err)) {
        tokenStore.clear()
        onUnauthorized?.()
      }
    }
  }
  return res
}

// xhrUpload 走 XMLHttpRequest 上传，因为 fetch API 不支持 upload progress 事件。
//
// 复用 apiFetch 的鉴权语义：
//   - 自动带 Authorization
//   - 401 触发一次 refresh 重试
//   - 解析后端 { code, msg, data } 响应包，与 apiFetch 一致
//   - 失败抛 ApiError(message, status)
//
// 调用方提供：
//   - body: 任何可被 XHR 直接发送的实体（FormData / Blob 等）
//   - onProgress(loaded, total): 上传字节进度回调，total 可能为 0（流不可知长度）
//   - signal: 可选 AbortSignal，触发 abort 时会立即取消并 reject
export type XhrUploadOptions = {
  onProgress?: (loaded: number, total: number) => void
  signal?: AbortSignal
  /** 默认 POST */
  method?: "POST" | "PUT"
  /** 跳过 Authorization；与 apiFetch 的 auth: false 等价 */
  auth?: boolean
  /** 额外的请求头 */
  headers?: Record<string, string>
}

export type XhrUploadBody = Exclude<XMLHttpRequestBodyInit, never>

export function xhrUpload<T = any>(
  path: string,
  body: XhrUploadBody,
  opts: XhrUploadOptions = {}
): Promise<T> {
  return doXhrUpload<T>(path, body, opts, false)
}

function doXhrUpload<T>(
  path: string,
  body: XhrUploadBody,
  opts: XhrUploadOptions,
  didRefresh: boolean
): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    const method = opts.method ?? "POST"
    xhr.open(method, `${API_BASE}${path}`, true)
    if (opts.auth !== false) {
      const token = tokenStore.getAccess()
      if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`)
    }
    const merchantId = readStoredMerchantId()
    if (merchantId) xhr.setRequestHeader("X-Merchant-Id", String(merchantId))
    for (const [k, v] of Object.entries(opts.headers ?? {})) {
      xhr.setRequestHeader(k, v)
    }
    if (opts.onProgress) {
      xhr.upload.onprogress = (e) => {
        opts.onProgress!(e.loaded, e.lengthComputable ? e.total : 0)
      }
    }
    let aborted = false
    if (opts.signal) {
      if (opts.signal.aborted) {
        aborted = true
        try {
          xhr.abort()
        } catch {}
        reject(new ApiError("已取消", 0))
        return
      }
      const onAbort = () => {
        aborted = true
        try {
          xhr.abort()
        } catch {}
      }
      opts.signal.addEventListener("abort", onAbort, { once: true })
    }
    xhr.onerror = () => {
      if (!aborted) reject(new ApiError("网络错误", 0))
    }
    xhr.onabort = () => reject(new ApiError("已取消", 0))
    xhr.onload = async () => {
      const status = xhr.status
      let parsed: ApiResponse<T> | null = null
      try {
        parsed = JSON.parse(xhr.responseText) as ApiResponse<T>
      } catch {
        /* ignore */
      }
      const isAuthFailure =
        status === 401 ||
        (parsed && (parsed.code === 401 || (parsed as any).code === 40101))
      const canRetry =
        isAuthFailure &&
        opts.auth !== false &&
        !didRefresh &&
        !NO_REFRESH_PATHS.includes(path) &&
        !!tokenStore.getRefresh()
      if (canRetry) {
        try {
          await ensureRefresh()
          const result = await doXhrUpload<T>(path, body, opts, true)
          resolve(result)
          return
        } catch (err) {
          // 只有服务器明确拒绝刷新才登出；网络问题保留登录状态，这次上传失败
          if (refreshRejected(err)) {
            tokenStore.clear()
            onUnauthorized?.()
          }
          reject(
            err instanceof ApiError ? err : new ApiError("网络不稳定，请稍后再试", 0)
          )
          return
        }
      } else if (isAuthFailure && opts.auth !== false) {
        tokenStore.clear()
        onUnauthorized?.()
      }
      if (
        status >= 200 &&
        status < 300 &&
        parsed &&
        (parsed.code === 0 || parsed.code === 200)
      ) {
        resolve((parsed.data ?? (parsed as any)) as T)
        return
      }
      const message =
        parsed?.message || (parsed as any)?.msg || xhr.statusText || "上传失败"
      reject(new ApiError(message, status))
    }
    xhr.send(body)
  })
}

export async function apiFetch<T = any>(
  path: string,
  init: RequestInit & { auth?: boolean } = {}
): Promise<T> {
  let res = await doFetch(path, init)
  let body: ApiResponse<T> | null = null
  try {
    body = (await res.clone().json()) as ApiResponse<T>
  } catch {
    // ignore
  }

  const isAuthFailure =
    res.status === 401 || (body && (body.code === 401 || body.code === 40101))

  const canRetry =
    isAuthFailure &&
    init.auth !== false &&
    !NO_REFRESH_PATHS.includes(path) &&
    !!tokenStore.getRefresh()

  if (canRetry) {
    try {
      const fresh = await ensureRefresh()
      res = await doFetch(path, init, fresh)
      body = null
      try {
        body = (await res.clone().json()) as ApiResponse<T>
      } catch {
        /* ignore */
      }
    } catch (err) {
      // 只有服务器明确拒绝刷新才登出；网络问题 / 服务暂时不可用时保留登录状态，这次请求失败
      if (refreshRejected(err)) {
        tokenStore.clear()
        onUnauthorized?.()
      }
      throw err instanceof ApiError ? err : new ApiError("网络不稳定，请稍后再试", 0)
    }
  } else if (isAuthFailure && init.auth !== false) {
    tokenStore.clear()
    onUnauthorized?.()
  }

  if (!res.ok || (body && body.code !== 0 && body.code !== 200)) {
    const message =
      body?.message || (body as any)?.msg || res.statusText || "request failed"
    throw new ApiError(message, res.status, body?.code, body?.data)
  }
  return normalizeNullArrays(body?.data ?? body) as T
}

// Go 后端会把 nil slice 序列化成 JSON 的 null（而不是 []），
// 例如分页空结果是 { items: null, total: 0 }，前端 .items.map 直接炸。
// 这里递归遍历响应体，把所有"在数组语义键上"或"明显是数组字段名"的 null 兜底成 []。
const ARRAY_FIELD_NAMES = new Set([
  "items",
  "list",
  "rows",
  "data",
  "results",
  "records",
  "children",
  "roles",
  "permissions",
  "groups",
  "members",
  "users",
  "skus",
  "options",
  "axes",
  "categories",
  "media",
  "attributes",
  "attachments",
  "slots",
  "delivery_steps",
  "addons",
  "reviews",
  "qa",
  "labels",
  "addresses",
  "templates",
  "popups",
  "notifications",
  "announcements",
  "orders",
  "products",
  "files",
  "scenes",
  "entries",
  "events",
  "change_requests",
  "forms",
  "fields",
  "ids",
  "tags",
  "merchant_memberships",
])

function normalizeNullArrays(input: unknown, depth = 0): unknown {
  if (depth > 8 || input == null) return input
  if (Array.isArray(input)) {
    for (let i = 0; i < input.length; i++) {
      input[i] = normalizeNullArrays(input[i], depth + 1)
    }
    return input
  }
  if (typeof input !== "object") return input
  const obj = input as Record<string, unknown>
  for (const k of Object.keys(obj)) {
    const v = obj[k]
    if (v === null && ARRAY_FIELD_NAMES.has(k)) {
      obj[k] = []
    } else if (v && typeof v === "object") {
      obj[k] = normalizeNullArrays(v, depth + 1)
    }
  }
  return obj
}

export type Permission = { id: number; code: string; name?: string }
export type Role = {
  id: number
  code: string
  name: string
  sensitive?: boolean
  permissions?: Permission[]
}
export type AuthUserGuard = {
  level: 1 | 2 | 3
  level_name: string
  frame_url: string
  expired_time: string
}
export type MerchantMembership = {
  merchant_id: number
  code: string
  name: string
  role: "owner" | "admin" | "staff" | string
  is_enabled: boolean
}

export type AuthUser = {
  id: number
  username: string
  email: string
  nickname?: string
  avatar?: string
  bili_uid?: string
  status: number
  phone?: string | null
  /** 是否主动设置过密码；B 站登录用户在首次设置前为 false。 */
  password_set?: boolean
  /** 走完「完善资料」引导的时间；未走过为空。 */
  profile_completed_at?: string | null
  /** 由后端算好的「是否还必须走完善资料引导」，前端不要自己再推一遍。 */
  needs_profile_setup?: boolean
  roles?: Role[]
  merchant_memberships?: MerchantMembership[]
  /** 当前 B 站大航海身份；未在舰或已过期为 null/undefined。 */
  guard?: AuthUserGuard | null
}
export type TokenPair = {
  access_token: string
  refresh_token: string
  access_expires_at?: string
  refresh_expires_at?: string
}

export const authApi = {
  emailConfig() {
    return apiFetch<{
      email_register_enabled: boolean
      resend_seconds: number
    }>("/api/v1/auth/email/config", { auth: false })
  },
  sendEmailCode(email: string) {
    return apiFetch<{ ok: boolean }>("/api/v1/auth/email/send", {
      method: "POST",
      auth: false,
      body: JSON.stringify({ email }),
    })
  },
  registerEmail(input: {
    email: string
    code: string
    username: string
    password: string
    agree_terms: boolean
  }) {
    return apiFetch<{ ok: boolean }>("/api/v1/auth/email/register", {
      method: "POST",
      auth: false,
      body: JSON.stringify(input),
    })
  },
  /** agreeTerms：登录页勾选了《用户协议》《隐私政策》，后端记下同意的版本。 */
  login(username: string, password: string, agreeTerms = false) {
    return apiFetch<{ user: AuthUser; token: TokenPair }>(
      "/api/v1/auth/login",
      {
        method: "POST",
        body: JSON.stringify({ username, password, agree_terms: agreeTerms }),
        auth: false,
      }
    )
  },
  async sendSms(phone: string, scene: "login" | "reset") {
    // 后台开启人机验证时先弹出验证；未开启返回 undefined，请求体里不带该字段。
    const { obtainCaptchaParam } = await import("~/lib/aliyun-captcha")
    const captcha_verify_param = await obtainCaptchaParam()
    return apiFetch<{ ok: boolean }>("/api/v1/auth/sms/send", {
      method: "POST",
      body: JSON.stringify({ phone, scene, captcha_verify_param }),
      auth: false,
    })
  },
  loginBySms(phone: string, code: string, agreeTerms = false) {
    return apiFetch<{ user: AuthUser; token: TokenPair }>(
      "/api/v1/auth/sms/login",
      {
        method: "POST",
        body: JSON.stringify({ phone, code, agree_terms: agreeTerms }),
        auth: false,
      }
    )
  },
  register(input: {
    username: string
    email: string
    password: string
    nickname?: string
  }) {
    return apiFetch<{ user: AuthUser; granted_super_admin: boolean }>(
      "/api/v1/auth/register",
      {
        method: "POST",
        body: JSON.stringify(input),
        auth: false,
      }
    )
  },
  // 公开：users 表是否非空。签到页用来判断是否要展示"你将成为超管"提示。
  bootstrapStatus() {
    return apiFetch<{ users_exist: boolean }>("/api/v1/auth/bootstrap", {
      method: "GET",
      auth: false,
    })
  },
  resetPassword(input: { phone: string; code: string; new_password: string }) {
    return apiFetch<{ ok: boolean }>("/api/v1/auth/password/reset", {
      method: "POST",
      body: JSON.stringify(input),
      auth: false,
    })
  },
  me() {
    return apiFetch<AuthUser>("/api/v1/auth/me", { method: "GET" })
  },
  logout() {
    const refresh = tokenStore.getRefresh()
    return apiFetch<{ ok: boolean }>("/api/v1/auth/logout", {
      method: "POST",
      body: JSON.stringify({ refresh_token: refresh || "" }),
    })
  },
}

export function userIsAdmin(user: AuthUser | null | undefined): boolean {
  if (!user || !user.roles) return false
  return user.roles.some((r) => r.code === "super-admin" || r.code === "admin")
}

export function userIsSuperAdmin(user: AuthUser | null | undefined): boolean {
  return !!user?.roles?.some((r) => r.code === "super-admin")
}

export function userCanEnterOwner(user: AuthUser | null | undefined): boolean {
  if (userIsAdmin(user)) return true
  return (user?.merchant_memberships?.length ?? 0) > 0
}
