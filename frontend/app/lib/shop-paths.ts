import * as React from "react"

/**
 * 买家前台的路径。前台只有一套地址（不再区分桌面 /mall 与手机 /shop），页面按屏幕宽度渲染桌面版或手机版：
 *   /                     商城首页            /:shopCode            店铺
 *   /p/:code              商品（无店铺兜底）    /:shopCode/p/:code    店铺里的商品
 *   /cart /wallet /account /account/password /orders /orders/:code /workshop-redemptions
 *   /authorized-apps /address /address/labels /address/new /address/:id
 * 旧地址 /mall/… 与 /shop/…（已发出的通知、收藏）由 legacyStorePath 换成新地址。
 */

/** 店铺首页；没有店铺时是商城首页。 */
export function storefrontPath(shopCode?: string | null): string {
  const s = shopCode?.trim()
  return s ? `/${encodeURIComponent(s)}` : "/"
}

/** 商品页。规范地址带店铺 code；没有店铺时走全局唯一的兜底地址。 */
export function productPath(productCode: string, shopCode?: string | null): string {
  const p = encodeURIComponent(productCode)
  const s = shopCode?.trim()
  return s ? `/${encodeURIComponent(s)}/p/${p}` : `/p/${p}`
}

/** 订单详情。 */
export function orderPath(code: string): string {
  return `/orders/${encodeURIComponent(code)}`
}

/**
 * 顶层的系统路径：店铺 code 不能用这些（否则 /:shopCode 会被系统页面盖住）。
 * 与后端 service.ReservedShopCodes 保持一致（比较时不区分大小写）。
 */
export const RESERVED_TOP_LEVEL = new Set([
  "about", "account", "address", "admin", "api", "app", "assets", "authorized-apps", "cart", "checkout", "favicon.ico",
  "files", "forgot-password", "healthz", "help", "home", "legal", "live", "login", "logout", "mall", "me", "oauth",
  "orders", "payments", "otel", "owner", "p", "robots.txt", "s", "settings",
  "setup-profile", "share", "shop", "shops", "signup", "static", "wallet", "workshop-redemptions", "ws",
])

/**
 * 旧的 /mall/… 与 /shop/… 地址对应的新地址（不含查询串）：
 * /mall → /，/mall/s/:shop → /:shop，/mall/s/:shop/p/:code → /:shop/p/:code，其余去掉前缀。
 * 不是旧地址时返回 null。
 */
export function legacyStorePath(pathname: string): string | null {
  const m = /^\/(mall|shop)(\/.*)?$/.exec(pathname)
  if (!m) return null
  let rest = (m[2] ?? "").replace(/^\/+/, "").replace(/\/+$/, "")
  if (rest === "s") rest = ""
  else if (rest.startsWith("s/")) rest = rest.slice(2)
  return "/" + rest
}

/** 前台换成手机版的宽度（与 hooks/use-mobile 的 768 断点一致）。 */
export const NARROW_QUERY = "(max-width: 767px)"

function subscribeNarrow(onChange: () => void) {
  const mql = window.matchMedia(NARROW_QUERY)
  mql.addEventListener("change", onChange)
  return () => mql.removeEventListener("change", onChange)
}

function narrowNow() {
  return window.matchMedia(NARROW_QUERY).matches
}

/**
 * 当前是不是手机版前台（窄屏）。首次渲染就给出正确结果（不会先渲染桌面版再切换），窗口宽度变化时跟着切换。
 */
export function useNarrowStore(): boolean {
  return React.useSyncExternalStore(subscribeNarrow, narrowNow, () => false)
}

/** 店铺首页 /:shopCode 的店铺 code（单段、且不是系统路径）；不是店铺页时返回 null。 */
export function storefrontCodeOf(pathname: string): string | null {
  const m = /^\/([^/]+)\/?$/.exec(pathname)
  if (!m) return null
  const seg = decodeURIComponent(m[1])
  return RESERVED_TOP_LEVEL.has(seg.toLowerCase()) ? null : seg
}

/** 是不是商品页（/p/:code 或 /:shopCode/p/:code）。 */
export function isProductPath(pathname: string): boolean {
  if (/^\/p\/[^/]+\/?$/.test(pathname)) return true
  const m = /^\/([^/]+)\/p\/[^/]+\/?$/.exec(pathname)
  return !!m && !RESERVED_TOP_LEVEL.has(decodeURIComponent(m[1]).toLowerCase())
}
