export type AppPlatformCell = {
  target: "windows" | "darwin" | "linux"
  arch: "x86_64" | "aarch64" | "i686" | "armv7"
  os: string
  archLabel: string
}

export const APP_PLATFORM_CELLS: AppPlatformCell[] = [
  { target: "windows", arch: "x86_64", os: "Windows", archLabel: "x64" },
  { target: "windows", arch: "aarch64", os: "Windows", archLabel: "ARM64" },
  { target: "darwin", arch: "x86_64", os: "macOS", archLabel: "Intel" },
  {
    target: "darwin",
    arch: "aarch64",
    os: "macOS",
    archLabel: "Apple Silicon",
  },
  { target: "linux", arch: "x86_64", os: "Linux", archLabel: "x64" },
  { target: "linux", arch: "aarch64", os: "Linux", archLabel: "ARM64" },
]

/** 制品变体 → 人看得懂的名字。空串是不含显卡 SDK 的增量包。 */
export const APP_VARIANT_LABELS: Record<string, string> = {
  "": "增量包（不含显卡 SDK）",
  rtx30: "RTX 30 系完整包",
  rtx40: "RTX 40 系完整包",
  rtx50: "RTX 50 系完整包",
}

export function appVariantLabel(variant?: string): string {
  const key = (variant ?? "").trim()
  return APP_VARIANT_LABELS[key] ?? key
}

export const APP_ARCH_EXTRA: AppPlatformCell[] = [
  { target: "windows", arch: "i686", os: "Windows", archLabel: "x86" },
  { target: "linux", arch: "i686", os: "Linux", archLabel: "x86" },
  { target: "linux", arch: "armv7", os: "Linux", archLabel: "ARMv7" },
]

export function appPlatformKey(target: string, arch: string) {
  return `${target}-${arch}`
}

export function appPlatformLabel(target: string, arch: string): string {
  const hit = [...APP_PLATFORM_CELLS, ...APP_ARCH_EXTRA].find(
    (c) => c.target === target && c.arch === arch
  )
  if (hit) return `${hit.os} ${hit.archLabel}`
  return `${target} ${arch}`
}

export function parseAppPlatformKey(key: string): {
  target: string
  arch: string
} {
  const i = key.indexOf("-")
  if (i <= 0) return { target: key, arch: "" }
  return { target: key.slice(0, i), arch: key.slice(i + 1) }
}

/**
 * detectAppTarget 从 UA 猜当前系统，只猜 target 不猜 arch。
 * 架构靠 UA 猜不准（Apple Silicon 的 UA 仍自称 Intel），猜错会让人下错包，
 * 所以架构一律交给用户自己选。
 */
export function detectAppTarget(): AppPlatformCell["target"] | null {
  if (typeof navigator === "undefined") return null
  const hay = `${navigator.userAgent} ${navigator.platform ?? ""}`.toLowerCase()
  if (hay.includes("windows") || hay.includes("win32") || hay.includes("win64"))
    return "windows"
  if (hay.includes("mac")) return "darwin"
  if (hay.includes("linux") || hay.includes("x11")) return "linux"
  return null
}

/**
 * pickDefaultAppPlatform 选下载页默认展开的平台。
 * 只有「当前系统下恰好只有一个架构可选」时才自动选中，否则退回第一个，
 * 避免替用户在 Intel / Apple Silicon 之间瞎选。
 */
export function pickDefaultAppPlatform(keys: string[]): string | null {
  if (keys.length === 0) return null
  const target = detectAppTarget()
  if (target) {
    const mine = keys.filter((k) => parseAppPlatformKey(k).target === target)
    if (mine.length === 1) return mine[0]
  }
  return keys[0]
}
