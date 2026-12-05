import * as React from "react"
import { Link } from "react-router"
import { useQuery } from "@tanstack/react-query"
import {
  ChevronRightIcon,
  GiftIcon,
  PackageIcon,
  SparklesIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import {
  deriveDisplayStatus,
  orderApi,
  type Order,
  type OrderListRow,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { ShipmentStatusBadge } from "~/components/shipment/shipment-status-badge"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { ShopIdentity } from "~/components/mall/shop-identity"

const STATUS_LABEL: Record<Order["status"], string> = {
  pending_ops: "待报价",
  quoted: "已报价",
  pending_pay: "待支付",
  pending_form: "待填表",
  in_progress: "履约中",
  pending_accept: "待验收",
  completed: "已完成",
  closed: "已关闭",
}

type OrdersViewProps = {
  /** 顶部标题与简介。在右侧面板里通常隐藏（面板自身已有标题），路由页则展示。 */
  showHeader?: boolean
  /** 跳到订单详情之前的回调，通常用于关闭右侧面板。 */
  onBeforeNavigate?: () => void
}

export function OrdersView({
  showHeader = false,
  onBeforeNavigate,
}: OrdersViewProps) {
  const ordersQuery = useQuery({
    queryKey: queryKeys.orders.me({}),
    queryFn: () => orderApi.myList({ size: 50 }),
  })

  return (
    <div className="flex flex-col gap-6">
      {showHeader && (
        <header>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            我的订单
          </h1>
          <p className="text-sm text-muted-foreground">
            查看你提交的所有订单与当前状态。
          </p>
        </header>
      )}

      {ordersQuery.isPending ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-20 w-full rounded-xl" />
          ))}
        </div>
      ) : (ordersQuery.data?.items?.length ?? 0) === 0 ? (
        <Card className="flex flex-col items-center gap-3 p-12 text-center">
          <p className="text-sm text-muted-foreground">还没有订单</p>
          <Button asChild className="h-10" onClick={onBeforeNavigate}>
            <Link to="/">去逛逛</Link>
          </Button>
        </Card>
      ) : (
        <ul className="flex flex-col gap-3">
          {ordersQuery.data?.items?.map((o, idx) => (
            <li
              key={o.id}
              className="order-row-in"
              style={{ animationDelay: `${Math.min(idx, 10) * 30}ms` }}
            >
              <Link
                to={`/orders/${o.code}`}
                onClick={onBeforeNavigate}
                aria-label={`订单 ${o.code} · 状态 ${STATUS_LABEL[o.status]} · 金额 ${formatAmount(o.total_amount)} ${currencyLabel(o.currency_code)}`}
                className="group flex items-center gap-4 rounded-xl bg-canvas p-4 transition-transform [touch-action:manipulation] hover:-translate-y-px active:scale-[0.99] outline-none focus-visible:ring-2 focus-visible:ring-foreground/40 focus-visible:ring-offset-2"
              >
                <div className="flex-1 min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    {o.merchant_name ? (
                      <ShopIdentity
                        surface="mall"
                        code={o.merchant_code}
                        name={o.merchant_name}
                        logoUrl={o.merchant_logo_url}
                        size="sm"
                        embedded
                      />
                    ) : null}
                    <span className="font-mono text-sm tabular-nums text-foreground/80">
                      {o.code}
                    </span>
                    <DerivedStatusBadge order={o} />
                    <ProductTypePill type={o.product_type} />
                    {(o.source === "gift_batch" || o.source === "gift") && (
                      <span className="inline-flex h-5 items-center gap-1 rounded-full bg-rose-50 px-2 text-[11px] font-medium text-rose-700 ring-1 ring-inset ring-rose-600/15 dark:bg-rose-500/10 dark:text-rose-300">
                        <GiftIcon aria-hidden className="size-3" /> 礼物
                      </span>
                    )}
                    {o.status === "pending_form" && (
                      <span className="inline-flex items-center gap-1 rounded-full bg-amber-50 px-2 py-0.5 text-[11px] font-medium text-amber-900 ring-1 ring-inset ring-amber-600/25 dark:bg-amber-500/10 dark:text-amber-200">
                        <span
                          className="size-1.5 rounded-full bg-amber-500 motion-safe:animate-pulse"
                          aria-hidden
                        />
                        待填写表单
                      </span>
                    )}
                    {o.product_type === "physical" &&
                      o.shipment_status &&
                      o.status !== "completed" && (
                        <ShipmentStatusBadge status={o.shipment_status} />
                      )}
                    {o.product_type === "physical" &&
                      o.has_address === false &&
                      (o.status === "pending_form" ||
                        o.status === "in_progress" ||
                        o.status === "pending_accept") &&
                      (!o.shipment_status ||
                        o.shipment_status === "pending") && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-amber-50 px-2 py-0.5 text-[11px] font-medium text-amber-900 ring-1 ring-inset ring-amber-600/25 dark:bg-amber-500/10 dark:text-amber-200">
                          需补录地址
                        </span>
                      )}
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground tabular-nums">
                    {new Date(o.placed_at).toLocaleString()}
                    {o.product_type === "physical" &&
                      !o.shipment_status &&
                      o.status !== "completed" &&
                      o.status !== "closed" && (
                        <span className="ml-2 text-amber-700">· 待商家发货</span>
                      )}
                    {o.tracking_number && (
                      <span className="ml-2 font-mono text-muted-foreground/80">
                        · {o.carrier_name ?? o.carrier_code} {o.tracking_number}
                      </span>
                    )}
                  </p>
                </div>
                <div className="text-right">
                  {(o.source === "gift_batch" || o.source === "gift") ? (
                    <div className="text-sm font-medium text-rose-700 dark:text-rose-300">
                      礼物赠送
                    </div>
                  ) : (
                    <>
                      <div className="text-base font-medium tabular-nums">
                        {formatAmount(o.total_amount)}
                      </div>
                      <div className="text-xs text-muted-foreground tabular-nums">
                        {currencyLabel(o.currency_code)}
                      </div>
                    </>
                  )}
                </div>
                <ChevronRightIcon
                  aria-hidden
                  className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5"
                />
              </Link>
            </li>
          ))}
        </ul>
      )}
      <style>{`
        @keyframes order-row-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
        .order-row-in { animation: order-row-in 320ms cubic-bezier(0.2,0,0,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .order-row-in { animation: none !important; }
        }
      `}</style>
    </div>
  )
}

function ProductTypePill({
  type,
}: {
  type?: OrderListRow["product_type"]
}) {
  if (!type) return null
  if (type === "virtual") {
    return (
      <span
        aria-label="虚拟商品订单"
        className="inline-flex h-5 items-center gap-1 rounded-full bg-emerald-50 px-2 text-[11px] font-medium text-emerald-800 ring-1 ring-inset ring-emerald-600/15 dark:bg-emerald-500/10 dark:text-emerald-300"
      >
        <SparklesIcon aria-hidden className="size-3" /> 虚拟
      </span>
    )
  }
  return (
    <span
      aria-label="实体商品订单"
      className="inline-flex h-5 items-center gap-1 rounded-full bg-sky-50 px-2 text-[11px] font-medium text-sky-800 ring-1 ring-inset ring-sky-600/15 dark:bg-sky-500/10 dark:text-sky-300"
    >
      <PackageIcon aria-hidden className="size-3" /> 实体
    </span>
  )
}

function DerivedStatusBadge({
  order,
}: {
  order: {
    status: Order["status"]
    product_type?: "virtual" | "physical"
    shipment_status?: OrderListRow["shipment_status"]
  }
}) {
  const { label, tone } = deriveDisplayStatus({
    status: order.status,
    product_type: order.product_type,
    shipment_status: order.shipment_status ?? null,
  })
  if (tone === "success") return <Badge>{label}</Badge>
  if (tone === "muted") return <Badge variant="outline">{label}</Badge>
  if (tone === "danger")
    return (
      <Badge className="bg-rose-600 text-white hover:bg-rose-600/90">
        {label}
      </Badge>
    )
  if (tone === "warn")
    return (
      <Badge className="bg-amber-700 text-white hover:bg-amber-700/90">
        {label}
      </Badge>
    )
  return <Badge variant="secondary">{label}</Badge>
}
