const MAINLAND_PHONE_RE = /^1[3-9]\d{9}$/

/** 去掉 +86 / 86 前缀后校验大陆 11 位手机号。非法返回 null。 */
export function normalizeMainlandPhone(raw: string): string | null {
  let s = raw.trim().replace(/[\s-]/g, "")
  if (s.startsWith("+86")) s = s.slice(3)
  else if (s.startsWith("86") && s.length === 13) s = s.slice(2)
  if (!MAINLAND_PHONE_RE.test(s)) return null
  return s
}

/**
 * looksLikePhone 字符串是否长得像大陆手机号。
 * 用户名和昵称都不允许是这个形状——它们会对外展示，填成手机号等于自己把号码公开。
 * 与后端 model.LooksLikePhone 保持一致，改一处要改两处。
 */
export function looksLikePhone(v: string): boolean {
  return MAINLAND_PHONE_RE.test(v.trim())
}

export function maskPhone(phone: string): string {
  const n = normalizeMainlandPhone(phone) ?? phone.trim()
  if (n.length < 7) return n
  return `${n.slice(0, 3)}****${n.slice(-4)}`
}
