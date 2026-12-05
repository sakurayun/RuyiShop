// 礼物派单：datetime-local 输入与 RFC3339 之间的转换。

// fromLocalInput 把 <input type="datetime-local"> 的值（本地时区，无秒/无时区）
// 转成后端可解析的 ISO8601 字符串。
export function fromLocalInput(local: string): string | null {
  if (!local) return null
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return null
  return d.toISOString()
}

// toLocalInput 把后端 ISO 字符串转成 datetime-local 控件可显示的值
// （YYYY-MM-DDTHH:mm，本地时区）。
export function toLocalInput(iso?: string | null): string {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  const pad = (n: number) => String(n).padStart(2, "0")
  return (
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}` +
    `T${pad(d.getHours())}:${pad(d.getMinutes())}`
  )
}
