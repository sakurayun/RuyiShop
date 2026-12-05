// guest-fingerprint.ts
// 访客指纹：为未登录访客在 localStorage 中持久化一个随机 ID，
// 用于盲水印溯源。登录用户改用 uid + username，不依赖此模块。
// SSR 安全：所有 localStorage 访问均做 typeof window 守卫。

const GUEST_ID_KEY = "ps_guest_id"

/**
 * 生成 16 字节随机十六进制字符串作为访客指纹。
 * 优先用 crypto.getRandomValues（更高质量），兜底 Math.random。
 */
function generateGuestId(): string {
  if (typeof crypto !== "undefined" && crypto.getRandomValues) {
    const buf = new Uint8Array(16)
    crypto.getRandomValues(buf)
    return Array.from(buf)
      .map((b) => b.toString(16).padStart(2, "0"))
      .join("")
  }
  // 兜底：Math.random 拼接（安全性较低，仅作保底）
  return Array.from({ length: 16 }, () =>
    Math.floor(Math.random() * 256)
      .toString(16)
      .padStart(2, "0"),
  ).join("")
}

/**
 * 读取（或按需生成并持久化）访客指纹。
 * 在 SSR 环境中（没有 window）返回空字符串，由调用方决定是否跳过。
 */
export function getGuestId(): string {
  if (typeof window === "undefined") return ""

  const existing = window.localStorage.getItem(GUEST_ID_KEY)
  if (existing) return existing

  const id = generateGuestId()
  try {
    window.localStorage.setItem(GUEST_ID_KEY, id)
  } catch {
    // localStorage 不可用（无痕模式 storage 已满等）时降级返回内存值
  }
  return id
}
