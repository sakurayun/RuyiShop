import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  CircleAlertIcon,
  DownloadIcon,
  KeyRoundIcon,
  MapPinIcon,
  PackageIcon,
  PanelRightOpenIcon,
  PencilIcon,
  RefreshCwIcon,
  TicketIcon,
  TruckIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { AuthImage } from "~/components/auth-image"
import { CopyButton } from "~/components/copy-button"
import {
  BuyerIdentity,
  formatOrderTime,
  OpsBadge,
  OrderActionsMenu,
  OrderChannelTag,
  OrderStatusPill,
  PayChannelTag,
  ProductTypeTag,
} from "~/components/owner/order-bits"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { ShipmentStatusBadge } from "~/components/shipment/shipment-status-badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { formatMoney } from "~/lib/currency"
import { COMMON_CARRIERS, logisticsApi } from "~/lib/api/logistics"
import { orderApi, type AdminOrderFilters, type OrderListRow, type OrderOpsSummary } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"
import { cn } from "~/lib/utils"
import { MallOrderDetailView } from "./mall-order-detail"

const PAGE_SIZE = 20

const STATUS_TABS = [
  { value: "all", label: "全部" },
  { value: "pending_ops", label: "待报价" },
  { value: "quoted", label: "已报价" },
  { value: "pending_pay", label: "待支付" },
  { value: "in_progress", label: "履约中" },
  { value: "pending_accept", label: "待验收" },
  { value: "completed", label: "已完成" },
  { value: "closed", label: "已关闭" },
]

type TypeFilter = "all" | NonNullable<AdminOrderFilters["product_type"]>
type ChannelFilter = "all" | NonNullable<AdminOrderFilters["channel"]>

// 物流筛选只在选了「实体」时出现
const TYPE_FILTERS: { value: TypeFilter; label: string }[] = [
  { value: "all", label: "全部" },
  { value: "virtual", label: "虚拟" },
  { value: "physical", label: "实体" },
]

const CHANNEL_FILTERS: { value: ChannelFilter; label: string }[] = [
  { value: "all", label: "全部" },
  { value: "purchase", label: "购买" },
  { value: "free_claim", label: "免费领取" },
  { value: "redeem", label: "B站兑换" },
  { value: "gift", label: "赠送" },
]

const SHIPMENT_FILTERS = [
  { value: "all", label: "全部" },
  { value: "none", label: "未发货" },
  { value: "dispatched", label: "已发货" },
  { value: "in_transit", label: "运输中" },
  { value: "delivering", label: "派送中" },
  { value: "delivered", label: "已签收" },
  { value: "exception", label: "异常" },
]

/**
 * 商家后台 · 订单列表。
 *
 * 每笔订单一张卡：顶栏是订单号 / 下单时间 / 标签 / 当前进度，主体是「买了什么 · 买家 · 收货与物流 · 金额与操作」。
 * 按容器宽度排版（@container/list）：窄（手机、右侧面板打开时）上下堆叠，宽时排成四列。
 * 「详情」在右侧面板打开（手机上面板铺满全屏）；改订单状态在「⋯」菜单里，可撤销。
 */
export default function MallOrdersPage() {
  const [page, setPage] = React.useState(1)
  const [status, setStatus] = React.useState<string>("all")
  const [productType, setProductType] = React.useState<TypeFilter>("all")
  const [shipmentStatus, setShipmentStatus] = React.useState<string>("all")
  const [channel, setChannel] = React.useState<ChannelFilter>("all")
  const { currentMerchantId } = useShop()
  const { open: openPanel } = useRightPanel()

  const openOrderDetail = React.useCallback(
    (code: string) => {
      openPanel({
        kind: "order-detail",
        title: (
          <span className="font-mono tabular-nums">
            订单 <span className="font-medium">{code}</span>
          </span>
        ),
        content: <MallOrderDetailView code={code} embedded />,
      })
    },
    [openPanel],
  )

  const filters = {
    status: status === "all" ? undefined : status,
    product_type: productType === "all" ? undefined : productType,
    shipment_status: shipmentStatus === "all" ? undefined : shipmentStatus,
    channel: channel === "all" ? undefined : channel,
  }
  const listQuery = useQuery({
    queryKey: queryKeys.orders.admin({
      page,
      size: PAGE_SIZE,
      ...filters,
      merchant_id: currentMerchantId,
    }),
    queryFn: () =>
      orderApi.adminList({
        page,
        size: PAGE_SIZE,
        ...filters,
        merchant_id: currentMerchantId ?? undefined,
      }),
    enabled: !!currentMerchantId,
    placeholderData: (prev) => prev,
  })

  const total = listQuery.data?.total ?? 0
  const items = listQuery.data?.items ?? []
  const counts = listQuery.data?.status_counts ?? {}
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const loading = listQuery.isPending
  const narrowed =
    productType !== "all" || shipmentStatus !== "all" || channel !== "all"

  /** 改筛选：换类型时清掉只对旧类型有意义的筛选（物流只给实体）。 */
  const applyFilter = (next: {
    type?: TypeFilter
    shipment?: string
    channel?: ChannelFilter
  }) => {
    const type = next.type ?? productType
    setProductType(type)
    setShipmentStatus(type === "physical" ? (next.shipment ?? shipmentStatus) : "all")
    if (next.channel) setChannel(next.channel)
    setPage(1)
  }
  const clearFilters = () => {
    setProductType("all")
    setShipmentStatus("all")
    setChannel("all")
    setPage(1)
  }

  const exportCsv = async () => {
    try {
      await orderApi.exportCSV(filters)
      toast.success("已开始下载 CSV")
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "导出失败")
    }
  }

  return (
    <div className="@container/page flex flex-col gap-4 p-4 sm:gap-5 sm:p-6">
      <header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight text-balance">订单</h1>
          <p className="text-sm text-pretty text-muted-foreground tabular-nums">
            {loading ? "加载中…" : `共 ${total} 笔`} · 订单创建即扣款，无需审核
          </p>
        </div>
        <div className="grid w-full grid-cols-2 gap-2 @lg/page:flex @lg/page:w-auto">
          <BatchRefreshButton />
          <Button variant="outline" onClick={exportCsv}>
            <DownloadIcon data-icon="inline-start" />
            导出 CSV
          </Button>
        </div>
      </header>

      {listQuery.data?.ops_summary ? (
        <OpsOverview summary={listQuery.data.ops_summary} onFilter={(f) => {
          setStatus("all")
          applyFilter(f)
        }} />
      ) : null}

      {/* 订单状态：窄屏横向滑动，贴边显示 */}
      <div className="-mx-4 min-w-0 overflow-x-auto px-4 [scrollbar-width:none] sm:mx-0 sm:px-0 [&::-webkit-scrollbar]:hidden">
        <Tabs
          value={status}
          onValueChange={(v) => {
            setStatus(v)
            setPage(1)
          }}
        >
          <TabsList>
            {STATUS_TABS.map((t) => (
              <TabsTrigger key={t.value} value={t.value}>
                {t.label}
                <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[10px] font-medium text-muted-foreground tabular-nums">
                  {counts[t.value] ?? 0}
                </span>
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>

      {/* 筛选：类型 · 来源；实体再按物流 */}
      <div className="flex flex-col gap-2 rounded-xl border border-border bg-muted/30 p-2.5 @3xl/page:px-3">
        <div className="flex flex-col gap-2 @3xl/page:flex-row @3xl/page:items-center @3xl/page:gap-5">
          <FilterGroup label="类型">
            {TYPE_FILTERS.map((o) => (
              <FilterChip key={o.value} active={productType === o.value} onClick={() => applyFilter({ type: o.value })}>
                {o.label}
              </FilterChip>
            ))}
          </FilterGroup>
          <FilterGroup label="来源">
            {CHANNEL_FILTERS.map((o) => (
              <FilterChip key={o.value} active={channel === o.value} onClick={() => applyFilter({ channel: o.value })}>
                {o.label}
              </FilterChip>
            ))}
          </FilterGroup>
          {narrowed ? (
            <button
              type="button"
              onClick={clearFilters}
              className="inline-flex h-7 w-fit items-center gap-1 rounded-full px-2 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground @3xl/page:ml-auto"
            >
              <XIcon className="size-3.5" />
              清除筛选
            </button>
          ) : null}
        </div>
        {productType === "physical" ? (
          <div className="border-t border-dashed border-border pt-2">
            <FilterGroup label="物流">
              {SHIPMENT_FILTERS.map((o) => (
                <FilterChip
                  key={o.value}
                  active={shipmentStatus === o.value}
                  onClick={() => applyFilter({ shipment: o.value })}
                >
                  {o.label}
                </FilterChip>
              ))}
            </FilterGroup>
          </div>
        ) : null}
      </div>

      <div className="@container/list">
        {loading ? (
          <OrderListSkeleton />
        ) : items.length === 0 ? (
          <Card className="flex flex-col items-center gap-3 rounded-2xl px-4 py-14 text-center text-sm text-muted-foreground">
            <PackageIcon className="size-8 opacity-40" />
            {status !== "all" || narrowed ? (
              <>
                <span>没有符合条件的订单</span>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setStatus("all")
                    clearFilters()
                  }}
                >
                  查看全部订单
                </Button>
              </>
            ) : (
              <span>还没有订单</span>
            )}
          </Card>
        ) : (
          <ul
            role="list"
            className={cn("flex flex-col gap-3 transition-opacity", listQuery.isFetching && "opacity-70")}
          >
            {items.map((o) => (
              <OrderCard key={o.id} order={o} onOpen={() => openOrderDetail(o.code)} />
            ))}
          </ul>
        )}
      </div>

      {totalPages > 1 ? (
        <nav aria-label="分页" className="flex items-center justify-between gap-3 text-sm">
          <span className="text-muted-foreground tabular-nums">
            第 {page} / {totalPages} 页
          </span>
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
              <ChevronLeftIcon data-icon="inline-start" />
              上一页
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={page >= totalPages}
              onClick={() => setPage((p) => p + 1)}
            >
              下一页
              <ChevronRightIcon data-icon="inline-end" />
            </Button>
          </div>
        </nav>
      ) : null}
    </div>
  )
}

function BatchRefreshButton() {
  const mut = useMutation({
    mutationFn: () => logisticsApi.adminBatchRefresh({ only_older_than_minutes: 30 }),
    onSuccess: (rep) => {
      toast.success(`批量刷新完成：成功 ${rep.refreshed} / 失败 ${rep.failed} / 共 ${rep.total}`)
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "批量刷新失败"),
  })
  return (
    <Button variant="outline" onClick={() => mut.mutate()} disabled={mut.isPending}>
      <RefreshCwIcon data-icon="inline-start" className={mut.isPending ? "animate-spin" : undefined} />
      {mut.isPending ? "刷新中…" : "刷新物流"}
    </Button>
  )
}

function FilterGroup({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="shrink-0 text-xs text-muted-foreground">{label}</span>
      <div className="-mr-2.5 flex min-w-0 items-center gap-1 overflow-x-auto pr-2.5 [scrollbar-width:none] @3xl/page:mr-0 @3xl/page:pr-0 [&::-webkit-scrollbar]:hidden">
        {children}
      </div>
    </div>
  )
}

function FilterChip({
  active,
  onClick,
  children,
}: {
  active: boolean
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        "inline-flex h-7 shrink-0 items-center rounded-full px-3 text-xs font-medium whitespace-nowrap transition-colors duration-150",
        active
          ? "bg-foreground text-background"
          : "bg-background text-muted-foreground ring-1 ring-border hover:bg-muted hover:text-foreground",
      )}
    >
      {children}
    </button>
  )
}

/* ───────────────────────── 订单卡 ───────────────────────── */

function OrderCard({ order: o, onOpen }: { order: OrderListRow; onOpen: () => void }) {
  const physical = o.product_type === "physical"
  return (
    <li className="overflow-hidden rounded-2xl border border-border bg-card text-card-foreground">
      {/* 顶栏：订单号 · 下单时间 · 标签 · 当前进度 */}
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5 border-b border-border bg-muted/40 px-3 py-2 @2xl/list:px-4">
        <span className="inline-flex min-w-0 items-center gap-0.5">
          <button
            type="button"
            onClick={onOpen}
            className="truncate rounded font-mono text-sm font-medium tabular-nums underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
            aria-label={`查看订单 ${o.code} 详情`}
          >
            {o.code}
          </button>
          <CopyButton value={o.code} successMessage="已复制订单号" />
        </span>
        <span className="text-xs text-muted-foreground tabular-nums">{formatOrderTime(o.placed_at)}</span>
        <span className="flex flex-wrap items-center gap-1">
          <ProductTypeTag type={o.product_type} />
          <OrderChannelTag channel={o.channel} source={o.source} />
          <PayChannelTag order={o} />
        </span>
        <OrderStatusPill
          status={o.status}
          productType={o.product_type}
          shipmentStatus={o.shipment_status}
          className="ml-auto"
        />
      </div>

      {/* 主体：窄屏堆叠（商品 | 金额 / 买家 / 收货物流 / 操作），宽屏四列 */}
      <div className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-4 gap-y-3 p-3 @2xl/list:p-4 @4xl/list:grid-cols-[minmax(0,1.5fr)_minmax(0,0.9fr)_minmax(0,1.5fr)_auto] @4xl/list:gap-x-6">
        <ItemSummary order={o} className="col-start-1 row-start-1 @4xl/list:row-span-2" />

        <div className="col-start-2 row-start-1 flex flex-col items-end gap-1 text-right @4xl/list:col-start-4">
          <span className="text-base font-semibold tabular-nums">{formatMoney(o.total_amount, o.currency_code)}</span>
          {o.item_qty ? <span className="text-xs text-muted-foreground tabular-nums">共 {o.item_qty} 件</span> : null}
        </div>

        <div className="col-span-2 row-start-2 min-w-0 @4xl/list:col-span-1 @4xl/list:col-start-2 @4xl/list:row-span-2 @4xl/list:row-start-1">
          <ColumnLabel>买家</ColumnLabel>
          <BuyerIdentity
            userId={o.buyer_user_id}
            nickname={o.buyer_nickname}
            username={o.buyer_username}
            avatar={o.buyer_avatar}
            biliUid={o.buyer_bili_uid}
          />
        </div>

        <div className="col-span-2 row-start-3 min-w-0 @4xl/list:col-span-1 @4xl/list:col-start-3 @4xl/list:row-span-2 @4xl/list:row-start-1">
          <ColumnLabel>{physical ? "收货与物流" : "交付与运营"}</ColumnLabel>
          {physical ? <ShippingSummary order={o} /> : <VirtualOps order={o} />}
          {physical && o.redeem_external_id ? <RedeemLine order={o} className="mt-2" /> : null}
        </div>

        <div className="col-span-2 row-start-4 flex items-center justify-end gap-1 @4xl/list:col-span-1 @4xl/list:col-start-4 @4xl/list:row-start-2 @4xl/list:self-end">
          <Button variant="outline" size="sm" onClick={onOpen} className="flex-1 @4xl/list:flex-none">
            <PanelRightOpenIcon data-icon="inline-start" />
            详情
          </Button>
          <OrderActionsMenu code={o.code} status={o.status} />
        </div>
      </div>
    </li>
  )
}

function ColumnLabel({ children }: { children: React.ReactNode }) {
  return <div className="mb-1.5 hidden text-xs text-muted-foreground @4xl/list:block">{children}</div>
}

/**
 * 虚拟商品的交付与运营：应用程序看授权；B站兑换显示B站订单号。
 * 旧后端没有运营字段时退回「虚拟商品，无需发货」。
 */
function VirtualOps({ order: o }: { order: OrderListRow }) {
  const grant =
    o.app_grant === "active"
      ? { label: "授权有效", tone: "success" as const }
      : o.app_grant === "suspended"
        ? { label: "授权已暂停", tone: "warn" as const }
        : o.app_grant === "revoked"
          ? { label: "授权已撤销", tone: "muted" as const }
          : null
  if (!grant && !o.redeem_external_id) {
    return <p className="text-sm text-muted-foreground">虚拟商品，无需发货</p>
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-center gap-1.5">
        {grant ? (
          <OpsBadge tone={grant.tone}>
            <KeyRoundIcon className="size-3.5" aria-hidden />
            {grant.label}
          </OpsBadge>
        ) : null}
      </div>
      {o.redeem_external_id ? <RedeemLine order={o} /> : null}
    </div>
  )
}

/** B站兑换：B站订单号（可复制）；B站订单退款后兑换被撤销时注明。 */
function RedeemLine({ order: o, className }: { order: OrderListRow; className?: string }) {
  return (
    <div className={cn("flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-muted-foreground", className)}>
      <TicketIcon className="size-3.5 shrink-0" aria-hidden />
      <span>B站订单</span>
      <span className="inline-flex min-w-0 items-center gap-0.5">
        <code className="truncate font-mono text-foreground tabular-nums">{o.redeem_external_id}</code>
        <CopyButton value={o.redeem_external_id ?? ""} successMessage="已复制B站订单号" />
      </span>
      {o.redeem_revoked ? (
        <span className="font-medium text-rose-700 dark:text-rose-300">已退款，兑换已撤销</span>
      ) : null}
    </div>
  )
}

type OverviewFilter = { type?: TypeFilter; channel?: ChannelFilter }

/**
 * 运营概况：店铺全部订单（不随下面的筛选变化）。先看来源，再看类型。
 * 数字可以点，点了按对应条件筛选列表。
 */
function OpsOverview({ summary: s, onFilter }: { summary: OrderOpsSummary; onFilter: (f: OverviewFilter) => void }) {
  if (s.total === 0) return null
  return (
    // 窄屏左右滑动（不把订单挤到下面），宽了两列
    <section
      aria-label="运营概况"
      className="-mx-4 flex snap-x snap-mandatory gap-3 overflow-x-auto px-4 pb-1 [scrollbar-width:none] sm:mx-0 sm:px-0 [&::-webkit-scrollbar]:hidden @xl/page:grid @xl/page:grid-cols-2 @xl/page:overflow-visible @xl/page:pb-0"
    >
      <OverviewCard
        title="B站兑换"
        value={s.redeemed}
        unit="单"
        onClick={() => onFilter({ type: "all", channel: "redeem" })}
        footer={
          <>
            {s.redeem_shop > 0 ? <span className="text-muted-foreground">小店 {s.redeem_shop} · 工坊 {s.redeemed - s.redeem_shop}</span> : null}
            <StatLink onClick={() => onFilter({ type: "all", channel: "purchase" })}>购买 {s.purchase}</StatLink>
            <StatLink onClick={() => onFilter({ type: "all", channel: "free_claim" })}>免费领取 {s.free_claim}</StatLink>
            <StatLink onClick={() => onFilter({ type: "all", channel: "gift" })}>赠送 {s.gift}</StatLink>
          </>
        }
      />
      <OverviewCard
        title="全部订单"
        value={s.total}
        unit="单"
        onClick={() => onFilter({ type: "all", channel: "all" })}
        footer={
          <>
            <span className="text-muted-foreground">已付款 {s.paid}</span>
            <StatLink onClick={() => onFilter({ type: "virtual", channel: "all" })}>虚拟 {s.virtual}</StatLink>
            <StatLink onClick={() => onFilter({ type: "physical", channel: "all" })}>实体 {s.physical}</StatLink>
          </>
        }
      />
    </section>
  )
}

function OverviewCard({
  title,
  value,
  unit,
  footer,
  onClick,
}: {
  title: string
  value: number
  unit: string
  footer: React.ReactNode
  onClick: () => void
}) {
  return (
    <div className="flex w-[82%] min-w-0 shrink-0 snap-start flex-col gap-2 rounded-2xl border border-border bg-card p-3.5 text-card-foreground @xl/page:w-auto">
      <button
        type="button"
        onClick={onClick}
        className="-m-1 flex flex-col items-start rounded-lg p-1 text-left transition-colors hover:bg-muted/60 focus-visible:outline-2 focus-visible:outline-ring"
      >
        <span className="text-xs text-muted-foreground">{title}</span>
        <span className="mt-0.5 flex items-baseline gap-1">
          <span className="text-2xl font-semibold tracking-tight tabular-nums">{value.toLocaleString()}</span>
          <span className="text-xs text-muted-foreground">{unit}</span>
        </span>
      </button>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs tabular-nums">{footer}</div>
    </div>
  )
}

function StatLink({ children, onClick, tone }: { children: React.ReactNode; onClick: () => void; tone?: "warn" | "danger" }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "rounded underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-ring",
        tone === "warn"
          ? "font-medium text-amber-700 dark:text-amber-300"
          : tone === "danger"
            ? "font-medium text-rose-700 dark:text-rose-300"
            : "text-foreground/80 hover:text-foreground",
      )}
    >
      {children}
    </button>
  )
}

/** 买了什么：封面 + 名称 + 规格；多条订单项提示「等 N 件商品」。 */
function ItemSummary({ order: o, className }: { order: OrderListRow; className?: string }) {
  const cover = resolveFileUrl(o.item_cover_url)
  const name = o.item_name || `商品 #${o.product_id}`
  return (
    <div className={cn("flex min-w-0 gap-3", className)}>
      <div className="size-14 shrink-0 overflow-hidden rounded-lg bg-muted ring-1 ring-inset ring-foreground/10 @2xl/list:size-16">
        {cover ? (
          <AuthImage src={cover} alt={name} className="size-full object-cover" wrapperClassName="size-full" loading="lazy" />
        ) : (
          <span className="flex size-full items-center justify-center text-muted-foreground/50">
            <PackageIcon className="size-5" />
          </span>
        )}
      </div>
      <div className="min-w-0 flex-1">
        <div className="line-clamp-2 text-sm leading-snug font-medium text-pretty" title={name}>
          {name}
        </div>
        {o.item_spec ? (
          <div className="mt-1 line-clamp-1 text-xs text-muted-foreground" title={o.item_spec}>
            {o.item_spec}
          </div>
        ) : null}
        {(o.item_lines ?? 0) > 1 ? (
          <div className="mt-1 text-xs text-muted-foreground tabular-nums">等 {o.item_lines} 种商品</div>
        ) : null}
      </div>
    </div>
  )
}

/** 实体订单：收货人 + 地址，下面是物流（已发货显示单号与最新轨迹，未发货直接在这里填单号发货）。 */
function ShippingSummary({ order: o }: { order: OrderListRow }) {
  const region = [o.ship_region, o.ship_detail].filter(Boolean).join(" ").replace(/\s+/g, " ").trim()
  return (
    <div className="flex min-w-0 flex-col gap-2.5">
      {o.has_address ? (
        <div className="flex min-w-0 gap-2 text-sm">
          <MapPinIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
          <div className="min-w-0 leading-snug" title={`${o.ship_recipient ?? ""} ${o.ship_phone ?? ""}\n${region}`}>
            <span className="font-medium">{o.ship_recipient || "—"}</span>
            {o.ship_phone ? (
              <span className="ml-2 text-xs text-muted-foreground tabular-nums">{o.ship_phone}</span>
            ) : null}
            {region ? <div className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">{region}</div> : null}
          </div>
        </div>
      ) : (
        <span className="inline-flex w-fit items-center gap-1.5 rounded-full bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-800 ring-1 ring-inset ring-amber-500/25 dark:text-amber-300">
          <MapPinIcon className="size-3.5" aria-hidden />
          待买家补录收货地址
        </span>
      )}
      {o.tracking_number || o.has_address ? <ShipmentInline order={o} /> : null}
    </div>
  )
}

function ShipmentInline({ order: o }: { order: OrderListRow }) {
  const qc = useQueryClient()
  const hasShipment = !!o.tracking_number
  const [editing, setEditing] = React.useState(false)
  const [carrier, setCarrier] = React.useState(o.carrier_code ?? "auto")
  const [tracking, setTracking] = React.useState(o.tracking_number ?? "")

  React.useEffect(() => {
    if (!editing) {
      setCarrier(o.carrier_code ?? "auto")
      setTracking(o.tracking_number ?? "")
    }
  }, [editing, o.carrier_code, o.tracking_number])

  const submit = useMutation({
    mutationFn: () => {
      const fn = hasShipment ? logisticsApi.adminUpdate : logisticsApi.adminDispatch
      return fn(o.code, { carrier_code: carrier, tracking_number: tracking.trim() })
    },
    onSuccess: () => {
      toast.success(hasShipment ? "运单已更新" : "已发货")
      setEditing(false)
      qc.invalidateQueries({ queryKey: queryKeys.orders.all })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  if (!hasShipment || editing) {
    return (
      <form
        className="flex flex-wrap items-center gap-1.5 rounded-xl bg-muted/40 p-2 ring-1 ring-inset ring-border"
        onSubmit={(e) => {
          e.preventDefault()
          if (tracking.trim()) submit.mutate()
        }}
      >
        <span className="inline-flex w-full items-center gap-1.5 text-xs font-medium text-muted-foreground">
          <TruckIcon className="size-3.5" aria-hidden />
          {hasShipment ? "修改运单" : "填写运单号发货"}
        </span>
        <Select value={carrier} onValueChange={setCarrier} disabled={submit.isPending}>
          <SelectTrigger aria-label={`订单 ${o.code} 快递公司`} size="sm" className="w-[6.5rem] bg-background text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {COMMON_CARRIERS.map((c) => (
              <SelectItem key={c.code} value={c.code} className="text-xs">
                {c.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Input
          value={tracking}
          onChange={(e) => setTracking(e.target.value)}
          placeholder="快递单号"
          aria-label={`订单 ${o.code} 快递单号`}
          disabled={submit.isPending}
          className="h-8 min-w-0 flex-1 basis-32 bg-background font-mono text-xs tabular-nums"
        />
        <div className="flex gap-1.5">
          <Button type="submit" size="sm" disabled={!tracking.trim() || submit.isPending}>
            {submit.isPending ? "保存中…" : hasShipment ? "保存" : "发货"}
          </Button>
          {hasShipment ? (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={submit.isPending}
              onClick={() => setEditing(false)}
            >
              取消
            </Button>
          ) : null}
        </div>
      </form>
    )
  }

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <ShipmentStatusBadge status={o.shipment_status ?? "pending"} />
        <span className="text-xs text-muted-foreground">{o.carrier_name || o.carrier_code}</span>
        <span className="inline-flex min-w-0 items-center gap-0.5">
          <code className="truncate font-mono text-xs tabular-nums">{o.tracking_number}</code>
          <CopyButton value={o.tracking_number ?? ""} successMessage="已复制快递单号" />
        </span>
        <Button
          size="sm"
          variant="ghost"
          aria-label={`修改订单 ${o.code} 的快递单号`}
          className="h-7 px-2 text-xs text-muted-foreground"
          onClick={() => setEditing(true)}
        >
          <PencilIcon className="size-3" />
          修改
        </Button>
      </div>
      {o.last_event_text ? (
        <p className="line-clamp-2 text-xs leading-snug text-muted-foreground" title={o.last_event_text}>
          {o.last_event_time ? (
            <span className="mr-1.5 text-foreground/70 tabular-nums">{formatOrderTime(o.last_event_time)}</span>
          ) : null}
          {o.last_event_text}
        </p>
      ) : null}
    </div>
  )
}

function OrderListSkeleton() {
  return (
    <ul role="list" aria-busy className="flex flex-col gap-3">
      {Array.from({ length: 4 }).map((_, i) => (
        <li key={i} className="overflow-hidden rounded-2xl border border-border bg-card">
          <div className="flex items-center gap-3 border-b border-border bg-muted/40 px-4 py-2.5">
            <Skeleton className="h-4 w-40" />
            <Skeleton className="h-4 w-20" />
            <Skeleton className="ml-auto h-5 w-16 rounded-full" />
          </div>
          <div className="flex gap-3 p-4">
            <Skeleton className="size-14 shrink-0 rounded-lg" />
            <div className="flex min-w-0 flex-1 flex-col gap-2 pt-1">
              <Skeleton className="h-4 w-2/3 max-w-80" />
              <Skeleton className="h-3 w-32" />
              <Skeleton className="h-8 w-48" />
            </div>
            <Skeleton className="h-5 w-16" />
          </div>
        </li>
      ))}
    </ul>
  )
}
