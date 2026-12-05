import * as React from "react"
import { Link } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { ArrowDownIcon, ArrowUpIcon, CoinsIcon, SnowflakeIcon } from "lucide-react"

import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { currencyApi } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { currencyLabel, formatAmount } from "~/lib/currency"

// 钱包面板：横向币种卡片 + 最近 8 条流水。
// 只在登录后显示；接 GET /me/balances + GET /me/ledger。

const KIND_LABEL: Record<string, string> = {
  recharge: "充值",
  spend: "扣减",
  freeze: "冻结",
  unfreeze: "解冻",
  settle: "结算",
  refund: "退款",
  adjust: "调整",
}

export function MyWalletPanel() {
  const balQuery = useQuery({
    queryKey: queryKeys.balances.me(),
    queryFn: () => currencyApi.myBalances(),
  })
  const ledgerQuery = useQuery({
    queryKey: ["me", "ledger", { size: 8 }],
    queryFn: () => currencyApi.myLedger({ size: 8 }),
  })

  return (
    <section className="px-4 lg:px-6">
      <div className="flex items-baseline justify-between mb-3">
        <h2 className="text-base font-semibold tracking-tight">钱包</h2>
        <Link
          to="/"
          className="text-xs text-muted-foreground hover:text-foreground transition-colors"
        >
          去商城 →
        </Link>
      </div>

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {balQuery.isPending
          ? Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-28 rounded-2xl" />
            ))
          : (balQuery.data ?? []).map((b, i) => (
              <BalanceCard
                key={b.currency_id}
                code={b.currency_code}
                name={b.currency_name}
                symbol={b.symbol}
                balance={b.balance}
                frozen={b.frozen}
                index={i}
              />
            ))}
      </div>

      <div className="mt-4 rounded-2xl border bg-card">
        <div className="flex items-center justify-between border-b px-4 py-3">
          <h3 className="text-sm font-medium tracking-tight">最近流水</h3>
        </div>
        {ledgerQuery.isPending ? (
          <div className="p-3">
            <Skeleton className="h-24 w-full" />
          </div>
        ) : (ledgerQuery.data?.items?.length ?? 0) === 0 ? (
          <p className="px-4 py-6 text-center text-sm text-muted-foreground">
            还没有流水
          </p>
        ) : (
          <ul className="divide-y">
            {((ledgerQuery.data?.items ?? []) as LedgerRow[]).map((r, i) => (
              <LedgerRowView key={r.id} row={r} index={i} />
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}

type LedgerRow = {
  id: number
  user_id: number
  currency_id: number
  kind: string
  change: string
  balance_after: string
  frozen_after: string
  ref_type: string
  ref_id: string
  memo?: string
  created_at: string
}

function LedgerRowView({ row, index }: { row: LedgerRow; index: number }) {
  const change = Number(row.change)
  const positive = change > 0
  const isFrozenLike = row.kind === "freeze" || row.kind === "unfreeze"
  const Icon = isFrozenLike ? SnowflakeIcon : positive ? ArrowUpIcon : ArrowDownIcon
  const tone = isFrozenLike
    ? "bg-blue-500/10 text-blue-600 dark:text-blue-400"
    : positive
      ? "bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
      : "bg-rose-500/10 text-rose-600 dark:text-rose-400"
  return (
    <li
      className="flex items-center gap-3 px-4 py-3"
      style={{
        animation: "ledger-in 280ms cubic-bezier(0.2,0,0,1) both",
        animationDelay: `${Math.min(index, 8) * 25}ms`,
      }}
    >
      <span
        className={
          "flex size-8 shrink-0 items-center justify-center rounded-full " + tone
        }
      >
        <Icon className="size-4" />
      </span>
      <div className="flex-1 min-w-0">
        <div className="flex items-center gap-2 text-sm">
          <span className="font-medium">{KIND_LABEL[row.kind] ?? row.kind}</span>
          <span className="truncate text-xs text-muted-foreground tabular-nums">
            {row.ref_type === "order" ? `订单 ${row.ref_id}` : row.ref_type + ":" + row.ref_id}
          </span>
        </div>
        <p className="text-xs text-muted-foreground tabular-nums">
          {new Date(row.created_at).toLocaleString()}
        </p>
      </div>
      <div className="text-right tabular-nums">
        <div className={"text-sm font-medium " + (positive ? "text-emerald-600 dark:text-emerald-400" : change < 0 ? "" : "")}>
          {positive ? "+" : ""}
          {formatAmount(row.change)}
        </div>
        <div className="text-xs text-muted-foreground">
          余 {formatAmount(row.balance_after)} · 冻 {formatAmount(row.frozen_after)}
        </div>
      </div>
      <style>{`
        @keyframes ledger-in {
          from { opacity: 0; transform: translateY(3px); }
          to { opacity: 1; transform: translateY(0); }
        }
      `}</style>
    </li>
  )
}

export function BalanceCard({
  code,
  name,
  symbol,
  balance,
  frozen,
  index,
}: {
  code: string
  name: string
  symbol: string
  balance: string
  frozen: string
  index: number
}) {
  const hasFrozen = Number(frozen) > 0
  return (
    <Card
      className="relative overflow-hidden p-4"
      style={{
        animation: "wallet-card-in 320ms cubic-bezier(0.2,0,0,1) both",
        animationDelay: `${Math.min(index, 6) * 40}ms`,
      }}
    >
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <span className="flex size-8 items-center justify-center rounded-full bg-foreground/[0.04] text-foreground/70">
            <CoinsIcon className="size-4" />
          </span>
          <div className="leading-tight">
            <div className="font-medium tabular-nums">
              {currencyLabel(code)}
            </div>
            <div className="text-[11px] text-muted-foreground">{name}</div>
          </div>
        </div>
        {symbol && (
          <span className="text-xs text-muted-foreground tabular-nums">
            {symbol}
          </span>
        )}
      </div>
      <div className="mt-3 flex items-baseline gap-1">
        <span className="text-2xl font-semibold tabular-nums tracking-tight">
          {formatAmount(balance)}
        </span>
        <span className="text-xs text-muted-foreground">可用</span>
      </div>
      {hasFrozen && (
        <div className="mt-1 inline-flex items-center gap-1 rounded-full bg-blue-500/10 px-2 py-0.5 text-[11px] text-blue-700 dark:text-blue-400 tabular-nums">
          <SnowflakeIcon className="size-3" />
          冻结 {formatAmount(frozen)}
        </div>
      )}
      <style>{`
        @keyframes wallet-card-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
      `}</style>
    </Card>
  )
}
