import { Navigate, useLocation } from "react-router"

import { legacyStorePath } from "~/lib/shop-paths"

/**
 * 旧地址 /mall/… 与 /shop/…（已发出的通知、收藏的链接）：换成新地址，保留查询串与锚点。
 * 例如 /mall/s/FAN/p/abc → /FAN/p/abc，/shop/orders/O123 → /orders/O123。
 */
export default function LegacyStoreRedirect() {
  const { pathname, search, hash } = useLocation()
  return <Navigate to={(legacyStorePath(pathname) ?? "/") + search + hash} replace />
}
