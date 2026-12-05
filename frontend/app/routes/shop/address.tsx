import * as React from "react"
import { Link, useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  CheckCircle2Icon,
  MapPinIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  StarIcon,
  TagIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { useConfirm } from "~/components/confirm-dialog"
import {
  Sheet,
  SheetContent,
  SheetTitle,
} from "~/components/ui/sheet"
import { ApiError } from "~/lib/api"
import {
  addressApi,
  addressLabelApi,
  type UserAddress,
  type UserAddressLabel,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

/**
 * /shop/address — 移动端地址管理列表
 *
 * 特性：
 *  - 标签筛选 chip 横滚（首项"全部"）
 *  - 卡片化地址条，点击进入编辑；右上 ⋯ 弹出 bottom Sheet 操作菜单
 *  - 底部固定"+ 新增地址"按钮
 *  - 三态（空 / 加载 / 错误）
 */
export default function ShopAddressPage() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const ask = useConfirm()

  const listQuery = useQuery<UserAddress[]>({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
  })
  const labelsQuery = useQuery<UserAddressLabel[]>({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
  })
  const labels = labelsQuery.data ?? []
  const labelById = React.useMemo(() => {
    const m = new Map<number, UserAddressLabel>()
    for (const l of labels) m.set(l.id, l)
    return m
  }, [labels])

  const [labelFilter, setLabelFilter] = React.useState<number | "all">("all")
  const filtered = React.useMemo(() => {
    const list = listQuery.data ?? []
    if (labelFilter === "all") return list
    return list.filter((a) => a.label_id === labelFilter)
  }, [listQuery.data, labelFilter])

  const [actionFor, setActionFor] = React.useState<UserAddress | null>(null)

  const setDefaultMu = useMutation({
    mutationFn: (id: number) => addressApi.setDefault(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已设为默认")
      setActionFor(null)
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })
  const removeMu = useMutation({
    mutationFn: (id: number) => addressApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已删除")
      setActionFor(null)
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{addressCss}</style>

      {/* Header */}
      <header className="sticky top-0 z-30 flex items-center justify-between gap-2 bg-white/85 px-3 py-2.5 backdrop-blur">
        <button
          type="button"
          aria-label="返回"
          onClick={() => navigate("/")}
          className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
        >
          <ArrowLeftIcon className="size-5" />
        </button>
        <h1 className="text-[15px] font-semibold">收货地址</h1>
        <Link
          to="/address/labels"
          aria-label="管理标签"
          className="inline-flex h-9 items-center gap-1 rounded-full px-3 text-[12px] font-medium text-foreground/85 transition active:scale-95 hover:bg-muted/60"
        >
          <TagIcon className="size-4" />
          标签
        </Link>
      </header>

      {/* 标签筛选条 */}
      {labels.length > 0 && (
        <div className="shop-scroll-x flex items-center gap-1.5 overflow-x-auto px-3 py-2">
          <FilterChip
            active={labelFilter === "all"}
            onClick={() => setLabelFilter("all")}
            label="全部"
          />
          {labels.map((l) => (
            <FilterChip
              key={l.id}
              active={labelFilter === l.id}
              onClick={() => setLabelFilter(l.id)}
              label={l.name}
              dotColor={l.color}
            />
          ))}
        </div>
      )}

      {/* 地址列表 */}
      <main className="mx-2.5 mt-2 pb-28">
        {listQuery.isPending ? (
          <ListSkeleton />
        ) : filtered.length === 0 ? (
          <EmptyState
            labelFilter={labelFilter}
            onAdd={() => navigate("/address/new")}
          />
        ) : (
          <ul className="flex flex-col gap-2">
            {filtered.map((a, idx) => {
              const lbl = a.label_id ? labelById.get(a.label_id) : null
              return (
                <li
                  key={a.id}
                  className="addr-row-in"
                  style={{ animationDelay: `${Math.min(idx, 8) * 30}ms` }}
                >
                  <AddressCard
                    address={a}
                    label={lbl ?? null}
                    onOpen={() => navigate(`/address/${a.id}`)}
                    onMore={() => setActionFor(a)}
                  />
                </li>
              )
            })}
          </ul>
        )}
      </main>

      {/* 底部固定新增按钮 */}
      <div
        className="fixed inset-x-0 bottom-0 z-40 bg-gradient-to-t from-[#fafafa] via-[#fafafa]/95 to-transparent px-3 pt-4 pb-3"
        style={{ paddingBottom: "calc(env(safe-area-inset-bottom) + 12px)" }}
      >
        <button
          type="button"
          onClick={() => navigate("/address/new")}
          className="inline-flex h-12 w-full items-center justify-center gap-1.5 rounded-full bg-[var(--brand-primary)] text-[14px] font-semibold text-white transition active:scale-[0.97]"
        >
          <PlusIcon className="size-4" strokeWidth={2.5} />
          新增地址
        </button>
      </div>

      {/* 操作 Sheet */}
      <Sheet
        open={!!actionFor}
        onOpenChange={(v) => !v && setActionFor(null)}
      >
        <SheetContent
          side="bottom"
          showCloseButton={false}
          className="rounded-t-3xl border-0 p-0"
          style={{
            ["--glass-bg" as never]: "#ffffff",
            ["--glass-opacity" as never]: "1",
            backgroundColor: "#ffffff",
            backdropFilter: "none",
          }}
        >
          <SheetTitle className="sr-only">地址操作</SheetTitle>
          {actionFor && (
            <div className="flex flex-col">
              <div className="mx-auto my-2 h-1 w-10 rounded-full bg-muted" />
              <div className="border-b border-black/5 px-5 py-3">
                <div className="flex items-center gap-2 text-[14px] font-semibold">
                  {actionFor.recipient_name}
                  <span className="text-[12px] font-normal text-muted-foreground tabular-nums">
                    {actionFor.phone}
                  </span>
                </div>
                <p className="mt-1 line-clamp-2 text-[12px] text-muted-foreground">
                  {fullAddressOf(actionFor)}
                </p>
              </div>
              <div className="flex flex-col py-1">
                <SheetAction
                  icon={<PencilIcon className="size-4" />}
                  label="编辑"
                  onClick={() => {
                    const id = actionFor.id
                    setActionFor(null)
                    navigate(`/address/${id}`)
                  }}
                />
                {!actionFor.is_default && (
                  <SheetAction
                    icon={<StarIcon className="size-4" />}
                    label="设为默认"
                    onClick={() => setDefaultMu.mutate(actionFor.id)}
                  />
                )}
                <SheetAction
                  icon={<Trash2Icon className="size-4" />}
                  label="删除"
                  destructive
                  onClick={async () => {
                    const ok = await ask({
                      title: "删除该地址？",
                      description: `${actionFor.recipient_name} · ${actionFor.phone}`,
                      tone: "destructive",
                    })
                    if (ok) removeMu.mutate(actionFor.id)
                  }}
                />
              </div>
              <button
                type="button"
                onClick={() => setActionFor(null)}
                className="mx-3 mb-2 mt-2 h-11 rounded-full bg-muted/70 text-[14px] font-medium text-foreground/85 transition active:scale-[0.97]"
                style={{
                  marginBottom: "calc(env(safe-area-inset-bottom) + 8px)",
                }}
              >
                取消
              </button>
            </div>
          )}
        </SheetContent>
      </Sheet>
    </div>
  )
}

/* ───────────────────────── 子组件 ───────────────────────── */

function FilterChip({
  active,
  onClick,
  label,
  dotColor,
}: {
  active: boolean
  onClick: () => void
  label: string
  dotColor?: string
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        "inline-flex h-8 shrink-0 items-center gap-1.5 rounded-full px-3 text-[12px] font-medium leading-none",
        "transition-[background-color,color,transform] duration-200 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)] active:scale-[0.94]",
        active
          ? "bg-foreground text-background"
          : "bg-white text-muted-foreground hover:text-foreground",
      )}
    >
      {dotColor && (
        <span
          aria-hidden
          className="size-2.5 rounded-full ring-1 ring-inset ring-black/10"
          style={{ backgroundColor: dotColor }}
        />
      )}
      {label}
    </button>
  )
}

function AddressCard({
  address,
  label,
  onOpen,
  onMore,
}: {
  address: UserAddress
  label: UserAddressLabel | null
  onOpen: () => void
  onMore: () => void
}) {
  return (
    <article className="relative overflow-hidden rounded-2xl bg-white">
      <button
        type="button"
        onClick={onOpen}
        className="flex w-full items-start gap-3 p-4 text-left transition active:scale-[0.995]"
      >
        <span
          className={cn(
            "grid size-9 shrink-0 place-items-center rounded-full",
            address.is_default
              ? "bg-emerald-100 text-emerald-700"
              : "bg-muted text-muted-foreground",
          )}
          aria-hidden
        >
          <MapPinIcon className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[14px]">
            <span className="font-semibold">{address.recipient_name}</span>
            <span className="text-muted-foreground tabular-nums">
              {address.phone}
            </span>
            {address.is_default && (
              <span className="inline-flex items-center gap-1 rounded-full bg-emerald-100 px-2 py-0.5 text-[10px] font-medium text-emerald-700">
                <CheckCircle2Icon className="size-3" />
                默认
              </span>
            )}
            {label && (
              <span className="inline-flex items-center gap-1 rounded-full bg-muted px-2 py-0.5 text-[10px] font-medium text-foreground/80">
                <span
                  aria-hidden
                  className="size-2 rounded-full ring-1 ring-inset ring-black/10"
                  style={{ backgroundColor: label.color }}
                />
                {label.name}
              </span>
            )}
          </div>
          <p className="text-[12.5px] leading-relaxed text-muted-foreground">
            {fullAddressOf(address)}
          </p>
        </div>
      </button>
      <button
        type="button"
        onClick={onMore}
        aria-label="更多操作"
        className="absolute right-2 top-2 grid size-9 place-items-center rounded-full text-muted-foreground transition active:scale-90 hover:bg-muted/60"
      >
        <MoreHorizontalIcon className="size-4" />
      </button>
    </article>
  )
}

function SheetAction({
  icon,
  label,
  onClick,
  destructive,
}: {
  icon: React.ReactNode
  label: string
  onClick: () => void
  destructive?: boolean
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "flex items-center gap-3 px-5 py-3.5 text-left transition active:bg-muted/50",
        destructive ? "text-rose-600" : "text-foreground",
      )}
    >
      <span
        className={cn(
          "grid size-9 shrink-0 place-items-center rounded-full",
          destructive ? "bg-rose-100" : "bg-muted/60",
        )}
      >
        {icon}
      </span>
      <span className="text-[14px] font-medium">{label}</span>
    </button>
  )
}

function ListSkeleton() {
  return (
    <ul className="flex flex-col gap-2">
      {Array.from({ length: 3 }).map((_, i) => (
        <li
          key={i}
          className="flex items-start gap-3 rounded-2xl bg-white p-4"
        >
          <span className="size-9 shrink-0 animate-pulse rounded-full bg-muted/60" />
          <div className="flex flex-1 flex-col gap-2">
            <span className="h-4 w-1/2 animate-pulse rounded bg-muted/60" />
            <span className="h-3 w-3/4 animate-pulse rounded bg-muted/50" />
            <span className="h-3 w-2/3 animate-pulse rounded bg-muted/50" />
          </div>
        </li>
      ))}
    </ul>
  )
}

function EmptyState({
  labelFilter,
  onAdd,
}: {
  labelFilter: number | "all"
  onAdd: () => void
}) {
  const hint =
    labelFilter === "all" ? "还没有收货地址，添加一个吧" : "此标签下还没有地址"
  return (
    <div className="flex flex-col items-center gap-3 rounded-2xl bg-white px-6 py-14 text-center">
      <span className="grid size-12 place-items-center rounded-full bg-muted/60 text-muted-foreground">
        <MapPinIcon className="size-6" />
      </span>
      <p className="text-[13px] text-muted-foreground">{hint}</p>
      {labelFilter === "all" && (
        <button
          type="button"
          onClick={onAdd}
          className="inline-flex h-10 items-center gap-1.5 rounded-full bg-[var(--brand-primary)] px-4 text-[13px] font-semibold text-white transition active:scale-95"
        >
          <PlusIcon className="size-4" />
          新增地址
        </button>
      )}
    </div>
  )
}

function fullAddressOf(a: UserAddress): string {
  return [a.province, a.city, a.district, a.street, a.detail]
    .filter(Boolean)
    .join(" ")
}

const addressCss = `
.shop-scroll-x::-webkit-scrollbar { display: none; }
.shop-scroll-x { scrollbar-width: none; -ms-overflow-style: none; -webkit-overflow-scrolling: touch; }
.addr-row-in { animation: addr-row-in 320ms cubic-bezier(0.22,1,0.36,1) both; opacity: 0; }
@keyframes addr-row-in {
  from { opacity: 0; transform: translateY(4px); }
  to { opacity: 1; transform: translateY(0); }
}
@media (prefers-reduced-motion: reduce) {
  .addr-row-in { animation: none !important; opacity: 1 !important; transform: none !important; }
}
`
