import * as React from "react"
import { Link } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { FilterIcon, XIcon } from "lucide-react"

import { MAppBar } from "~/components/shop/m-app-bar"
import { MStatusTabs, type StatusTab } from "~/components/shop/m-status-tabs"
import { MOrderCard } from "~/components/shop/m-order-card"
import { MOrderEmpty } from "~/components/shop/m-order-empty"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "~/components/ui/sheet"
import { Skeleton } from "~/components/ui/skeleton"
import { orderApi, type Order, type OrderListRow } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

type StatusKey = "all" | Order["status"]

const TAB_DEFS: ReadonlyArray<{ key: StatusKey; label: string }> = [
  { key: "all", label: "全部" },
  { key: "pending_pay", label: "待支付" },
  { key: "pending_form", label: "待填表" },
  { key: "in_progress", label: "履约中" },
  { key: "pending_accept", label: "待验收" },
  { key: "completed", label: "已完成" },
  { key: "closed", label: "已关闭" },
]

type ProductTypeFilter = "all" | "virtual" | "physical"
type ShipmentFilter =
  | "all"
  | "pending"
  | "dispatched"
  | "in_transit"
  | "delivering"
  | "delivered"
  | "exception"

const PAGE_SIZE = 20

export default function ShopMyOrdersPage() {
  const [tab, setTab] = React.useState<StatusKey>("all")
  const [productType, setProductType] = React.useState<ProductTypeFilter>("all")
  const [shipmentStatus, setShipmentStatus] =
    React.useState<ShipmentFilter>("all")
  const [filterOpen, setFilterOpen] = React.useState(false)

  // 滚动到 Tab 时切换底色
  const stuck = useStuckSentinel(48)

  const filterParams = React.useMemo(
    () => ({
      status: tab === "all" ? undefined : tab,
      product_type: productType === "all" ? undefined : productType,
      shipment_status:
        productType === "virtual" || shipmentStatus === "all"
          ? undefined
          : shipmentStatus,
    }),
    [tab, productType, shipmentStatus],
  )

  // 分页累积
  const [page, setPage] = React.useState(1)
  React.useEffect(() => {
    setPage(1)
  }, [tab, productType, shipmentStatus])

  const listQuery = useQuery({
    queryKey: queryKeys.orders.me({ ...filterParams, page, size: PAGE_SIZE }),
    queryFn: () =>
      orderApi.myList({ ...filterParams, page, size: PAGE_SIZE }),
    placeholderData: (prev) => prev,
  })

  // 累积每页的结果到 acc 中（避免分页跳转）
  const [acc, setAcc] = React.useState<OrderListRow[]>([])
  React.useEffect(() => {
    if (!listQuery.data) return
    if (page === 1) {
      setAcc(listQuery.data.items)
    } else {
      // 简单去重，按 id
      const map = new Map<number, OrderListRow>()
      for (const it of acc) map.set(it.id, it)
      for (const it of listQuery.data.items) map.set(it.id, it)
      setAcc(Array.from(map.values()))
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [listQuery.data, page])

  const total = listQuery.data?.total ?? 0
  const hasMore = acc.length < total

  // 触底加载
  const sentinelRef = React.useRef<HTMLDivElement | null>(null)
  React.useEffect(() => {
    const el = sentinelRef.current
    if (!el) return
    const io = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (e.isIntersecting && hasMore && !listQuery.isFetching) {
            setPage((p) => p + 1)
          }
        }
      },
      { rootMargin: "200px 0px" },
    )
    io.observe(el)
    return () => io.disconnect()
  }, [hasMore, listQuery.isFetching])

  const hasFilter = productType !== "all" || shipmentStatus !== "all"

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <MAppBar
        title="我的订单"
        backTo="/"
        right={
          <div className="flex items-center">
            <Link
              to="/workshop-redemptions"
              className="px-2 text-[13px] text-foreground/70 active:opacity-60"
            >
              订单兑换
            </Link>
            <button
              type="button"
              aria-label="筛选"
              onClick={() => setFilterOpen(true)}
              className="relative grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
            >
              <FilterIcon className="size-5" />
              {hasFilter && (
                <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-[var(--brand-primary)]" />
              )}
            </button>
          </div>
        }
      />

      {/* sentinel — 滚到 tab 粘住时切换底色 */}
      <div ref={stuck.sentinelRef} aria-hidden className="h-0" />

      <MStatusTabs
        tabs={TAB_DEFS as unknown as ReadonlyArray<StatusTab>}
        value={tab}
        onChange={(k) => setTab(k as StatusKey)}
        stuck={stuck.stuck}
      />

      <main
        className="flex flex-col gap-3 px-2.5 pt-3"
        style={{ paddingBottom: "calc(env(safe-area-inset-bottom) + 24px)" }}
      >
        {listQuery.isPending && acc.length === 0 ? (
          <ul className="flex flex-col gap-3">
            {Array.from({ length: 4 }).map((_, i) => (
              <li key={i}>
                <Skeleton className="h-[124px] w-full rounded-2xl" />
              </li>
            ))}
          </ul>
        ) : acc.length === 0 ? (
          <MOrderEmpty tab={tab} />
        ) : (
          <ul className="flex flex-col gap-3">
            {acc.map((o, i) => (
              <li
                key={o.id}
                className="m-order-card-in"
                style={{ animationDelay: `${Math.min(i, 8) * 28}ms` }}
              >
                <MOrderCard order={o} />
              </li>
            ))}
          </ul>
        )}

        <div ref={sentinelRef} aria-hidden className="h-6" />
        {listQuery.isFetching && acc.length > 0 && (
          <div className="grid place-items-center py-3 text-[12px] text-muted-foreground">
            加载中…
          </div>
        )}
        {!hasMore && acc.length > 0 && (
          <div className="grid place-items-center py-3 text-[11px] text-foreground/40">
            到底了
          </div>
        )}
      </main>

      <FilterSheet
        open={filterOpen}
        onOpenChange={setFilterOpen}
        productType={productType}
        shipmentStatus={shipmentStatus}
        onApply={(pt, ss) => {
          setProductType(pt)
          setShipmentStatus(ss)
          setFilterOpen(false)
        }}
        onReset={() => {
          setProductType("all")
          setShipmentStatus("all")
        }}
      />
    </div>
  )
}

/* ───────────────────────── 工具：粘附检测 ───────────────────────── */

function useStuckSentinel(threshold = 48) {
  const sentinelRef = React.useRef<HTMLDivElement | null>(null)
  const [stuck, setStuck] = React.useState(false)
  React.useEffect(() => {
    const el = sentinelRef.current
    if (!el) return
    const io = new IntersectionObserver(
      ([entry]) => setStuck(!entry.isIntersecting),
      { rootMargin: `-${threshold}px 0px 0px 0px`, threshold: 0 },
    )
    io.observe(el)
    return () => io.disconnect()
  }, [threshold])
  return { sentinelRef, stuck }
}

/* ───────────────────────── 筛选 Sheet ───────────────────────── */

function FilterSheet({
  open,
  onOpenChange,
  productType,
  shipmentStatus,
  onApply,
  onReset,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  productType: ProductTypeFilter
  shipmentStatus: ShipmentFilter
  onApply: (pt: ProductTypeFilter, ss: ShipmentFilter) => void
  onReset: () => void
}) {
  const [pt, setPt] = React.useState<ProductTypeFilter>(productType)
  const [ss, setSs] = React.useState<ShipmentFilter>(shipmentStatus)

  React.useEffect(() => {
    if (open) {
      setPt(productType)
      setSs(shipmentStatus)
    }
  }, [open, productType, shipmentStatus])

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="bottom"
        className="rounded-t-3xl border-0 p-0"
      >
        <div
          className="flex flex-col"
          style={{ paddingBottom: "max(env(safe-area-inset-bottom), 12px)" }}
        >
          <SheetHeader className="flex flex-row items-center justify-between border-b border-black/[0.06] px-4 py-3.5">
            <div>
              <SheetTitle className="text-[15px] font-semibold tracking-tight">
                筛选订单
              </SheetTitle>
              <SheetDescription className="sr-only">
                按商品类型与物流状态筛选订单
              </SheetDescription>
            </div>
            <button
              type="button"
              aria-label="关闭"
              onClick={() => onOpenChange(false)}
              className="grid size-9 place-items-center rounded-full text-foreground/60 transition active:scale-90"
            >
              <XIcon className="size-4" />
            </button>
          </SheetHeader>

          <div className="flex flex-col gap-5 px-4 py-4">
            <FilterGroup label="商品类型">
              <ChipRow
                value={pt}
                onChange={(v) => setPt(v as ProductTypeFilter)}
                options={[
                  { value: "all", label: "全部" },
                  { value: "virtual", label: "虚拟" },
                  { value: "physical", label: "实体" },
                ]}
              />
            </FilterGroup>

            <FilterGroup
              label="物流状态"
              hint={pt === "virtual" ? "虚拟商品无物流" : undefined}
            >
              <ChipRow
                value={ss}
                onChange={(v) => setSs(v as ShipmentFilter)}
                disabled={pt === "virtual"}
                options={[
                  { value: "all", label: "全部" },
                  { value: "pending", label: "待发货" },
                  { value: "dispatched", label: "已发货" },
                  { value: "in_transit", label: "运输中" },
                  { value: "delivering", label: "派送中" },
                  { value: "delivered", label: "已签收" },
                  { value: "exception", label: "异常" },
                ]}
              />
            </FilterGroup>
          </div>

          <div className="flex items-center gap-2 border-t border-black/[0.06] px-3 pt-3">
            <button
              type="button"
              onClick={() => {
                setPt("all")
                setSs("all")
                onReset()
              }}
              className="grid h-11 flex-1 place-items-center rounded-full bg-white text-[14px] font-medium text-foreground ring-1 ring-inset ring-foreground/15 transition active:scale-[0.97]"
            >
              重置
            </button>
            <button
              type="button"
              onClick={() => onApply(pt, ss)}
              className="grid h-11 flex-[2] place-items-center rounded-full bg-foreground text-[14px] font-medium text-white transition active:scale-[0.97]"
            >
              应用
            </button>
          </div>
        </div>
      </SheetContent>
    </Sheet>
  )
}

function FilterGroup({
  label,
  hint,
  children,
}: {
  label: string
  hint?: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between">
        <span className="text-[12px] font-semibold tracking-tight text-foreground/70">
          {label}
        </span>
        {hint && <span className="text-[11px] text-muted-foreground">{hint}</span>}
      </div>
      {children}
    </div>
  )
}

function ChipRow({
  value,
  onChange,
  options,
  disabled,
}: {
  value: string
  onChange: (v: string) => void
  options: ReadonlyArray<{ value: string; label: string }>
  disabled?: boolean
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap gap-1.5",
        disabled && "pointer-events-none opacity-40",
      )}
    >
      {options.map((o) => {
        const active = o.value === value
        return (
          <button
            key={o.value}
            type="button"
            onClick={() => onChange(o.value)}
            className={cn(
              "h-9 rounded-full px-3 text-[13px] leading-none transition active:scale-[0.96]",
              active
                ? "bg-foreground text-white"
                : "bg-foreground/[0.05] text-foreground/80 ring-1 ring-inset ring-foreground/10",
            )}
          >
            {o.label}
          </button>
        )
      })}
    </div>
  )
}
