/** Owner 当前店铺，供管理端请求自动带上 X-Merchant-Id。 */
export const CURRENT_MERCHANT_STORAGE_KEY = "ps_current_merchant_id"

export function readStoredMerchantId(): number | null {
  if (typeof window === "undefined") return null
  const n = Number(window.localStorage.getItem(CURRENT_MERCHANT_STORAGE_KEY) || "")
  return Number.isInteger(n) && n > 0 ? n : null
}

export function writeStoredMerchantId(id: number | null) {
  if (typeof window === "undefined") return
  if (id && id > 0) {
    window.localStorage.setItem(CURRENT_MERCHANT_STORAGE_KEY, String(id))
  } else {
    window.localStorage.removeItem(CURRENT_MERCHANT_STORAGE_KEY)
  }
}
