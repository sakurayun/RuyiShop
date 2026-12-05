import * as XLSX from "xlsx"

// 派单名单 Excel 解析：读取首个 sheet，按表头关键词自动映射到标准字段，
// 返回行数据 + 映射表供管理员在 UI 中确认 / 纠正。

// 标准字段（与后端 RecipientInput 对齐；qty 仅用于前端展示与默认数量提示）
export type RecipientField =
  | "bili_uid"
  | "nickname"
  | "recipient_name"
  | "phone"
  | "address"
  | "qty"

export const RECIPIENT_FIELDS: { key: RecipientField; label: string; required: boolean }[] = [
  { key: "bili_uid", label: "UID", required: true },
  { key: "nickname", label: "用户昵称", required: false },
  { key: "recipient_name", label: "收件人", required: false },
  { key: "phone", label: "联系电话", required: false },
  { key: "address", label: "收货地址", required: false },
  { key: "qty", label: "数量", required: false },
]

// 关键词表：表头包含任一关键词即视为匹配（小写、去空格后比较）
const FIELD_KEYWORDS: Record<RecipientField, string[]> = {
  bili_uid: ["uid", "b站", "bili", "用户id", "账号", "uid号"],
  nickname: ["昵称", "用户昵称", "网名", "name", "用户名"],
  recipient_name: ["收件人", "收货人", "联系人", "姓名"],
  phone: ["电话", "手机", "联系方式", "phone", "tel", "手机号"],
  address: ["地址", "收货地址", "address", "详细地址"],
  qty: ["数量", "件数", "qty", "数目", "个数"],
}

export type ParsedRecipientRow = {
  bili_uid: string
  nickname: string
  recipient_name: string
  phone: string
  address: string
  qty: number
}

// 列名 → 标准字段的映射；null 表示该标准字段未匹配到任何列
export type ColumnMapping = Record<RecipientField, string | null>

export type ParseResult = {
  /** 表头列名（原始顺序） */
  columns: string[]
  /** 自动推断的映射（管理员可在 UI 中调整） */
  mapping: ColumnMapping
  /** 原始行数据：每行是 列名 → 单元格字符串 */
  rawRows: Record<string, string>[]
}

function normalize(s: string): string {
  return String(s ?? "").trim().toLowerCase().replace(/\s+/g, "")
}

// guessMapping 按关键词为每个标准字段挑选最匹配的列名。
function guessMapping(columns: string[]): ColumnMapping {
  const mapping: ColumnMapping = {
    bili_uid: null,
    nickname: null,
    recipient_name: null,
    phone: null,
    address: null,
    qty: null,
  }
  const used = new Set<string>()
  for (const { key } of RECIPIENT_FIELDS) {
    const keywords = FIELD_KEYWORDS[key]
    for (const col of columns) {
      if (used.has(col)) continue
      const norm = normalize(col)
      if (keywords.some((kw) => norm.includes(kw))) {
        mapping[key] = col
        used.add(col)
        break
      }
    }
  }
  return mapping
}

// parseRecipientExcel 解析 Excel / CSV 文件，返回列、自动映射与原始行。
export async function parseRecipientExcel(file: File): Promise<ParseResult> {
  const buf = await file.arrayBuffer()
  const wb = XLSX.read(buf, { type: "array" })
  const sheetName = wb.SheetNames[0]
  if (!sheetName) {
    throw new Error("文件中没有任何工作表")
  }
  const sheet = wb.Sheets[sheetName]
  // header:1 → 返回二维数组，第一行作表头
  const matrix = XLSX.utils.sheet_to_json<string[]>(sheet, {
    header: 1,
    blankrows: false,
    defval: "",
    raw: false,
  })
  if (matrix.length === 0) {
    throw new Error("文件为空")
  }
  const headerRow = matrix[0].map((c) => String(c ?? "").trim())
  // 去重 / 补全空列名
  const columns = headerRow.map((c, i) => c || `列${i + 1}`)
  const rawRows: Record<string, string>[] = []
  for (let r = 1; r < matrix.length; r++) {
    const row = matrix[r]
    const obj: Record<string, string> = {}
    let hasAny = false
    columns.forEach((col, i) => {
      const v = String(row?.[i] ?? "").trim()
      obj[col] = v
      if (v) hasAny = true
    })
    if (hasAny) rawRows.push(obj)
  }
  return { columns, mapping: guessMapping(columns), rawRows }
}

// applyMapping 按管理员确认后的映射把原始行转成标准结构。
export function applyMapping(
  rawRows: Record<string, string>[],
  mapping: ColumnMapping,
): ParsedRecipientRow[] {
  const pick = (row: Record<string, string>, field: RecipientField): string => {
    const col = mapping[field]
    if (!col) return ""
    return (row[col] ?? "").trim()
  }
  return rawRows.map((row) => {
    const qtyRaw = pick(row, "qty")
    const qty = Math.max(1, parseInt(qtyRaw, 10) || 1)
    return {
      bili_uid: pick(row, "bili_uid"),
      nickname: pick(row, "nickname"),
      recipient_name: pick(row, "recipient_name"),
      phone: pick(row, "phone"),
      address: pick(row, "address"),
      qty,
    }
  })
}
