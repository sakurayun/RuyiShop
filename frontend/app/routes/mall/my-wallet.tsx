import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import {
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  CalendarClockIcon,
  CoinsIcon,
  HourglassIcon,
  PackageIcon,
  ScrollTextIcon,
  SnowflakeIcon,
  WalletIcon,
} from "lucide-react"

import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "~/components/ui/tabs"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Skeleton } from "~/components/ui/skeleton"
import {
  currencyApi,
  type BalanceView,
  type CurrencyLedger,
  type PointBatchView,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { formatAmount } from "~/lib/currency"
import { cn } from "~/lib/utils"
import { BalanceCard } from "~/components/my-wallet"

const POINTS_CODE = "points"

// ===================== 工具 =====================

function formatDate(s: string | null | undefined, withTime = true) {
  if (!s) return "—"
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s
  const y = d.getFullYear()
  const M = String(d.getMonth() + 1).padStart(2, "0")
  const D = String(d.getDate()).padStart(2, "0")
  const h = String(d.getHours()).padStart(2, "0")
  const m = String(d.getMinutes()).padStart(2, "0")
  return withTime ? `${y}-${M}-${D} ${h}:${m}` : `${y}-${M}-${D}`
}

function daysUntil(iso: string | null): number | null {
  if (!iso) return null
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return null
  const ms = t - Date.now()
  return Math.ceil(ms / (24 * 60 * 60 * 1000))
}

const LEDGER_KIND_META: Record<
  string,
  { label: string; tone: "in" | "out" | "neutral" }
> = {
  recharge: { label: "充值", tone: "in" },
  refund: { label: "退款", tone: "in" },
  unfreeze: { label: "解冻", tone: "in" },
  spend: { label: "消费", tone: "out" },
  freeze: { label: "冻结", tone: "out" },
  settle: { label: "结算", tone: "out" },
  expire: { label: "过期", tone: "out" },
  adjust: { label: "调整", tone: "neutral" },
}

function ledgerMeta(kind: string) {
  return (
    LEDGER_KIND_META[kind] ?? {
      label: kind,
      tone: "neutral" as const,
    }
  )
}

// 根据剩余天数返回过期紧迫程度的样式
function expiryBadgeTone(days: number | null): {
  className: string
  label: string
} {
  if (days == null) return { className: "bg-muted text-muted-foreground", label: "永久" }
  if (days < 0)
    return {
      className: "bg-rose-100 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300",
      label: "已过期",
    }
  if (days <= 7)
    return {
      className: "bg-rose-100 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300",
      label: `${days} 天后过期`,
    }
  if (days <= 30)
    return {
      className: "bg-amber-100 text-amber-800 dark:bg-amber-500/15 dark:text-amber-200",
      label: `${days} 天后过期`,
    }
  return {
    className: "bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-200",
    label: `${days} 天后过期`,
  }
}

// 数字渐入动画（count-up）；尊重 prefers-reduced-motion
function useCountUp(target: number, durationMs = 600) {
  const [val, setVal] = React.useState(target)
  React.useEffect(() => {
    if (!Number.isFinite(target)) {
      setVal(0)
      return
    }
    const reduce =
      typeof window !== "undefined" &&
      window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
    if (reduce) {
      setVal(target)
      return
    }
    const start = performance.now()
    const from = 0
    let raf = 0
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / durationMs)
      const eased = 1 - Math.pow(1 - t, 3)
      setVal(from + (target - from) * eased)
      if (t < 1) raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [target, durationMs])
  return val
}

// ===================== 页面 =====================

export default function MyWalletPage() {
  const balancesQuery = useQuery({
    queryKey: queryKeys.balances.me(),
    queryFn: () => currencyApi.myBalances(),
  })

  const points = balancesQuery.data?.find((b) => b.currency_code === POINTS_CODE)

  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-6 px-4 py-8 md:py-10">
      <header className="flex items-center gap-3">
        <span className="grid size-10 place-items-center rounded-2xl bg-primary/10 text-primary">
          <WalletIcon className="size-5" />
        </span>
        <div className="flex flex-col leading-tight">
          <h1 className="text-xl font-semibold">我的钱包</h1>
          <span className="text-xs text-muted-foreground">
            全部币种余额与积分明细
          </span>
        </div>
      </header>

      {balancesQuery.isPending ? (
        <Skeleton className="h-32 w-full rounded-2xl" />
      ) : balancesQuery.isError ? (
        <div role="alert" className="text-sm text-destructive">
          余额加载失败，请重试。
          <Button variant="ghost" onClick={() => void balancesQuery.refetch()}>重试</Button>
        </div>
      ) : balancesQuery.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">暂无可用币种</p>
      ) : (
        <section aria-label="全部币种余额" className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {balancesQuery.data.map((b, index) => (
            <BalanceCard key={b.currency_id} code={b.currency_code} name={b.currency_name}
              symbol={b.symbol} balance={b.balance} frozen={b.frozen} index={index} />
          ))}
        </section>
      )}

      {points && !balancesQuery.isError && <>
      <h2 className="text-base font-semibold">积分详情</h2>
      <BalanceHero balance={points} loading={false} />

      <Tabs defaultValue="ledger" className="w-full">
        <TabsList className="w-full max-w-md">
          <TabsTrigger value="ledger" className="gap-1.5">
            <ScrollTextIcon className="size-3.5" /> 流水
          </TabsTrigger>
          <TabsTrigger value="batches" className="gap-1.5">
            <PackageIcon className="size-3.5" /> 批次
          </TabsTrigger>
          <TabsTrigger value="expiring" className="gap-1.5">
            <HourglassIcon className="size-3.5" /> 即将过期
          </TabsTrigger>
        </TabsList>

        <TabsContent
          value="ledger"
          className="mt-4 data-[state=inactive]:hidden data-[state=active]:animate-in data-[state=active]:fade-in-0 data-[state=active]:slide-in-from-bottom-1 data-[state=active]:duration-200"
        >
          <LedgerTab />
        </TabsContent>
        <TabsContent
          value="batches"
          className="mt-4 data-[state=inactive]:hidden data-[state=active]:animate-in data-[state=active]:fade-in-0 data-[state=active]:slide-in-from-bottom-1 data-[state=active]:duration-200"
        >
          <BatchesTab />
        </TabsContent>
        <TabsContent
          value="expiring"
          className="mt-4 data-[state=inactive]:hidden data-[state=active]:animate-in data-[state=active]:fade-in-0 data-[state=active]:slide-in-from-bottom-1 data-[state=active]:duration-200"
        >
          <ExpiringTab />
        </TabsContent>
      </Tabs>
      </>}
    </div>
  )
}

// ===================== Hero =====================

function BalanceHero({
  balance,
  loading,
}: {
  balance: BalanceView | undefined
  loading: boolean
}) {
  const target = Number(balance?.balance ?? 0)
  const displayed = useCountUp(target)
  // 整数余额按整数动画；带小数的余额（B站发放周期保留小数模式产生）固定 2 位
  const targetIsInt = Number.isInteger(target)
  const displayedFormatted = targetIsInt
    ? Math.round(displayed).toLocaleString("zh-CN")
    : displayed.toLocaleString("zh-CN", {
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      })
  const expiringAmount = balance?.expiring_soon?.amount
  const expiringBatches = balance?.expiring_soon?.batches ?? 0
  const expiringDate = balance?.expiring_soon?.expires_at

  return (
    <section
      className={cn(
        "relative overflow-hidden rounded-[28px] p-4 text-white shadow-lg",
        "bg-gradient-to-br from-rose-500 via-red-500 to-orange-500",
      )}
    >
      <div className="pointer-events-none absolute -right-12 -top-16 size-56 rounded-full bg-white/20 blur-3xl" />
      <div className="pointer-events-none absolute -bottom-20 -left-10 size-56 rounded-full bg-amber-300/30 blur-3xl" />

      <div className="relative flex items-start justify-between gap-4">
        <div className="flex flex-col gap-1">
          <span className="inline-flex items-center gap-1.5 text-xs font-medium uppercase tracking-wider text-white/80">
            <CoinsIcon className="size-3.5" />
            可用积分
          </span>
          {loading ? (
            <Skeleton className="mt-1 h-10 w-44 bg-white/30" />
          ) : (
            <span className="text-4xl font-semibold tabular-nums leading-tight drop-shadow-sm md:text-5xl">
              {displayedFormatted}
            </span>
          )}
          <span className="text-[11px] text-white/70">
            含发放批次合计；冻结部分仅在结算/退款时影响
          </span>
        </div>
      </div>

      <div className="relative mt-5 grid grid-cols-1 gap-3 md:grid-cols-3">
        <HeroStat
          icon={<SnowflakeIcon className="size-4" />}
          label="冻结"
          value={loading ? "…" : formatAmount(balance?.frozen ?? "0")}
          hint="正在订单 / 待结算占用"
        />
        <HeroStat
          icon={<HourglassIcon className="size-4" />}
          label="30天内将过期"
          value={
            loading
              ? "…"
              : expiringAmount
                ? `${formatAmount(expiringAmount)}`
                : "0"
          }
          hint={
            expiringBatches > 0
              ? `${expiringBatches} 批 · 最近 ${formatDate(expiringDate, false)}`
              : "暂无即将过期"
          }
          warn={expiringBatches > 0}
        />
        <HeroStat
          icon={<CalendarClockIcon className="size-4" />}
          label="币种"
          value={balance?.currency_name ?? "积分"}
          hint={`代码：${(balance?.currency_code ?? POINTS_CODE).toUpperCase()}`}
        />
      </div>
    </section>
  )
}

function HeroStat({
  icon,
  label,
  value,
  hint,
  warn,
}: {
  icon: React.ReactNode
  label: string
  value: React.ReactNode
  hint?: string
  warn?: boolean
}) {
  return (
    <div
      className={cn(
        "rounded-xl px-4 py-3 text-foreground shadow-sm transition-colors",
        // 暗色模式用半透明白色叠层在红色 hero 上得到柔和"霜面"效果
        warn
          ? "bg-amber-50 dark:bg-amber-500/15"
          : "bg-white dark:bg-white/10",
      )}
    >
      <div
        className={cn(
          "flex items-center gap-1.5 text-[11px] font-medium uppercase tracking-wide",
          warn
            ? "text-amber-700 dark:text-amber-200"
            : "text-muted-foreground dark:text-white/70",
        )}
      >
        {icon}
        {label}
      </div>
      <div
        className={cn(
          "mt-1 text-xl font-semibold tabular-nums",
          "dark:text-white",
        )}
      >
        {value}
      </div>
      {hint && (
        <div
          className={cn(
            "mt-0.5 text-[11px]",
            warn
              ? "text-amber-700/80 dark:text-amber-200/80"
              : "text-muted-foreground dark:text-white/60",
          )}
        >
          {hint}
        </div>
      )}
    </div>
  )
}

// ===================== 流水 Tab =====================

function LedgerTab() {
  const [page, setPage] = React.useState(1)
  const size = 20
  const q = { currency_code: POINTS_CODE, page, size }
  const ledgerQuery = useQuery({
    queryKey: queryKeys.balances.myLedger(q),
    queryFn: () => currencyApi.myLedger(q),
    placeholderData: (prev) => prev,
  })

  const items = ledgerQuery.data?.items ?? []
  const total = ledgerQuery.data?.total ?? 0
  const maxPage = Math.max(1, Math.ceil(total / size))

  return (
    <div className="rounded-2xl border bg-card">
      <div className="flex items-center justify-between border-b px-4 py-3">
        <h2 className="text-sm font-medium">积分流水</h2>
        <span className="text-xs text-muted-foreground tabular-nums">
          共 {total} 条
        </span>
      </div>

      <ul className="divide-y">
        {ledgerQuery.isLoading
          ? Array.from({ length: 5 }).map((_, i) => (
              <li key={i} className="flex items-center gap-3 px-4 py-3.5">
                <Skeleton className="size-8 rounded-full" />
                <div className="flex flex-1 flex-col gap-1.5">
                  <Skeleton className="h-3.5 w-1/3" />
                  <Skeleton className="h-3 w-1/4" />
                </div>
                <Skeleton className="h-4 w-16" />
              </li>
            ))
          : items.length === 0
            ? (
              <li className="px-4 py-12 text-center text-sm text-muted-foreground">
                暂无流水记录
              </li>
            )
            : items.map((row) => <LedgerRow key={row.id} row={row} />)}
      </ul>

      {total > size && (
        <div className="flex items-center justify-between gap-2 border-t px-4 py-3">
          <span className="text-xs text-muted-foreground tabular-nums">
            第 {page} / {maxPage} 页
          </span>
          <div className="flex gap-2">
            <Button
              variant="outline"
              className="h-10 px-4"
              disabled={page <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              上一页
            </Button>
            <Button
              variant="outline"
              className="h-10 px-4"
              disabled={page >= maxPage}
              onClick={() => setPage((p) => Math.min(maxPage, p + 1))}
            >
              下一页
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}

function LedgerRow({ row }: { row: CurrencyLedger }) {
  const meta = ledgerMeta(row.kind)
  const isIn = meta.tone === "in" || row.change.startsWith("+")
  const isOut = meta.tone === "out" || row.change.startsWith("-")
  const sign = isIn ? "+" : isOut ? "-" : ""
  const amount = row.change.replace(/^[+-]/, "")

  return (
    <li className="group flex items-center gap-3 px-4 py-3.5 transition-colors hover:bg-accent/30">
      <span
        className={cn(
          "grid size-9 shrink-0 place-items-center rounded-full",
          isIn && "bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300",
          isOut && "bg-rose-100 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300",
          !isIn && !isOut && "bg-muted text-muted-foreground",
        )}
      >
        {isIn ? (
          <ArrowDownIcon className="size-4" />
        ) : isOut ? (
          <ArrowUpIcon className="size-4" />
        ) : (
          <CoinsIcon className="size-4" />
        )}
      </span>
      <div className="flex min-w-0 flex-1 flex-col">
        <div className="flex items-center gap-2 text-sm">
          <span className="font-medium">{meta.label}</span>
          {row.memo && (
            <span className="truncate text-xs text-muted-foreground">
              {row.memo}
            </span>
          )}
        </div>
        <span className="text-[11px] text-muted-foreground tabular-nums">
          {formatDate(row.created_at)} · 余额 {formatAmount(row.balance_after)}
        </span>
      </div>
      <span
        className={cn(
          "text-sm font-semibold tabular-nums",
          isIn && "text-emerald-600 dark:text-emerald-400",
          isOut && "text-rose-600 dark:text-rose-400",
        )}
      >
        {sign}
        {formatAmount(amount)}
      </span>
    </li>
  )
}

// ===================== 批次 Tab =====================

function BatchesTab() {
  const [status, setStatus] = React.useState<
    "active" | "exhausted" | "expired"
  >("active")

  const q = { currency_code: POINTS_CODE, status, page: 1, size: 100 }
  const batchesQuery = useQuery({
    queryKey: queryKeys.balances.myBatches(q),
    queryFn: () => currencyApi.myPointBatches(q),
    placeholderData: (prev) => prev,
  })

  const items = batchesQuery.data?.items ?? []

  return (
    <div className="rounded-2xl border bg-card">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
        <h2 className="text-sm font-medium">积分发放记录</h2>
        <div
          role="tablist"
          aria-label="批次状态"
          className="inline-flex h-9 items-center gap-1 rounded-full bg-muted p-1 text-xs"
        >
          {(
            [
              ["active", "有效中"],
              ["exhausted", "已用完"],
              ["expired", "已过期"],
            ] as const
          ).map(([key, label]) => {
            const selected = status === key
            return (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={selected}
                onClick={() => setStatus(key)}
                className={cn(
                  "inline-flex h-7 items-center justify-center rounded-full px-3 transition-colors duration-150",
                  "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-muted",
                  selected
                    ? "bg-background text-foreground shadow-sm"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                {label}
              </button>
            )
          })}
        </div>
      </div>

      <div className="grid gap-3 p-4 md:grid-cols-2">
        {batchesQuery.isLoading ? (
          Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-28 rounded-2xl" />
          ))
        ) : items.length === 0 ? (
          <div className="col-span-full py-12 text-center text-sm text-muted-foreground">
            暂无{status === "active" ? "有效" : status === "exhausted" ? "已用完" : "已过期"}的批次
          </div>
        ) : (
          items.map((b, i) => (
            <div
              key={b.id}
              className="motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-1 motion-safe:duration-300"
              style={{ animationDelay: `${Math.min(i, 8) * 40}ms` }}
            >
              <BatchCard batch={b} />
            </div>
          ))
        )}
      </div>
    </div>
  )
}

function BatchCard({ batch }: { batch: PointBatchView }) {
  const granted = Number(batch.granted_amount || "0")
  const remaining = Number(batch.remaining_amount || "0")
  const usedPct =
    granted > 0
      ? Math.min(100, Math.max(0, ((granted - remaining) / granted) * 100))
      : 0
  const days = daysUntil(batch.expires_at)
  const tone = expiryBadgeTone(days)
  const isExpired = batch.status === "expired"
  const isExhausted = batch.status === "exhausted"

  return (
    <div
      className={cn(
        "group relative flex flex-col gap-2 rounded-2xl border bg-background p-4 transition-all duration-200",
        "hover:-translate-y-0.5 hover:shadow-md",
        isExpired && "opacity-70",
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex flex-col">
          <span className="text-[11px] uppercase tracking-wider text-muted-foreground">
            批次 #{batch.id}
          </span>
          <span className="mt-0.5 text-2xl font-semibold tabular-nums">
            {formatAmount(batch.remaining_amount)}
            <span className="ml-1 text-xs font-normal text-muted-foreground">
              / {formatAmount(batch.granted_amount)}
            </span>
          </span>
        </div>
        {batch.status === "active" ? (
          <span
            className={cn(
              "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium",
              tone.className,
            )}
          >
            {(days ?? 9999) <= 7 && <AlertTriangleIcon className="size-3" />}
            {tone.label}
          </span>
        ) : (
          <Badge variant="secondary" className="text-[11px]">
            {isExhausted ? "已用完" : isExpired ? "已过期" : batch.status}
          </Badge>
        )}
      </div>

      {/* 进度条：已用占比 */}
      <div className="h-1.5 overflow-hidden rounded-full bg-muted">
        <div
          className={cn(
            "h-full rounded-full transition-[width] duration-500",
            isExpired
              ? "bg-muted-foreground/40"
              : usedPct > 80
                ? "bg-amber-500"
                : "bg-primary",
          )}
          style={{ width: `${usedPct}%` }}
        />
      </div>

      <dl className="grid grid-cols-2 gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
        <div>
          <dt className="opacity-70">获得时间</dt>
          <dd className="text-foreground tabular-nums">
            {formatDate(batch.granted_at, false)}
          </dd>
        </div>
        <div>
          <dt className="opacity-70">过期时间</dt>
          <dd className="text-foreground tabular-nums">
            {batch.expires_at ? formatDate(batch.expires_at, false) : "永久"}
          </dd>
        </div>
        {batch.memo && (
          <div className="col-span-2">
            <dt className="opacity-70">备注</dt>
            <dd className="truncate text-foreground">{batch.memo}</dd>
          </div>
        )}
      </dl>
    </div>
  )
}

// ===================== 即将过期 Tab =====================

function ExpiringTab() {
  const q = { currency_code: POINTS_CODE, days: 30 }
  const expQuery = useQuery({
    queryKey: queryKeys.balances.myExpiring(q),
    queryFn: () => currencyApi.myExpiringSoon(q),
  })

  const summary = expQuery.data?.summary
  const batches = expQuery.data?.batches ?? []

  return (
    <div className="rounded-2xl border bg-card">
      <div className="flex items-center justify-between border-b px-4 py-3">
        <h2 className="text-sm font-medium">未来 30 天即将过期</h2>
        {summary && (
          <span className="inline-flex items-center gap-1.5 rounded-full bg-amber-100 px-2.5 py-1 text-[11px] font-medium text-amber-800 dark:bg-amber-500/15 dark:text-amber-200">
            <HourglassIcon className="size-3" />
            合计 {formatAmount(summary.amount)} · {summary.batches} 批
          </span>
        )}
      </div>

      {expQuery.isLoading ? (
        <div className="space-y-3 p-4">
          <Skeleton className="h-16 rounded-xl" />
          <Skeleton className="h-16 rounded-xl" />
        </div>
      ) : batches.length === 0 ? (
        <div className="flex flex-col items-center gap-2 px-4 py-14 text-center">
          <span className="grid size-10 place-items-center rounded-full bg-emerald-100 text-emerald-600 dark:bg-emerald-500/15 dark:text-emerald-300">
            <CoinsIcon className="size-5" />
          </span>
          <span className="text-sm font-medium">30 天内无积分即将过期</span>
          <span className="text-xs text-muted-foreground">过期后将无法使用！</span>
        </div>
      ) : (
        <ul className="relative divide-y">
          {batches.map((b, i) => {
            const days = daysUntil(b.expires_at)
            const tone = expiryBadgeTone(days)
            return (
              <li
                key={b.id}
                className="flex items-center gap-4 px-4 py-3.5 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-1 motion-safe:duration-300"
                style={{ animationDelay: `${Math.min(i, 8) * 35}ms` }}
              >
                <span
                  className={cn(
                    "grid size-10 shrink-0 place-items-center rounded-full",
                    tone.className,
                  )}
                >
                  <CalendarClockIcon className="size-4" />
                </span>
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="text-sm font-medium tabular-nums">
                    {formatAmount(b.remaining_amount)} 积分将于{" "}
                    {formatDate(b.expires_at, false)} 过期
                  </span>
                  <span className="text-[11px] text-muted-foreground tabular-nums">
                    批次 #{b.id} · 获得于 {formatDate(b.granted_at, false)}
                    {b.memo ? ` · ${b.memo}` : ""}
                  </span>
                </div>
                <span
                  className={cn(
                    "shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium",
                    tone.className,
                  )}
                >
                  {tone.label}
                </span>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
