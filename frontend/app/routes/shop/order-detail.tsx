import * as React from "react"
import { OrderPaymentPanel } from "~/components/online-payment"
import { Link, useNavigate, useParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import {
  CheckIcon,
  ChevronDownIcon,
  CopyIcon,
  MapPinIcon,
  PencilIcon,
} from "lucide-react"
import { toast } from "sonner"

import { MAppBar } from "~/components/shop/m-app-bar"
import { MSection } from "~/components/shop/m-section"
import { MPriceRow } from "~/components/shop/m-price-row"
import { MTimeline, type TimelineNode } from "~/components/shop/m-timeline"
import { MActionBar } from "~/components/shop/m-action-bar"
import { ShopIdentity } from "~/components/mall/shop-identity"
import { ShipmentPanel } from "~/components/shipment/shipment-panel"
import { VirtualGiftPanel } from "~/components/virtual-gift/virtual-gift-panel"
import { AppDeliveryPanel } from "~/components/mall/app-delivery-panel"
import { OrderFormsRunner } from "~/components/form-schema/order-form-runner"
import { AddressChangeBanner } from "~/components/address/address-change-banner"
import { AddressChangeDialog } from "~/components/address/address-change-dialog"
import { AddressFillDialog } from "~/components/address/address-fill-dialog"
import { Skeleton } from "~/components/ui/skeleton"
import { orderFormsApi } from "~/lib/api/order-forms"
import {
  deriveDisplayStatus,
  orderApi,
  type Order,
  type OrderDetail,
} from "~/lib/api/mall"
import { currencyLabel, formatMoney } from "~/lib/currency"
import { payChannelLabel } from "~/lib/pay-channel"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

const STATUS_HEADLINE: Record<
  Order["status"],
  { title: string; sub: string }
> = {
  pending_ops: { title: "待商家报价", sub: "商家审核后即可继续" },
  quoted: { title: "已报价 · 待支付", sub: "请尽快完成支付" },
  pending_pay: { title: "待支付", sub: "请前往支付以继续订单流程" },
  pending_form: { title: "待填写表单", sub: "完成必填表单后将进入履约" },
  in_progress: { title: "履约中", sub: "请耐心等待商家处理" },
  pending_accept: { title: "待验收", sub: "请确认收货以完成订单" },
  completed: { title: "已完成", sub: "感谢你的购买" },
  closed: { title: "已关闭", sub: "" },
}

const TONE_BANNER: Record<
  ReturnType<typeof deriveDisplayStatus>["tone"],
  string
> = {
  success: "from-emerald-50 to-emerald-50/40 text-emerald-900",
  info: "from-sky-50 to-sky-50/40 text-sky-900",
  warn: "from-amber-50 to-amber-50/40 text-amber-950",
  danger: "from-rose-50 to-rose-50/40 text-rose-900",
  muted: "from-foreground/[0.04] to-foreground/[0.02] text-foreground/80",
}

export default function ShopOrderDetailPage() {
  const { code } = useParams()
  if (!code) return null
  return <OrderDetailView code={code} />
}

function OrderDetailView({ code }: { code: string }) {
  const navigate = useNavigate()
  const orderQuery = useQuery({
    queryKey: queryKeys.orders.detail(code),
    queryFn: () => orderApi.get(code),
  })

  if (orderQuery.isPending) {
    return (
      <div className="min-h-svh bg-[#fafafa]">
        <MAppBar title="订单详情" backTo="/orders" />
        <div className="flex flex-col gap-3 px-2.5 pt-3">
          <Skeleton className="h-20 w-full rounded-2xl" />
          <Skeleton className="h-40 w-full rounded-2xl" />
          <Skeleton className="h-32 w-full rounded-2xl" />
        </div>
      </div>
    )
  }
  if (orderQuery.isError || !orderQuery.data) {
    return (
      <div className="min-h-svh bg-[#fafafa]">
        <MAppBar title="订单详情" backTo="/orders" />
        <div className="mx-auto mt-16 flex max-w-sm flex-col items-center gap-3 px-6 text-center">
          <p className="text-[14px] text-muted-foreground">订单不存在或加载失败</p>
          <button
            type="button"
            onClick={() => orderQuery.refetch()}
            className="grid h-10 place-items-center rounded-full bg-foreground px-5 text-[13px] font-medium text-white transition active:scale-[0.97]"
          >
            重试
          </button>
        </div>
      </div>
    )
  }

  const order = orderQuery.data
  const derived = deriveDisplayStatus({
    status: order.status,
    product_type: order.product_type,
    shipment_status: (order.shipment?.status ?? null) as
      | "pending"
      | "dispatched"
      | "in_transit"
      | "delivering"
      | "delivered"
      | "exception"
      | null,
  })
  const headline =
    order.status === "pending_pay" && order.pay_channel === "offline"
      ? {
          title: "待支付",
          sub: "请按下方说明完成站外付款，商家确认后再发货",
        }
      : STATUS_HEADLINE[order.status]
  const isPhysical = order.product_type === "physical"
  const isVirtual = order.product_type === "virtual"

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <MAppBar
        title="订单详情"
        backTo="/orders"
        right={<CopyOrderCodeButton code={order.code} />}
      />

      <main
        className="flex flex-col gap-4 px-2.5 pt-3"
        style={{ paddingBottom: "calc(env(safe-area-inset-bottom) + 96px)" }}
      >
        {order.merchant_name ? (
          <div className="rounded-2xl bg-white px-3 py-1 shop-card">
            <ShopIdentity
              surface="shop"
              code={order.merchant_code}
              name={order.merchant_name}
              logoUrl={order.merchant_logo_url}
              size="md"
            />
          </div>
        ) : null}

        {/* 状态横幅 */}
        <div
          className={cn(
            "rounded-2xl bg-gradient-to-br px-4 py-4 shop-card",
            TONE_BANNER[derived.tone],
          )}
        >
          <div className="flex items-center gap-2 text-[11px] font-medium uppercase tracking-wider opacity-70">
            <span>{derived.label}</span>
            <span>·</span>
            <span className="font-mono tabular-nums">{order.code.slice(-8)}</span>
          </div>
          <div className="mt-1 text-[17px] font-semibold tracking-tight">
            {headline.title}
          </div>
          {headline.sub && (
            <p className="mt-1 text-[13px] opacity-80">{headline.sub}</p>
          )}
        </div>

        {/* 商品 */}
        <MSection title="商品">
          {order.source === "bili_workshop" && <p className="text-sm text-muted-foreground">B站工坊订单兑换 · 无需扣积分</p>}
          <ul className="flex flex-col gap-3">
            {order.items.map((item) => (
              <li
                key={item.id}
                className="flex flex-col gap-2.5 rounded-2xl bg-white p-3.5 shop-card"
              >
                <div className="min-w-0">
                  <p className="line-clamp-2 text-[15px] font-semibold leading-snug tracking-tight">
                    {item.product_name}
                  </p>
                  {item.sku_spec_text ? (
                    <p className="mt-0.5 break-all text-[11px] text-muted-foreground">
                      {item.sku_spec_text}
                    </p>
                  ) : null}
                </div>

                <div className="flex flex-col gap-1.5">
                  <MPriceRow
                    kind="main"
                    label={item.product_name}
                    sub="主商品"
                    unit={formatMoney(item.unit_base_price, order.currency_code)}
                    qty={item.qty}
                    total={formatMoney(
                      mulQty(item.unit_base_price, item.qty),
                      order.currency_code,
                    )}
                    delay={0}
                  />
                  {item.sku_spec_text && (
                    <MPriceRow
                      kind="spec"
                      label="规格"
                      sub={item.sku_spec_text}
                      delay={30}
                    />
                  )}
                  {(item.addons ?? []).map((a, i) => (
                    <MPriceRow
                      key={a.id}
                      kind="addon"
                      label={a.addon_name || a.option_label}
                      sub={a.option_label}
                      unit={`${Number(a.delta_amount) >= 0 ? "+" : ""}${formatMoney(a.delta_amount, order.currency_code)}`}
                      qty={item.qty}
                      total={`${Number(a.delta_amount) >= 0 ? "+" : ""}${formatMoney(
                        mulQty(a.delta_amount, item.qty),
                        order.currency_code,
                      )}`}
                      delay={60 + i * 30}
                    />
                  ))}
                </div>

                <div className="flex items-baseline justify-end gap-2 border-t border-black/[0.04] pt-2.5">
                  <span className="text-[11px] text-muted-foreground">本商品合计</span>
                  <span className="text-[18px] font-semibold tabular-nums tracking-tight">
                    {formatMoney(item.line_total, order.currency_code)}
                  </span>
                </div>
                {item.offline_phrase_snapshot ? (
                  <p className="whitespace-pre-wrap rounded-xl bg-[#fafafa] px-3 py-2 text-[13px] leading-relaxed text-foreground/85">
                    {item.offline_phrase_snapshot}
                  </p>
                ) : null}
              </li>
            ))}
          </ul>
        </MSection>

        {/* 支付 */}
        <MSection title="支付与时间">
          <div className="flex flex-col rounded-2xl bg-white px-4 py-2 shop-card">
            <KvRow
              label={order.paid_at ? "已付金额" : "应付金额"}
              value={
                <span className="text-[18px] font-semibold tabular-nums tracking-tight">
                  {formatMoney(order.total_amount, order.currency_code)}{" "}
                  <span className="text-[12px] font-normal text-muted-foreground">
                    {currencyLabel(order.currency_code)}
                  </span>
                </span>
              }
            />
            <KvRow
              label="支付方式"
              value={payChannelLabel(order.pay_channel)}
            />
            <KvRow
              label="支付时间"
              value={
                order.paid_at
                  ? new Date(order.paid_at).toLocaleString()
                  : "未支付"
              }
            />
            <KvRow
              label="下单时间"
              value={new Date(order.placed_at).toLocaleString()}
            />
            {order.closed_at && (
              <KvRow
                label="关闭时间"
                value={new Date(order.closed_at).toLocaleString()}
              />
            )}
            {order.offline_phrase_snapshot ? (
              <div
                data-offline-phrase
                className="border-t border-black/[0.04] py-3"
              >
                <div className="mb-1 text-[12px] text-muted-foreground">
                  线下交易说明
                </div>
                <p className="whitespace-pre-wrap text-[13px] leading-relaxed text-foreground/90">
                  {order.offline_phrase_snapshot}
                </p>
              </div>
            ) : null}
          </div>
        </MSection>

        <OrderPaymentPanel code={order.code} online={order.pay_channel === "online"} />
        {/* 订单流转时间线 */}
        <MSection title="订单流转">
          <MTimeline nodes={buildTimeline(order)} />
        </MSection>

        {/* 实体专属：地址 + 物流 */}
        {isPhysical && <PhysicalSections order={order} />}

        {/* 虚拟专属：兑换资源。Deck 插件混合实体订单也要展示客户端 CTA。 */}
        {(isVirtual || order.deck_plugin_client_delivery) && (
          <MSection title="兑换资源">
            <RedeemHelp />
            <div className="m-gift-wrap rounded-2xl bg-white p-1 shop-card">
              <VirtualGiftPanel
                orderCode={order.code}
                hideIfEmpty={!!order.application_delivery}
                clientDelivery={!!order.deck_plugin_client_delivery}
              />
            </div>
          </MSection>
        )}

        <AppDeliveryPanel
          orderCode={order.code}
          enabled={
            order.status !== "closed" &&
            (!!order.paid_at ||
              order.status === "completed" ||
              order.status === "in_progress" ||
              order.status === "pending_accept")
          }
        />

        {/* 交付表单（按需） */}
        <OrderFormsBlock orderCode={order.code} />

        {/* 备注 */}
        {order.note && (
          <MSection title="备注">
            <p className="select-text rounded-2xl bg-white p-4 text-[13px] leading-relaxed text-foreground/90 shop-card">
              {order.note}
            </p>
          </MSection>
        )}
      </main>

      <BottomActions order={order} onGo={navigate} />

      <style>{`
        @keyframes m-order-card-in {
          from { opacity: 0; transform: translateY(6px); }
          to { opacity: 1; transform: translateY(0); }
        }
        .m-order-card-in { animation: m-order-card-in 320ms cubic-bezier(0.22,1,0.36,1) both; }
        @keyframes m-price-row-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
        .m-price-row { animation: m-price-row-in 280ms cubic-bezier(0.22,1,0.36,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .m-order-card-in, .m-price-row { animation: none !important; }
        }
      `}</style>
    </div>
  )
}

/* ───────────────────────── 子区块 ───────────────────────── */

function KvRow({
  label,
  value,
}: {
  label: string
  value: React.ReactNode
}) {
  return (
    <div className="flex items-center justify-between border-b border-black/[0.04] py-2.5 last:border-b-0">
      <dt className="text-[12px] text-muted-foreground">{label}</dt>
      <dd className="text-[13px] tabular-nums">{value}</dd>
    </div>
  )
}

function CopyOrderCodeButton({ code }: { code: string }) {
  const [copied, setCopied] = React.useState(false)
  const timer = React.useRef<number | null>(null)
  React.useEffect(() => () => {
    if (timer.current) window.clearTimeout(timer.current)
  }, [])
  return (
    <button
      type="button"
      aria-label={copied ? "已复制" : "复制订单号"}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(code)
          setCopied(true)
          toast.success("已复制订单号")
          if (timer.current) window.clearTimeout(timer.current)
          timer.current = window.setTimeout(() => setCopied(false), 1500)
        } catch {
          toast.error("复制失败，请长按订单号手动复制")
        }
      }}
      className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
    >
      {copied ? (
        <CheckIcon className="size-5 text-emerald-600" />
      ) : (
        <CopyIcon className="size-[18px]" />
      )}
    </button>
  )
}

function PhysicalSections({ order }: { order: OrderDetail }) {
  const [changeOpen, setChangeOpen] = React.useState(false)
  const [fillOpen, setFillOpen] = React.useState(false)
  const addr = order.address
  const shipStatus = order.shipment?.status ?? "pending"
  const shipped = shipStatus !== "pending"
  const isGift = order.source === "gift_batch"
  const fillableStatus =
    order.status === "pending_form" ||
    order.status === "in_progress" ||
    order.status === "pending_accept"
  const canFill = !addr && !shipped && fillableStatus
  // 礼物订单走「直接改址」（截止时间前、无审批）；其余走改址申请。
  const canChange =
    !!addr && !shipped && (isGift ? order.gift_address_editable === true : true)
  const blockedReason = !addr
    ? shipped
      ? "订单已发货，无法再补录地址"
      : !fillableStatus
        ? "订单当前状态不支持补录收货地址"
        : null
    : null

  return (
    <>
      <MSection title="收货地址">
        {addr ? (
          <div className="flex flex-col gap-1 rounded-2xl bg-white px-4 py-3.5 shop-card">
            <div className="flex items-center gap-2">
              <MapPinIcon className="size-4 text-foreground/40" />
              <span className="text-[14px] font-semibold tracking-tight">
                {addr.recipient_name}
              </span>
              <span className="text-[12px] tabular-nums text-muted-foreground">
                {addr.phone}
              </span>
            </div>
            <p className="pl-6 text-[13px] leading-relaxed text-foreground/80">
              {addr.province}
              {addr.city}
              {addr.district}
              {addr.street}
              {addr.detail}
            </p>
            {canChange && (
              <button
                type="button"
                onClick={() => setChangeOpen(true)}
                className="ml-6 mt-1 inline-flex items-center gap-1 self-start rounded-full bg-foreground/[0.05] px-2.5 py-1 text-[11px] font-medium text-foreground/70 transition active:scale-[0.97]"
              >
                <PencilIcon className="size-3" />{" "}
                {isGift ? "修改收货地址" : "申请修改地址"}
              </button>
            )}
          </div>
        ) : (
          <div className="flex items-center justify-between gap-2 rounded-2xl bg-white px-4 py-3.5 shop-card">
            <span className="text-[13px] text-muted-foreground">
              {canFill ? "该订单未关联收货地址" : blockedReason ?? "暂无收货地址"}
            </span>
            {canFill && (
              <button
                type="button"
                onClick={() => setFillOpen(true)}
                className="grid h-9 place-items-center rounded-full bg-foreground px-3.5 text-[12px] font-medium text-white transition active:scale-[0.97]"
              >
                补录地址
              </button>
            )}
          </div>
        )}
        {addr && !isGift && (
          <AddressChangeBanner
            orderCode={order.code}
            onRequestChange={canChange ? () => setChangeOpen(true) : undefined}
            frameClassName="m-banner-wrap rounded-2xl bg-white p-1 shop-card"
          />
        )}
        <AddressChangeDialog
          open={changeOpen}
          onOpenChange={setChangeOpen}
          orderCode={order.code}
          currentAddress={addr ?? undefined}
          mode={isGift ? "gift" : "approval"}
        />
        <AddressFillDialog
          open={fillOpen}
          onOpenChange={setFillOpen}
          orderCode={order.code}
        />
      </MSection>

      <MSection title="物流">
        <div className="rounded-2xl bg-white p-1 shop-card m-shipment-wrap">
          <ShipmentPanel
            orderCode={order.code}
            productType={order.product_type}
            initial={order.shipment ?? undefined}
            mode="user"
          />
        </div>
      </MSection>
    </>
  )
}

function RedeemHelp() {
  const [open, setOpen] = React.useState(false)
  return (
    <div className="rounded-2xl bg-emerald-50/60 px-3.5 py-2.5 ring-1 ring-inset ring-emerald-600/10">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center justify-between gap-2 text-left"
        aria-expanded={open}
      >
        <span className="text-[12px] font-semibold tracking-tight text-emerald-900">
          如何使用兑换资源？
        </span>
        <ChevronDownIcon
          className={cn(
            "size-4 text-emerald-800/60 transition-transform duration-200",
            open && "rotate-180",
          )}
        />
      </button>
      {open && (
        <p className="mt-1.5 text-[12px] leading-relaxed text-emerald-900/80">
          兑换资源在支付完成后自动发放。点击下方"复制"或"下载"即可获取兑换码/卡密/素材；如有问题请联系商家。
        </p>
      )}
    </div>
  )
}

function OrderFormsBlock({ orderCode }: { orderCode: string }) {
  const summaryQuery = useQuery({
    queryKey: queryKeys.forms.orderSummary(orderCode),
    queryFn: () => orderFormsApi.summary(orderCode),
  })
  const summary = summaryQuery.data
  if (!summary) return null
  if (summary.total_required === 0 && summary.total_optional === 0) return null
  const remainingRequired = Math.max(
    0,
    summary.total_required - summary.submitted_required,
  )
  const totalAll = summary.total_required + summary.total_optional
  const submittedAll = summary.submitted_required + (summary.submitted_optional ?? 0)
  return (
    <MSection
      title="交付表单"
      right={
        <span className="tabular-nums">
          已填 {submittedAll}/{totalAll}
          {remainingRequired > 0 && (
            <span className="ml-1 text-amber-700">· 必填 {remainingRequired}</span>
          )}
        </span>
      }
    >
      <div className="rounded-2xl bg-white p-1 shop-card m-forms-wrap">
        <OrderFormsRunner orderCode={orderCode} />
      </div>
    </MSection>
  )
}

function BottomActions({
  order,
  onGo,
}: {
  order: OrderDetail
  onGo: (to: string) => void
}) {
  const productCode = order.items[0]?.sku_code // 用于"再次购买"回到商品页（fallback）
  const repurchase = () => onGo(`/shop`)

  switch (order.status) {
    case "pending_pay":
      if (order.pay_channel === "offline") {
        return (
          <MActionBar
            primary={{
              key: "offline-pay",
              label: "查看付款说明",
              onClick: () => {
                document
                  .querySelector("[data-offline-phrase]")
                  ?.scrollIntoView({ behavior: "smooth", block: "start" })
              },
            }}
          />
        )
      }
      return (
        <MActionBar
          primary={{
            key: "pay",
            label: "去支付",
            onClick: () =>
              toast.message("请前往购物车完成支付", {
                description: "桌面端可在 /mall/cart 完成支付",
              }),
          }}
        />
      )
    case "quoted":
      return (
        <MActionBar
          primary={{
            key: "pay",
            label: "去支付",
            onClick: () =>
              toast.message("请前往购物车完成支付", {
                description: "桌面端可在 /mall/cart 完成支付",
              }),
          }}
        />
      )
    case "pending_form":
      return (
        <MActionBar
          primary={{
            key: "fill",
            label: "立即填写",
            onClick: () => {
              const el = document.querySelector(".m-forms-wrap")
              el?.scrollIntoView({ behavior: "smooth", block: "start" })
            },
          }}
        />
      )
    case "in_progress":
      if (order.product_type === "physical") {
        return (
          <MActionBar
            primary={{
              key: "track",
              label: "查看物流",
              onClick: () => {
                document
                  .querySelector(".m-shipment-wrap")
                  ?.scrollIntoView({ behavior: "smooth", block: "start" })
              },
            }}
          />
        )
      }
      return (
        <MActionBar
          primary={{ key: "repurchase", label: "再次购买", onClick: repurchase }}
        />
      )
    case "pending_accept":
      return (
        <MActionBar
          secondary={{
            key: "track",
            label: "查看物流",
            onClick: () => {
              document
                .querySelector(".m-shipment-wrap")
                ?.scrollIntoView({ behavior: "smooth", block: "start" })
            },
          }}
          primary={{
            key: "confirm",
            label: "确认收货",
            onClick: () =>
              toast.message("请联系商家完成验收", {
                description: "确认收货功能开放后将可直接操作",
              }),
          }}
        />
      )
    case "completed":
      return (
        <MActionBar
          secondary={
            order.product_type === "virtual"
              ? {
                  key: "view-assets",
                  label: "查看兑换",
                  onClick: () => {
                    document
                      .querySelector(".m-banner-wrap")
                      ?.scrollIntoView({ behavior: "smooth", block: "start" })
                  },
                }
              : undefined
          }
          primary={{ key: "repurchase", label: "再次购买", onClick: repurchase }}
        />
      )
    case "closed":
      return (
        <MActionBar
          primary={{ key: "repurchase", label: "再次购买", onClick: repurchase }}
        />
      )
    default:
      return null
  }
  // 防御：unreachable
  void productCode
}

/* ───────────────────────── 工具 ───────────────────────── */

function decimalsOf(s: string): number {
  const dot = s.indexOf(".")
  return dot < 0 ? 0 : s.length - dot - 1
}
function mulQty(unit: string, qty: number): string {
  const n = Number(unit) || 0
  return (n * qty).toFixed(decimalsOf(unit))
}

function buildTimeline(order: OrderDetail): TimelineNode[] {
  const nodes: TimelineNode[] = []
  const isPhysical = order.product_type === "physical"
  const isVirtual = order.product_type === "virtual"
  const isClosed = order.status === "closed"
  const isCompleted = order.status === "completed"
  const hasPaid = !!order.paid_at

  const fmt = (t?: string | null) =>
    t ? new Date(t).toLocaleString() : undefined

  // 下单
  nodes.push({
    key: "placed",
    label: "已下单",
    time: fmt(order.placed_at),
    state: "done",
  })

  // 付款
  nodes.push({
    key: "paid",
    label: "已支付",
    time: fmt(order.paid_at),
    state: hasPaid ? "done" : order.status === "pending_pay" ? "active" : "todo",
  })

  if (isPhysical) {
    const ship = order.shipment
    const shipStatus = ship?.status ?? "pending"
    const shipped = shipStatus !== "pending"
    nodes.push({
      key: "dispatched",
      label: "已发货",
      sub: ship?.tracking_number
        ? `${ship.carrier_name ?? ship.carrier_code ?? ""} ${ship.tracking_number}`
        : undefined,
      time: fmt(ship?.dispatched_at),
      state: shipped ? "done" : "todo",
    })
    nodes.push({
      key: "in_transit",
      label: "运输/派送中",
      sub: ship?.last_event_text ?? undefined,
      time: fmt(ship?.last_event_time),
      state:
        shipStatus === "in_transit" || shipStatus === "delivering"
          ? "active"
          : shipStatus === "delivered" || isCompleted
            ? "done"
            : "todo",
    })
    nodes.push({
      key: "delivered",
      label: "已签收",
      time: fmt(ship?.completed_at),
      state:
        shipStatus === "delivered" || isCompleted ? "done" : "todo",
    })
  } else if (isVirtual) {
    nodes.push({
      key: "assets",
      label: "兑换资源已生成",
      sub: hasPaid ? "可在下方「兑换资源」区查看" : undefined,
      state: hasPaid ? "done" : "todo",
    })
  }

  nodes.push({
    key: "completed",
    label: isClosed ? "订单已关闭" : "订单完成",
    time: isClosed
      ? fmt(order.closed_at)
      : isCompleted
        ? fmt(order.paid_at)
        : undefined,
    state: isCompleted ? "done" : isClosed ? "done" : "todo",
  })

  return nodes
}
