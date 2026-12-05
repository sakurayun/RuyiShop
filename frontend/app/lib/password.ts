// 用户主动设置/修改密码时通用的强度评估。
// PC（mall/my-account）和移动端（shop/account-password）共用同一份评分逻辑，
// 保证两端的进度条颜色 / 文案一致。
export type PasswordStrength = {
  score: 0 | 1 | 2 | 3
  label: string
  /** 进度条彩色 segment 用的 Tailwind 类名 */
  className: string
}

const STRENGTH_TABLE = [
  { label: "弱", className: "bg-rose-500" },
  { label: "一般", className: "bg-amber-500" },
  { label: "良好", className: "bg-lime-500" },
  { label: "强", className: "bg-emerald-500" },
] as const

export function passwordStrength(p: string): PasswordStrength {
  if (!p) return { score: 0, label: "", className: "" }
  let score = 0
  if (p.length >= 8) score++
  if (/[A-Z]/.test(p) && /[a-z]/.test(p)) score++
  if (/\d/.test(p) && /[^A-Za-z0-9]/.test(p)) score++
  const s = Math.min(score, 3) as 0 | 1 | 2 | 3
  return { score: s, ...STRENGTH_TABLE[s] }
}
