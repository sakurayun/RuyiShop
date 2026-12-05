import { apiFetch } from "~/lib/api"

export type UpdateChannel = "stable" | "beta" | "nightly"

// 与后端 service.UpdateSettings 对齐
export type UpdateSettings = {
  auto_check_enabled: boolean
  check_interval_hours: number
  channel: UpdateChannel
  allow_prerelease: boolean // 已被 channel 取代，保留用于向后兼容

  // 自动应用更新（master 开关）；下面两个子条件 OR 关系
  auto_apply_enabled: boolean

  // 凌晨低流量时段（本机时区，[start, end)，end<=start 视为跨午夜）
  auto_apply_night_enabled: boolean
  auto_apply_night_start_hour: number // 0..23
  auto_apply_night_end_hour: number   // 0..23

  // 持续无访客达到 N 分钟
  auto_apply_idle_enabled: boolean
  auto_apply_idle_minutes: number     // 5..240

  // GitHub Personal Access Token（仅私有仓库需要）。
  // GET 永远返回空串；PUT 空串 = 保留旧值；PUT "-" = 显式清空。
  github_token: string

  // 国内下载加速：开启后下载更新包改用 GitHub 镜像 / 代理源。
  // 仅作用于公开仓库（无 token）的下载，校验照常；私有仓库走 Token 直连。
  github_mirror_enabled: boolean
  github_mirror: string // 镜像前缀，如 https://gh-proxy.com
}

// 与后端 service.ReleaseInfo 对齐
export type ReleaseInfo = {
  tag: string
  channel: UpdateChannel
  published_at: string
  html_url: string
  body: string
  prerelease: boolean
  asset_name: string
  asset_url: string
  asset_size: number
  sums_url: string
}

// 与后端 service.UpdateStatus 对齐
export type UpdateStatus = {
  current_version: string
  current_commit: string
  build_date: string
  repo: string
  platform: string
  latest: ReleaseInfo | null
  has_update: boolean
  last_checked_at: string
  check_error?: string
  settings: UpdateSettings
  disabled: boolean

  // 实时运行指标
  idle_seconds: number
  server_hour: number
  auto_apply_state: "off" | "waiting" | "matched"
}

// 镜像测速结果（与后端 handler.TestMirror 返回结构对齐）
export type MirrorTestResult = {
  ok: boolean
  latency_ms: number
  url: string
  error?: string
}

export const systemUpdateApi = {
  status: () =>
    apiFetch<UpdateStatus>("/api/v1/admin/system/update/status"),

  // 强制刷新缓存：成功返回 { status }；GitHub 失败时返回 { status, check_error }
  check: () =>
    apiFetch<{ status: UpdateStatus; check_error?: string }>(
      "/api/v1/admin/system/update/check",
      { method: "POST" }
    ),

  apply: () =>
    apiFetch<{ task_id: number }>(
      "/api/v1/admin/system/update/apply",
      { method: "POST" }
    ),

  getSettings: () =>
    apiFetch<UpdateSettings>("/api/v1/admin/system/update/settings"),

  putSettings: (s: UpdateSettings) =>
    apiFetch<UpdateSettings>("/api/v1/admin/system/update/settings", {
      method: "PUT",
      body: JSON.stringify(s),
    }),

  // 测速选定的镜像源：成功返回 { ok:true, latency_ms }；不可用返回 { ok:false, error }
  mirrorTest: (mirror: string) =>
    apiFetch<MirrorTestResult>("/api/v1/admin/system/update/mirror/test", {
      method: "POST",
      body: JSON.stringify({ mirror }),
    }),
}

// 默认设置（前端初值；后端缺失时也会应用相同 defaults）
export const UPDATE_SETTINGS_DEFAULT: UpdateSettings = {
  auto_check_enabled: true,
  check_interval_hours: 6,
  channel: "stable",
  allow_prerelease: false,

  auto_apply_enabled: false,
  auto_apply_night_enabled: true,
  auto_apply_night_start_hour: 2,
  auto_apply_night_end_hour: 5,
  auto_apply_idle_enabled: false,
  auto_apply_idle_minutes: 30,
  github_token: "",

  github_mirror_enabled: false,
  github_mirror: "",
}

// 通道展示元信息：徽标颜色 / 中文名 / 简介
export const CHANNEL_META: Record<
  UpdateChannel,
  { label: string; tone: string; pill: string; description: string }
> = {
  stable: {
    label: "正式版",
    tone: "emerald",
    pill: "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
    description: "经过完整发布流程的稳定版本；适合生产部署。",
  },
  beta: {
    label: "测试版",
    tone: "amber",
    pill: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
    description: "包含正式版 + 预发布候选；新功能更快但可能有粗糙。",
  },
  nightly: {
    label: "夜间版",
    tone: "violet",
    pill: "bg-violet-500/15 text-violet-700 dark:text-violet-300",
    description: "随主干提交滚动构建；用于尝鲜与回归验证，可能不稳定。",
  },
}

// 国内下载加速 — 内置镜像 / 代理源（社区公益，可用性随时间变化，建议测速后选用）。
// 改写规则：最终下载地址 = url + "/" + 原始 https://github.com/... 直链。
export const MIRROR_PRESETS: { label: string; url: string; note: string }[] = [
  { label: "gh-proxy", url: "https://gh-proxy.com", note: "社区公益 · 常用" },
  { label: "ghfast.top", url: "https://ghfast.top", note: "多节点加速" },
  { label: "ghproxy.net", url: "https://ghproxy.net", note: "社区公益" },
  { label: "gh.llkk.cc", url: "https://gh.llkk.cc", note: "备用节点" },
]

// 镜像前缀的轻量校验：必须以 http(s):// 开头。最终安全校验仍在后端 mirrorRewrite。
export function isValidMirror(s: string): boolean {
  return /^https?:\/\/.+/i.test(s.trim())
}

// 把秒数格式化为 "12 分钟" / "1 小时 5 分钟" / "刚刚"
export function formatIdle(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 30) return "刚刚"
  const m = Math.floor(seconds / 60)
  if (m < 60) return `${m} 分钟`
  const h = Math.floor(m / 60)
  const rem = m % 60
  return rem === 0 ? `${h} 小时` : `${h} 小时 ${rem} 分钟`
}

// "02:00 ~ 05:00"，跨午夜也能正确显示
export function formatHourWindow(start: number, end: number): string {
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(start)}:00 ~ ${pad(end)}:00`
}

// 字节数格式化（与后端 humanBytes 对齐）
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B"
  const KB = 1024
  const MB = KB * 1024
  const GB = MB * 1024
  if (n >= GB) return `${(n / GB).toFixed(2)} GB`
  if (n >= MB) return `${(n / MB).toFixed(2)} MB`
  if (n >= KB) return `${(n / KB).toFixed(1)} KB`
  return `${n} B`
}

// "x 分钟前" / "x 小时前"
//
// 注意：Go 端 time.Time 的零值会被序列化为 "0001-01-01T00:00:00Z"，
// 直接 new Date 出来是 BC 1 年（getTime ≈ -62e12），减出来会得到 73 万多天的
// 离谱数字。这里把任何不晚于 1970 的时间都视为"未检查"。
export function relativeTime(iso: string): string {
  if (!iso) return "未检查"
  // Go time.Time{} 零值 -> 字符串以 "0001-01-01" 开头
  if (iso.startsWith("0001-01-01")) return "未检查"
  const t = new Date(iso).getTime()
  if (!Number.isFinite(t) || t <= 0) return "未检查"
  const now = Date.now()
  if (t > now) return "刚刚" // 时钟回拨等异常，不当作未来
  const diff = now - t
  const m = Math.floor(diff / 60_000)
  if (m < 1) return "刚刚"
  if (m < 60) return `${m} 分钟前`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h} 小时前`
  const d = Math.floor(h / 24)
  return `${d} 天前`
}
