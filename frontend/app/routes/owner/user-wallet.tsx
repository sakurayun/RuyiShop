import * as React from "react"
import { Link, useParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  ArrowUpRightIcon,
  CalendarClockIcon,
  CopyIcon,
  GiftIcon,
  HourglassIcon,
  PlusIcon,
  RefreshCcwIcon,
  WalletIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { useConfirm } from "~/components/confirm-dialog"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Skeleton } from "~/components/ui/skeleton"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { ApiError } from "~/lib/api"
import {
  currencyApi,
  type AdminAdjustInput,
  type BalanceView,
  type CurrencyLedger,
  type PendingPointsView,
  type PointBatchView,
} from "~/lib/api/mall"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { currencyLabel, formatAmount } from "~/lib/currency"

const POINT_CODE = "points"
const PAGE_SIZE = 20

const KIND_OPTIONS = [
  { value: "", label: "全部" },
  { value: "recharge", label: "充值/赠送" },
  { value: "spend", label: "消费" },
  { value: "freeze", label: "冻结" },
  { value: "unfreeze", label: "解冻" },
  { value: "settle", label: "结算" },
  { value: "refund", label: "退款" },
  { value: "adjust", label: "调账" },
  { value: "expire", label: "到期回收" },
] as const

function kindLabel(kind: string): string {
  return KIND_OPTIONS.find((o) => o.value === kind)?.label ?? kind
}

export default function UserWalletPage() {
  const { id } = useParams()
  const userID = Number(id)
  const qc = useQueryClient()
  const { open, close } = useRightPanel()

  const summaryQuery = useQuery({
    queryKey: queryKeys.userWallet.summary(userID),
    queryFn: () => currencyApi.adminUserSummary(userID),
    enabled: Number.isFinite(userID) && userID > 0,
  })

  const [currencyFilter, setCurrencyFilter] = React.useState<string>("")
  const [kindFilter, setKindFilter] = React.useState<string>("")
  const [page, setPage] = React.useState(1)

  const ledgerQuery = useQuery({
    queryKey: queryKeys.userWallet.ledger(userID, {
      currency_code: currencyFilter,
      kind: kindFilter,
      page,
    }),
    queryFn: () =>
      currencyApi.adminUserLedger(userID, {
        currency_code: currencyFilter || undefined,
        kind: kindFilter || undefined,
        page,
        size: PAGE_SIZE,
      }),
    enabled: Number.isFinite(userID) && userID > 0,
    placeholderData: (prev) => prev,
  })

  const batchesQuery = useQuery({
    queryKey: queryKeys.userWallet.batches(userID, { status: "active" }),
    queryFn: () =>
      currencyApi.adminUserBatches(userID, { status: "active", size: 50 }),
    enabled: Number.isFinite(userID) && userID > 0,
  })

  const sweepMutation = useMutation({
    mutationFn: () => currencyApi.adminRunPointExpireSweep(),
    onSuccess: (res) => {
      toast.success(
        `已回收 ${res.batches_expired} 批，金额 ${res.amount_reclaim}`,
      )
      qc.invalidateQueries({ queryKey: queryKeys.userWallet.all })
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "回收失败"),
  })

  const refresh = () => {
    qc.invalidateQueries({ queryKey: queryKeys.userWallet.all })
  }

  const openAdjust = (initial?: { currency_code: string }) => {
    const balances = summaryQuery.data?.balances ?? []
    open({
      title: "调整用户余额",
      content: (
        <AdjustForm
          userID={userID}
          balances={balances}
          initialCurrency={initial?.currency_code}
          onDone={() => {
            close()
            refresh()
          }}
        />
      ),
    })
  }

  if (!Number.isFinite(userID) || userID <= 0) {
    return (
      <div className="p-6 text-sm text-muted-foreground">无效的用户 ID</div>
    )
  }

  const data = summaryQuery.data
  const user = data?.user
  const balances = data?.balances ?? []
  const pendingClaim = data?.pending_claim
  const pendingAllocate = data?.pending_allocate
  const hasPending =
    (pendingClaim && Number(pendingClaim.amount) > 0) ||
    (pendingAllocate && Number(pendingAllocate.amount) > 0)

  return (
    <div className="flex flex-col gap-6 p-6">
      <div>
        <Button variant="ghost" size="sm" asChild>
          <Link to="/owner/users">
            <ArrowLeftIcon /> 返回用户列表
          </Link>
        </Button>
      </div>

      {/* 用户身份卡片 */}
      <Card className="p-5">
        {summaryQuery.isPending || !user ? (
          <div className="flex items-center gap-4">
            <Skeleton className="size-16 rounded-full" />
            <div className="flex-1 space-y-2">
              <Skeleton className="h-5 w-32" />
              <Skeleton className="h-4 w-48" />
            </div>
          </div>
        ) : (
          <div className="flex flex-wrap items-start gap-4">
            <Avatar size="lg" className="size-16">
              {user.avatar && (
                <AvatarImage
                  src={resolveFileUrl(user.avatar) ?? user.avatar}
                  alt={user.nickname || user.username}
                />
              )}
              <AvatarFallback>
                {(user.nickname || user.username || "?")
                  .slice(0, 1)
                  .toUpperCase()}
              </AvatarFallback>
            </Avatar>
            <div className="flex flex-1 flex-col gap-1.5">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-xl font-semibold">
                  {user.nickname || user.username}
                </h1>
                <Badge variant="secondary">@{user.username}</Badge>
                {user.status === 1 ? (
                  <Badge>正常</Badge>
                ) : (
                  <Badge variant="outline">已禁用</Badge>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
                <span>邮箱：{user.email || "—"}</span>
                <CopyableUid biliUid={user.bili_uid} />
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Button
                variant="outline"
                size="sm"
                onClick={() => sweepMutation.mutate()}
                disabled={sweepMutation.isPending}
              >
                <CalendarClockIcon />
                回收过期积分
              </Button>
              <Button onClick={() => openAdjust()}>
                <PlusIcon /> 调账
              </Button>
            </div>
          </div>
        )}
      </Card>

      {/* 未到账积分（B 站体系）：只在两者之一有值时显示，避免对非 B 站用户产生噪音 */}
      {(summaryQuery.isPending || hasPending) && (
        <section className="flex flex-col gap-3">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold">未到账积分</h2>
            <span className="text-xs text-muted-foreground">
              来自 B 站直播收益结算
            </span>
          </div>
          {summaryQuery.isPending ? (
            <div className="grid gap-3 md:grid-cols-2">
              <Skeleton className="h-28 rounded-xl" />
              <Skeleton className="h-28 rounded-xl" />
            </div>
          ) : (
            <div className="grid gap-3 md:grid-cols-2">
              <PendingPointsCard
                kind="claim"
                view={pendingClaim}
                hasBiliUid={!!user?.bili_uid}
              />
              <PendingPointsCard kind="allocate" view={pendingAllocate} />
            </div>
          )}
        </section>
      )}

      {/* 余额卡片组 */}
      <section className="flex flex-col gap-3">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold">币种余额</h2>
          <Button
            variant="ghost"
            size="sm"
            onClick={refresh}
            disabled={summaryQuery.isFetching}
          >
            <RefreshCcwIcon /> 刷新
          </Button>
        </div>
        {summaryQuery.isPending ? (
          <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
            {[1, 2, 3].map((i) => (
              <Skeleton key={i} className="h-28 rounded-xl" />
            ))}
          </div>
        ) : balances.length === 0 ? (
          <Card className="p-6 text-center text-sm text-muted-foreground">
            还没有任何币种余额
          </Card>
        ) : (
          <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
            {balances.map((b) => (
              <BalanceCard
                key={b.currency_id}
                view={b}
                onAdjust={() => openAdjust({ currency_code: b.currency_code })}
              />
            ))}
          </div>
        )}
      </section>

      {/* 积分批次（仅在有 active 批次时显示） */}
      {batchesQuery.data && (batchesQuery.data.items?.length ?? 0) > 0 && (
        <section className="flex flex-col gap-3">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold">
              积分批次 · 仅显示有效中
            </h2>
            <span className="text-xs text-muted-foreground tabular-nums">
              共 {batchesQuery.data.total ?? batchesQuery.data.items?.length ?? 0} 条
            </span>
          </div>
          <Card className="p-0 overflow-hidden">
            <table className="w-full text-sm">
              <thead className="border-b bg-muted/40 text-xs text-muted-foreground">
                <tr>
                  <th className="px-3 py-2 text-left font-medium">发放</th>
                  <th className="px-3 py-2 text-right font-medium">原额度</th>
                  <th className="px-3 py-2 text-right font-medium">剩余</th>
                  <th className="px-3 py-2 text-left font-medium">过期</th>
                  <th className="px-3 py-2 text-left font-medium">来源</th>
                  <th className="px-3 py-2 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody>
                {batchesQuery.data.items?.map((b) => (
                  <BatchRow key={b.id} b={b} userID={userID} />
                ))}
              </tbody>
            </table>
          </Card>
        </section>
      )}

      {/* 流水 */}
      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <h2 className="text-sm font-semibold">余额流水</h2>
          <div className="flex flex-wrap items-center gap-2">
            <Select
              value={currencyFilter || "__all__"}
              onValueChange={(v) => {
                setCurrencyFilter(v === "__all__" ? "" : v)
                setPage(1)
              }}
            >
              <SelectTrigger className="h-8 w-32">
                <SelectValue placeholder="币种" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__all__">全部币种</SelectItem>
                {balances.map((b) => (
                  <SelectItem key={b.currency_code} value={b.currency_code}>
                    {b.currency_name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select
              value={kindFilter || "__all__"}
              onValueChange={(v) => {
                setKindFilter(v === "__all__" ? "" : v)
                setPage(1)
              }}
            >
              <SelectTrigger className="h-8 w-36">
                <SelectValue placeholder="类型" />
              </SelectTrigger>
              <SelectContent>
                {KIND_OPTIONS.map((o) => (
                  <SelectItem key={o.value} value={o.value || "__all__"}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <Card className="p-0 overflow-hidden">
          <table className="w-full text-sm">
            <thead className="border-b bg-muted/40 text-xs text-muted-foreground">
              <tr>
                <th className="px-3 py-2 text-left font-medium">时间</th>
                <th className="px-3 py-2 text-left font-medium">类型</th>
                <th className="px-3 py-2 text-right font-medium">变动</th>
                <th className="px-3 py-2 text-right font-medium">余额后</th>
                <th className="px-3 py-2 text-left font-medium">来源</th>
                <th className="px-3 py-2 text-left font-medium">备注</th>
              </tr>
            </thead>
            <tbody>
              {ledgerQuery.isPending ? (
                <tr>
                  <td colSpan={6} className="px-3 py-6 text-center text-muted-foreground">
                    加载中…
                  </td>
                </tr>
              ) : (ledgerQuery.data?.items ?? []).length === 0 ? (
                <tr>
                  <td colSpan={6} className="px-3 py-6 text-center text-muted-foreground">
                    暂无流水
                  </td>
                </tr>
              ) : (
                ledgerQuery.data!.items.map((l) => (
                  <LedgerRow
                    key={l.id}
                    l={l}
                    currencyCode={currencyCodeOf(l, balances)}
                  />
                ))
              )}
            </tbody>
          </table>
          {ledgerQuery.data && ledgerQuery.data.total > PAGE_SIZE && (
            <div className="flex items-center justify-between border-t px-3 py-2 text-xs text-muted-foreground">
              <span>
                共 {ledgerQuery.data.total} 条 · 第 {page} /{" "}
                {Math.max(1, Math.ceil(ledgerQuery.data.total / PAGE_SIZE))} 页
              </span>
              <div className="flex items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  disabled={page <= 1}
                  onClick={() => setPage((p) => p - 1)}
                >
                  上一页
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={
                    page >= Math.ceil(ledgerQuery.data.total / PAGE_SIZE)
                  }
                  onClick={() => setPage((p) => p + 1)}
                >
                  下一页
                </Button>
              </div>
            </div>
          )}
        </Card>
      </section>
    </div>
  )
}

function CopyableUid({ biliUid }: { biliUid?: string }) {
  if (!biliUid) {
    return <span>B 站 UID：—</span>
  }
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(biliUid)
      toast.success("已复制 UID")
    } catch {
      toast.error("复制失败")
    }
  }
  return (
    <span className="inline-flex items-center gap-1">
      B 站 UID：<span className="font-medium tabular-nums">{biliUid}</span>
      <button
        type="button"
        onClick={copy}
        className="inline-flex size-5 items-center justify-center rounded hover:bg-muted text-muted-foreground hover:text-foreground"
        aria-label="复制 UID"
      >
        <CopyIcon className="size-3.5" />
      </button>
    </span>
  )
}

function BalanceCard({
  view,
  onAdjust,
}: {
  view: BalanceView
  onAdjust: () => void
}) {
  const isPoint = view.currency_code === POINT_CODE
  return (
    <Card className="flex flex-col gap-3 p-4">
      <div className="flex items-start justify-between gap-2">
        <div className="flex items-center gap-2">
          <WalletIcon className="size-4 text-muted-foreground" />
          <span className="text-sm font-medium">{view.currency_name}</span>
          <Badge variant="outline" className="text-[10px]">
            {currencyLabel(view.currency_code)}
          </Badge>
        </div>
        <Button variant="ghost" size="sm" onClick={onAdjust}>
          调账
        </Button>
      </div>
      <div className="flex items-baseline gap-1.5">
        <span className="text-2xl font-semibold tabular-nums tracking-tight">
          {formatAmount(view.balance)}
        </span>
        <span className="text-sm text-muted-foreground">{view.symbol}</span>
      </div>
      {Number(view.frozen) > 0 && (
        <div className="text-xs text-muted-foreground tabular-nums">
          冻结 · {formatAmount(view.frozen)}
        </div>
      )}
      {isPoint && view.expiring_soon && (
        <div className="rounded-md bg-amber-500/[0.08] px-2.5 py-1.5 text-xs text-amber-700 dark:text-amber-400">
          近 30 天到期：
          <span className="font-medium tabular-nums">
            {formatAmount(view.expiring_soon.amount)}
          </span>
          {view.expiring_soon.expires_at && (
            <span className="ml-1 text-amber-700/70 dark:text-amber-400/70">
              · {formatDate(view.expiring_soon.expires_at)}
            </span>
          )}
        </div>
      )}
    </Card>
  )
}

// 未到账积分卡片：claim = 用户 bili_uid 上挂着的待领取（用户主动来领即到账）
//                  allocate = 周期里已匹配但管理员未发放（管理员一发就到账）
function PendingPointsCard({
  kind,
  view,
  hasBiliUid,
}: {
  kind: "claim" | "allocate"
  view: PendingPointsView | undefined
  hasBiliUid?: boolean
}) {
  const amount = view?.amount ?? "0"
  const count = view?.count ?? 0
  const isZero = Number(amount) <= 0

  const meta =
    kind === "claim"
      ? {
          title: "待领取积分",
          icon: GiftIcon,
          accent:
            "from-violet-500/[0.08] to-violet-500/[0.02] text-violet-600 dark:text-violet-400",
          ring: "ring-violet-500/15",
          desc: hasBiliUid
            ? "已匹配该用户 B 站 UID，等待用户主动来领取"
            : "用户尚未绑定 B 站 UID，无法显示对应待领取额度",
          tag: count > 0 ? `${count} 笔挂起` : "暂无挂起",
          linkLabel: "查看周期与待领取池",
        }
      : {
          title: "待分配积分",
          icon: HourglassIcon,
          accent:
            "from-amber-500/[0.08] to-amber-500/[0.02] text-amber-600 dark:text-amber-400",
          ring: "ring-amber-500/15",
          desc: "已在 B 站收益周期内匹配到该用户，等待管理员点击发放",
          tag: count > 0 ? `涉及 ${count} 个周期` : "暂无待分配",
          linkLabel: "去发放",
        }

  const Icon = meta.icon
  const showLink = !isZero

  return (
    <Card
      className={cn(
        "relative flex flex-col gap-3 overflow-hidden p-4 ring-1",
        meta.ring,
      )}
    >
      <div
        className={cn(
          "pointer-events-none absolute inset-0 bg-gradient-to-br",
          meta.accent.split(" ").slice(0, 2).join(" "),
        )}
        aria-hidden
      />
      <div className="relative flex items-start justify-between gap-2">
        <div className="flex items-center gap-2">
          <span
            className={cn(
              "flex size-7 items-center justify-center rounded-full bg-background/60 backdrop-blur",
              meta.accent.split(" ").slice(2).join(" "),
            )}
          >
            <Icon className="size-3.5" />
          </span>
          <span className="text-sm font-medium">{meta.title}</span>
        </div>
        <Badge variant="outline" className="text-[10px] backdrop-blur">
          {meta.tag}
        </Badge>
      </div>
      <div className="relative flex items-baseline gap-1.5">
        <span
          className={cn(
            "text-2xl font-semibold tabular-nums tracking-tight",
            isZero && "text-muted-foreground/60",
          )}
        >
          {formatAmount(amount)}
        </span>
        <span className="text-sm text-muted-foreground">积分</span>
      </div>
      <div className="relative flex items-end justify-between gap-2">
        <div className="text-xs text-muted-foreground">{meta.desc}</div>
        {showLink && (
          <Link
            to="/owner/bili/payout-cycles"
            className={cn(
              "inline-flex shrink-0 items-center gap-0.5 self-end text-xs font-medium hover:underline underline-offset-4",
              meta.accent.split(" ").slice(2).join(" "),
            )}
          >
            {meta.linkLabel}
            <ArrowUpRightIcon className="size-3" />
          </Link>
        )}
      </div>
    </Card>
  )
}

function BatchRow({ b, userID }: { b: PointBatchView; userID: number }) {
  const exp = b.expires_at ? new Date(b.expires_at) : null
  const soon = exp ? exp.getTime() - Date.now() < 30 * 24 * 3600 * 1000 : false
  const ask = useConfirm()
  const qc = useQueryClient()
  const expireMu = useMutation({
    mutationFn: () => currencyApi.adminExpirePointBatch(b.id),
    onSuccess: () => {
      toast.success("已过期该批次")
      qc.invalidateQueries({ queryKey: queryKeys.userWallet.all })
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "过期失败"),
  })
  const isActive = b.status === "active"
  return (
    <tr className="border-b last:border-b-0 text-sm">
      <td className="px-3 py-2 text-muted-foreground tabular-nums">
        {formatDate(b.granted_at)}
      </td>
      <td className="px-3 py-2 text-right tabular-nums">{formatAmount(b.granted_amount)}</td>
      <td className="px-3 py-2 text-right font-medium tabular-nums">
        {formatAmount(b.remaining_amount)}
      </td>
      <td className="px-3 py-2">
        {exp ? (
          <span
            className={cn(
              "tabular-nums",
              soon && "text-amber-600 dark:text-amber-400",
            )}
          >
            {formatDate(b.expires_at!)}
          </span>
        ) : (
          <span className="text-muted-foreground">永久</span>
        )}
      </td>
      <td className="px-3 py-2 text-xs text-muted-foreground">
        {b.source_ref_type ? `${b.source_ref_type}/${b.source_ref_id}` : "—"}
      </td>
      <td className="px-3 py-2 text-right">
        {isActive ? (
          <Button
            size="sm"
            variant="ghost"
            className="h-7 text-rose-600 hover:bg-rose-50 hover:text-rose-700 dark:hover:bg-rose-500/10"
            disabled={expireMu.isPending}
            onClick={async () => {
              const ok = await ask({
                title: "立即过期此批次？",
                description: `用户 #${userID} 的剩余 ${formatAmount(b.remaining_amount)} 将被回收，写入一条 expire 流水。此操作无法撤销。`,
                tone: "destructive",
                confirmText: "立即过期",
              })
              if (ok) expireMu.mutate()
            }}
          >
            过期
          </Button>
        ) : (
          <span className="text-xs text-muted-foreground">—</span>
        )}
      </td>
    </tr>
  )
}

function LedgerRow({
  l,
  currencyCode,
}: {
  l: CurrencyLedger
  currencyCode: string
}) {
  const change = Number(l.change)
  const positive = change > 0
  const negative = change < 0
  return (
    <tr className="border-b last:border-b-0">
      <td className="px-3 py-2 text-xs text-muted-foreground tabular-nums">
        {formatDateTime(l.created_at)}
      </td>
      <td className="px-3 py-2">
        <Badge variant="outline" className="text-[10px]">
          {kindLabel(l.kind)}
        </Badge>
      </td>
      <td
        className={cn(
          "px-3 py-2 text-right tabular-nums",
          positive && "text-emerald-600",
          negative && "text-rose-600",
        )}
      >
        {positive ? "+" : ""}
        {formatAmount(l.change)} {currencyLabel(currencyCode)}
      </td>
      <td className="px-3 py-2 text-right tabular-nums text-muted-foreground">
        {formatAmount(l.balance_after)}
      </td>
      <td className="px-3 py-2 text-xs text-muted-foreground">
        {l.ref_type === "order" ? (
          <Link
            to={`/owner/mall/orders/${l.ref_id}`}
            className="text-foreground hover:underline"
          >
            订单 {l.ref_id}
          </Link>
        ) : (
          `${l.ref_type}/${l.ref_id}`
        )}
      </td>
      <td className="px-3 py-2 text-xs text-muted-foreground">
        {l.memo || "—"}
      </td>
    </tr>
  )
}

function currencyCodeOf(l: CurrencyLedger, balances: BalanceView[]): string {
  return (
    balances.find((b) => b.currency_id === l.currency_id)?.currency_code ?? ""
  )
}

function formatDate(s: string): string {
  try {
    return new Date(s).toLocaleDateString()
  } catch {
    return s
  }
}
function formatDateTime(s: string): string {
  try {
    return new Date(s).toLocaleString()
  } catch {
    return s
  }
}

// =============================== Adjust Form ===============================

function AdjustForm({
  userID,
  balances,
  initialCurrency,
  onDone,
}: {
  userID: number
  balances: BalanceView[]
  initialCurrency?: string
  onDone: () => void
}) {
  const [currencyCode, setCurrencyCode] = React.useState<string>(
    initialCurrency || balances[0]?.currency_code || POINT_CODE,
  )
  const [change, setChange] = React.useState<string>("")
  const [memo, setMemo] = React.useState<string>("")
  const [validityDays, setValidityDays] = React.useState<string>("365")
  const [error, setError] = React.useState<string | null>(null)

  const isPoint = currencyCode === POINT_CODE
  const isPositive = Number(change) > 0

  const mutation = useMutation({
    mutationFn: (body: AdminAdjustInput) =>
      currencyApi.adminAdjustBalance(userID, body),
    onSuccess: () => {
      toast.success("调账成功")
      onDone()
    },
    onError: (e) => {
      const msg = e instanceof ApiError ? e.message : "调账失败"
      setError(msg)
      toast.error(msg)
    },
  })

  const runSubmit = () => {
    setError(null)
    if (!currencyCode) {
      setError("请选择币种")
      return
    }
    const trimmed = change.trim()
    const n = Number(trimmed)
    if (!trimmed || !Number.isFinite(n) || n === 0) {
      setError("变动数额必须是非零数字")
      return
    }
    const body: AdminAdjustInput = {
      currency_code: currencyCode,
      change: trimmed,
      memo: memo.trim() || undefined,
    }
    if (isPoint && isPositive) {
      const d = parseInt(validityDays, 10)
      if (Number.isFinite(d) && d > 0) {
        body.validity_days = d
      }
    }
    mutation.mutate(body)
  }

  const onFormSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    runSubmit()
  }

  return (
    <form
      id="balance-adjust-form"
      className="flex flex-col gap-6"
      onSubmit={onFormSubmit}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>币种</FieldLabel>
          <Select value={currencyCode} onValueChange={setCurrencyCode}>
            <SelectTrigger>
              <SelectValue placeholder="选择币种" />
            </SelectTrigger>
            <SelectContent>
              {balances.map((b) => (
                <SelectItem key={b.currency_code} value={b.currency_code}>
                  {b.currency_name}（{b.currency_code}）· 当前 {formatAmount(b.balance)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel htmlFor="change">变动数额</FieldLabel>
          <Input
            id="change"
            value={change}
            onChange={(e) => setChange(e.target.value)}
            placeholder="正数发放 / 负数扣减"
            inputMode="decimal"
          />
          <FieldDescription>
            正数表示给用户增加；负数表示扣减。
          </FieldDescription>
        </Field>
        {isPoint && isPositive && (
          <Field>
            <FieldLabel htmlFor="validity">有效期（天）</FieldLabel>
            <Input
              id="validity"
              value={validityDays}
              onChange={(e) => setValidityDays(e.target.value)}
              inputMode="numeric"
              placeholder="留空则按币种默认"
            />
            <FieldDescription>
              该批次将在 N 天后过期；消费时按近过期优先扣减。
            </FieldDescription>
          </Field>
        )}
        <Field>
          <FieldLabel htmlFor="memo">备注</FieldLabel>
          <Input
            id="memo"
            value={memo}
            onChange={(e) => setMemo(e.target.value)}
            placeholder="可选，例如：补偿 / 活动赠送"
          />
        </Field>
      </FieldGroup>
      {error && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">
            {error}
          </FieldDescription>
        </Field>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={mutation.isPending}
        >
          取消
        </Button>
        <Button
          type="button"
          onClick={runSubmit}
          disabled={mutation.isPending}
        >
          {mutation.isPending ? "提交中…" : "确认调账"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}
