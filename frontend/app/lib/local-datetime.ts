// 后台「开始时间」这类 <input type="datetime-local"> 与带时区 ISO 8601 之间的转换。
// datetime-local 没有时区，按本机时间理解；发给后端时带上本机的时区偏移，后端按这个时刻判断。

const pad2 = (n: number) => String(Math.abs(Math.trunc(n))).padStart(2, "0")

/** ISO → datetime-local 的值（本机时间，到分钟）；空或无效返回 ""。 */
export function toLocalInput(iso: string | null | undefined) {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

/** 本机时区的偏移，如「+08:00」。 */
export function tzOffset(d: Date = new Date()) {
  const off = -d.getTimezoneOffset()
  return `${off >= 0 ? "+" : "-"}${pad2(off / 60)}:${pad2(off % 60)}`
}

/** 带时区的 ISO 8601，如 2026-10-10T20:00:00+08:00。 */
export function toIsoWithOffset(d: Date) {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}${tzOffset(d)}`
}
