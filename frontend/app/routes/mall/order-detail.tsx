import * as React from "react"
import { OrderPaymentPanel } from "~/components/online-payment"
import { Link, useParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  CheckCircle2Icon,
  MapPinIcon,
  TriangleAlertIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { ShipmentPanel } from "~/components/shipment/shipment-panel"
import { VirtualGiftPanel } from "~/components/virtual-gift/virtual-gift-panel"
import { AppDeliveryPanel } from "~/components/mall/app-delivery-panel"
import { OrderFormsRunner } from "~/components/form-schema/order-form-runner"
import { AddressChangeBanner } from "~/components/address/address-change-banner"
import { AddressChangeDialog } from "~/components/address/address-change-dialog"
import { AddressFillDialog } from "~/components/address/address-fill-dialog"
import { orderFormsApi } from "~/lib/api/order-forms"
import {
  deriveDisplayStatus,
  orderApi,
  productApi,
  type Order,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { currencyLabel, formatMoney } from "~/lib/currency"
import { ShopIdentity } from "~/components/mall/shop-identity"
import { payChannelLabel } from "~/lib/pay-channel"
// import { OrderReviewBox } from "~/components/order-review-box" // 评价功能开放后启用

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

export default function OrderDetailPage() {
  const { code } = useParams()
  if (!code) return null
  return <OrderView code={code} />
}

function OrderView({ code }: { code: string }) {
  const orderQuery = useQuery({
    queryKey: queryKeys.orders.detail(code),
    queryFn: () => orderApi.get(code),
  })

  // 关联商品封面：必须在所有早 return 之前调用，否则 hooks 顺序会变化
  const productID = orderQuery.data?.product_id
  const productQuery = useQuery({
    queryKey: ["product", "by-id", productID ?? 0],
    queryFn: () => productApi.publicGetByID(productID!),
    enabled: !!productID,
  })
  const cover = resolveFileUrl(productQuery.data?.cover_url)

  if (orderQuery.isPending) {
    return (
      <div className="mx-auto flex max-w-3xl flex-col gap-4 px-4 py-8">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    )
  }
  if (orderQuery.isError || !orderQuery.data) {
    return (
      <div className="mx-auto max-w-3xl px-4 py-8">
        <Button variant="ghost" asChild className="h-10">
          <Link to="/orders">
            <ArrowLeftIcon /> 返回我的订单
          </Link>
        </Button>
        <Card className="mt-6 flex flex-col items-center gap-3 p-12 text-center text-sm text-muted-foreground">
          <span>订单不存在</span>
          <Button
            variant="outline"
            className="h-10"
            onClick={() => orderQuery.refetch()}
          >
            重试
          </Button>
        </Card>
      </div>
    )
  }

  const order = orderQuery.data
  const isClosed = order.status === "closed"
  const isCompleted = order.status === "completed"

  // 一张订单可同时包含虚拟与实体商品（后台批量派发的礼物订单），
  // 因此不能只看订单级 product_type，需要逐订单项判断，分别渲染虚拟礼物 / 物流。
  const itemTypes = order.items
    .map((it) => it.product_type)
    .filter((t): t is "virtual" | "physical" => !!t)
  const hasPhysical = itemTypes.length
    ? itemTypes.includes("physical")
    : order.product_type === "physical"
  const hasVirtual = itemTypes.length
    ? itemTypes.includes("virtual")
    : order.product_type === "virtual"

  return (
    <div className="mx-auto max-w-[110rem] px-3 md:px-4 py-4 md:py-8">
      {/* 面包屑：3 层路径 */}
      <nav
        aria-label="Breadcrumb"
        className="mb-3 px-1 text-xs text-muted-foreground tabular-nums"
      >
        <Link to="/" className="hover:text-foreground">
          商城
        </Link>
        <span className="mx-1.5 text-muted-foreground/50">/</span>
        <Link to="/orders" className="hover:text-foreground">
          我的订单
        </Link>
        <span className="mx-1.5 text-muted-foreground/50">/</span>
        <span className="text-foreground">{order.code}</span>
      </nav>

      {/* 顶部：标题 + 操作（独占一行） */}
      <header className="mb-5 flex flex-wrap items-center justify-between gap-3 rounded-2xl bg-canvas px-4 md:px-6 py-4 md:py-5">
        <div className="flex min-w-0 flex-col gap-2">
          {order.merchant_name ? (
            <ShopIdentity
              surface="mall"
              code={order.merchant_code}
              name={order.merchant_name}
              logoUrl={order.merchant_logo_url}
              size="md"
            />
          ) : null}
          <h1 className="text-lg font-semibold tracking-tight">
            订单：
            <span className="ml-1 font-mono text-base font-normal tabular-nums text-muted-foreground">
              {order.code}
            </span>
          </h1>
          {order.source === "bili_workshop" && <p className="text-sm text-muted-foreground">B站工坊订单兑换 · 无需扣积分</p>}
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" asChild className="h-10">
            <Link to="/orders">
              <ArrowLeftIcon /> 返回订单列表
            </Link>
          </Button>
          <DerivedHeaderBadge
            order={{
              status: order.status,
              // 混合订单以实体物流状态为准（更能反映"待发货/运输中"等需要关注的进度）
              product_type: hasPhysical ? "physical" : "virtual",
              shipment: order.shipment,
            }}
          />
        </div>
      </header>

      <OrderPaymentPanel code={order.code} online={order.pay_channel === "online"} />
      {/* 主体：左 1/3 右 2/3（lg 以上） */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
        {/* 左列（1/3）：商品 / 支付 / 状态备注 */}
        <div className="flex flex-col gap-5 rounded-2xl bg-canvas px-4 py-4 md:px-6 md:py-6 lg:col-span-1">

      {/* === 商品 === */}
      <section className="flex flex-col gap-3">
        <SectionHeading>商品</SectionHeading>
        <ul className="flex flex-col gap-3">
          {order.items.map((item) => {
            const itemAddons = item.addons ?? []
            // 把每行价格拆成多条独立 row：主 SKU、副参数、各增项；最后单独一行行小计
            type Row = {
              key: string
              kind: "main" | "spec" | "addon"
              label: string
              sub?: string // 二级文字（如 SKU code、增项说明）
              unit?: string // 单价
              qty?: number
              total?: string // 行小计
            }
            const rows: Row[] = []
            const decimalsOf = (s: string): number => {
              const dot = s.indexOf(".")
              return dot < 0 ? 0 : s.length - dot - 1
            }
            const mulQty = (unit: string, qty: number): string => {
              const n = Number(unit) || 0
              return (n * qty).toFixed(decimalsOf(unit))
            }
            rows.push({
              key: "main",
              kind: "main",
              label: item.product_name,
              unit: formatMoney(item.unit_base_price, order.currency_code),
              qty: item.qty,
              total: formatMoney(
                mulQty(item.unit_base_price, item.qty),
                order.currency_code,
              ),
            })
            // 副参数：仅展示，无单价
            if (item.sku_spec_text) {
              rows.push({
                key: "spec",
                kind: "spec",
                label: "规格",
                sub: item.sku_spec_text,
              })
            }
            for (const a of itemAddons) {
              rows.push({
                key: `addon-${a.id}`,
                kind: "addon",
                label: a.addon_name || a.option_label,
                sub: a.option_label,
                unit: `${Number(a.delta_amount) >= 0 ? "+" : ""}${formatMoney(a.delta_amount, order.currency_code)}`,
                qty: item.qty,
                total: `${Number(a.delta_amount) >= 0 ? "+" : ""}${formatMoney(
                  mulQty(a.delta_amount, item.qty),
                  order.currency_code,
                )}`,
              })
            }

            return (
              <li
                key={item.id}
                className="flex flex-col gap-4 rounded-2xl bg-surface p-4 lg:p-5"
              >
                {/* 商品标题区 */}
                <div className="flex items-start gap-3 sm:gap-4">
                  <ItemImage cover={cover} alt={item.product_name} />
                  <div className="min-w-0 flex-1 pt-0.5">
                    <div className="text-base font-semibold tracking-tight text-pretty">
                      {item.product_name}
                    </div>
                    {item.sku_spec_text ? (
                      <div className="mt-1 text-xs text-muted-foreground">
                        {item.sku_spec_text}
                      </div>
                    ) : null}
                  </div>
                </div>

                {/* 价格明细：每行独立彩色卡片 — 名称(+副) / 单价 / 数量 / 小计 */}
                <div className="flex flex-col gap-2">
                  {/* 表头（仅 sm+ 显示，让窄屏更紧凑） */}
                  <div className="hidden grid-cols-[1fr_auto_auto_auto] items-center gap-x-6 px-4 text-[11px] font-medium text-muted-foreground sm:grid">
                    <span>项目</span>
                    <span className="w-28 text-right tabular-nums">单价</span>
                    <span className="w-14 text-right tabular-nums">数量</span>
                    <span className="w-32 text-right tabular-nums">小计</span>
                  </div>
                  {rows.map((r, i) => (
                    <PriceRow
                      key={r.key}
                      row={r}
                      delay={Math.min(i, 6) * 30}
                    />
                  ))}
                </div>

                {/* 行总计：单独一行靠右 */}
                <div className="flex items-baseline justify-end gap-3 pt-1">
                  <span className="text-sm text-muted-foreground">
                    本商品合计
                  </span>
                  <span className="text-xl font-semibold tabular-nums tracking-tight">
                    {formatMoney(item.line_total, order.currency_code)}
                  </span>
                </div>
                {item.offline_phrase_snapshot ? (
                  <p className="whitespace-pre-wrap rounded-xl bg-muted/50 px-3 py-2 text-sm text-pretty">
                    {item.offline_phrase_snapshot}
                  </p>
                ) : null}
              </li>
            )
          })}
        </ul>
      </section>

      {/* === 支付 === */}
      <section className="flex flex-col gap-3">
        <SectionHeading>支付</SectionHeading>
        <div className="rounded-2xl bg-surface p-4">
          <PayRow
            label={order.paid_at ? "已付金额" : "应付金额"}
            value={formatMoney(order.total_amount, order.currency_code)}
            bold
          />
          <PayRow
            label="支付方式"
            value={payChannelLabel(order.pay_channel)}
          />
          <PayRow
            label="支付时间"
            value={
              order.paid_at
                ? new Date(order.paid_at).toLocaleString()
                : "未支付"
            }
          />
          <PayRow
            label="下单时间"
            value={new Date(order.placed_at).toLocaleString()}
          />
          {order.offline_phrase_snapshot ? (
            <div className="pt-3">
              <div className="mb-1 text-sm text-muted-foreground">
                线下交易说明
              </div>
              <p className="whitespace-pre-wrap text-sm text-foreground/90 text-pretty">
                {order.offline_phrase_snapshot}
              </p>
            </div>
          ) : null}
        </div>
      </section>

      {/* === 备注 / 状态 === */}
      <section className="flex flex-col gap-3">
        <SectionHeading>状态与备注</SectionHeading>
        <div className="rounded-2xl bg-surface p-4">
          <PayRow label="当前状态" value={STATUS_LABEL[order.status]} />
          <PayRow
            label="下单时间"
            value={new Date(order.placed_at).toLocaleString()}
          />
          {order.closed_at && (
            <PayRow
              label="关闭时间"
              value={new Date(order.closed_at).toLocaleString()}
            />
          )}
          <div className="pt-3">
            <div className="mb-1 text-sm text-muted-foreground">备注</div>
            <p className="text-sm text-foreground/90 text-pretty">
              {order.note || "—"}
            </p>
          </div>
        </div>
      </section>

      {/* stagger 入场 + reduced-motion 兜底 */}
      <style>{`
        @keyframes chip-in {
          from { opacity: 0; transform: translateY(6px); }
          to   { opacity: 1; transform: translateY(0); }
        }
        .chip-in { animation: chip-in 280ms cubic-bezier(0.22,1,0.36,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .chip-in { animation: none !important; }
        }
      `}</style>

      {/* 评价功能暂时隐藏；启用时恢复顶部 import 与下方组件
        {isCompleted && (
          <OrderReviewBox
            orderID={order.id}
            productID={order.product_id}
            firstSkuID={order.items[0]?.sku_id}
          />
        )}
      */}
        </div>

        {/* 右列（2/3）：交付表单 / 收货地址 / 虚拟礼物 / 物流 */}
        <div className="flex flex-col gap-5 rounded-2xl bg-canvas px-4 py-4 md:px-6 md:py-6 lg:col-span-2">
          {/* 交付表单（如有） */}
          <OrderFormsSection orderCode={order.code} />

          {/* 收货地址 + 改址申请（含实体商品才有 address） */}
          {hasPhysical && <OrderAddressSection order={order} />}

          {/* 虚拟礼物素材：含虚拟商品时显示。
              礼物订单可同时含实体与虚拟商品，故与下方物流卡片可并存。 */}
          {(hasVirtual || order.deck_plugin_client_delivery) && (
            <VirtualGiftPanel
              orderCode={order.code}
              hideIfEmpty={!!order.application_delivery}
              clientDelivery={!!order.deck_plugin_client_delivery}
            />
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

          {/* 物流轨迹：含实体商品时显示 */}
          {hasPhysical && (
            <ShipmentPanel
              orderCode={order.code}
              productType="physical"
              initial={order.shipment ?? undefined}
              mode="user"
            />
          )}

          {/* 兜底：既未识别出实体也未识别出虚拟（异常数据）时，回退到原始单一面板 */}
          {!hasPhysical && !hasVirtual && (
            <ShipmentPanel
              orderCode={order.code}
              productType={order.product_type}
              initial={order.shipment ?? undefined}
              mode="user"
              clientDelivery={!!order.deck_plugin_client_delivery}
            />
          )}
        </div>
      </div>
    </div>
  )
}

function SectionHeading({ children }: { children: React.ReactNode }) {
  return (
    <h2 className="px-1 text-sm font-medium tracking-tight text-muted-foreground">
      {children}
    </h2>
  )
}

// 已迁出到 ~/lib/currency；此处再导出保证旧引用不破
export { currencyLabel, formatMoney }

function PriceRow({
  row,
  delay = 0,
}: {
  row: {
    kind: "main" | "spec" | "addon"
    label: string
    sub?: string
    unit?: string
    qty?: number
    total?: string
  }
  delay?: number
}) {
  // 三档色卡（无描边）：
  //   main  → 浅蓝（主商品）
  //   spec  → 浅紫（规格描述，仅展示）
  //   addon → 浅琥珀（额外加价）
  const toneCls = {
    main: "bg-sky-50 dark:bg-sky-500/10",
    spec: "bg-violet-50 dark:bg-violet-500/10",
    addon: "bg-amber-50 dark:bg-amber-500/10",
  }[row.kind]
  const titleCls = {
    main: "text-sky-950 font-semibold dark:text-sky-100",
    spec: "text-violet-950 font-medium dark:text-violet-100",
    addon: "text-amber-950 font-medium dark:text-amber-100",
  }[row.kind]
  const subCls = {
    main: "text-sky-900 dark:text-sky-200",
    spec: "text-violet-900 dark:text-violet-200",
    addon: "text-amber-900 dark:text-amber-200",
  }[row.kind]
  const numCls = {
    main: "text-sky-950 dark:text-sky-100",
    spec: "text-violet-900 dark:text-violet-200",
    addon: "text-amber-950 dark:text-amber-100",
  }[row.kind]

  const isSpec = row.kind === "spec"
  return (
    <div
      className={cn(
        "chip-in grid grid-cols-[1fr_auto] items-center gap-x-4 rounded-xl px-4 py-3.5 sm:grid-cols-[1fr_auto_auto_auto] sm:gap-x-6",
        toneCls,
      )}
      style={{ animationDelay: `${delay}ms` }}
    >
      {/* 名称列：标题 + 二级文字 */}
      <div className="min-w-0">
        <div className={cn("truncate text-sm", titleCls)}>{row.label}</div>
        {row.sub && (
          <div className={cn("mt-0.5 truncate text-xs", subCls)}>
            {row.sub}
          </div>
        )}
      </div>

      {isSpec ? (
        <div className={cn("self-center text-right text-sm sm:col-span-3", subCls)}>
          仅展示
        </div>
      ) : (
        <>
          <div
            className={cn(
              "hidden w-28 self-center text-right text-base whitespace-nowrap tabular-nums sm:block",
              numCls,
            )}
          >
            {row.unit ?? "—"}
          </div>
          <div
            className={cn(
              "hidden w-14 self-center text-right text-base whitespace-nowrap tabular-nums sm:block",
              subCls,
            )}
          >
            × {row.qty ?? 0}
          </div>
          <div
            className={cn(
              "w-32 self-center text-right text-lg font-semibold whitespace-nowrap tabular-nums",
              numCls,
            )}
          >
            {row.total ?? "—"}
          </div>
          {/* 窄屏：名称下方显示 单价 × 数量 摘要 */}
          <div
            className={cn(
              "col-span-2 mt-1 text-right text-xs tabular-nums sm:hidden",
              subCls,
            )}
          >
            {row.unit ?? ""}
            {row.qty != null ? ` × ${row.qty}` : ""}
          </div>
        </>
      )}
    </div>
  )
}

function PriceChip({
  label,
  value,
  tone = "default",
  delay = 0,
}: {
  label: string
  value: string
  tone?: "default" | "muted" | "addon" | "accent"
  delay?: number
}) {
  // 视觉分级：
  //   default → 中性白底（主 SKU、实际单价）
  //   muted   → 灰底次级信息（增项加价小计、Qty）
  //   addon   → 浅琥珀色，明示"额外加价"
  //   accent  → 深色反白，强调"行小计"主结果
  // 移除描边：白底 chip 用浅灰背景 #f8f8f8 与卡片白底拉开对比
  const toneCls = {
    default: "bg-subtle text-foreground",
    muted: "bg-subtle text-foreground/80",
    addon: "bg-amber-50 text-amber-900",
    accent: "bg-foreground text-background",
  }[tone]

  // a11y：addon tone 在 amber-50 上 muted-foreground 对比不够，单独走 amber-800
  const labelCls =
    tone === "accent"
      ? "text-background/70"
      : tone === "addon"
        ? "text-amber-800"
        : "text-muted-foreground"

  // hierarchy：accent 用 semibold 突出"行小计"主结果；其它 medium 即可
  const valueCls =
    tone === "accent" ? "font-semibold" : "font-medium"

  return (
    <div
      className={cn(
        "chip-in flex flex-col gap-0.5 rounded-xl px-3 py-2.5",
        toneCls,
      )}
      style={{ animationDelay: `${delay}ms` }}
      title={label}
    >
      <span className={cn("text-xs font-medium line-clamp-1", labelCls)}>
        {label}
      </span>
      <span
        className={cn(
          "text-sm tabular-nums tracking-tight tabular-nums",
          valueCls,
        )}
      >
        {value}
      </span>
    </div>
  )
}

function ItemImage({ cover, alt }: { cover: string | undefined; alt: string }) {
  return (
    <div className="size-16 shrink-0 overflow-hidden rounded-xl bg-muted sm:size-20">
      {cover ? (
        <AuthImage
          src={cover}
          alt={alt}
          width={96}
          height={96}
          loading="lazy"
          decoding="async"
          className="size-full object-cover"
          wrapperClassName="size-full"
        />
      ) : (
        <div
          aria-hidden
          className="flex size-full items-center justify-center text-[10px] text-muted-foreground/70"
        >
          no cover
        </div>
      )}
    </div>
  )
}

function PayRow({
  label,
  value,
  bold,
}: {
  label: string
  value: string
  bold?: boolean
}) {
  return (
    <div className="flex items-center justify-between border-b py-3 last:border-b-0">
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className={cn("text-sm tabular-nums", bold && "text-base font-semibold")}>
        {value}
      </dd>
    </div>
  )
}

function OrderFormsSection({ orderCode }: { orderCode: string }) {
  const summaryQuery = useQuery({
    queryKey: queryKeys.forms.orderSummary(orderCode),
    queryFn: () => orderFormsApi.summary(orderCode),
  })
  const summary = summaryQuery.data
  if (!summary) return null
  // 没有任何表单 → 隐藏整块
  if (summary.total_required === 0 && summary.total_optional === 0) return null

  const remainingRequired = Math.max(
    0,
    summary.total_required - summary.submitted_required,
  )
  return (
    <div className="flex flex-col gap-3">
      {remainingRequired > 0 && (
        <div className="flex items-center gap-3 rounded-r-xl border-l-4 border-amber-500 bg-amber-50/80 px-4 py-3 text-sm text-amber-900 dark:border-amber-400 dark:bg-amber-500/10 dark:text-amber-100">
          <span className="font-semibold">
            还有 {remainingRequired} 份必填表单未提交
          </span>
          <span className="opacity-80">提交后订单将进入下一步</span>
        </div>
      )}
      <OrderFormsRunner orderCode={orderCode} />
    </div>
  )
}

function DerivedHeaderBadge({
  order,
}: {
  order: {
    status: Order["status"]
    product_type?: "virtual" | "physical"
    shipment?: { status?: string } | null
  }
}) {
  const { label, tone } = deriveDisplayStatus({
    status: order.status,
    product_type: order.product_type,
    shipment_status: (order.shipment?.status as
      | "pending"
      | "dispatched"
      | "in_transit"
      | "delivering"
      | "delivered"
      | "exception"
      | undefined) ?? null,
  })

  // 状态显示：扁平徽章 + 状态点，不带 hover/pointer 交互，避免被误解为按钮。
  const TONE_STYLE: Record<typeof tone, { wrap: string; dot: string }> = {
    success: {
      wrap: "bg-emerald-50 text-emerald-900 ring-emerald-600/20 dark:bg-emerald-500/10 dark:text-emerald-100 dark:ring-emerald-400/25",
      dot: "bg-emerald-500",
    },
    info: {
      wrap: "bg-sky-50 text-sky-900 ring-sky-600/20 dark:bg-sky-500/10 dark:text-sky-100 dark:ring-sky-400/25",
      dot: "bg-sky-500",
    },
    warn: {
      wrap: "bg-amber-50 text-amber-900 ring-amber-600/25 dark:bg-amber-500/10 dark:text-amber-100 dark:ring-amber-400/30",
      dot: "bg-amber-500",
    },
    danger: {
      wrap: "bg-rose-50 text-rose-900 ring-rose-600/20 dark:bg-rose-500/10 dark:text-rose-100 dark:ring-rose-400/25",
      dot: "bg-rose-500",
    },
    muted: {
      wrap: "bg-muted text-muted-foreground ring-foreground/10",
      dot: "bg-muted-foreground/60",
    },
  }
  const t = TONE_STYLE[tone]

  return (
    <span
      role="status"
      aria-label={`订单状态：${label}`}
      className={cn(
        "pointer-events-none inline-flex h-10 cursor-default items-center rounded-full px-4 text-sm font-medium select-none",
        t.wrap,
      )}
    >
      {label}
    </span>
  )
}

function OrderAddressSection({ order }: { order: Awaited<ReturnType<typeof orderApi.get>> }) {
  const [changeOpen, setChangeOpen] = React.useState(false)
  const [fillOpen, setFillOpen] = React.useState(false)
  const addr = order.address
  const shipStatus = order.shipment?.status ?? "pending"
  const shipped = shipStatus !== "pending"
  // 后端 canSetAddressInitial 同款白名单
  const fillableStatus =
    order.status === "pending_form" ||
    order.status === "in_progress" ||
    order.status === "pending_accept"
  const isGift = order.source === "gift_batch"

  // 地址是否已填写完整：收货人 / 电话 / 详细地址三者齐全才算。
  // 礼物订单在后台建单时，即便管理员没填地址也会生成一条空的 OrderAddress 快照，
  // 所以不能只判断 addr 是否存在，必须看关键字段是否为空。
  const hasText = (v?: string) => !!v && v.trim().length > 0
  const addrComplete =
    !!addr &&
    hasText(addr.recipient_name) &&
    hasText(addr.phone) &&
    hasText(addr.detail)

  const canFill = !addr && !shipped && fillableStatus
  // 礼物订单走「直接改址」（截止时间前、无审批）；其余走改址申请。
  const canChange =
    !!addr && !shipped && (isGift ? order.gift_address_editable === true : true)
  // 地址缺失 / 不完整时，用户当前是否还有办法补全
  const canProvideAddress = canFill || (isGift && canChange)

  // 无法填写时的灰显原因
  const blockedReason = shipped
    ? "订单已发货，无法再修改收货地址"
    : !addr && !fillableStatus
      ? "订单当前状态不支持补录收货地址"
      : "当前无法修改收货地址，如有需要请联系管理员"

  return (
    <section className="flex flex-col gap-2">
      <SectionHeading>收货地址</SectionHeading>
      {addrComplete ? (
        <Card className="flex flex-wrap items-start gap-3 px-4 py-3">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-baseline gap-2 text-sm">
              <span className="font-medium">{addr?.recipient_name}</span>
              <span className="tabular-nums text-muted-foreground">
                {addr?.phone}
              </span>
            </div>
            <p className="mt-1 text-sm text-muted-foreground">
              {addr?.province}
              {addr?.city}
              {addr?.district}
              {addr?.street}
              {addr?.detail}
            </p>
          </div>
          {isGift && canChange && (
            <Button
              size="sm"
              variant="outline"
              onClick={() => setChangeOpen(true)}
            >
              修改收货地址
            </Button>
          )}
        </Card>
      ) : canProvideAddress ? (
        // 地址缺失 / 不完整且用户可补全 → 醒目提醒，引导尽快填写并提交
        <AddressMissingAlert
          partial={!!addr}
          onFill={() => (canFill ? setFillOpen(true) : setChangeOpen(true))}
        />
      ) : (
        <Card className="flex flex-col gap-1 px-4 py-3 text-sm">
          <span className="text-muted-foreground">
            {addr ? "该订单收货地址尚未填写完整" : "该订单未关联收货地址"}
          </span>
          <span className="text-xs text-muted-foreground">{blockedReason}</span>
        </Card>
      )}

      {/* 地址完整且为非礼物订单时：改址 banner（含"修改地址"入口）。礼物订单走直接改址，不显示审批 banner。 */}
      {addrComplete && !isGift && (
        <AddressChangeBanner
          orderCode={order.code}
          onRequestChange={canChange ? () => setChangeOpen(true) : undefined}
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
    </section>
  )
}

/**
 * AddressMissingAlert 收货地址缺失 / 不完整时的醒目提醒。
 *
 * 用强对比的琥珀色告警样式 + 脉冲按钮，把视线引导到"立即填写"上，
 * 督促用户尽快填写并提交收货地址，避免影响发货 / 礼物送达。
 */
function AddressMissingAlert({
  partial,
  onFill,
}: {
  /** true = 已有地址但字段不全；false = 完全没有地址 */
  partial: boolean
  onFill: () => void
}) {
  return (
    <div
      role="alert"
      className={cn(
        "flex flex-wrap items-center gap-3",
        "rounded-r-xl border-l-4 border-amber-500 bg-amber-50 px-4 py-3.5",
        "dark:border-amber-400 dark:bg-amber-500/10",
      )}
    >
      <span
        aria-hidden
        className="flex size-9 shrink-0 items-center justify-center rounded-full bg-amber-100 text-amber-700 dark:bg-amber-500/20 dark:text-amber-300"
      >
        <MapPinIcon className="size-5" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5 text-sm font-semibold text-amber-900 dark:text-amber-100">
          <TriangleAlertIcon className="size-4 shrink-0" />
          {partial ? "收货地址不完整，请尽快补全" : "请尽快填写收货地址"}
        </div>
        <p className="mt-0.5 text-xs leading-relaxed text-amber-800/90 dark:text-amber-200/80">
          {partial
            ? "当前收货信息缺少收货人、电话或详细地址，可能影响礼物送达，请尽快补全并提交。"
            : "该订单还没有收货地址，需填写后才能安排发货，请尽快填写并提交，以免影响送达。"}
        </p>
      </div>
      <Button
        size="sm"
        onClick={onFill}
        className={cn(
          "addr-fill-cta shrink-0 bg-amber-600 text-white hover:bg-amber-700",
          "dark:bg-amber-500 dark:text-amber-950 dark:hover:bg-amber-400",
        )}
      >
        立即填写
      </Button>
      {/* 脉冲高亮：引导视线到 CTA；prefers-reduced-motion 下停用 */}
      <style>{`
        @keyframes addr-fill-pulse {
          0%, 100% { box-shadow: 0 0 0 0 rgba(245, 158, 11, 0.5); }
          50%      { box-shadow: 0 0 0 6px rgba(245, 158, 11, 0); }
        }
        .addr-fill-cta { animation: addr-fill-pulse 1.8s ease-in-out infinite; }
        @media (prefers-reduced-motion: reduce) {
          .addr-fill-cta { animation: none !important; }
        }
      `}</style>
    </div>
  )
}
