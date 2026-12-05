import dayjs from "dayjs"
import { MonitorSmartphoneIcon } from "lucide-react"

import { Badge } from "~/components/ui/badge"
import type { OAuthDevice } from "~/lib/api/oauth"
import { cn } from "~/lib/utils"

const END_REASON: Record<string, string> = {
  user: "用户退出",
  admin: "管理员撤销",
  logout: "客户端退出登录",
  grant: "授权已撤销",
  replaced: "已被新的登录取代",
  password: "账号密码已修改",
  phone: "绑定的手机号已变更",
}

/** 最近这么久内用过才算「活跃中」；其余登录有效的显示「已登录」。 */
const RECENT_MS = 15 * 60 * 1000

/** UA 里提炼「系统 · 客户端」，桌面客户端 UA 通常是「应用名/版本 (系统)」。 */
function summarizeUserAgent(ua: string): string {
  if (!ua) return ""
  const os = /Windows/i.test(ua)
    ? "Windows"
    : /Android/i.test(ua)
      ? "Android"
      : /iPhone|iPad|iOS/i.test(ua)
        ? "iOS"
        : /Mac OS|Macintosh|Darwin/i.test(ua)
          ? "macOS"
          : /Linux/i.test(ua)
            ? "Linux"
            : ""
  const app = ua.split(/\s+/)[0]?.replace(/\(.*$/, "") ?? ""
  const generic = /^Mozilla\//i.test(app)
  return [os, generic ? "" : app].filter(Boolean).join(" · ") || ua
}

export function deviceTitle(d: OAuthDevice): string {
  return d.device_name || summarizeUserAgent(d.user_agent) || "未知设备"
}

/**
 * 设备状态。online 来自客户端心跳（运行中）；active 只表示登录凭证仍有效，不代表正在使用：
 * 没有心跳的客户端，最近 15 分钟用过标「活跃中」，否则为「已登录」。
 */
export function deviceStatus(d: OAuthDevice): { label: string; online: boolean } {
  if (d.online) return { label: "在线", online: true }
  if (d.active) {
    const last = new Date(d.last_used_at ?? d.created_at).getTime()
    return Date.now() - last < RECENT_MS
      ? { label: "活跃中", online: true }
      : { label: "已登录", online: false }
  }
  if (d.ended_at) return { label: END_REASON[d.end_reason] ?? "已退出", online: false }
  return { label: "已过期", online: false }
}

function fmt(t: string | null | undefined) {
  return t ? dayjs(t).format("YYYY-MM-DD HH:mm") : "—"
}

/** 设备的主信息块：名称、状态、IP 与时间。右侧操作由调用方放在 children。 */
export function DeviceRow({
  device,
  showStatus = false,
  compact = false,
  className,
  children,
}: {
  device: OAuthDevice
  showStatus?: boolean
  compact?: boolean
  className?: string
  children?: React.ReactNode
}) {
  const status = deviceStatus(device)
  const ipText =
    device.first_ip && device.first_ip !== device.ip
      ? `${device.ip || "—"}（首次 ${device.first_ip}）`
      : device.ip || "—"
  return (
    <div className={cn("flex min-w-0 items-start gap-3", className)}>
      <MonitorSmartphoneIcon
        className={cn(
          "mt-0.5 size-4 shrink-0",
          status.online ? "text-emerald-600 dark:text-emerald-400" : "text-muted-foreground",
        )}
      />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className={cn("truncate font-medium", compact ? "text-xs" : "text-sm")}>
            {deviceTitle(device)}
          </span>
          {showStatus && (
            <Badge variant={status.online ? "default" : "secondary"} className="shrink-0">
              {status.label}
            </Badge>
          )}
        </div>
        {device.device_name && device.user_agent && !compact && (
          <span className="truncate text-[11px] text-muted-foreground" title={device.user_agent}>
            {device.user_agent}
          </span>
        )}
        <span className="text-[11px] text-pretty text-muted-foreground tabular-nums">
          {ipText} · 登录于 {fmt(device.created_at)}
          {device.last_used_at ? ` · 最近使用 ${fmt(device.last_used_at)}` : ""}
          {device.app_version ? ` · 版本 ${device.app_version}` : ""}
          {device.ended_at ? ` · 结束于 ${fmt(device.ended_at)}` : ""}
        </span>
      </div>
      {children}
    </div>
  )
}
