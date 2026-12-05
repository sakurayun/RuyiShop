import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CopyIcon, ExternalLinkIcon, MoreHorizontalIcon } from "lucide-react"
import { toast } from "sonner"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Button } from "~/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import {
  deriveDisplayStatus,
  orderApi,
  type Order,
  type OrderChannel,
  type ShipmentStatusValue,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

/**
 * 商家后台订单列表 / 订单详情共用的小组件：状态标签、类型 / 来源 / 支付标签、买家身份、
 * 「更多」菜单（改订单状态、复制订单号）。颜色都带深色模式。
 */

export const ORDER_STATUS_LABEL: Record<Order["status"], string> = {
  pending_ops: "待报价",
  quoted: "已报价",
  pending_pay: "待支付",
  pending_form: "待填表",
  in_progress: "履约中",
  pending_accept: "待验收",
  completed: "已完成",
  closed: "已关闭",
}

/** 可以手动设置的订单状态（待填表由系统维护，不在这里出现）。 */
export const ORDER_STATUS_OPTIONS: Order["status"][] = [
  "pending_ops",
  "quoted",
  "pending_pay",
  "in_progress",
  "pending_accept",
  "completed",
  "closed",
]

const TONE_CLASS = {
  success: "bg-emerald-500/10 text-emerald-700 ring-emerald-500/25 dark:text-emerald-300",
  muted: "bg-muted text-muted-foreground ring-foreground/10",
  danger: "bg-rose-500/10 text-rose-700 ring-rose-500/25 dark:text-rose-300",
  warn: "bg-amber-500/10 text-amber-800 ring-amber-500/25 dark:text-amber-300",
  info: "bg-sky-500/10 text-sky-700 ring-sky-500/25 dark:text-sky-300",
  fuchsia: "bg-fuchsia-500/10 text-fuchsia-700 ring-fuchsia-500/25 dark:text-fuchsia-300",
  teal: "bg-teal-500/10 text-teal-700 ring-teal-500/25 dark:text-teal-300",
} as const

/** 订单当前进度（实体商品按物流细分：待发货 / 已发货 / 已签收…）。 */
export function OrderStatusPill({
  status,
  productType,
  shipmentStatus,
  className,
}: {
  status: Order["status"]
  productType?: "virtual" | "physical"
  shipmentStatus?: ShipmentStatusValue | null
  className?: string
}) {
  const { label, tone } = deriveDisplayStatus({
    status,
    product_type: productType,
    shipment_status: shipmentStatus ?? null,
  })
  return (
    <span
      className={cn(
        "inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full px-2.5 text-xs font-medium whitespace-nowrap ring-1 ring-inset",
        TONE_CLASS[tone],
        className,
      )}
    >
      <span aria-hidden className="size-1.5 rounded-full bg-current opacity-80" />
      {label}
    </span>
  )
}

const TAG = "inline-flex h-5 shrink-0 items-center rounded-md px-1.5 text-[11px] font-medium whitespace-nowrap ring-1 ring-inset"

export function ProductTypeTag({ type }: { type?: "virtual" | "physical" }) {
  if (!type) return null
  return type === "virtual" ? (
    <span className={cn(TAG, "bg-emerald-500/10 text-emerald-700 ring-emerald-500/25 dark:text-emerald-300")}>虚拟</span>
  ) : (
    <span className={cn(TAG, "bg-sky-500/10 text-sky-700 ring-sky-500/25 dark:text-sky-300")}>实体</span>
  )
}

/** 订单来源：赠送 / 批量礼物 / B站兑换；普通自助下单不显示。 */
export function OrderSourceTag({ source }: { source?: Order["source"] }) {
  const label =
    source === "gift" ? "赠送" : source === "gift_batch" ? "礼物" : source === "bili_workshop" ? "B站兑换" : null
  if (!label) return null
  return (
    <span
      className={cn(
        TAG,
        source === "bili_workshop"
          ? "bg-pink-500/10 text-pink-700 ring-pink-500/25 dark:text-pink-300"
          : "bg-rose-500/10 text-rose-700 ring-rose-500/25 dark:text-rose-300",
      )}
    >
      {label}
    </span>
  )
}

export const ORDER_CHANNEL_LABEL: Record<OrderChannel, string> = {
  purchase: "购买",
  free_claim: "免费领取",
  redeem_workshop: "B站工坊兑换",
  redeem_shop: "B站小店兑换",
  gift: "赠送",
  gift_batch: "礼物",
}

/** 订单来源（免费领取 / B站兑换 / 赠送 / 礼物；普通购买不显示）。channel 缺失（旧后端）时按 source 判断。 */
export function OrderChannelTag({ channel, source }: { channel?: OrderChannel; source?: Order["source"] }) {
  if (!channel) return <OrderSourceTag source={source} />
  if (channel === "purchase") return null
  const tone =
    channel === "redeem_shop" || channel === "redeem_workshop"
      ? "bg-pink-500/10 text-pink-700 ring-pink-500/25 dark:text-pink-300"
      : channel === "free_claim"
        ? "bg-teal-500/10 text-teal-700 ring-teal-500/25 dark:text-teal-300"
        : "bg-rose-500/10 text-rose-700 ring-rose-500/25 dark:text-rose-300"
  return <span className={cn(TAG, tone)}>{ORDER_CHANNEL_LABEL[channel]}</span>
}

type Tone = keyof typeof TONE_CLASS

/** 运营小标签（授权等），颜色与订单状态一致。 */
export function OpsBadge({ tone, children, title }: { tone: Tone; children: React.ReactNode; title?: string }) {
  return (
    <span
      title={title}
      className={cn(
        "inline-flex h-6 shrink-0 items-center gap-1 rounded-full px-2 text-xs font-medium whitespace-nowrap ring-1 ring-inset",
        TONE_CLASS[tone],
      )}
    >
      {children}
    </span>
  )
}

/** 已付款（同后端 paidOrderSQL）。 */
export function isOrderPaid(o: Pick<Order, "paid_at" | "status">) {
  return !!o.paid_at || o.status === "in_progress" || o.status === "pending_accept" || o.status === "completed"
}

/** 线下交易（未付款时注明）；钱包支付不显示。 */
export function PayChannelTag({ order }: { order: Pick<Order, "pay_channel" | "paid_at" | "status"> }) {
  if (order.pay_channel === "online") return <span className={cn(TAG, "bg-muted text-muted-foreground")}>人民币线上支付{!order.paid_at ? " · 未付" : ""}</span>
  if (order.pay_channel !== "offline") return null
  const unpaid = !order.paid_at && order.status === "pending_pay"
  return (
    <span
      className={cn(
        TAG,
        unpaid
          ? "bg-amber-500/10 text-amber-800 ring-amber-500/25 dark:text-amber-300"
          : "bg-muted text-muted-foreground ring-foreground/10",
      )}
    >
      线下{unpaid ? " · 未付" : ""}
    </span>
  )
}

/** 买家：头像 + 昵称（无昵称用用户名 / #ID）+ B站 UID。 */
export function BuyerIdentity({
  userId,
  nickname,
  username,
  avatar,
  biliUid,
  size = "sm",
  className,
}: {
  userId?: number
  nickname?: string
  username?: string
  avatar?: string
  biliUid?: string
  size?: "sm" | "md"
  className?: string
}) {
  const primary = nickname || username || (userId ? `#${userId}` : "—")
  const secondary = [
    nickname && username ? `@${username}` : "",
    biliUid ? `B站 ${biliUid}` : "",
    userId && (nickname || username) ? `#${userId}` : "",
  ].filter(Boolean)
  const src = resolveFileUrl(avatar)
  return (
    <div className={cn("flex min-w-0 items-center gap-2.5", className)}>
      <Avatar className={size === "md" ? "size-10" : "size-8"}>
        {src ? <AvatarImage src={src} alt={primary} /> : null}
        <AvatarFallback className="text-xs">{primary.replace(/^#/, "").slice(0, 1).toUpperCase()}</AvatarFallback>
      </Avatar>
      <div className="min-w-0 leading-tight">
        <div className={cn("truncate font-medium", size === "md" ? "text-base" : "text-sm")}>{primary}</div>
        {secondary.length > 0 ? (
          <div className="mt-0.5 truncate text-xs text-muted-foreground tabular-nums">{secondary.join(" · ")}</div>
        ) : null}
      </div>
    </div>
  )
}

/** 时间：今年的省略年份（10-07 14:30），其余带年份。 */
export function formatOrderTime(iso?: string | null): string {
  if (!iso) return "—"
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return "—"
  const sameYear = d.getFullYear() === new Date().getFullYear()
  return d.toLocaleString("zh-CN", {
    ...(sameYear ? {} : { year: "numeric" }),
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  })
}

/** 改订单状态（成功后提示里可以撤销）。 */
export function useSetOrderStatus(code: string, current: Order["status"]) {
  const qc = useQueryClient()
  const mut = useMutation({
    mutationFn: (status: Order["status"]) => orderApi.adminSetStatus(code, status),
    onSuccess: (_data, status) => {
      qc.invalidateQueries({ queryKey: queryKeys.orders.all })
      toast.success(`订单状态已设为「${ORDER_STATUS_LABEL[status]}」`, {
        action: { label: "撤销", onClick: () => mut.mutate(current) },
        duration: 8000,
      })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "状态更新失败"),
  })
  return mut
}

/** 「更多」菜单：修改订单状态、复制订单号、在新页面打开详情。 */
export function OrderActionsMenu({
  code,
  status,
  showOpenPage = true,
  triggerClassName,
}: {
  code: string
  status: Order["status"]
  showOpenPage?: boolean
  triggerClassName?: string
}) {
  const setStatus = useSetOrderStatus(code, status)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code)
      toast.success("已复制订单号")
    } catch {
      toast.error("复制失败")
    }
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`订单 ${code} 的更多操作`}
          disabled={setStatus.isPending}
          className={triggerClassName}
        >
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-48">
        <DropdownMenuLabel className="text-xs text-muted-foreground">修改订单状态</DropdownMenuLabel>
        <DropdownMenuRadioGroup
          value={status}
          onValueChange={(v) => {
            if (v !== status) setStatus.mutate(v as Order["status"])
          }}
        >
          {ORDER_STATUS_OPTIONS.map((s) => (
            <DropdownMenuRadioItem key={s} value={s}>
              {ORDER_STATUS_LABEL[s]}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          <DropdownMenuItem onClick={copy}>
            <CopyIcon /> 复制订单号
          </DropdownMenuItem>
          {showOpenPage ? (
            <DropdownMenuItem asChild>
              <Link to={`/owner/mall/orders/${encodeURIComponent(code)}`} target="_blank">
                <ExternalLinkIcon /> 在新页面打开
              </Link>
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
