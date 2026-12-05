import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import dayjs from "dayjs"
import {
  ChevronDownIcon,
  Loader2Icon,
  MonitorSmartphoneIcon,
  ShieldOffIcon,
  SlidersHorizontalIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Skeleton } from "~/components/ui/skeleton"
import { useConfirm } from "~/components/confirm-dialog"
import { DeviceRow } from "~/components/oauth/device-row"
import { ScopeChecklist } from "~/components/oauth/scope-checklist"
import { ApiError } from "~/lib/api"
import { oauthApi, type OAuthDevice, type OAuthGrant } from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

function errMsg(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback
}

function expiryText(expiresAt: string | null): { text: string; warn: boolean } {
  if (!expiresAt) return { text: "长期有效", warn: false }
  const d = dayjs(expiresAt)
  if (d.isBefore(dayjs())) return { text: "已过期", warn: true }
  return { text: `${d.format("YYYY-MM-DD")} 到期`, warn: false }
}

/**
 * AuthorizedAppsManager 「我授权的应用」核心交互：查看 / 调整权限范围 / 退出设备 / 撤销授权。
 * PC 与移动端页面共用本组件，仅外层壳不同。
 */
export function AuthorizedAppsManager() {
  const listQuery = useQuery({
    queryKey: queryKeys.oauth.myGrants(),
    queryFn: () => oauthApi.myGrants(),
  })

  const items = listQuery.data?.items ?? []

  if (listQuery.isPending) {
    return (
      <div className="flex flex-col gap-3">
        {Array.from({ length: 2 }).map((_, i) => (
          <Skeleton key={i} className="h-36 w-full rounded-2xl" />
        ))}
      </div>
    )
  }
  if (listQuery.isError) {
    return (
      <div className="rounded-2xl border bg-card p-6 text-sm text-destructive">
        加载失败，请稍后重试。
      </div>
    )
  }
  if (items.length === 0) {
    return (
      <div className="flex flex-col items-center gap-2 rounded-2xl border bg-card px-4 py-14 text-center">
        <div className="flex size-12 items-center justify-center rounded-2xl bg-muted">
          <ShieldOffIcon className="size-6 text-muted-foreground" />
        </div>
        <p className="text-sm font-medium">还没有授权任何第三方应用</p>
        <p className="max-w-xs text-xs text-pretty text-muted-foreground">
          当你授权某个应用访问账号后，它会出现在这里，可随时调整权限或撤销。
        </p>
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-3">
      {items.map((g, i) => (
        <GrantCard key={g.id} grant={g} index={i} />
      ))}
    </div>
  )
}

function GrantCard({ grant, index }: { grant: OAuthGrant; index: number }) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const [panel, setPanel] = React.useState<"none" | "scopes" | "devices">("none")
  const expiry = expiryText(grant.expires_at)

  const revokeMutation = useMutation({
    mutationFn: () => oauthApi.revokeMyGrant(grant.id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.oauth.myGrants() })
      toast.success("已撤销授权")
    },
    onError: (e) => toast.error(errMsg(e, "撤销失败")),
  })

  return (
    <div
      style={{ animationDelay: `${Math.min(index, 12) * 45}ms` }}
      className="flex flex-col gap-3 rounded-2xl border bg-card p-4 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-2"
    >
      {/* 头部 */}
      <div className="flex items-start gap-3">
        <AppLogo name={grant.client_name} logoUrl={grant.client_logo} />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <h3 className="truncate font-semibold">{grant.client_name}</h3>
          {grant.client_description && (
            <p className="line-clamp-1 text-xs text-muted-foreground">
              {grant.client_description}
            </p>
          )}
          <p
            className={cn(
              "text-xs tabular-nums",
              expiry.warn
                ? "text-amber-600 dark:text-amber-400"
                : "text-muted-foreground",
            )}
          >
            {expiry.text} · {grant.scopes.length} 项权限
          </p>
        </div>
      </div>

      {/* 已授权权限概览 */}
      <div className="flex flex-wrap gap-1.5">
        {grant.scopes.map((s) => (
          <span
            key={s.code}
            className="rounded-md bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground"
            title={s.description}
          >
            {s.name}
          </span>
        ))}
      </div>

      {/* 操作条 */}
      <div className="flex flex-wrap items-center gap-1.5">
        <Button
          variant="outline"
          size="sm"
          className="active:scale-[0.96]"
          onClick={() => setPanel(panel === "scopes" ? "none" : "scopes")}
        >
          <SlidersHorizontalIcon data-icon="inline-start" />
          管理权限
          <ChevronDownIcon
            data-icon="inline-end"
            className={cn(
              "transition-transform duration-200",
              panel === "scopes" && "rotate-180",
            )}
          />
        </Button>
        <Button
          variant="outline"
          size="sm"
          className="active:scale-[0.96]"
          onClick={() => setPanel(panel === "devices" ? "none" : "devices")}
        >
          <MonitorSmartphoneIcon data-icon="inline-start" />
          登录设备
          {grant.active_token_count > 0 && (
            <span className="tabular-nums">({grant.active_token_count})</span>
          )}
          <ChevronDownIcon
            data-icon="inline-end"
            className={cn(
              "transition-transform duration-200",
              panel === "devices" && "rotate-180",
            )}
          />
        </Button>
        <Button
          variant="ghost"
          size="sm"
          disabled={revokeMutation.isPending}
          className="ml-auto text-destructive hover:bg-destructive/5 hover:text-destructive active:scale-[0.96]"
          onClick={async () => {
            const ok = await ask({
              title: `撤销对“${grant.client_name}”的授权？`,
              description:
                "该应用将立即失去对你账号的访问权限，所有设备都会退出登录。",
              tone: "destructive",
            })
            if (ok) revokeMutation.mutate()
          }}
        >
          <ShieldOffIcon data-icon="inline-start" />
          撤销授权
        </Button>
      </div>

      {panel === "scopes" && (
        <ScopeEditor grant={grant} onClose={() => setPanel("none")} />
      )}
      {panel === "devices" && <DeviceList grantId={grant.id} />}
    </div>
  )
}

/** ScopeEditor 部分撤销：在已授权范围内取消勾选并保存。 */
function ScopeEditor({
  grant,
  onClose,
}: {
  grant: OAuthGrant
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [selected, setSelected] = React.useState<string[]>(
    grant.scopes.map((s) => s.code),
  )

  const saveMutation = useMutation({
    mutationFn: () => oauthApi.updateMyGrant(grant.id, selected),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.oauth.myGrants() })
      toast.success("权限范围已更新")
      onClose()
    },
    onError: (e) => toast.error(errMsg(e, "保存失败")),
  })

  const changed =
    selected.length !== grant.scopes.length ||
    !grant.scopes.every((s) => selected.includes(s.code))

  return (
    <div className="flex flex-col gap-3 rounded-xl border bg-muted/30 p-3 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1">
      <p className="text-xs text-pretty text-muted-foreground">
        取消勾选即可收回对应权限，立即生效。如需收回全部权限，请直接撤销授权。
      </p>
      <ScopeChecklist
        scopes={grant.scopes}
        selected={selected}
        onChange={setSelected}
      />
      <div className="flex items-center justify-end gap-2">
        <Button
          variant="ghost"
          size="sm"
          onClick={onClose}
          disabled={saveMutation.isPending}
        >
          取消
        </Button>
        <Button
          size="sm"
          disabled={!changed || selected.length === 0 || saveMutation.isPending}
          onClick={() => saveMutation.mutate()}
          className="active:scale-[0.96]"
        >
          {saveMutation.isPending ? "保存中…" : "保存修改"}
        </Button>
      </div>
    </div>
  )
}

/** DeviceList 某授权下的登录设备，可单独退出；可展开查看已退出的登录历史。 */
function DeviceList({ grantId }: { grantId: number }) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const [history, setHistory] = React.useState(false)
  const devicesQuery = useQuery({
    queryKey: queryKeys.oauth.grantSessions(grantId, history),
    queryFn: () => oauthApi.myGrantSessions(grantId, history),
  })

  const revokeMutation = useMutation({
    mutationFn: (id: number) => oauthApi.revokeMySession(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["oauth", "grant-sessions", grantId] })
      qc.invalidateQueries({ queryKey: queryKeys.oauth.myGrants() })
      toast.success("该设备已退出登录")
    },
    onError: (e) => toast.error(errMsg(e, "操作失败")),
  })

  const devices = devicesQuery.data?.items ?? []

  return (
    <div className="flex flex-col gap-2 rounded-xl border bg-muted/30 p-3 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1">
      {devicesQuery.isPending ? (
        <Skeleton className="h-12 w-full rounded-lg" />
      ) : devices.length === 0 ? (
        <p className="py-2 text-center text-xs text-muted-foreground">
          {history ? "还没有登录记录" : "当前没有已登录的设备"}
        </p>
      ) : (
        devices.map((d: OAuthDevice) => (
          <div key={d.id} className="rounded-lg bg-card p-2.5">
            <DeviceRow device={d} showStatus compact>
              {d.active && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label="退出此设备"
                  disabled={revokeMutation.isPending}
                  className="shrink-0 text-muted-foreground hover:text-destructive active:scale-[0.92]"
                  onClick={async () => {
                    const ok = await ask({
                      title: "退出这台设备？",
                      description: "该设备上的登录会立即失效，需要重新授权才能再次使用。",
                      tone: "destructive",
                    })
                    if (ok) revokeMutation.mutate(d.id)
                  }}
                >
                  {revokeMutation.isPending && revokeMutation.variables === d.id ? (
                    <Loader2Icon className="animate-spin" />
                  ) : (
                    <XIcon />
                  )}
                </Button>
              )}
            </DeviceRow>
          </div>
        ))
      )}
      <button
        type="button"
        onClick={() => setHistory((v) => !v)}
        className="self-start text-[11px] text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
      >
        {history ? "只看已登录的设备" : "查看登录历史"}
      </button>
    </div>
  )
}

function AppLogo({ name, logoUrl }: { name: string; logoUrl: string }) {
  const [broken, setBroken] = React.useState(false)
  if (logoUrl && !broken) {
    return (
      <img
        src={logoUrl}
        alt={name}
        onError={() => setBroken(true)}
        className="size-11 shrink-0 rounded-xl object-cover ring-1 ring-foreground/10"
      />
    )
  }
  return (
    <div className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-base font-semibold text-primary ring-1 ring-foreground/10">
      {name.trim().charAt(0).toUpperCase() || "?"}
    </div>
  )
}
