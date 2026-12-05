import * as React from "react"
import { useNavigate } from "react-router"
import { useInfiniteQuery, useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  ArrowDownIcon,
  ArrowLeftIcon,
  ArrowUpIcon,
  CalendarClockIcon,
  CoinsIcon,
  HourglassIcon,
  PackageIcon,
  ScrollTextIcon,
  SnowflakeIcon,
} from "lucide-react"

import {
  currencyApi,
  type CurrencyLedger,
  type PointBatchView,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { cn } from "~/lib/utils"
import { BalanceCard } from "~/components/my-wallet"

const POINTS_CODE = "points"

/* ───────────────────── helpers ───────────────────── */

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
  return Math.ceil((t - Date.now()) / (24 * 60 * 60 * 1000))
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
  return LEDGER_KIND_META[kind] ?? { label: kind, tone: "neutral" as const }
}

function expiryBadge(days: number | null) {
  if (days == null)
    return { className: "bg-white/15 text-white", label: "永久" }
  if (days < 0)
    return {
      className: "bg-rose-500/20 text-rose-100",
      label: "已过期",
    }
  if (days <= 7)
    return {
      className: "bg-rose-500/20 text-rose-100",
      label: `${days} 天后过期`,
    }
  if (days <= 30)
    return {
      className: "bg-amber-500/25 text-amber-100",
      label: `${days} 天后过期`,
    }
  return {
    className: "bg-emerald-500/25 text-emerald-100",
    label: `${days} 天后过期`,
  }
}

// 数字渐入动画；尊重 prefers-reduced-motion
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
    let raf = 0
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / durationMs)
      const eased = 1 - Math.pow(1 - t, 3)
      setVal(target * eased)
      if (t < 1) raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [target, durationMs])
  return val
}

/* ───────────────────── 页面主体 ───────────────────── */

type TabKey = "ledger" | "batches" | "expiring"

export default function ShopWalletPage() {
  const navigate = useNavigate()
  const [tab, setTab] = React.useState<TabKey>("ledger")

  const balancesQuery = useQuery({
    queryKey: queryKeys.balances.me(),
    queryFn: () => currencyApi.myBalances(),
  })
  const points = balancesQuery.data?.find(
    (b) => b.currency_code === POINTS_CODE,
  )

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{walletCss}</style>

      {/* Header */}
      <header className="sticky top-0 z-30 flex items-center justify-between gap-2 bg-white/85 px-3 py-2.5 backdrop-blur">
        <button
          type="button"
          aria-label="返回"
          onClick={() => navigate(-1)}
          className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
        >
          <ArrowLeftIcon className="size-5" />
        </button>
        <h1 className="text-[15px] font-semibold">我的钱包</h1>
        <span className="size-10" aria-hidden />
      </header>

      <section aria-label="全部币种余额" className="mx-2.5 mt-3 grid gap-3 sm:grid-cols-2">
        {balancesQuery.isPending ? (
          <p className="p-4 text-sm text-muted-foreground" role="status">正在加载余额…</p>
        ) : balancesQuery.isError ? (
          <div role="alert" className="p-4 text-sm text-destructive">
            余额加载失败，请重试。
            <button type="button" className="ml-2 underline" onClick={() => void balancesQuery.refetch()}>重试</button>
          </div>
        ) : balancesQuery.data.length === 0 ? (
          <p className="p-4 text-sm text-muted-foreground">暂无可用币种</p>
        ) : balancesQuery.data.map((b, index) => (
          <BalanceCard key={b.currency_id} code={b.currency_code} name={b.currency_name}
            symbol={b.symbol} balance={b.balance} frozen={b.frozen} index={index} />
        ))}
      </section>

      {points && !balancesQuery.isError && <>
      <h2 className="mx-4 mt-6 text-base font-semibold">积分详情</h2>
      {/* 积分独有的批次与到期信息，不套用到其他币种。 */}
      <BalanceHero
        balance={points?.balance}
        frozen={points?.frozen}
        expiringAmount={points?.expiring_soon?.amount}
        expiringBatches={points?.expiring_soon?.batches}
        loading={balancesQuery.isPending}
      />

      {/* Tabs 头 sticky */}
      <div className="sticky top-[56px] z-20 bg-[#fafafa]">
        <div className="mx-2.5 mt-3 mb-2 flex gap-1 rounded-full bg-white p-1">
          {(
            [
              { k: "ledger", label: "流水" },
              { k: "batches", label: "批次" },
              { k: "expiring", label: "即将过期" },
            ] as { k: TabKey; label: string }[]
          ).map((t) => (
            <button
              key={t.k}
              type="button"
              onClick={() => setTab(t.k)}
              aria-pressed={tab === t.k}
              className={cn(
                "h-9 flex-1 rounded-full text-[13px] font-medium leading-none",
                "transition-[background-color,color,transform] duration-200 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)] active:scale-[0.96]",
                tab === t.k
                  ? "bg-foreground text-background"
                  : "text-muted-foreground hover:text-foreground",
              )}
            >
              {t.label}
            </button>
          ))}
        </div>
      </div>

      {/* Tabs 内容（key 让切换时重新挂载触发进场动画） */}
      <main key={tab} className="pb-10 wallet-tab-in">
        {tab === "ledger" && <LedgerInfinite />}
        {tab === "batches" && <BatchesPanel />}
        {tab === "expiring" && <ExpiringPanel />}
      </main>
      </>}
    </div>
  )
}

/* ───────────────────── 余额英雄卡 ───────────────────── */

function BalanceHero({
  balance,
  frozen,
  expiringAmount,
  expiringBatches,
  loading,
}: {
  balance?: string
  frozen?: string
  expiringAmount?: string
  expiringBatches?: number
  loading: boolean
}) {
  const target = balance ? parseFloat(balance) : 0
  const animated = useCountUp(target, 600)
  const display = formatAmount(animated.toFixed(0))

  return (
    <section
      className="relative mx-2.5 mt-3 overflow-hidden rounded-3xl bg-white p-5 shadow-[0_1px_2px_rgba(0,0,0,0.04)]"
      aria-busy={loading}
    >
      <div className="flex items-baseline gap-2">
        <CoinsIcon className="size-5 text-[var(--brand-primary)]" />
        <span className="text-[13px] font-medium text-muted-foreground">
          可用积分
        </span>
      </div>
      <div className="mt-2 flex items-baseline gap-2">
        <span className="text-[36px] font-bold leading-none tabular-nums tracking-tight text-foreground">
          {loading ? "—" : display}
        </span>
        <span className="text-[13px] font-medium text-muted-foreground">
          {currencyLabel(POINTS_CODE)}
        </span>
      </div>

      <div className="mt-5 grid grid-cols-2 gap-3">
        <HeroStat
          icon={<SnowflakeIcon className="size-3.5" />}
          label="冻结"
          value={frozen ? `${formatAmount(frozen)} 积分` : "0 积分"}
        />
        <HeroStat
          icon={<HourglassIcon className="size-3.5" />}
          label="30 天即将过期"
          value={
            expiringAmount && parseFloat(expiringAmount) > 0
              ? `${formatAmount(expiringAmount)} 积分${
                  expiringBatches ? ` · ${expiringBatches} 批` : ""
                }`
              : "暂无"
          }
        />
      </div>
    </section>
  )
}

function HeroStat({
  icon,
  label,
  value,
}: {
  icon: React.ReactNode
  label: string
  value: string
}) {
  return (
    <div className="flex flex-col gap-0.5 rounded-2xl bg-white border border-black/[0.06] px-3 py-2 shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
      <span className="inline-flex items-center gap-1 text-[11px] font-medium text-muted-foreground">
        {icon}
        {label}
      </span>
      <span className="truncate text-[13px] font-semibold tabular-nums text-foreground">
        {value}
      </span>
    </div>
  )
}

/* ───────────────────── 流水（无限加载） ───────────────────── */

function LedgerInfinite() {
  const size = 20
  const query = useInfiniteQuery({
    queryKey: queryKeys.balances.myLedger({
      currency_code: POINTS_CODE,
      size,
    }),
    initialPageParam: 1 as number,
    queryFn: ({ pageParam }) =>
      currencyApi.myLedger({
        currency_code: POINTS_CODE,
        page: pageParam as number,
        size,
      }),
    getNextPageParam: (last, all) => {
      const loaded = all.reduce((s, p) => s + p.items.length, 0)
      return loaded < last.total ? all.length + 1 : undefined
    },
  })

  const items = query.data?.pages.flatMap((p) => p.items) ?? []
  const total = query.data?.pages[0]?.total ?? 0

  // 触底自动加载
  const sentinelRef = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    const el = sentinelRef.current
    if (!el) return
    const io = new IntersectionObserver((entries) => {
      if (entries[0].isIntersecting && query.hasNextPage && !query.isFetchingNextPage) {
        void query.fetchNextPage()
      }
    })
    io.observe(el)
    return () => io.disconnect()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query.hasNextPage, query.isFetchingNextPage])

  if (query.isPending) return <LedgerSkeleton />
  if (items.length === 0)
    return (
      <EmptyState
        icon={<ScrollTextIcon className="size-7 opacity-60" />}
        title="暂无流水记录"
        hint="充值、消费、过期等变动会在这里展示"
      />
    )

  return (
    <section className="mx-2.5 mt-1 overflow-hidden rounded-2xl bg-white">
      <div className="flex items-center justify-between border-b border-black/5 px-4 py-2.5">
        <span className="text-[13px] font-medium text-foreground/90">
          积分流水
        </span>
        <span className="text-[11px] text-muted-foreground tabular-nums">
          共 {total} 条
        </span>
      </div>
      <ul className="divide-y divide-black/[0.04]">
        {items.map((row, i) => (
          <LedgerRow key={row.id} row={row} index={i} />
        ))}
      </ul>
      <div
        ref={sentinelRef}
        className="grid place-items-center px-4 py-4 text-[11px] text-muted-foreground"
      >
        {query.isFetchingNextPage
          ? "加载中…"
          : query.hasNextPage
            ? "上滑加载更多"
            : items.length > 0
              ? "已经到底了"
              : ""}
      </div>
    </section>
  )
}

function LedgerRow({ row, index }: { row: CurrencyLedger; index: number }) {
  const meta = ledgerMeta(row.kind)
  const isIn = meta.tone === "in" || row.change.startsWith("+")
  const isOut = meta.tone === "out" || row.change.startsWith("-")
  const sign = isIn ? "+" : isOut ? "-" : ""
  const amount = row.change.replace(/^[+-]/, "")
  return (
    <li
      className="group flex items-center gap-3 px-4 py-3 wallet-row-in"
      style={{ animationDelay: `${Math.min(index, 12) * 24}ms` }}
      onClick={() => {
        if (row.memo) toast.info(row.memo)
        else if (row.ref_type) toast.info(`${row.ref_type} · ${row.ref_id}`)
      }}
    >
      <span
        className={cn(
          "grid size-9 shrink-0 place-items-center rounded-full",
          isIn && "bg-emerald-100 text-emerald-700",
          isOut && "bg-rose-100 text-rose-700",
          !isIn && !isOut && "bg-muted text-muted-foreground",
        )}
        aria-hidden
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
        <div className="flex items-center gap-2 text-[13px]">
          <span className="font-medium">{meta.label}</span>
          {row.memo && (
            <span className="truncate text-[11px] text-muted-foreground">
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
          "shrink-0 text-[14px] font-semibold tabular-nums",
          isIn && "text-emerald-600",
          isOut && "text-rose-600",
        )}
      >
        {sign}
        {formatAmount(amount)}
      </span>
    </li>
  )
}

function LedgerSkeleton() {
  return (
    <section className="mx-2.5 mt-1 overflow-hidden rounded-2xl bg-white">
      <ul className="divide-y divide-black/[0.04]">
        {Array.from({ length: 6 }).map((_, i) => (
          <li key={i} className="flex items-center gap-3 px-4 py-3">
            <span className="size-9 shrink-0 animate-pulse rounded-full bg-muted/70" />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <span className="h-3.5 w-1/3 animate-pulse rounded bg-muted/70" />
              <span className="h-3 w-1/4 animate-pulse rounded bg-muted/60" />
            </div>
            <span className="h-4 w-16 animate-pulse rounded bg-muted/70" />
          </li>
        ))}
      </ul>
    </section>
  )
}

/* ───────────────────── 批次 Tab ───────────────────── */

type BatchStatus = "active" | "exhausted" | "expired" | "all"

function BatchesPanel() {
  const [status, setStatus] = React.useState<BatchStatus>("active")
  const q = {
    currency_code: POINTS_CODE,
    status: status === "all" ? undefined : status,
    page: 1,
    size: 60,
  }
  const query = useQuery({
    queryKey: queryKeys.balances.myBatches(q as Record<string, unknown>),
    queryFn: () => currencyApi.myPointBatches(q),
  })
  const items = query.data?.items ?? []

  return (
    <section className="mx-2.5 mt-1 flex flex-col gap-2">
      {/* 状态切换 */}
      <div className="flex items-center gap-1.5 overflow-x-auto pb-1 pl-0.5 shop-scroll-x">
        {(
          [
            { k: "active", label: "可用" },
            { k: "exhausted", label: "已用完" },
            { k: "expired", label: "已过期" },
            { k: "all", label: "全部" },
          ] as { k: BatchStatus; label: string }[]
        ).map((s) => (
          <button
            key={s.k}
            type="button"
            onClick={() => setStatus(s.k)}
            aria-pressed={status === s.k}
            className={cn(
              "shrink-0 rounded-full px-3 py-1 text-[12px] font-medium leading-none",
              "transition-[background-color,color,transform] duration-200 active:scale-[0.95]",
              status === s.k
                ? "bg-foreground text-background"
                : "bg-white text-muted-foreground",
            )}
          >
            {s.label}
          </button>
        ))}
      </div>

      {query.isPending ? (
        <div className="flex flex-col gap-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <span
              key={i}
              className="h-24 animate-pulse rounded-2xl bg-white"
            />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<PackageIcon className="size-7 opacity-60" />}
          title="暂无积分批次"
          hint="不同来源的积分会以独立批次记录与计算过期时间"
        />
      ) : (
        <ul className="flex flex-col gap-2">
          {items.map((b, i) => (
            <BatchCard key={b.id} batch={b} index={i} />
          ))}
        </ul>
      )}
    </section>
  )
}

function BatchCard({ batch, index }: { batch: PointBatchView; index: number }) {
  const granted = parseFloat(batch.granted_amount) || 0
  const remaining = parseFloat(batch.remaining_amount) || 0
  const used = Math.max(0, granted - remaining)
  const usedPct = granted > 0 ? Math.min(100, (used / granted) * 100) : 0
  const days = daysUntil(batch.expires_at)
  const tone = expiryBadge(days)
  const statusLabel =
    batch.status === "active"
      ? "可用"
      : batch.status === "exhausted"
        ? "已用完"
        : "已过期"

  return (
    <li
      className="flex flex-col gap-2 rounded-2xl bg-white p-3.5 wallet-row-in"
      style={{ animationDelay: `${Math.min(index, 10) * 30}ms` }}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-[15px] font-semibold tabular-nums">
          +{formatAmount(batch.granted_amount)} 积分
        </span>
        <span
          className={cn(
            "rounded-full px-2 py-0.5 text-[11px] font-medium",
            batch.status === "active" && tone.className.replace(/text-\w+-100/, ""),
            batch.status !== "active" && "bg-muted text-muted-foreground",
          )}
        >
          {statusLabel}
        </span>
      </div>
      <div className="flex items-baseline justify-between gap-2 text-[11px] tabular-nums text-muted-foreground">
        <span>
          剩余 <span className="text-foreground font-semibold">{formatAmount(batch.remaining_amount)}</span>
          {" / "}
          {formatAmount(batch.granted_amount)}
        </span>
        <span>{usedPct.toFixed(0)}% 已使用</span>
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted/60">
        <div
          className={cn(
            "h-full rounded-full transition-[width] duration-500",
            usedPct >= 80 ? "bg-amber-500" : "bg-[var(--brand-primary)]",
          )}
          style={{ width: `${usedPct}%` }}
        />
      </div>
      <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground tabular-nums">
        <span>
          获得 {formatDate(batch.granted_at, false)}
          {batch.expires_at
            ? ` · 到期 ${formatDate(batch.expires_at, false)}`
            : " · 永久"}
        </span>
        {batch.status === "active" && (
          <span
            className={cn(
              "shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium",
              tone.className.replace(/text-\w+-100/, "text-foreground/80"),
            )}
          >
            {tone.label}
          </span>
        )}
      </div>
      {batch.memo && (
        <span className="truncate text-[11px] text-muted-foreground">
          {batch.memo}
        </span>
      )}
    </li>
  )
}

/* ───────────────────── 即将过期 Tab ───────────────────── */

function ExpiringPanel() {
  const q = { currency_code: POINTS_CODE, days: 30 }
  const query = useQuery({
    queryKey: queryKeys.balances.myExpiring(q),
    queryFn: () => currencyApi.myExpiringSoon(q),
  })
  const summary = query.data?.summary
  const batches = query.data?.batches ?? []

  return (
    <section className="mx-2.5 mt-1 overflow-hidden rounded-2xl bg-white">
      <div className="flex items-center justify-between border-b border-black/5 px-4 py-3">
        <span className="text-[13px] font-medium text-foreground/90">
          未来 30 天即将过期
        </span>
        {summary && parseFloat(summary.amount) > 0 && (
          <span className="inline-flex items-center gap-1 rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800">
            <HourglassIcon className="size-3" />
            合计 {formatAmount(summary.amount)} · {summary.batches} 批
          </span>
        )}
      </div>
      {query.isPending ? (
        <div className="flex flex-col gap-2 p-3">
          <span className="h-14 animate-pulse rounded-xl bg-muted/60" />
          <span className="h-14 animate-pulse rounded-xl bg-muted/60" />
        </div>
      ) : batches.length === 0 ? (
        <EmptyState
          icon={
            <span className="grid size-10 place-items-center rounded-full bg-emerald-100 text-emerald-600">
              <CoinsIcon className="size-5" />
            </span>
          }
          title="30 天内无积分即将过期"
          hint="过期后积分将无法使用，记得及时使用哦"
        />
      ) : (
        <ul className="divide-y divide-black/[0.04]">
          {batches.map((b, i) => {
            const days = daysUntil(b.expires_at)
            const tone = expiryBadge(days)
            return (
              <li
                key={b.id}
                className="flex items-center gap-3 px-4 py-3 wallet-row-in"
                style={{ animationDelay: `${Math.min(i, 8) * 30}ms` }}
              >
                <span
                  className={cn(
                    "grid size-10 shrink-0 place-items-center rounded-full",
                    days != null && days <= 7
                      ? "bg-rose-100 text-rose-700"
                      : days != null && days <= 30
                        ? "bg-amber-100 text-amber-700"
                        : "bg-emerald-100 text-emerald-700",
                  )}
                  aria-hidden
                >
                  <CalendarClockIcon className="size-4" />
                </span>
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-[13px] font-medium tabular-nums">
                    {formatAmount(b.remaining_amount)} 积分将于{" "}
                    {formatDate(b.expires_at, false)} 过期
                  </span>
                  <span className="truncate text-[11px] text-muted-foreground tabular-nums">
                    批次 #{b.id} · 获得于 {formatDate(b.granted_at, false)}
                    {b.memo ? ` · ${b.memo}` : ""}
                  </span>
                </div>
                <span
                  className={cn(
                    "shrink-0 rounded-full px-2 py-0.5 text-[10px] font-medium",
                    tone.className.replace(/text-\w+-100/, "text-foreground/80"),
                  )}
                >
                  {tone.label}
                </span>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}

/* ───────────────────── 通用空态 ───────────────────── */

function EmptyState({
  icon,
  title,
  hint,
}: {
  icon: React.ReactNode
  title: string
  hint?: string
}) {
  return (
    <div className="mx-2.5 mt-2 flex flex-col items-center gap-2 rounded-2xl bg-white px-4 py-12 text-center">
      <span className="text-muted-foreground">{icon}</span>
      <span className="text-[13px] font-medium">{title}</span>
      {hint && (
        <span className="text-[11px] text-muted-foreground">{hint}</span>
      )}
    </div>
  )
}

/* ───────────────────── CSS ───────────────────── */

const walletCss = `
.wallet-tab-in { animation: wallet-fade-in 280ms cubic-bezier(0.22,1,0.36,1) both; }
.wallet-row-in { animation: wallet-row-in 320ms cubic-bezier(0.22,1,0.36,1) both; opacity: 0; }
@keyframes wallet-fade-in {
  from { opacity: 0; transform: translateY(6px); }
  to { opacity: 1; transform: translateY(0); }
}
@keyframes wallet-row-in {
  from { opacity: 0; transform: translateY(4px); }
  to { opacity: 1; transform: translateY(0); }
}
.shop-scroll-x::-webkit-scrollbar { display: none; }
.shop-scroll-x { scrollbar-width: none; -ms-overflow-style: none; -webkit-overflow-scrolling: touch; }
@media (prefers-reduced-motion: reduce) {
  .wallet-tab-in, .wallet-row-in { animation: none !important; opacity: 1 !important; transform: none !important; }
}
/* 主题色渐变与 product.tsx 共用同名 class；这里 fallback 内联一次以防加载顺序 */
.shop-brand-grad {
  background: linear-gradient(180deg, var(--brand-primary) 0%, color-mix(in srgb, var(--brand-primary) 88%, #000) 100%);
}
`
