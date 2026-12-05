import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useSearchParams } from "react-router"
import dayjs from "dayjs"
import { ScanEyeIcon, ShieldOffIcon, UserIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import { oauthApi, type OAuthGrant } from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"

function errMsg(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback
}

/** grantExpiry 把到期时间格式化为可读文案 + 是否过期。 */
export function grantExpiry(expiresAt: string | null): {
  text: string
  expired: boolean
} {
  if (!expiresAt) return { text: "长期有效", expired: false }
  const d = dayjs(expiresAt)
  if (d.isBefore(dayjs())) return { text: "已过期", expired: true }
  return { text: `${d.format("YYYY-MM-DD HH:mm")} 到期`, expired: false }
}

export default function OAuthGrantsPage() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const [searchParams, setSearchParams] = useSearchParams()
  const clientFilter = searchParams.get("client") ?? ""

  const listQuery = useQuery({
    queryKey: queryKeys.oauth.grants({ client: clientFilter }),
    queryFn: () =>
      oauthApi.allGrants(clientFilter ? { client_id: clientFilter } : {}),
  })

  const items = listQuery.data?.items ?? []

  const revokeMutation = useMutation({
    mutationFn: (id: number) => oauthApi.revokeGrant(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.oauth.all })
      toast.success("授权已撤销")
    },
    onError: (e) => toast.error(errMsg(e, "撤销失败")),
  })

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            OAuth · 授权记录
          </h1>
          <p className="text-sm text-pretty text-muted-foreground">
            所有用户对第三方应用的授权。撤销后，该用户对此应用的全部令牌立即失效。
          </p>
        </div>
        {clientFilter && (
          <Button
            variant="outline"
            size="sm"
            className="active:scale-[0.96]"
            onClick={() => setSearchParams({}, { replace: true })}
          >
            清除筛选
          </Button>
        )}
      </header>

      {clientFilter && (
        <p className="-mt-2 text-xs text-muted-foreground">
          已按应用 <code className="font-mono">{clientFilter}</code> 筛选
        </p>
      )}

      {listQuery.isPending ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-28 w-full rounded-2xl" />
          ))}
        </div>
      ) : listQuery.isError ? (
        <Card className="p-6 text-sm text-destructive">加载失败，请稍后重试。</Card>
      ) : items.length === 0 ? (
        <Card className="flex flex-col items-center gap-2 px-4 py-16 text-center">
          <div className="flex size-12 items-center justify-center rounded-2xl bg-muted">
            <ShieldOffIcon className="size-6 text-muted-foreground" />
          </div>
          <p className="text-sm text-muted-foreground">暂无授权记录</p>
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {items.map((g, i) => (
            <AdminGrantCard
              key={g.id}
              grant={g}
              index={i}
              busy={revokeMutation.isPending}
              onRevoke={async () => {
                const ok = await ask({
                  title: `撤销该授权？`,
                  description: `“${g.client_name}”将立即失去对 ${g.username || `用户 #${g.user_id}`} 账号的访问权限，已签发的令牌全部作废。`,
                  tone: "destructive",
                })
                if (ok) revokeMutation.mutate(g.id)
              }}
            />
          ))}
        </div>
      )}
    </div>
  )
}

function AdminGrantCard({
  grant,
  index,
  busy,
  onRevoke,
}: {
  grant: OAuthGrant
  index: number
  busy: boolean
  onRevoke: () => void
}) {
  const expiry = grantExpiry(grant.expires_at)
  return (
    <Card
      style={{ animationDelay: `${Math.min(index, 12) * 40}ms` }}
      className="flex flex-col gap-3 p-4 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-2 sm:flex-row sm:items-start"
    >
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-semibold">{grant.client_name}</span>
          <span className="text-muted-foreground">·</span>
          <span className="inline-flex items-center gap-1 text-sm text-muted-foreground">
            <UserIcon className="size-3.5" />
            {grant.user_nickname || grant.username || `用户 #${grant.user_id}`}
          </span>
        </div>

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

        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground tabular-nums">
          <span className={expiry.expired ? "text-amber-600 dark:text-amber-400" : ""}>
            {expiry.text}
          </span>
          <span>{grant.active_token_count} 个有效令牌</span>
          {grant.last_used_at && (
            <span>
              最近使用 {dayjs(grant.last_used_at).format("YYYY-MM-DD HH:mm")}
            </span>
          )}
        </div>
      </div>

      <div className="flex shrink-0 items-center gap-1.5">
        {grant.status === 1 && (
          <Button
            variant="outline"
            size="sm"
            asChild
            className="active:scale-[0.96]"
          >
            <Link to={`/owner/oauth/data-preview/${grant.id}`}>
              <ScanEyeIcon data-icon="inline-start" />
              预览数据
            </Link>
          </Button>
        )}
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          onClick={onRevoke}
          className="text-destructive hover:bg-destructive/5 hover:text-destructive active:scale-[0.96]"
        >
          <ShieldOffIcon data-icon="inline-start" />
          撤销授权
        </Button>
      </div>
    </Card>
  )
}
