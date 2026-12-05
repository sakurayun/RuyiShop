export type PayChannel = "wallet" | "offline"

export function payChannelLabel(ch?: string | null): string {
  if (ch === "online") return "人民币线上支付"
  return ch === "offline" ? "线下交易" : "账户余额（即时扣款）"
}

export function isOfflinePay(ch?: string | null): boolean {
  return ch === "offline"
}

export function skuOfflineCurrencyCode(sku?: {
  offline_enabled?: boolean
  offline_currency_code?: string | null
} | null): string {
  return sku?.offline_enabled && sku.offline_currency_code
    ? sku.offline_currency_code
    : ""
}

type Priced = {
  is_enabled?: boolean
  currency_code?: string
  price: string
  compare_at_price?: string
}

/** 按当前付款通道挑一条启用价：线下用绑定币种，钱包用指定币种或最低价。 */
export function pickSkuDisplayPrice(
  prices: Priced[] | undefined,
  opts: { payChannel: PayChannel; preferredCode?: string },
): { price: string; compareAt: string | null; currency: string } | null {
  const enabled = (prices ?? []).filter((p) => p.is_enabled && p.currency_code)
  if (enabled.length === 0) return null
  let picked = enabled[0]!
  if (opts.preferredCode) {
    const hit = enabled.find((p) => p.currency_code === opts.preferredCode)
    if (hit) picked = hit
  } else {
    picked = enabled.reduce((a, b) =>
      parseFloat(a.price) <= parseFloat(b.price) ? a : b,
    )
  }
  return {
    price: picked.price,
    compareAt:
      picked.compare_at_price && picked.compare_at_price !== ""
        ? picked.compare_at_price
        : null,
    currency: picked.currency_code ?? "",
  }
}
