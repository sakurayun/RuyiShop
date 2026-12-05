import * as React from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { useNavigate, useSearchParams } from "react-router"
import {
  ArrowRightIcon,
  CheckCircle2Icon,
  Loader2Icon,
  LockKeyholeIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
} from "lucide-react"

import { AuthImage } from "~/components/auth-image"
import { Button } from "~/components/ui/button"
import { Checkbox } from "~/components/ui/checkbox"
import { Skeleton } from "~/components/ui/skeleton"
import { GlobalBackground } from "~/components/global-background"
import { DeviceRow } from "~/components/oauth/device-row"
import { ScopeChecklist } from "~/components/oauth/scope-checklist"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { useAuth } from "~/lib/auth"
import { ApiError } from "~/lib/api"
import { filesApi } from "~/lib/api/files"
import {
  oauthApi,
  type OAuthAuthorizeInfo,
  type OAuthDevice,
} from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

export function meta() {
  return [{ title: "授权 · PointShop" }]
}

const panelClass =
  "rounded-3xl bg-card/95 shadow-[0_10px_44px_-16px_rgba(0,0,0,0.4)] ring-1 ring-foreground/[0.06] backdrop-blur-md"

/** 授权有效期预设；days=0 表示长期有效。 */
const DURATIONS = [
  { label: "1 天", days: 1 },
  { label: "7 天", days: 7 },
  { label: "30 天", days: 30 },
  { label: "90 天", days: 90 },
  { label: "180 天", days: 180 },
  { label: "1 年", days: 365 },
  { label: "长期有效", days: 0 },
]

/** 回环主机：桌面应用的本机回调。 */
const LOOPBACK_HOSTS = ["127.0.0.1", "localhost", "[::1]"]

/**
 * 只允许跳回 https，或本机回环地址的 http（与后端 ValidateRedirectURI 一致）。
 * javascript: / data: / 自定义协议等一律不跳：在本站页面里导航过去就能拿到当前登录态。
 */
function isSafeRedirect(uri: string): boolean {
  let u: URL
  try {
    u = new URL(uri)
  } catch {
    return false
  }
  if (u.username || u.password) return false
  if (u.protocol === "https:") return true
  return u.protocol === "http:" && LOOPBACK_HOSTS.includes(u.hostname)
}

/** 回调地址不安全，拒绝跳转。 */
class UnsafeRedirectError extends Error {
  constructor() {
    super(
      "这个应用的回调地址不安全（只允许 https 或本机地址），已阻止跳转，请联系应用开发者"
    )
  }
}

function decisionErrorMessage(e: unknown): string {
  return e instanceof ApiError || e instanceof UnsafeRedirectError
    ? e.message
    : "操作失败，请重试"
}

function safeHost(uri: string): string {
  try {
    return new URL(uri).host
  } catch {
    return uri
  }
}

export default function OAuthAuthorizePage() {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const { user, loading: authLoading } = useAuth()

  const clientId = params.get("client_id") ?? ""
  const redirectUri = params.get("redirect_uri") ?? ""
  const scopeParam = params.get("scope") ?? ""
  const state = params.get("state") ?? ""
  const codeChallenge = params.get("code_challenge") ?? ""
  const codeChallengeMethod = params.get("code_challenge_method") ?? ""
  // 客户端可在授权链接上带 device_id：同一设备重新登录不占新名额。
  const deviceId = params.get("device_id") ?? ""

  // 未登录 → 带 redirect 回跳参数转登录页。
  React.useEffect(() => {
    if (authLoading || user) return
    const here = `${window.location.pathname}${window.location.search}`
    navigate(`/login?redirect=${encodeURIComponent(here)}`, { replace: true })
  }, [authLoading, user, navigate])

  const infoQuery = useQuery({
    queryKey: [...queryKeys.oauth.all, "authorize", clientId, redirectUri, scopeParam, deviceId],
    queryFn: () =>
      oauthApi.authorizeInfo({
        client_id: clientId,
        redirect_uri: redirectUri,
        scope: scopeParam,
        state,
        device_id: deviceId || undefined,
      }),
    enabled: !!user && !!clientId && !!redirectUri,
    retry: false,
  })

  const [selected, setSelected] = React.useState<string[]>([])
  const [durationDays, setDurationDays] = React.useState(30)
  const [err, setErr] = React.useState<string | null>(null)
  const [busy, setBusy] = React.useState(false)
  const seeded = React.useRef(false)

  // 首次拿到 info：默认勾选全部申请的节点。
  React.useEffect(() => {
    if (seeded.current || !infoQuery.data) return
    seeded.current = true
    setSelected(infoQuery.data.scopes.map((s) => s.code))
  }, [infoQuery.data])

  const decisionMut = useMutation({
    mutationFn: async (approved: boolean) => {
      // 同意和拒绝都会跳回回调地址：先确认协议安全，不安全的不提交、也不跳。
      if (!isSafeRedirect(redirectUri)) throw new UnsafeRedirectError()
      const res = await oauthApi.approve({
        client_id: clientId,
        redirect_uri: redirectUri,
        state,
        scopes: approved ? selected : [],
        duration_days: durationDays,
        code_challenge: codeChallenge || undefined,
        code_challenge_method: codeChallengeMethod || undefined,
        approved,
        device_id: deviceId || undefined,
      })
      if (!isSafeRedirect(res.redirect)) throw new UnsafeRedirectError()
      return res
    },
    onSuccess: (res) => {
      // 跳回第三方。成功态短暂可见（见 redirecting）。
      window.location.href = res.redirect
    },
    onError: (e) => setErr(decisionErrorMessage(e)),
  })

  const handleApprove = async (kickIds: number[]) => {
    setErr(null)
    setBusy(true)
    try {
      for (const id of kickIds) {
        await oauthApi.revokeMySession(id)
      }
      if (kickIds.length > 0) {
        await infoQuery.refetch()
      }
      await decisionMut.mutateAsync(true)
    } catch (e) {
      setErr(decisionErrorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const redirecting =
    busy || decisionMut.isPending || decisionMut.isSuccess

  return (
    <div className="relative min-h-dvh">
      <div className="public-shell-bg fixed inset-0 -z-10 isolate">
        <GlobalBackground />
      </div>

      <main className="relative mx-auto flex min-h-dvh max-w-lg items-center p-3 sm:p-5">
        <div className={cn(panelClass, "w-full min-w-0 p-6 sm:p-7")}>
          {authLoading || !user ? (
            <CenteredState
              icon={<Loader2Icon className="size-5 animate-spin" />}
              text="正在确认登录状态…"
            />
          ) : !clientId || !redirectUri ? (
            <ErrorState message="授权链接缺少必要参数（client_id / redirect_uri）。" />
          ) : infoQuery.isPending ? (
            <LoadingSkeleton />
          ) : infoQuery.isError ? (
            <ErrorState
              message={
                infoQuery.error instanceof ApiError
                  ? infoQuery.error.message
                  : "无法加载授权信息"
              }
            />
          ) : (
            <ConsentBody
              info={infoQuery.data}
              redirectHost={safeHost(redirectUri)}
              selected={selected}
              onSelectedChange={setSelected}
              durationDays={durationDays}
              onDurationChange={setDurationDays}
              err={err}
              redirecting={redirecting}
              approved={decisionMut.isSuccess}
              onApprove={handleApprove}
              onDeny={() => {
                setErr(null)
                decisionMut.mutate(false)
              }}
            />
          )}
        </div>
      </main>
    </div>
  )
}

function ConsentBody({
  info,
  redirectHost,
  selected,
  onSelectedChange,
  durationDays,
  onDurationChange,
  err,
  redirecting,
  approved,
  onApprove,
  onDeny,
}: {
  info: OAuthAuthorizeInfo
  redirectHost: string
  selected: string[]
  onSelectedChange: (v: string[]) => void
  durationDays: number
  onDurationChange: (v: number) => void
  err: string | null
  redirecting: boolean
  approved: boolean
  onApprove: (kickIds: number[]) => void
  onDeny: () => void
}) {
  const devices = info.devices ?? []
  const maxDevices = info.max_devices ?? 0
  const activeCount = info.active_token_count ?? 0
  const atLimit = maxDevices > 0 && activeCount >= maxDevices
  const needKick = atLimit ? activeCount - maxDevices + 1 : 0
  const [kickIds, setKickIds] = React.useState<number[]>([])

  React.useEffect(() => {
    setKickIds([])
  }, [info.grant_id, activeCount])

  const kickSet = React.useMemo(() => new Set(kickIds), [kickIds])
  const toggleKick = (id: number) => {
    setKickIds((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    )
  }

  if (approved) {
    return (
      <CenteredState
        icon={
          <CheckCircle2Icon className="size-6 text-emerald-600 dark:text-emerald-400" />
        }
        text="授权成功，正在跳转回应用…"
      />
    )
  }

  const canApprove =
    selected.length > 0 && (!atLimit || kickIds.length >= needKick)

  return (
    <div className="flex flex-col gap-6">
      {/* 应用身份 */}
      <header className="flex flex-col items-center gap-3 text-center motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-1">
        <ConsentLogo name={info.client.name} logoUrl={info.client.logo_url} />
        <div className="flex flex-col gap-1">
          <h1 className="text-lg font-semibold tracking-tight text-balance">
            授权「{info.client.name}」访问你的账号
          </h1>
          {info.client.description && (
            <p className="text-sm text-pretty text-muted-foreground">
              {info.client.description}
            </p>
          )}
        </div>
      </header>

      {info.existing_grant && (
        <div
          className="flex items-center gap-2 rounded-xl bg-muted/60 px-3 py-2 text-xs text-muted-foreground motion-safe:animate-in motion-safe:fade-in-0"
          style={{ animationDelay: "60ms" }}
        >
          <ShieldCheckIcon className="size-4 shrink-0" />
          你此前已授权过此应用，确认后将更新授权范围与有效期。
        </div>
      )}

      {maxDevices > 0 && !atLimit ? (
        <p className="text-center text-xs text-muted-foreground tabular-nums">
          此应用最多同时登录 {maxDevices} 台设备（当前 {activeCount}）
        </p>
      ) : null}

      {atLimit ? (
        <DeviceKickList
          devices={devices}
          maxDevices={maxDevices}
          activeCount={activeCount}
          needKick={needKick}
          kickSet={kickSet}
          onToggle={toggleKick}
        />
      ) : null}

      {/* 权限节点 */}
      <section
        className="flex flex-col gap-2.5 motion-safe:animate-in motion-safe:fade-in-0"
        style={{ animationDelay: "90ms" }}
      >
        <div className="flex items-baseline justify-between gap-2">
          <h2 className="text-sm font-medium">该应用将获得以下权限</h2>
          <span className="text-xs text-muted-foreground tabular-nums">
            已选 {selected.length}/{info.scopes.length}
          </span>
        </div>
        <p className="text-xs text-pretty text-muted-foreground">
          取消勾选即可只授予部分权限。第三方只能拿到你已勾选范围内、且不超过你本人权限的数据。
        </p>
        <ScopeChecklist
          scopes={info.scopes}
          selected={selected}
          onChange={onSelectedChange}
        />
      </section>

      {/* 有效期 */}
      <section
        className="flex flex-col gap-2.5 motion-safe:animate-in motion-safe:fade-in-0"
        style={{ animationDelay: "120ms" }}
      >
        <h2 className="text-sm font-medium">授权有效期</h2>
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
          {DURATIONS.map((d) => {
            const active = d.days === durationDays
            return (
              <button
                key={d.days}
                type="button"
                onClick={() => onDurationChange(d.days)}
                className={cn(
                  "rounded-xl border px-2 py-2 text-sm font-medium transition-colors duration-150 active:scale-[0.96]",
                  active
                    ? "border-primary bg-primary text-primary-foreground"
                    : "border-border bg-card text-muted-foreground hover:bg-muted/50 hover:text-foreground",
                )}
              >
                {d.label}
              </button>
            )
          })}
        </div>
        <p className="text-xs text-muted-foreground">
          到期后授权自动失效。你也可以随时在「我授权的应用」中手动撤销。
        </p>
      </section>

      {err && (
        <div className="flex items-center gap-2 rounded-xl bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <ShieldAlertIcon className="size-4 shrink-0" />
          {err}
        </div>
      )}

      {/* 操作 */}
      <section
        className="flex flex-col gap-3 motion-safe:animate-in motion-safe:fade-in-0"
        style={{ animationDelay: "150ms" }}
      >
        <Button
          size="lg"
          disabled={redirecting || !canApprove}
          onClick={() => onApprove(kickIds)}
          className="active:scale-[0.97]"
        >
          {redirecting ? (
            <Loader2Icon data-icon="inline-start" className="animate-spin" />
          ) : (
            <CheckCircle2Icon data-icon="inline-start" />
          )}
          {selected.length === 0
            ? "请至少选择一项权限"
            : atLimit && kickIds.length < needKick
              ? `请先勾选至少 ${needKick} 台设备`
              : "授权并继续"}
        </Button>
        <Button
          variant="ghost"
          disabled={redirecting}
          onClick={onDeny}
          className="text-muted-foreground active:scale-[0.97]"
        >
          拒绝
        </Button>
        <p className="flex items-center justify-center gap-1.5 text-center text-[11px] text-muted-foreground">
          <LockKeyholeIcon className="size-3" />
          授权后将跳转至
          <span className="font-medium text-foreground">{redirectHost}</span>
          <ArrowRightIcon className="size-3" />
        </p>
      </section>
    </div>
  )
}

function DeviceKickList({
  devices,
  maxDevices,
  activeCount,
  needKick,
  kickSet,
  onToggle,
}: {
  devices: OAuthDevice[]
  maxDevices: number
  activeCount: number
  needKick: number
  kickSet: Set<number>
  onToggle: (id: number) => void
}) {
  return (
    <section
      className="flex flex-col gap-2.5 motion-safe:animate-in motion-safe:fade-in-0"
      style={{ animationDelay: "70ms" }}
    >
      <div className="flex items-start gap-2 rounded-xl bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200">
        <ShieldAlertIcon className="mt-0.5 size-4 shrink-0" />
        <p className="text-pretty">
          已达同时登录上限（{activeCount}/{maxDevices}
          ）。请勾选至少 {needKick}{" "}
          台要退出的设备，授权后这些会话会立即失效。不会自动踢掉最旧的设备。
        </p>
      </div>
      {devices.length === 0 ? (
        <p className="text-xs text-muted-foreground">
          当前没有可勾选的设备，请到「我授权的应用」里退出设备后再试。
        </p>
      ) : (
        <div className="flex flex-col gap-2">
          {devices.map((d) => {
            const checked = kickSet.has(d.id)
            return (
              <label
                key={d.id}
                className={cn(
                  "flex cursor-pointer items-start gap-3 rounded-xl border p-3 transition-colors",
                  checked
                    ? "border-primary/40 bg-primary/[0.05]"
                    : "border-border bg-card hover:bg-muted/40",
                )}
              >
                <Checkbox
                  checked={checked}
                  onCheckedChange={() => onToggle(d.id)}
                  className="mt-0.5 shrink-0"
                  aria-label="退出此设备"
                />
                <DeviceRow device={d} className="flex-1" />
              </label>
            )
          })}
        </div>
      )}
    </section>
  )
}

/**
 * 应用图标。后端给的 logo_url 通常就是该客户端所属商品的封面
 * （见 OAuthService.clientLogo），而商城图片这个文件场景是「登录可读」——
 * 原生 <img> 带不了 Authorization，直接 src 会吃 401，所以内部文件走 AuthImage
 * （带凭据 fetch → blob）。授权页本来就要求先登录，凭据一定在。
 * 外链（http/https）不需要凭据，仍用普通 <img>。
 */
function ConsentLogo({ name, logoUrl }: { name: string; logoUrl: string }) {
  const [broken, setBroken] = React.useState(false)
  const initial = name.trim().charAt(0).toUpperCase() || "?"
  const placeholder = (
    <span className="text-2xl font-semibold text-primary">{initial}</span>
  )
  const boxClass =
    "flex size-16 items-center justify-center rounded-2xl bg-primary/10 ring-1 ring-foreground/10"
  const imgClass = "size-16 rounded-2xl object-cover ring-1 ring-foreground/10"

  React.useEffect(() => {
    setBroken(false)
  }, [logoUrl])

  if (!logoUrl || broken) {
    return <div className={boxClass}>{placeholder}</div>
  }
  if (isInternalFileUrl(logoUrl)) {
    return (
      <AuthImage
        src={resolveFileUrl(logoUrl)}
        alt={name}
        fallback={placeholder}
        className={imgClass}
        wrapperClassName={boxClass}
      />
    )
  }
  return (
    <img
      src={logoUrl}
      alt={name}
      onError={() => setBroken(true)}
      className={imgClass}
    />
  )
}

/** 内部文件地址（/api/v1/files/{token}），需要带凭据取。 */
function isInternalFileUrl(url: string): boolean {
  return !!filesApi.tokenFromUrl(url)
}

function CenteredState({
  icon,
  text,
}: {
  icon: React.ReactNode
  text: string
}) {
  return (
    <div className="flex flex-col items-center gap-3 py-12 text-center">
      <span className="text-muted-foreground">{icon}</span>
      <p className="text-sm text-muted-foreground">{text}</p>
    </div>
  )
}

function ErrorState({ message }: { message: string }) {
  return (
    <div className="flex flex-col items-center gap-3 py-10 text-center">
      <div className="flex size-12 items-center justify-center rounded-2xl bg-destructive/10">
        <ShieldAlertIcon className="size-6 text-destructive" />
      </div>
      <h1 className="text-base font-semibold">无法完成授权</h1>
      <p className="max-w-xs text-sm text-pretty text-muted-foreground">
        {message}
      </p>
    </div>
  )
}

function LoadingSkeleton() {
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col items-center gap-3">
        <Skeleton className="size-16 rounded-2xl" />
        <Skeleton className="h-5 w-48" />
        <Skeleton className="h-4 w-32" />
      </div>
      <div className="flex flex-col gap-2">
        {Array.from({ length: 4 }).map((_, i) => (
          <Skeleton key={i} className="h-16 w-full rounded-xl" />
        ))}
      </div>
      <Skeleton className="h-11 w-full rounded-3xl" />
    </div>
  )
}
