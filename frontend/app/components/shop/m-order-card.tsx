import * as React from "react"
import { Link } from "react-router"
import { ChevronRightIcon, GiftIcon, PackageIcon, SparklesIcon } from "lucide-react"

import {
  deriveDisplayStatus,
  type Order,
  type OrderListRow,
} from "~/lib/api/mall"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { cn } from "~/lib/utils"
import { ShopIdentity } from "~/components/mall/shop-identity"

const STATUS_TONE: Record<
  ReturnType<typeof deriveDisplayStatus>["tone"],
  string
> = {
  success:
    "bg-emerald-50 text-emerald-800 ring-emerald-600/15",
  info: "bg-sky-50 text-sky-800 ring-sky-600/15",
  warn: "bg-amber-50 text-amber-900 ring-amber-600/25",
  danger: "bg-rose-50 text-rose-800 ring-rose-600/20",
  muted: "bg-foreground/[0.05] text-foreground/70 ring-foreground/10",
}

const PENDING_FORM_TONE =
  "bg-amber-50 text-amber-900 ring-amber-600/25"

type Props = {
  order: OrderListRow
  /** 列表入场动画延迟（ms） */
  delay?: number
}

/** 移动端订单列表卡片 */
export function MOrderCard({ order: o, delay = 0 }: Props) {
  const derived = deriveDisplayStatus({
    status: o.status,
    product_type: o.product_type,
    shipment_status: o.shipment_status ?? null,
  })
  const needAddress =
    o.product_type === "physical" &&
    o.has_address === false &&
    (o.status === "pending_form" ||
      o.status === "in_progress" ||
      o.status === "pending_accept") &&
    (!o.shipment_status || o.shipment_status === "pending")

  return (
    <Link
      to={`/orders/${o.code}`}
      className={cn(
        "shop-card group flex flex-col gap-2.5 rounded-2xl bg-white p-3.5 transition active:scale-[0.985]",
        "outline-none focus-visible:ring-2 focus-visible:ring-foreground/40",
      )}
      style={delay ? { animationDelay: `${delay}ms` } : undefined}
      aria-label={`订单 ${o.code} · ${derived.label}`}
    >
      {/* 顶行：单号 + 状态 */}
      <div className="flex items-center justify-between gap-2">
        {o.merchant_name ? (
          <ShopIdentity
            surface="shop"
            code={o.merchant_code}
            name={o.merchant_name}
            logoUrl={o.merchant_logo_url}
            size="sm"
            embedded
          />
        ) : (
          <span className="truncate font-mono text-[12px] tabular-nums text-foreground/65">
            {o.code}
          </span>
        )}
        <span
          className={cn(
            "inline-flex h-5 items-center rounded-full px-2 text-[11px] font-medium leading-none ring-1 ring-inset",
            STATUS_TONE[derived.tone],
          )}
        >
          {derived.label}
        </span>
      </div>

      {/* 商品行：类型 icon + 名称 + 摘要 */}
      <div className="flex items-start gap-2.5">
        <span
          aria-hidden
          className={cn(
            "mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl",
            o.product_type === "virtual"
              ? "bg-emerald-50 text-emerald-700"
              : "bg-sky-50 text-sky-700",
          )}
        >
          {o.product_type === "virtual" ? (
            <SparklesIcon className="size-4" />
          ) : (
            <PackageIcon className="size-4" />
          )}
        </span>
        <div className="min-w-0 flex-1">
          <p className="text-[13px] font-medium leading-snug tracking-tight text-foreground/90">
            {o.product_type === "virtual" ? "虚拟商品订单" : "实体商品订单"}
          </p>
          <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
            <span
              className={cn(
                "inline-flex h-4 items-center gap-1 rounded-full px-1.5 ring-1 ring-inset",
                o.product_type === "virtual"
                  ? "bg-emerald-50 text-emerald-800 ring-emerald-600/15"
                  : "bg-sky-50 text-sky-800 ring-sky-600/15",
              )}
            >
              {o.product_type === "virtual" ? "虚拟" : "实体"}
            </span>
            {(o.source === "gift_batch" || o.source === "gift") && (
              <span className="inline-flex h-4 items-center gap-1 rounded-full bg-rose-50 px-1.5 text-rose-700 ring-1 ring-inset ring-rose-600/15">
                <GiftIcon className="size-2.5" />
                礼物
              </span>
            )}
            {o.status === "pending_form" && (
              <span
                className={cn(
                  "inline-flex h-4 items-center gap-1 rounded-full px-1.5 ring-1 ring-inset",
                  PENDING_FORM_TONE,
                )}
              >
                待填写
              </span>
            )}
            {needAddress && (
              <span
                className={cn(
                  "inline-flex h-4 items-center gap-1 rounded-full px-1.5 ring-1 ring-inset",
                  PENDING_FORM_TONE,
                )}
              >
                需补录地址
              </span>
            )}
          </div>
        </div>
        <ChevronRightIcon className="mt-1.5 size-4 shrink-0 text-foreground/30 transition-transform group-active:translate-x-0.5" />
      </div>

      {/* 物流摘要（仅实体且有事件） */}
      {o.product_type === "physical" && o.last_event_text && (
        <div className="rounded-xl bg-foreground/[0.03] px-3 py-2">
          <div className="flex items-baseline justify-between gap-2">
            <span className="truncate text-[12px] text-foreground/80">
              {o.last_event_text}
            </span>
            {o.last_event_time && (
              <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
                {relativeTime(o.last_event_time)}
              </span>
            )}
          </div>
        </div>
      )}

      {/* 底行：下单时间 + 实付 */}
      <div className="flex items-baseline justify-between gap-2 pt-0.5">
        <span className="text-[11px] tabular-nums text-muted-foreground">
          {new Date(o.placed_at).toLocaleString()}
        </span>
        {(o.source === "gift_batch" || o.source === "gift") ? (
          <span className="text-[13px] font-medium tracking-tight text-rose-700">
            礼物赠送
          </span>
        ) : (
          <span className="text-[13px] tabular-nums text-muted-foreground">
            实付{" "}
            <span className="text-[16px] font-semibold tracking-tight text-foreground">
              {formatAmount(o.total_amount)}
            </span>{" "}
            {currencyLabel(o.currency_code)}
          </span>
        )}
      </div>
    </Link>
  )
}

function relativeTime(ts: string): string {
  const t = new Date(ts).getTime()
  if (!Number.isFinite(t)) return ""
  const diff = (Date.now() - t) / 1000
  if (diff < 60) return "刚刚"
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  if (diff < 86400 * 7) return `${Math.floor(diff / 86400)} 天前`
  return new Date(ts).toLocaleDateString()
}

// 为兼容 status 文案在导出方便其他组件复用：保留 Order 类型引用以避免摇树。
export type { Order, OrderListRow }
