import * as React from "react"
import { OrderPaymentPanel } from "~/components/online-payment"
import { Link, useParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  CheckCircle2Icon,
  CheckIcon,
  ClockIcon,
  CircleAlertIcon,
  FileTextIcon,
  GiftIcon,
  InfoIcon,
  KeyRoundIcon,
  MapPinIcon,
  PackageIcon,
  PencilIcon,
  ReceiptTextIcon,
  SparklesIcon,
  TicketIcon,
  TruckIcon,
  UserIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { CopyButton } from "~/components/copy-button"
import {
  BuyerIdentity,
  formatOrderTime,
  OpsBadge,
  ORDER_CHANNEL_LABEL,
  ORDER_STATUS_LABEL,
  OrderActionsMenu,
  OrderChannelTag,
  OrderStatusPill,
  PayChannelTag,
  ProductTypeTag,
} from "~/components/owner/order-bits"
import { orderApi, type OrderDetail } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { orderProgressSteps, orderPurchaseStep, orderRefundStep } from "~/lib/order-progress"
import { ShipmentPanel } from "~/components/shipment/shipment-panel"
import { DispatchForm } from "~/components/shipment/dispatch-form"
import { orderFormsApi, parseSnapshot, parseResponse } from "~/lib/api/order-forms"
import {
  addressApi,
  addressChangeApi,
  type AddressChangeRequest,
} from "~/lib/api/address"
import {
  AddressChangeReviewPanel,
  useHasPendingAddressChange,
} from "~/components/address/address-change-review-panel"
import { formatAmount, currencyLabel, formatMoney } from "~/lib/currency"
import { payChannelLabel } from "~/lib/pay-channel"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"

export default function MallOrderDetailPage() {
  const { code } = useParams()
  if (!code) return null
  return <MallOrderDetailView code={code} />
}

/**
 * 订单详情视图。既作为独立路由页（默认 embedded=false）使用，
 * 也作为 RightPanel 内嵌组件（embedded=true）使用：
 *   - embedded 时去掉外层内边距与「返回订单列表」（面板头部有关闭按钮）
 *   - 排版按自身容器宽度（@container/detail）：窄（面板、手机）单列，宽时右侧多一列「买家 / 订单信息」
 */
export function MallOrderDetailView({
  code,
  embedded = false,
}: {
  code: string
  embedded?: boolean
}) {
  return <View code={code} embedded={embedded} />
}

function View({ code, embedded = false }: { code: string; embedded?: boolean }) {
  const orderQuery = useQuery({
    queryKey: queryKeys.orders.detail(code),
    queryFn: () => orderApi.adminGet(code),
  })

  const wrap = cn("@container/detail mx-auto flex w-full flex-col gap-4", embedded ? "" : "max-w-6xl p-4 sm:p-6")

  if (orderQuery.isPending) {
    return (
      <div className={wrap}>
        <Skeleton className="h-44 w-full rounded-2xl" />
        <Skeleton className="h-64 w-full rounded-2xl" />
      </div>
    )
  }
  if (orderQuery.isError || !orderQuery.data) {
    return (
      <div className={wrap}>
        {!embedded && <BackLink />}
        <Card className="items-center gap-2 rounded-2xl p-12 text-center text-sm text-muted-foreground">
          <PackageIcon className="size-8 opacity-40" />
          订单不存在或无权访问
        </Card>
      </div>
    )
  }

  const order = orderQuery.data
  const isVirtual = order.product_type === "virtual"
  const ops = order.ops

  return (
    <div className={wrap}>
      {!embedded && <BackLink />}

      <OrderHeaderCard order={order} embedded={embedded} />

      <div className="grid items-start gap-4 @4xl/detail:grid-cols-[minmax(0,1fr)_20rem]">
        {/* 主列：买了什么 → 收货与物流 / 交付 → 应用授权 → 用户填写 → 改址记录 */}
        <div className="flex min-w-0 flex-col gap-4">
          <ItemsAndAmountCard order={order} />
          <OrderPaymentPanel code={order.code} online={order.pay_channel === "online"} buyer={false} />
          {isVirtual ? (
            <VirtualDeliveryCard order={order} />
          ) : (
            <LogisticsSection order={order} />
          )}
          {ops && ops.grants.length > 0 ? <AppGrantsCard grants={ops.grants} /> : null}
          <AdminFormsCard orderCode={order.code} />
          <AdminAddressChangesCard orderCode={order.code} />
        </div>

        {/* 侧列：买家 + B站兑换 + 订单信息（窄屏排在主列下面） */}
        <div className="flex min-w-0 flex-col gap-4 @4xl/detail:sticky @4xl/detail:top-4">
          <BuyerCard order={order} />
          {ops?.redemption ? <RedemptionCard r={ops.redemption} /> : null}
          <OrderInfoCard order={order} />
        </div>
      </div>
    </div>
  )
}

function BackLink() {
  return (
    <Button variant="ghost" size="sm" asChild className="-ml-2 w-fit">
      <Link to="/owner/mall/orders">
        <ArrowLeftIcon data-icon="inline-start" /> 返回订单列表
      </Link>
    </Button>
  )
}

/** 统一的卡片：标题 + 右侧操作 + 内容。 */
function Section({
  title,
  icon: Icon,
  action,
  children,
  className,
}: {
  title: React.ReactNode
  icon?: React.ComponentType<{ className?: string }>
  action?: React.ReactNode
  children: React.ReactNode
  className?: string
}) {
  return (
    <Card className={cn("gap-0 rounded-2xl border border-border p-4 @xl/detail:p-5", className)}>
      <div className="mb-3 flex min-h-8 items-center gap-2">
        {Icon ? <Icon className="size-4 shrink-0 text-muted-foreground" /> : null}
        <h2 className="text-sm font-semibold tracking-tight">{title}</h2>
        {action ? <div className="ml-auto flex items-center gap-1">{action}</div> : null}
      </div>
      {children}
    </Card>
  )
}

/* ───────────────────────── 顶部：订单号 + 状态 + 进度 ───────────────────────── */

function OrderHeaderCard({ order, embedded }: { order: OrderDetail; embedded: boolean }) {
  return (
    <Card className="gap-0 rounded-2xl border border-border p-4 @xl/detail:p-5">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="text-xs text-muted-foreground">订单号</p>
          <div className="flex min-w-0 items-center gap-1">
            <h1 className="truncate font-mono text-lg font-semibold tracking-tight tabular-nums @xl/detail:text-xl">
              {order.code}
            </h1>
            <CopyButton value={order.code} successMessage="已复制订单号" />
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-1">
            <ProductTypeTag type={order.product_type} />
            <OrderChannelTag channel={order.ops?.channel} source={order.source} />
            <PayChannelTag order={order} />
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <OrderStatusPill
            status={order.status}
            productType={order.product_type}
            shipmentStatus={order.shipment?.status ?? null}
          />
          <OrderActionsMenu code={order.code} status={order.status} showOpenPage={embedded} />
        </div>
      </div>

      <div className="mt-5">
        <OrderProgress order={order} />
      </div>

      {order.source === "gift" && order.gift ? (
        <div className="mt-4 flex gap-2.5 rounded-xl bg-rose-500/10 px-3 py-2.5 text-sm text-rose-900 ring-1 ring-inset ring-rose-500/20 dark:text-rose-100">
          <GiftIcon className="mt-0.5 size-4 shrink-0" aria-hidden />
          <p className="min-w-0 text-pretty">
            {order.gift.granter
              ? order.gift.granter.nickname || order.gift.granter.username
              : `用户 #${order.gift.granted_by}`}{" "}
            赠送 ·{" "}
            {order.gift.permanent
              ? "永久"
              : `到期 ${order.gift.expires_at ? new Date(order.gift.expires_at).toLocaleString() : "—"}`}
            {order.gift.status === "revoked"
              ? ` · 已于 ${order.gift.revoked_at ? new Date(order.gift.revoked_at).toLocaleString() : ""} 撤销${order.gift.revoke_reason ? `：${order.gift.revoke_reason}` : ""}`
              : order.gift.status === "expired"
                ? " · 已到期收回"
                : ""}
            {order.gift.note ? ` · 备注：${order.gift.note}` : ""}
          </p>
        </div>
      ) : null}
      {order.source === "bili_workshop" ? (
        <p className="mt-4 rounded-xl bg-muted/50 px-3 py-2 text-sm text-muted-foreground">
          B站工坊 / 小店订单兑换，无需扣积分
        </p>
      ) : null}
    </Card>
  )
}

/**
 * 订单进度：下单 → 付款 → 发货 → 签收 → 完成（虚拟商品为 交付）；
 * B站兑换前置实际购买节点。
 * 售后关单保留购买/兑换流程，按真实时间排列退款完成和商城关单，检测时间另列。
 */
export function OrderProgress({ order }: { order: OrderDetail }) {
  const purchase = orderPurchaseStep(order)
  const refund = orderRefundStep(order)
  if (order.status === "closed" && !refund) {
    return (
      <div className="flex flex-wrap items-center gap-2 rounded-xl bg-muted/50 px-3 py-2.5 text-sm text-muted-foreground">
        <ClockIcon className="size-4 shrink-0" aria-hidden />
        订单已关闭
        {order.closed_at ? <span className="tabular-nums">· {formatOrderTime(order.closed_at)}</span> : null}
        {purchase ? <span className="text-xs tabular-nums">{purchase.label} · {purchase.time ? formatOrderTime(purchase.time) : purchase.missingTime}</span> : null}
        <span className="ml-auto text-xs tabular-nums">下单 {formatOrderTime(order.placed_at)}</span>
      </div>
    )
  }
  const steps = orderProgressSteps(order)
  const current = order.status === "closed" ? -1 : steps.findIndex((s) => !s.done)
  return (
    <div className="space-y-2">
      <div className="overflow-x-auto pb-1">
        <ol
          className="grid"
          style={{ gridTemplateColumns: `repeat(${steps.length}, minmax(5.5rem, 1fr))` }}
          aria-label="订单进度"
        >
          {steps.map((s, i) => {
            const active = i === current
            return (
              <li key={s.label} className="relative flex flex-col items-center text-center" aria-current={active ? "step" : undefined}>
                {i > 0 ? (
                  <span
                    aria-hidden
                    className={cn(
                      "absolute top-2.5 right-1/2 h-0.5 w-full -translate-y-1/2",
                      s.done ? "bg-primary" : "bg-border",
                    )}
                  />
                ) : null}
                <span
                  className={cn(
                    "relative z-10 flex size-5 items-center justify-center rounded-full ring-4 ring-card",
                    s.done
                      ? "bg-primary text-primary-foreground"
                      : active
                        ? "border-2 border-primary bg-card text-primary"
                        : "bg-muted text-muted-foreground",
                  )}
                >
                  {s.done ? <CheckIcon className="size-3" strokeWidth={3} /> : <span className="size-1.5 rounded-full bg-current" />}
                </span>
                <span className={cn("mt-1.5 text-xs font-medium", !s.done && !active && "text-muted-foreground")}>
                  {s.label}
                </span>
                <span className="min-h-4 text-[10px] leading-4 text-muted-foreground tabular-nums">
                  {s.time ? formatOrderTime(s.time) : s.missingTime ?? (active ? "进行中" : "")}
                </span>
              </li>
            )
          })}
        </ol>
      </div>
      {refund ? (
        <p className="text-xs leading-5 text-muted-foreground">
          {refund.time ? `B站实际退款完成：${formatOrderTime(refund.time)}。` : "B站实际退款完成时间尚未获取，后台将继续补查。"}
          {order.ops?.redemption?.revoked_at ? ` 商城检测到售后并撤销授权：${formatOrderTime(order.ops.redemption.revoked_at)}。` : ""}
        </p>
      ) : null}
    </div>
  )
}

/* ───────────────────────── 商品与金额 ───────────────────────── */

/** 把 BuildSpecText 的输出（"颜色：黑色，尺寸：M"）拆成 [{axis,value}, ...]
 *  - 主分隔符优先全角 "，"，回退英文 ","
 *  - 键值分隔符优先全角 "："，回退英文 ":"
 *  - 解析失败的片段把整段当作 value，axis 留空
 */
function parseSpecPairs(text: string): Array<{ axis: string; value: string }> {
  if (!text) return []
  const segments = text.split(/[，,]/)
  return segments
    .map((seg) => seg.trim())
    .filter(Boolean)
    .map((seg) => {
      const idx = seg.search(/[：:]/)
      if (idx < 0) return { axis: "", value: seg }
      return {
        axis: seg.slice(0, idx).trim(),
        value: seg.slice(idx + 1).trim(),
      }
    })
}

/** 收货地址是否为空（所有字段都没填）—— 礼物订单收件人未填收货信息时会是这种情况 */
function isAddressEmpty(a: any): boolean {
  if (!a) return true
  return ![
    "recipient_name",
    "phone",
    "province",
    "city",
    "district",
    "street",
    "detail",
  ].some((k) => String(a[k] ?? "").trim() !== "")
}

function ItemsAndAmountCard({ order }: { order: OrderDetail }) {
  const cur = order.currency_code
  return (
    <Section title="商品明细" icon={ReceiptTextIcon}>
      <ul className="flex flex-col gap-3">
        {order.items.map((item) => {
          const addons = item.addons ?? []
          const coverSrc = resolveFileUrl(item.cover_url)
          const specs = parseSpecPairs(item.sku_spec_text ?? "")
          return (
            <li key={item.id} className="flex flex-col gap-3 rounded-xl bg-muted/40 p-3 ring-1 ring-inset ring-border">
              <div className="flex items-start gap-3">
                <div className="size-14 shrink-0 overflow-hidden rounded-lg bg-muted ring-1 ring-inset ring-foreground/10 @md/detail:size-16">
                  {coverSrc ? (
                    <AuthImage src={coverSrc} alt={item.product_name} className="size-full object-cover" wrapperClassName="size-full" />
                  ) : (
                    <span className="flex size-full items-center justify-center text-muted-foreground/50">
                      <PackageIcon className="size-5" />
                    </span>
                  )}
                </div>
                <div className="min-w-0 flex-1">
                  <div className="text-sm leading-snug font-semibold text-pretty @md/detail:text-base" title={`SKU ${item.sku_code}`}>
                    {item.product_name}
                  </div>
                  {specs.length > 0 ? (
                    <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                      {specs.map((p, i) => (
                        <span key={i} className="inline-flex h-6 items-center overflow-hidden rounded-full text-[11px] font-medium">
                          {p.axis ? (
                            <span className="bg-sky-500/15 px-2 text-sky-900 dark:text-sky-100">{p.axis}</span>
                          ) : null}
                          <span className="bg-sky-500/5 px-2 text-sky-900 ring-1 ring-inset ring-sky-500/15 dark:text-sky-200">
                            {p.value}
                          </span>
                        </span>
                      ))}
                    </div>
                  ) : (
                    <div className="mt-1 text-xs text-muted-foreground">默认规格</div>
                  )}
                </div>
                {/* 宽时价格在右侧 */}
                <ItemPrice item={item} currency={cur} className="hidden @md/detail:flex" />
              </div>
              {/* 窄时价格放在下面一行 */}
              <ItemPrice item={item} currency={cur} inline className="@md/detail:hidden" />

              {item.offline_phrase_snapshot ? (
                <p className="rounded-lg bg-background/70 px-3 py-2 text-sm whitespace-pre-wrap text-pretty">
                  {item.offline_phrase_snapshot}
                </p>
              ) : null}

              {addons.length > 0 && (
                <div className="rounded-lg bg-amber-500/10 px-3 py-2 text-xs ring-1 ring-inset ring-amber-500/20">
                  <div className="mb-1.5 text-[11px] font-medium text-amber-900/80 dark:text-amber-200/80">
                    增项（{addons.length}）
                  </div>
                  <ul className="flex flex-col gap-1.5">
                    {addons.map((a) => (
                      <li key={a.id} className="flex items-start justify-between gap-2 tabular-nums">
                        <div className="min-w-0 flex-1 text-amber-950 dark:text-amber-100">
                          <span className="font-medium">{a.addon_name}</span>
                          <span className="mx-1.5 opacity-50">·</span>
                          <span>{a.option_label}</span>
                          <Badge
                            variant="outline"
                            className="ml-2 h-4 border-amber-700/30 text-[9px] text-amber-900 dark:border-amber-300/30 dark:text-amber-200"
                          >
                            {a.delta_mode === "fixed" ? "固定" : "倍率"}
                          </Badge>
                          {a.delta_mode === "multiplier" && a.delta_rate_snapshot && (
                            <span className="ml-2 text-amber-900/70 dark:text-amber-200/70">×{a.delta_rate_snapshot}</span>
                          )}
                        </div>
                        <span className="shrink-0 text-amber-950 dark:text-amber-100">
                          {Number(a.delta_amount) >= 0 ? "+" : ""}
                          {formatMoney(a.delta_amount, cur)}
                        </span>
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </li>
          )
        })}
      </ul>

      <dl className="mt-4 flex flex-col gap-1.5 border-t border-border pt-4 text-sm tabular-nums">
        <div className="flex items-center justify-between text-muted-foreground">
          <dt>SKU 小计</dt>
          <dd>{formatMoney(order.subtotal, cur)}</dd>
        </div>
        <div className="flex items-center justify-between text-muted-foreground">
          <dt>增项小计</dt>
          <dd>
            {Number(order.addon_amount) >= 0 ? "+" : ""}
            {formatMoney(order.addon_amount, cur)}
          </dd>
        </div>
        <div className="mt-1 flex items-baseline justify-between border-t border-dashed border-border pt-2">
          <dt className="text-base font-semibold">订单合计</dt>
          <dd>
            <span className="text-2xl font-semibold tracking-tight">{formatAmount(order.total_amount)}</span>
            <span className="ml-1 text-sm text-muted-foreground">{currencyLabel(cur)}</span>
          </dd>
        </div>
      </dl>
    </Section>
  )
}

function ItemPrice({
  item,
  currency,
  inline = false,
  className,
}: {
  item: OrderDetail["items"][number]
  currency: string
  inline?: boolean
  className?: string
}) {
  if (inline) {
    return (
      <div className={cn("flex items-baseline justify-between gap-3 border-t border-dashed border-border pt-2 text-sm tabular-nums", className)}>
        <span className="text-muted-foreground">
          {formatMoney(item.unit_price_final, currency)} × {item.qty}
        </span>
        <span className="font-semibold">小计 {formatMoney(item.line_total, currency)}</span>
      </div>
    )
  }
  return (
    <div className={cn("shrink-0 flex-col items-end text-right tabular-nums", className)}>
      <div className="text-base font-semibold">{formatMoney(item.unit_price_final, currency)}</div>
      <div className="text-xs text-muted-foreground">× {item.qty}</div>
      <div className="mt-1 text-sm font-medium">小计 {formatMoney(item.line_total, currency)}</div>
    </div>
  )
}

/* ───────────────────────── 收货与物流 ───────────────────────── */

/** 管理员后台直接修改订单收货地址 —— 页面内联编辑，支持手动填写 + 智能识别。
 *  仅此订单生效，无需审批。 */
function AddressEditForm({
  orderCode,
  current,
  onClose,
}: {
  orderCode: string
  current: any
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [recipient, setRecipient] = React.useState(current?.recipient_name ?? "")
  const [phone, setPhone] = React.useState(current?.phone ?? "")
  const [address, setAddress] = React.useState(
    [current?.province, current?.city, current?.district, current?.street, current?.detail]
      .filter(Boolean)
      .join(""),
  )
  const [raw, setRaw] = React.useState("")

  const parseMut = useMutation({
    mutationFn: () => addressApi.parse(raw.trim()),
    onSuccess: (p) => {
      if (p.name) setRecipient(p.name)
      if (p.phone) setPhone(p.phone)
      const full = p.address || [p.province, p.city, p.district, p.street, p.detail].filter(Boolean).join("")
      if (full) setAddress(full)
      toast.success("已识别并填入")
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "识别失败"),
  })

  const saveMut = useMutation({
    mutationFn: () =>
      orderApi.adminSetAddress(orderCode, {
        new_recipient_name: recipient.trim(),
        new_phone: phone.trim(),
        new_detail: address.trim(),
      }),
    onSuccess: () => {
      toast.success("收货地址已修改")
      qc.invalidateQueries({ queryKey: queryKeys.orders.detail(orderCode) })
      qc.invalidateQueries({ queryKey: queryKeys.orders.all })
      onClose()
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "修改失败"),
  })

  const fieldCls =
    "w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50 dark:bg-input/30"

  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (!recipient.trim() || !phone.trim() || !address.trim()) {
          toast.error("收件人、电话、收货地址都要填写")
          return
        }
        saveMut.mutate()
      }}
    >
      <div className="rounded-xl border border-dashed border-border bg-muted/30 p-3">
        <div className="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
          <SparklesIcon className="size-3.5" />
          智能识别（粘贴整段收货信息自动拆分）
        </div>
        <textarea
          value={raw}
          onChange={(e) => setRaw(e.target.value)}
          rows={2}
          placeholder="例如：张三 13800138000 北京市朝阳区建国路 1 号"
          className="w-full resize-none rounded-md border border-input bg-background px-2.5 py-1.5 text-sm outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <Button
          type="button"
          size="sm"
          variant="secondary"
          className="mt-1.5"
          disabled={!raw.trim() || parseMut.isPending}
          onClick={() => parseMut.mutate()}
        >
          <SparklesIcon className="size-3.5" />
          {parseMut.isPending ? "识别中…" : "识别并填入"}
        </Button>
      </div>

      <div className="grid gap-3 @md/detail:grid-cols-2">
        <label className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">收件人</span>
          <Input value={recipient} onChange={(e) => setRecipient(e.target.value)} placeholder="收件人姓名" />
        </label>
        <label className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">联系电话</span>
          <Input value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="手机号" className="tabular-nums" />
        </label>
      </div>
      <label className="flex flex-col gap-1">
        <span className="text-xs text-muted-foreground">收货地址</span>
        <textarea
          value={address}
          onChange={(e) => setAddress(e.target.value)}
          rows={2}
          placeholder="省 / 市 / 区 + 详细地址"
          className={fieldCls}
        />
      </label>

      <div className="flex items-center gap-2">
        <Button type="submit" size="sm" disabled={saveMut.isPending}>
          {saveMut.isPending ? "保存中…" : "保存"}
        </Button>
        <Button type="button" size="sm" variant="outline" onClick={onClose}>
          取消
        </Button>
        <span className="ml-auto text-[11px] text-muted-foreground">仅本订单生效</span>
      </div>
    </form>
  )
}

function LogisticsSection({ order }: { order: OrderDetail }) {
  const [editing, setEditing] = React.useState(false)
  const [addrEditing, setAddrEditing] = React.useState(false)
  const [justApproved, setJustApproved] = React.useState(false)
  const hasShipment = !!order.shipment
  const hasPendingAddrChange = useHasPendingAddressChange(order.code)
  const canDispatch =
    !hasShipment &&
    !hasPendingAddrChange &&
    (order.status === "in_progress" || order.status === "pending_accept")
  const addr = order.address

  return (
    <>
      <Section
        title="收货地址"
        icon={MapPinIcon}
        action={
          !addrEditing ? (
            <Button size="sm" variant="outline" onClick={() => setAddrEditing(true)}>
              <PencilIcon data-icon="inline-start" /> 修改
            </Button>
          ) : null
        }
      >
        {addrEditing ? (
          <AddressEditForm orderCode={order.code} current={addr} onClose={() => setAddrEditing(false)} />
        ) : addr && !isAddressEmpty(addr) ? (
          <div className="text-sm">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="font-medium">{addr.recipient_name || "—"}</span>
              {addr.phone ? (
                <span className="inline-flex items-center gap-0.5 text-muted-foreground tabular-nums">
                  {addr.phone}
                  <CopyButton value={addr.phone} successMessage="已复制电话" />
                </span>
              ) : null}
            </div>
            <p className="mt-1.5 flex items-start gap-1 text-muted-foreground text-pretty">
              <span className="min-w-0">
                {addr.province}
                {addr.city}
                {addr.district}
                {addr.street}
                {addr.detail}
              </span>
              <CopyButton
                value={`${addr.recipient_name ?? ""} ${addr.phone ?? ""} ${[addr.province, addr.city, addr.district, addr.street, addr.detail].filter(Boolean).join("")}`.trim()}
                successMessage="已复制收货信息"
              />
            </p>
          </div>
        ) : (
          <p className="inline-flex items-center gap-1.5 rounded-full bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-800 ring-1 ring-inset ring-amber-500/25 dark:text-amber-300">
            买家还没有填写收货地址
          </p>
        )}
      </Section>

      <AddressChangeReviewPanel
        orderCode={order.code}
        onApproved={() => {
          setJustApproved(true)
          window.setTimeout(() => setJustApproved(false), 2400)
        }}
      />

      {justApproved && (
        <div
          role="status"
          aria-live="polite"
          className="flex items-center gap-2 rounded-xl bg-emerald-500/10 px-4 py-2.5 text-sm text-emerald-900 ring-1 ring-inset ring-emerald-500/25 motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-top-1 dark:text-emerald-100"
        >
          <CheckCircle2Icon className="size-4" aria-hidden />
          <span>地址已更新，可以继续发货</span>
        </div>
      )}

      <Section
        title="物流"
        icon={TruckIcon}
        action={
          hasShipment ? (
            <Button variant="ghost" size="sm" onClick={() => setEditing((v) => !v)}>
              {editing ? "取消" : "修改单号"}
            </Button>
          ) : null
        }
      >
        {hasShipment && !editing && (
          <ShipmentPanel orderCode={order.code} productType="physical" initial={order.shipment ?? undefined} mode="admin" />
        )}

        {hasShipment && editing && (
          <DispatchForm
            orderCode={order.code}
            mode="update"
            defaults={{
              carrier_code: order.shipment?.carrier_code,
              tracking_number: order.shipment?.tracking_number,
              sender_phone: order.shipment?.sender_phone,
              receiver_phone: order.shipment?.receiver_phone,
              note: order.shipment?.note,
            }}
            onDone={() => setEditing(false)}
          />
        )}

        {canDispatch && <DispatchForm orderCode={order.code} mode="dispatch" />}

        {!hasShipment && hasPendingAddrChange && (
          <div className="rounded-xl border border-dashed border-amber-500/40 bg-amber-500/10 px-4 py-6 text-center text-sm text-amber-900 dark:text-amber-100">
            有待审批的改址申请，请先在上方处理后再发货
          </div>
        )}

        {!hasShipment && !canDispatch && !hasPendingAddrChange && (
          <div className="rounded-xl border border-dashed border-border bg-muted/30 px-4 py-6 text-center text-sm text-muted-foreground">
            订单当前状态（{ORDER_STATUS_LABEL[order.status]}）暂不支持发货
          </div>
        )}
      </Section>
    </>
  )
}

function VirtualDeliveryCard({ order }: { order: OrderDetail }) {
  return (
    <Section title="交付" icon={PackageIcon}>
      <ShipmentPanel orderCode={order.code} productType="virtual" mode="admin" />
    </Section>
  )
}

/* ───────────────────────── 侧列：买家 / 订单信息 ───────────────────────── */

function BuyerCard({ order }: { order: OrderDetail }) {
  const b = order.buyer
  return (
    <Section title="买家" icon={UserIcon}>
      <BuyerIdentity
        size="md"
        userId={order.buyer_user_id}
        nickname={b?.nickname}
        username={b?.username}
        avatar={b?.avatar}
        biliUid={b?.bili_uid}
      />
    </Section>
  )
}

function OrderInfoCard({ order }: { order: OrderDetail }) {
  return (
    <Section title="订单信息" icon={FileTextIcon}>
      <dl className="flex flex-col gap-2 text-sm">
        {order.ops?.channel ? <InfoRow label="来源">{ORDER_CHANNEL_LABEL[order.ops.channel]}</InfoRow> : null}
        <InfoRow label="支付方式">
          {payChannelLabel(order.pay_channel)}
          {!order.paid_at && order.status === "pending_pay" ? (
            <span className="ml-1.5 text-amber-700 dark:text-amber-300">未支付</span>
          ) : null}
        </InfoRow>
        <InfoRow label="下单时间">{formatOrderTime(order.placed_at)}</InfoRow>
        {order.paid_at ? <InfoRow label="付款时间">{formatOrderTime(order.paid_at)}</InfoRow> : null}
        {order.closed_at ? <InfoRow label="关闭时间">{formatOrderTime(order.closed_at)}</InfoRow> : null}
        <InfoRow label="订单状态">{ORDER_STATUS_LABEL[order.status]}</InfoRow>
        <InfoRow label="商品 ID">#{order.product_id}</InfoRow>
      </dl>
      {order.note ? (
        <div className="mt-3 rounded-xl bg-muted/50 px-3 py-2 text-sm">
          <div className="text-xs text-muted-foreground">买家备注</div>
          <p className="mt-0.5 whitespace-pre-wrap text-pretty">{order.note}</p>
        </div>
      ) : null}
      {order.offline_phrase_snapshot ? (
        <div className="mt-3 rounded-xl bg-muted/50 px-3 py-2 text-sm">
          <div className="text-xs text-muted-foreground">线下交易说明</div>
          <p className="mt-0.5 whitespace-pre-wrap text-pretty">{order.offline_phrase_snapshot}</p>
        </div>
      ) : null}
    </Section>
  )
}

function InfoRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-right tabular-nums">{children}</dd>
    </div>
  )
}

/* ───────────────────────── B站兑换 / 应用授权 ───────────────────────── */

type RedemptionOps = NonNullable<NonNullable<OrderDetail["ops"]>["redemption"]>

function RedemptionCard({ r }: { r: RedemptionOps }) {
  return (
    <Section title="B站兑换" icon={TicketIcon}>
      {r.revoked_at ? (
        <div className="mb-3 rounded-xl bg-rose-500/10 px-3 py-2 text-sm text-rose-900 ring-1 ring-inset ring-rose-500/20 dark:text-rose-100">
          商城于 {formatOrderTime(r.revoked_at)} 检测到B站售后，自动关闭订单并撤销授权
          {r.revoke_reason ? `（${r.revoke_reason}）` : ""}
        </div>
      ) : null}
      <dl className="flex flex-col gap-2 text-sm">
        <InfoRow label="B站订单号">
          <span className="inline-flex items-center gap-0.5 font-mono">
            {r.external_order_id}
            <CopyButton value={r.external_order_id} successMessage="已复制B站订单号" />
          </span>
        </InfoRow>
        <InfoRow label="来源">{r.source === "shop" ? "B站小店" : "B站工坊"}</InfoRow>
        {r.account_label ? <InfoRow label="B站店铺">{r.account_label}</InfoRow> : null}
        {r.external_label ? <InfoRow label="B站商品">{r.external_label}</InfoRow> : null}
        <InfoRow label="数量">{r.qty}</InfoRow>
        {r.bili_name ? <InfoRow label="B站买家">{r.bili_name}</InfoRow> : null}
        <InfoRow label="B站购买时间">{r.purchased_at ? formatOrderTime(r.purchased_at) : "未获取"}</InfoRow>
        <InfoRow label="兑换时间">{formatOrderTime(r.created_at)}</InfoRow>
        {r.refunded_at || r.revoked_at ? <InfoRow label="B站退款完成时间">{r.refunded_at ? formatOrderTime(r.refunded_at) : "未获取，后台继续补查"}</InfoRow> : null}
        <InfoRow label="提交兑换">{r.attempts} 次</InfoRow>
        <InfoRow label="退款巡检">{r.refund_checked_at ? formatOrderTime(r.refund_checked_at) : "还没有巡检"}</InfoRow>
      </dl>
    </Section>
  )
}

type GrantOps = NonNullable<OrderDetail["ops"]>["grants"][number]

function AppGrantsCard({ grants }: { grants: GrantOps[] }) {
  return (
    <Section title="应用授权" icon={KeyRoundIcon}>
      <ul className="flex flex-col gap-2">
        {grants.map((g, i) => {
          const state = g.suspended_at ? "已暂停" : g.revoked_at ? "已撤销" : "有效"
          const tone = g.suspended_at ? "warn" : g.revoked_at ? "muted" : "success"
          const days = Math.round(g.seconds / 86400)
          return (
            <li key={i} className="flex items-center justify-between gap-3 rounded-xl bg-muted/40 px-3 py-2 text-sm ring-1 ring-inset ring-border">
              <span className="min-w-0">
                <span className="font-medium">{g.permanent ? "永久授权" : `${days} 天授权`}</span>
                <span className="ml-2 text-xs text-muted-foreground tabular-nums">生效 {formatOrderTime(g.effective_at)}</span>
              </span>
              <OpsBadge tone={tone}>{state}</OpsBadge>
            </li>
          )
        })}
      </ul>
    </Section>
  )
}

/* ───────────────────────── 用户填写的交付表单（只读） ───────────────────────── */

function AdminFormsCard({ orderCode }: { orderCode: string }) {
  const query = useQuery({
    queryKey: ["admin-forms", orderCode],
    queryFn: () => orderFormsApi.adminList(orderCode),
  })
  if (query.isPending) return null
  if (query.isError) {
    return <Card className="rounded-2xl p-4 text-sm text-destructive">加载用户填写失败</Card>
  }
  const items = query.data?.items ?? []
  const summary = query.data?.summary
  if (items.length === 0) return null

  return (
    <Section
      title="用户填写"
      icon={FileTextIcon}
      action={
        summary ? (
          <span className="text-xs text-muted-foreground tabular-nums">
            必填 {summary.submitted_required}/{summary.total_required}
            {summary.total_optional > 0 ? ` · 可选 ${summary.submitted_optional}/${summary.total_optional}` : ""}
          </span>
        ) : null
      }
    >
      <ul className="flex flex-col gap-3">
        {items.map((entry) => (
          <FormEntryReadOnly key={entry.id} entry={entry} />
        ))}
      </ul>
    </Section>
  )
}

function FormEntryReadOnly({
  entry,
}: {
  entry: { id: number; title: string; subject_type: string; subject_label?: string; is_required: boolean; status: string; submitted_at?: string; schema_snapshot: string; response: string }
}) {
  const snap = React.useMemo(() => parseSnapshot(entry.schema_snapshot), [entry.schema_snapshot])
  const resp = React.useMemo(() => parseResponse(entry.response), [entry.response])
  const submitted = entry.status === "submitted"

  return (
    <li className="rounded-xl bg-muted/40 p-3 ring-1 ring-inset ring-border">
      <div className="mb-2 flex flex-wrap items-center gap-1.5">
        <span className="mr-1 text-sm font-medium">{entry.title}</span>
        <Badge variant="outline" className="h-5 text-[10px]">
          {entry.subject_type === "sku" ? "SKU" : "增项"}
        </Badge>
        {entry.is_required ? (
          <Badge className="h-5 bg-rose-600 text-[10px] text-white hover:bg-rose-600/90">必填</Badge>
        ) : (
          <Badge variant="outline" className="h-5 text-[10px]">
            可选
          </Badge>
        )}
        {submitted ? (
          <Badge className="h-5 bg-emerald-600 text-[10px] text-white hover:bg-emerald-600/90">已提交</Badge>
        ) : (
          <Badge variant="secondary" className="h-5 text-[10px]">
            未提交
          </Badge>
        )}
        {entry.subject_label && <span className="text-xs text-muted-foreground">来自 {entry.subject_label}</span>}
        {submitted && entry.submitted_at && (
          <span className="ml-auto text-xs text-muted-foreground tabular-nums">{formatOrderTime(entry.submitted_at)}</span>
        )}
      </div>
      {!submitted ? (
        <p className="text-xs text-muted-foreground">用户尚未填写本份表单。</p>
      ) : (
        <dl className="grid grid-cols-1 gap-2 text-sm">
          {snap.fields.map((f) => {
            const v = resp[f.code]
            return (
              <div
                key={f.code}
                className="grid grid-cols-1 gap-1 border-t border-dashed border-border pt-2 first:border-t-0 first:pt-0 @md/detail:grid-cols-[8.75rem_1fr] @md/detail:gap-3"
              >
                <dt className="text-xs text-muted-foreground">
                  {f.label}
                  {f.is_required && <span className="ml-1 text-rose-600 dark:text-rose-400">*</span>}
                </dt>
                <dd className="min-w-0 break-words text-pretty">{renderValue(f.type, v, f.options)}</dd>
              </div>
            )
          })}
        </dl>
      )}
    </li>
  )
}

function renderValue(
  type: string,
  value: unknown,
  options?: { value: string; label: string }[],
): React.ReactNode {
  if (value == null || value === "") {
    return <span className="text-muted-foreground/60">—</span>
  }
  // radio：把 opt_xx 映射为 label
  if (type === "radio" && typeof value === "string") {
    const opt = options?.find((o) => o.value === value)
    return <span>{opt?.label ?? value}</span>
  }
  if (type === "checkbox" && Array.isArray(value)) {
    if (value.length === 0) return <span className="text-muted-foreground/60">—</span>
    return (
      <div className="flex flex-wrap gap-1">
        {(value as string[]).map((v) => {
          const opt = options?.find((o) => o.value === v)
          return (
            <Badge key={v} variant="secondary" className="text-[11px]">
              {opt?.label ?? v}
            </Badge>
          )
        })}
      </div>
    )
  }
  if (type === "file" && typeof value === "string") {
    return <FilePreview url={value} />
  }
  if (type === "textarea" && typeof value === "string") {
    return <span className="whitespace-pre-wrap">{value}</span>
  }
  return <span>{String(value)}</span>
}

const IMAGE_EXT = /\.(png|jpg|jpeg|gif|webp|avif|bmp|svg)(\?|$)/i
const VIDEO_EXT = /\.(mp4|webm|mov|m4v|ogv)(\?|$)/i

function FilePreview({ url }: { url: string }) {
  const resolved = resolveFileUrl(url) ?? url
  const isImage = IMAGE_EXT.test(url)
  const isVideo = VIDEO_EXT.test(url)
  const filename = decodeURIComponent(url.split("?")[0]?.split("/").pop() ?? "file")

  // HEAD 取文件大小，best-effort
  const [size, setSize] = React.useState<number | null>(null)
  React.useEffect(() => {
    if (isImage || isVideo) return
    let alive = true
    fetch(resolved, { method: "HEAD" })
      .then((r) => {
        const len = r.headers.get("content-length")
        if (alive && len) setSize(Number(len))
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [resolved, isImage, isVideo])

  if (isImage) {
    return (
      <a href={resolved} target="_blank" rel="noreferrer" className="inline-block max-w-full">
        <AuthImage
          src={resolved}
          alt={filename}
          loading="lazy"
          decoding="async"
          className="max-h-48 max-w-full rounded-lg object-contain @md/detail:max-w-xs"
          wrapperClassName="h-48 w-48 max-w-full rounded-lg"
        />
      </a>
    )
  }
  if (isVideo) {
    return <video src={resolved} controls preload="metadata" className="max-h-56 max-w-full rounded-lg bg-black @md/detail:max-w-xs" />
  }
  return (
    <a
      href={resolved}
      target="_blank"
      rel="noreferrer"
      className="inline-flex max-w-full items-center gap-2 rounded-md bg-muted/60 px-3 py-1.5 text-sm hover:bg-muted"
    >
      <FileTextIcon className="size-4 shrink-0 text-muted-foreground" />
      <span className="truncate font-medium">{filename}</span>
      {size != null && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{formatFileSize(size)}</span>}
    </a>
  )
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GB`
}

/* ───────────────────────── 收货地址变更历史 ───────────────────────── */

function AdminAddressChangesCard({ orderCode }: { orderCode: string }) {
  const query = useQuery({
    queryKey: ["admin-address-changes", orderCode],
    queryFn: () => addressChangeApi.adminList(orderCode),
  })
  if (query.isPending || query.isError) return null // 非实体订单或无权限：静默
  const rows = query.data ?? []
  if (rows.length === 0) return null

  return (
    <Section
      title="收货地址变更记录"
      icon={MapPinIcon}
      action={<span className="text-xs text-muted-foreground tabular-nums">共 {rows.length} 条</span>}
    >
      <ol className="relative ml-1 border-l border-border">
        {rows.map((req) => (
          <AddressChangeRow key={req.id} req={req} />
        ))}
      </ol>
    </Section>
  )
}

function AddressChangeRow({ req }: { req: AddressChangeRequest }) {
  const tone =
    req.status === "approved"
      ? "bg-emerald-500"
      : req.status === "rejected"
        ? "bg-rose-500"
        : req.status === "canceled"
          ? "bg-muted-foreground/40"
          : "bg-amber-500"
  const statusLabel =
    req.status === "approved"
      ? "已通过"
      : req.status === "rejected"
        ? "已拒绝"
        : req.status === "canceled"
          ? "已取消"
          : "待审核"
  return (
    <li className="relative pb-5 pl-5 last:pb-0">
      <span className={cn("absolute top-1 left-[-5px] size-2.5 rounded-full ring-2 ring-card", tone)} aria-hidden />
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <Badge variant="outline" className="h-5 text-[10px]">
          {statusLabel}
        </Badge>
        <span className="text-muted-foreground tabular-nums">{formatOrderTime(req.created_at)}</span>
        <span className="text-muted-foreground">申请人 #{req.requested_by}</span>
      </div>
      <div className="mt-2 grid grid-cols-1 gap-2 text-xs @md/detail:grid-cols-2">
        <div className="rounded-lg bg-muted/50 px-3 py-2">
          <div className="mb-0.5 text-[10px] text-muted-foreground">原地址</div>
          <div className="font-medium">
            {req.old_recipient_name || "—"} · {req.old_phone || "—"}
          </div>
          <div className="text-muted-foreground text-pretty">
            {[req.old_province, req.old_city, req.old_district, req.old_street, req.old_detail].filter(Boolean).join(" ")}
          </div>
        </div>
        <div className="rounded-lg bg-sky-500/10 px-3 py-2">
          <div className="mb-0.5 text-[10px] text-muted-foreground">新地址</div>
          <div className="font-medium">
            {req.new_recipient_name} · {req.new_phone}
          </div>
          <div className="text-muted-foreground text-pretty">
            {[req.new_province, req.new_city, req.new_district, req.new_street, req.new_detail].filter(Boolean).join(" ")}
          </div>
        </div>
      </div>
      {req.reason && (
        <div className="mt-2 text-xs text-muted-foreground">
          <span className="text-foreground/80">理由：</span>
          <span className="text-pretty">{req.reason}</span>
        </div>
      )}
      {(req.review_note || req.reviewed_at) && (
        <div className="mt-1 text-xs text-muted-foreground tabular-nums">
          {req.reviewed_at && <span>审核于 {formatOrderTime(req.reviewed_at)}</span>}
          {req.reviewed_by != null && <span className="ml-2">审核人 #{req.reviewed_by}</span>}
          {req.review_note && <span className="ml-2">· 备注：{req.review_note}</span>}
        </div>
      )}
    </li>
  )
}
