// 货币展示工具：把后端 currency code（POINTS/CNY/...）映射成中文单位。
// 所有需要展示金额的页面统一从这里取，避免散落硬编码。

const CURRENCY_LABEL: Record<string, string> = {
  POINTS: "积分",
  BILI_WORKSHOP: "积分",
  CNY: "元",
  USD: "美元",
  EUR: "欧元",
  JPY: "日元",
  HKD: "港币",
  GBP: "英镑",
  AUD: "澳币",
  CAD: "加币",
  SGD: "新元",
}

export function currencyLabel(code: string | undefined | null): string {
  if (!code) return ""
  return CURRENCY_LABEL[code.toUpperCase()] ?? code
}

const CURRENCY_NAME: Record<string, string> = {
  POINTS: "积分",
  CNY: "人民币",
  USD: "美元",
  EUR: "欧元",
  JPY: "日元",
  HKD: "港币",
  GBP: "英镑",
  AUD: "澳币",
  CAD: "加币",
  SGD: "新加坡元",
}

export type CurrencyNameSource = { code: string; name?: string }

/** 结算方式等选择器展示货币名称（人民币），不要用单位（元）。 */
export function currencyName(
  code: string | undefined | null,
  currencies?: CurrencyNameSource[] | null,
): string {
  if (!code) return ""
  const upper = code.toUpperCase()
  const hit = currencies?.find((c) => c.code.toUpperCase() === upper)
  if (hit?.name) return hit.name
  return CURRENCY_NAME[upper] ?? code
}

// formatAmount：按中文千分位展示金额。
//
// 小数显示规则（避免给整数硬塞 .00）：
//   - 没有小数点 → 整数（"100" → "100"）
//   - 小数部分**全是零** → 整数（"100.00" / "100.0" → "100"），因为 Postgres
//     numeric(18,2) 即便存的是 100 也会返回 "100.00"，硬展示成 100.00 就成了视觉噪音
//   - 小数部分**有非零位** → 保留全部原始位数（"100.50" → "100.50"，"100.5" → "100.5"）
//
// 这样无论后端数值是整数（旧 int 列）还是带小数（B 站发放周期"保留 2 位"模式
// 写入的 4.50），展示都自然——该有小数时有，没小数时不补。
export function formatAmount(
  amount: string | number | null | undefined,
): string {
  if (amount == null) return ""
  const raw = String(amount).trim()
  if (!raw) return ""
  const sign = raw.startsWith("+") || raw.startsWith("-") ? raw[0] : ""
  const body = sign ? raw.slice(1) : raw
  const n = Number(body)
  if (!Number.isFinite(n)) return raw
  const dotIdx = body.indexOf(".")
  let decimals = dotIdx < 0 ? 0 : body.length - dotIdx - 1
  if (dotIdx > 0) {
    const frac = body.slice(dotIdx + 1)
    if (/^0+$/.test(frac)) decimals = 0
  }
  return (
    sign +
    n.toLocaleString("zh-CN", {
      minimumFractionDigits: decimals,
      maximumFractionDigits: decimals,
    })
  )
}

// NBSP 防止数值与单位被换行拆开
const NBSP = " "

export function formatMoney(
  amount: string | number | null | undefined,
  code: string | undefined | null,
): string {
  const num = formatAmount(amount)
  const unit = currencyLabel(code)
  if (!num) return unit
  if (!unit) return num
  return `${num}${NBSP}${unit}`
}
