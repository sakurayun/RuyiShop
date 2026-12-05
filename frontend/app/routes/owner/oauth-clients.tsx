import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "react-router"
import {
  CopyIcon,
  KeyRoundIcon,
  PackageIcon,
  PencilIcon,
  ShieldCheckIcon,
  Trash2Icon,
  UsersIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { useConfirm } from "~/components/confirm-dialog"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { OAuthClientForm } from "~/components/owner/oauth-client-form"
import { ApiError } from "~/lib/api"
import { oauthApi, oauthClientStatus, type OAuthClient } from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"

function errMsg(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback
}

export default function OAuthClientsPage() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const { open, close } = useRightPanel()

  const listQuery = useQuery({
    queryKey: queryKeys.oauth.clients(),
    queryFn: () => oauthApi.listClients(),
  })

  const items = listQuery.data?.items ?? []

  const deleteMutation = useMutation({
    mutationFn: (id: number) => oauthApi.deleteClient(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.oauth.all })
      toast.success("应用已删除")
    },
    onError: (e) => toast.error(errMsg(e, "删除失败")),
  })

  const handleEdit = (c: OAuthClient) =>
    open({
      title: `编辑 · ${c.name}`,
      content: <OAuthClientForm client={c} onDone={close} />,
    })

  const copyClientID = async (v: string) => {
    try {
      await navigator.clipboard.writeText(v)
      toast.success("Client ID 已复制")
    } catch {
      toast.error("复制失败")
    }
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            OAuth · 应用
          </h1>
          <p className="text-sm text-pretty text-muted-foreground">
            总览已绑定应用程序商品的客户端。设备上限、默认发放和回调请到对应商品详情「登录与授权」配置，不能在此空白新建。
          </p>
        </div>
      </header>

      {listQuery.isPending ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-32 w-full rounded-2xl" />
          ))}
        </div>
      ) : listQuery.isError ? (
        <Card className="p-6 text-sm text-destructive">
          加载失败，请稍后重试。
        </Card>
      ) : items.length === 0 ? (
        <Card className="flex flex-col items-center gap-3 px-4 py-16 text-center">
          <div className="flex size-12 items-center justify-center rounded-2xl bg-muted">
            <KeyRoundIcon className="size-6 text-muted-foreground" />
          </div>
          <p className="text-sm text-muted-foreground">还没有任何 OAuth 应用</p>
          <p className="max-w-sm text-xs text-pretty text-muted-foreground">
            请到应用程序分类商品详情的「登录与授权」创建客户端。
          </p>
          <Button variant="outline" size="sm" asChild className="active:scale-[0.96]">
            <Link to="/owner/mall/products">
              <PackageIcon data-icon="inline-start" />
              前往商品列表
            </Link>
          </Button>
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {items.map((c, i) => {
            const enabled = c.status === oauthClientStatus.enabled
            return (
              <Card
                key={c.id}
                style={{ animationDelay: `${Math.min(i, 12) * 40}ms` }}
                className="flex flex-col gap-4 p-4 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-2 sm:flex-row sm:items-start"
              >
                <ClientLogo name={c.name} logoUrl={c.logo_url} />

                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="truncate font-semibold">{c.name}</h2>
                    <span
                      className={
                        enabled
                          ? "inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-600 dark:text-emerald-400"
                          : "inline-flex items-center gap-1 rounded-full bg-muted px-2 py-0.5 text-[11px] font-medium text-muted-foreground"
                      }
                    >
                      <span
                        className={
                          enabled
                            ? "size-1.5 rounded-full bg-emerald-500"
                            : "size-1.5 rounded-full bg-muted-foreground/50"
                        }
                      />
                      {enabled ? "启用中" : "已停用"}
                    </span>
                  </div>

                  {c.description && (
                    <p className="line-clamp-2 text-sm text-pretty text-muted-foreground">
                      {c.description}
                    </p>
                  )}

                  <button
                    type="button"
                    onClick={() => copyClientID(c.client_id)}
                    className="flex w-fit items-center gap-1.5 rounded-lg bg-muted px-2 py-1 font-mono text-xs text-muted-foreground transition-colors hover:text-foreground active:scale-[0.97]"
                    title="复制 Client ID"
                  >
                    {c.client_id}
                    <CopyIcon className="size-3" />
                  </button>

                  <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
                    <span className="inline-flex items-center gap-1">
                      <ShieldCheckIcon className="size-3.5" />
                      {c.scope_codes.length} 个权限节点
                    </span>
                    <span className="inline-flex items-center gap-1 tabular-nums">
                      <UsersIcon className="size-3.5" />
                      {c.grant_count} 位用户已授权
                    </span>
                    {c.product_id ? (
                      <Link
                        to={`/owner/mall/products/${c.product_id}`}
                        className="inline-flex items-center gap-1 text-foreground/80 hover:text-foreground"
                      >
                        <PackageIcon className="size-3.5" />
                        {c.product_name || "商品详情"}
                      </Link>
                    ) : (
                      <span className="text-destructive">未绑定商品</span>
                    )}
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1.5 sm:flex-col sm:items-end">
                  <Button
                    variant="outline"
                    size="sm"
                    asChild
                    className="active:scale-[0.96]"
                  >
                    <Link to={`/owner/oauth/grants?client=${c.client_id}`}>
                      <UsersIcon data-icon="inline-start" />
                      授权记录
                    </Link>
                  </Button>
                  <div className="flex items-center gap-1.5">
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label="编辑应用"
                      className="text-muted-foreground hover:text-foreground active:scale-[0.92]"
                      onClick={() => handleEdit(c)}
                    >
                      <PencilIcon />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label="删除应用"
                      disabled={deleteMutation.isPending}
                      className="text-muted-foreground hover:text-destructive active:scale-[0.92]"
                      onClick={async () => {
                        const ok = await ask({
                          title: `删除应用“${c.name}”？`,
                          description:
                            "删除后，所有用户对该应用的授权与令牌将立即失效，且不可恢复。",
                          tone: "destructive",
                        })
                        if (ok) deleteMutation.mutate(c.id)
                      }}
                    >
                      <Trash2Icon />
                    </Button>
                  </div>
                </div>
              </Card>
            )
          })}
        </div>
      )}
    </div>
  )
}

/** ClientLogo 应用 Logo；无图时回退到名称首字。 */
function ClientLogo({ name, logoUrl }: { name: string; logoUrl: string }) {
  const [broken, setBroken] = React.useState(false)
  if (logoUrl && !broken) {
    return (
      <img
        src={logoUrl}
        alt={name}
        onError={() => setBroken(true)}
        className="size-12 shrink-0 rounded-2xl object-cover ring-1 ring-foreground/10"
      />
    )
  }
  return (
    <div className="flex size-12 shrink-0 items-center justify-center rounded-2xl bg-primary/10 text-lg font-semibold text-primary ring-1 ring-foreground/10">
      {name.trim().charAt(0).toUpperCase() || "?"}
    </div>
  )
}
