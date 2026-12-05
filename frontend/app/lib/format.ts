// 通用格式化工具：与货币/数字无关、可在多处复用的小函数。

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB"] as const

/** 1024 进制；保留 1 位小数（< 10 时显 1 位、>= 100 时去尾）。*/
export function formatBytes(bytes: number | null | undefined): string {
  const n = Number(bytes)
  if (!Number.isFinite(n) || n <= 0) return "—"
  let v = n
  let i = 0
  while (v >= 1024 && i < BYTE_UNITS.length - 1) {
    v /= 1024
    i++
  }
  const digits = v >= 100 ? 0 : v >= 10 ? 1 : 1
  return `${v.toFixed(digits)} ${BYTE_UNITS[i]}`
}

/** 取扩展名（不含 .）；优先文件名末段，回退 content-type。 */
export function fileExt(
  name: string,
  contentType?: string | null,
): string | null {
  const dot = name.lastIndexOf(".")
  if (dot > 0 && dot < name.length - 1) {
    return name.slice(dot + 1).toUpperCase()
  }
  if (contentType) {
    const slash = contentType.indexOf("/")
    if (slash > 0) return contentType.slice(slash + 1).toUpperCase()
  }
  return null
}
