import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useParams } from "react-router"
import dayjs from "dayjs"
import {
  ArrowLeftIcon,
  ChevronRightIcon,
  DownloadIcon,
  FileJson2Icon,
  KeyRoundIcon,
  RefreshCwIcon,
  ScanEyeIcon,
  ShieldAlertIcon,
  UserIcon,
} from "lucide-react"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import {
  Code,
  CodeBlock,
  CodeHeader,
} from "~/components/animate-ui/components/animate/code"
import { ApiError } from "~/lib/api"
import { oauthApi, type OAuthGrantPreview } from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

function expiryLabel(expiresAt: string | null): { text: string; warn: boolean } {
  if (!expiresAt) return { text: "长期有效", warn: false }
  const d = dayjs(expiresAt)
  if (d.isBefore(dayjs())) return { text: "已过期", warn: true }
  return { text: `${d.format("YYYY-MM-DD HH:mm")} 到期`, warn: false }
}

/** /owner/oauth/data-preview[/:grantId] — owner 后台「授权数据预览」。 */
export default function OwnerOAuthDataPreviewPage() {
  const { grantId } = useParams()
  const id = Number(grantId)
  const pickerMode = !grantId
  const validId = Number.isFinite(id) && id > 0

  return (
    <div className="flex flex-col gap-6 p-6">
      {pickerMode ? (
        <GrantPicker />
      ) : validId ? (
        <PreviewView id={id} />
      ) : (
        <>
          <PageHeader />
          <Card className="p-6 text-sm text-destructive">无效的授权 ID。</Card>
        </>
      )}
    </div>
  )
}

function PageHeader() {
  return (
    <header className="flex flex-col gap-1">
      <h1 className="text-2xl font-semibold tracking-tight text-balance">
        OAuth · 数据预览
      </h1>
      <p className="text-sm text-pretty text-muted-foreground">
        以第三方客户端视角，查看某条授权下应用当前能访问到的用户数据（JSON）。
      </p>
    </header>
  )
}

/** GrantPicker 列出全部授权，供选择一条进入预览。 */
function GrantPicker() {
  const listQuery = useQuery({
    queryKey: queryKeys.oauth.grants({}),
    queryFn: () => oauthApi.allGrants(),
  })
  // 仅生效中的授权可预览：已撤销 / 应用已删除的授权不再有可访问的数据。
  const items = (listQuery.data?.items ?? []).filter((g) => g.status === 1)

  return (
    <>
      <PageHeader />

      {listQuery.isPending ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-20 w-full rounded-2xl" />
          ))}
        </div>
      ) : listQuery.isError ? (
        <Card className="p-6 text-sm text-destructive">加载失败，请稍后重试。</Card>
      ) : items.length === 0 ? (
        <Card className="flex flex-col items-center gap-2 px-4 py-16 text-center">
          <div className="flex size-12 items-center justify-center rounded-2xl bg-muted">
            <ScanEyeIcon className="size-6 text-muted-foreground" />
          </div>
          <p className="text-sm text-muted-foreground">暂无可预览的授权记录</p>
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {items.map((g, i) => {
            const expiry = expiryLabel(g.expires_at)
            return (
              <Card
                key={g.id}
                style={{ animationDelay: `${Math.min(i, 12) * 40}ms` }}
                className="p-0 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-2"
              >
                <Link
                  to={`/owner/oauth/data-preview/${g.id}`}
                  className="group flex items-center gap-3 rounded-xl p-4 transition-colors hover:bg-muted/40 active:scale-[0.99]"
                >
                  <AppLogo name={g.client_name} logoUrl={g.client_logo} />
                  <div className="flex min-w-0 flex-1 flex-col gap-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                      <span className="truncate font-semibold">
                        {g.client_name || "（应用已删除）"}
                      </span>
                      <span className="text-muted-foreground">·</span>
                      <span className="inline-flex items-center gap-1 text-sm text-muted-foreground">
                        <UserIcon className="size-3.5" />
                        {g.user_nickname || g.username || `用户 #${g.user_id}`}
                      </span>
                    </div>
                    <span
                      className={cn(
                        "text-xs tabular-nums",
                        expiry.warn
                          ? "text-amber-600 dark:text-amber-400"
                          : "text-muted-foreground",
                      )}
                    >
                      {g.scopes.length} 项权限 · {expiry.text}
                    </span>
                  </div>
                  <span className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-primary">
                    <ScanEyeIcon className="size-4" />
                    预览数据
                    <ChevronRightIcon className="size-4 transition-transform group-hover:translate-x-0.5" />
                  </span>
                </Link>
              </Card>
            )
          })}
        </div>
      )}
    </>
  )
}

/** PreviewView 单条授权的「第三方视角」数据预览。 */
function PreviewView({ id }: { id: number }) {
  const previewQuery = useQuery({
    queryKey: queryKeys.oauth.grantPreview(id),
    queryFn: () => oauthApi.previewGrant(id),
    retry: false,
  })

  return (
    <>
      <div className="flex flex-col gap-3">
        <Button
          variant="ghost"
          size="sm"
          asChild
          className="w-fit text-muted-foreground active:scale-[0.97]"
        >
          <Link to="/owner/oauth/data-preview">
            <ArrowLeftIcon data-icon="inline-start" />
            返回数据预览
          </Link>
        </Button>
        <PageHeader />
      </div>

      {previewQuery.isPending ? (
        <div className="flex flex-col gap-4">
          <Skeleton className="h-28 w-full rounded-2xl" />
          <Skeleton className="h-72 w-full rounded-2xl" />
        </div>
      ) : previewQuery.isError ? (
        <Card className="flex flex-col items-center gap-3 px-4 py-12 text-center">
          <div className="flex size-12 items-center justify-center rounded-2xl bg-destructive/10">
            <ShieldAlertIcon className="size-6 text-destructive" />
          </div>
          <p className="text-sm font-medium">无法加载数据预览</p>
          <p className="max-w-sm text-sm text-pretty text-muted-foreground">
            {previewQuery.error instanceof ApiError
              ? previewQuery.error.message
              : "请稍后重试"}
          </p>
        </Card>
      ) : (
        <PreviewBody
          data={previewQuery.data}
          grantId={id}
          onRefresh={() => previewQuery.refetch()}
          refreshing={previewQuery.isFetching}
        />
      )}
    </>
  )
}

function PreviewBody({
  data,
  grantId,
  onRefresh,
  refreshing,
}: {
  data: OAuthGrantPreview
  grantId: number
  onRefresh: () => void
  refreshing: boolean
}) {
  const { meta } = data
  const jsonStr = React.useMemo(
    () => JSON.stringify(data.preview, null, 2),
    [data.preview],
  )
  const expiry = expiryLabel(meta.expires_at)

  const downloadJson = () => {
    const blob = new Blob([jsonStr], { type: "application/json" })
    const url = URL.createObjectURL(blob)
    const a = document.createElement("a")
    a.href = url
    a.download = `oauth-data-preview-${grantId}.json`
    a.click()
    URL.revokeObjectURL(url)
  }

  return (
    <div className="flex flex-col gap-5">
      {/* 概览卡 */}
      <Card className="flex flex-col gap-3 p-4">
        <div className="flex items-center gap-3">
          <AppLogo name={meta.client_name} logoUrl={meta.client_logo} />
          <div className="flex min-w-0 flex-1 flex-col leading-tight">
            <div className="flex flex-wrap items-center gap-2">
              <span className="truncate font-semibold">{meta.client_name}</span>
              {meta.is_public && (
                <span className="rounded bg-sky-500/10 px-1.5 py-0.5 text-[10px] font-medium text-sky-600 dark:text-sky-400">
                  公共客户端
                </span>
              )}
            </div>
            <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
              <UserIcon className="size-3.5" />
              授权用户：
              {meta.user_nickname || meta.username || `#${meta.user_id}`}
            </span>
          </div>
          <span
            className={cn(
              "shrink-0 text-xs tabular-nums",
              expiry.warn
                ? "text-amber-600 dark:text-amber-400"
                : "text-muted-foreground",
            )}
          >
            {expiry.text} · {meta.active_token_count} 个有效令牌
          </span>
        </div>

        <div className="flex flex-col gap-1.5 border-t pt-3">
          <span className="text-xs font-medium text-muted-foreground">
            已授权范围（{meta.scopes.length} 项）
          </span>
          <div className="flex flex-wrap gap-1.5">
            {meta.scopes.map((s) => (
              <span
                key={s.code}
                title={s.description}
                className={cn(
                  "inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px]",
                  s.kind === "personal"
                    ? "bg-sky-500/10 text-sky-600 dark:text-sky-400"
                    : "bg-muted text-muted-foreground",
                )}
              >
                {s.kind === "personal" && (
                  <span className="size-1.5 rounded-full bg-sky-500" />
                )}
                {s.name}
              </span>
            ))}
          </div>
        </div>
      </Card>

      {/* JSON 主体 */}
      <div className="flex flex-col gap-2.5">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-medium">原始数据（第三方视角）</h2>
          <Button
            variant="ghost"
            size="sm"
            onClick={onRefresh}
            disabled={refreshing}
            className="text-muted-foreground active:scale-[0.96]"
          >
            <RefreshCwIcon
              data-icon="inline-start"
              className={refreshing ? "animate-spin" : ""}
            />
            刷新
          </Button>
        </div>

        <Code code={jsonStr} className="rounded-2xl">
          <CodeHeader copyButton icon={FileJson2Icon}>
            <span className="font-mono text-xs">response.json</span>
            <button
              type="button"
              onClick={downloadJson}
              className="ml-auto inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-muted-foreground transition-colors hover:bg-background hover:text-foreground active:scale-[0.96]"
            >
              <DownloadIcon className="size-3.5" />
              下载
            </button>
          </CodeHeader>
          <CodeBlock lang="json" className="max-h-[60vh] min-h-32" />
        </Code>

        <p className="text-[11px] text-pretty text-muted-foreground">
          <span className="inline-flex items-center gap-1">
            <KeyRoundIcon className="size-3" />
            operational_access
          </span>{" "}
          表示第三方可调用的平台接口能力，其 effective_permissions 已与授权用户本人的角色权限取交集 —— 第三方拿不到超过该用户本人的权限。
        </p>
      </div>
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
      {(name || "?").trim().charAt(0).toUpperCase() || "?"}
    </div>
  )
}
