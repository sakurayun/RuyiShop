import * as React from "react"
import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { Link, useNavigate } from "react-router"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  MoreHorizontalIcon,
  PlusIcon,
  DownloadIcon,
  Trash2Icon,
  PencilIcon,
  EyeIcon,
  EyeOffIcon,
  ListChecksIcon,
  SearchIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { ApiError } from "~/lib/api"
import {
  addonApi,
  categoryApi,
  currencyApi,
  productApi,
  skuApi,
  type AddonGroupView,
  type Currency,
  type Product,
  type SkuView,
} from "~/lib/api/mall"
import { WorkshopImportForm } from "~/components/bili-workshop/import-form"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"
import { cn } from "~/lib/utils"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"
import { CopyButton } from "~/components/copy-button"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { ProductQuickView } from "~/components/owner/product-quick-view"
import {
  ListingSubmitDialog,
  ProductStatusBadges,
  rejectionNote,
  useListingActions,
} from "~/components/owner/listing-review"
import { ReadinessChip } from "~/components/owner/product/listing-checklist"

const PAGE_SIZE = 20

/** 状态筛选只作用于当前页（与后端分页无关），计数也按当前页统计。 */
const STATUS_TABS: {
  value: string
  label: string
  filter?: (p: Product) => boolean
}[] = [
  { value: "all", label: "全部" },
  { value: "listed", label: "在售", filter: (p) => p.status === "listed" },
  {
    value: "pending_review",
    label: "审核中",
    filter: (p) => p.status === "pending_review",
  },
  { value: "draft", label: "草稿", filter: (p) => p.status === "draft" },
  { value: "delisted", label: "下架", filter: (p) => p.status === "delisted" },
  { value: "hidden", label: "不展示", filter: (p) => !!p.is_hidden },
]

/**
 * 商品列表：每个商品一行卡片，按列表自身宽度（容器查询，不看视口，侧栏展开也算）自适应——
 * 窄时价格/库存折到商品名下、操作收进「⋯」，宽时价格/库存单独成列；规格与增项是可换行的小标签，
 * 任何宽度下都不需要横向滚动。
 */
export default function MallProductsPage() {
  const [page, setPage] = React.useState(1)
  const [query, setQuery] = React.useState("")
  const [debouncedQuery, setDebouncedQuery] = React.useState("")
  const [tab, setTab] = React.useState("all")
  const { open, close } = useRightPanel()
  const [submitFor, setSubmitFor] = React.useState<Product | null>(null)
  const qc = useQueryClient()
  const ask = useConfirm()
  const { currentMerchantId } = useShop()

  React.useEffect(() => {
    const id = window.setTimeout(() => setDebouncedQuery(query.trim()), 300)
    return () => window.clearTimeout(id)
  }, [query])

  const catQuery = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
  })
  const categoryNameById = React.useMemo(() => {
    const m = new Map<number, string>()
    catQuery.data?.forEach((c) => m.set(c.id, c.name))
    return m
  }, [catQuery.data])

  // 后台 SKU 价目只带 currency_id，币种符号从启用币种列表里查
  const currencyQuery = useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
    staleTime: 5 * 60_000,
  })
  const currencies = React.useMemo(
    () => buildCurrencyLookup(currencyQuery.data),
    [currencyQuery.data]
  )

  const listQuery = useQuery({
    queryKey: queryKeys.products.adminList({
      page,
      size: PAGE_SIZE,
      q: debouncedQuery,
      merchant_id: currentMerchantId,
    }),
    queryFn: () =>
      productApi.adminList({
        page,
        size: PAGE_SIZE,
        q: debouncedQuery || undefined,
        merchant_id: currentMerchantId ?? undefined,
      }),
    enabled: !!currentMerchantId,
    placeholderData: (prev) => prev,
  })

  const hiddenMutation = useMutation({
    mutationFn: ({ id, hidden }: { id: number; hidden: boolean }) =>
      productApi.adminSetHidden(id, hidden),
    onSuccess: (_d, v) => {
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      toast.success(v.hidden ? "已设为不展示" : "已恢复展示")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => productApi.adminDelete(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      toast.success("商品已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const total = listQuery.data?.total ?? 0
  const items = listQuery.data?.items
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  const tabCounts = React.useMemo(() => {
    const m = new Map<string, number>()
    for (const t of STATUS_TABS) {
      m.set(
        t.value,
        t.filter ? (items ?? []).filter(t.filter).length : (items ?? []).length
      )
    }
    return m
  }, [items])
  const visibleItems = React.useMemo(() => {
    const f = STATUS_TABS.find((t) => t.value === tab)?.filter
    return f ? (items ?? []).filter(f) : (items ?? [])
  }, [items, tab])

  // 并行拉取每个商品的 SKU 与增项（含选项）数据
  const skuQueries = useQueries({
    queries: (items ?? []).map((p) => ({
      queryKey: queryKeys.skus.list(p.id),
      queryFn: () => skuApi.list(p.id),
      staleTime: 30_000,
    })),
  })
  const addonsQueries = useQueries({
    queries: (items ?? []).map((p) => ({
      queryKey: queryKeys.addons.publicList(p.code),
      queryFn: () => addonApi.publicListByCode(p.code),
      staleTime: 30_000,
    })),
  })
  // 未加载完时为 undefined（行内显示占位），加载失败按空处理
  const skusByProductId = React.useMemo(() => {
    const m = new Map<number, SkuView[] | undefined>()
    ;(items ?? []).forEach((p, i) => {
      const q = skuQueries[i]
      m.set(p.id, q?.isPending ? undefined : (q?.data ?? []))
    })
    return m
  }, [items, skuQueries])
  const addonsByProductId = React.useMemo(() => {
    const m = new Map<number, AddonGroupView[]>()
    ;(items ?? []).forEach((p, i) => m.set(p.id, addonsQueries[i]?.data ?? []))
    return m
  }, [items, addonsQueries])

  // 新建商品走整页向导：基本信息 → 规格与价格 → 交付 → 检查并上架。
  const navigate = useNavigate()
  const handleCreate = () => navigate("/owner/mall/products/new")

  // 从B站工坊/小店商品直接建草稿：价格、规格、库存、图片、简介一并同步。
  const handleImportWorkshop = () => {
    if (!currentMerchantId) {
      toast.error("请先选择店铺")
      return
    }
    open({
      title: "从B站工坊 / 小店导入商品",
      content: (
        <WorkshopImportForm merchantID={currentMerchantId} onDone={close} />
      ),
    })
  }

  const handlePreview = (p: Product) =>
    open({
      title: p.name,
      content: <ProductQuickView product={p} onClose={close} />,
    })

  const handleDelete = async (p: Product) => {
    const ok = await ask({
      title: `删除商品 "${p.name}"？`,
      description: `code: ${p.code}；商品所有 SKU/规格/增项一并删除。`,
      tone: "destructive",
    })
    if (ok) deleteMutation.mutate(p.id)
  }

  const loading = listQuery.isPending
  const errorText = listQuery.isError
    ? listQuery.error instanceof ApiError
      ? listQuery.error.message
      : "加载失败"
    : null

  return (
    <div className="@container/page flex flex-col gap-4 p-4 sm:gap-5 sm:p-6">
      <header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            商品
          </h1>
          <p className="text-sm text-pretty text-muted-foreground tabular-nums">
            管理商品 SPU、规格树与 SKU。
            {loading ? " 加载中..." : ` 共 ${total} 个`}
          </p>
        </div>
        <div className="grid w-full grid-cols-2 gap-2 @lg/page:flex @lg/page:w-auto">
          <Button variant="outline" onClick={handleImportWorkshop}>
            <DownloadIcon data-icon="inline-start" />
            从B站导入
          </Button>
          <Button onClick={handleCreate}>
            <PlusIcon data-icon="inline-start" />
            新建商品
          </Button>
        </div>
      </header>

      <div className="flex flex-col gap-3 @3xl/page:flex-row @3xl/page:items-center @3xl/page:justify-between">
        {/* 窄屏时状态页签横向滑动，贴边显示，不撑宽页面 */}
        <div className="-mx-4 min-w-0 overflow-x-auto px-4 [scrollbar-width:none] sm:mx-0 sm:px-0 [&::-webkit-scrollbar]:hidden">
          <Tabs value={tab} onValueChange={setTab}>
            <TabsList>
              {STATUS_TABS.map((t) => (
                <TabsTrigger key={t.value} value={t.value}>
                  {t.label}
                  <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[10px] font-medium text-muted-foreground tabular-nums">
                    {tabCounts.get(t.value) ?? 0}
                  </span>
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        </div>
        <div className="relative shrink-0 @3xl/page:w-72">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            type="search"
            placeholder="搜索商品名 / 编码"
            aria-label="搜索商品"
            value={query}
            onChange={(e) => {
              setPage(1)
              setQuery(e.target.value)
            }}
            className="pl-9"
          />
        </div>
      </div>

      {errorText ? (
        <div
          role="alert"
          className="rounded-xl border border-destructive/30 bg-destructive/5 px-4 py-2 text-sm text-destructive"
        >
          {errorText}
        </div>
      ) : null}

      <Card className="@container/list gap-0 rounded-2xl border border-border py-0">
        {loading ? (
          <ProductListSkeleton />
        ) : visibleItems.length === 0 ? (
          <div className="flex flex-col items-center gap-3 px-4 py-14 text-center text-sm text-muted-foreground">
            {total === 0 && !debouncedQuery ? (
              <>
                <span>还没有商品。新建一个，或从B站工坊 / 小店导入。</span>
                <Button size="sm" onClick={handleCreate}>
                  <PlusIcon data-icon="inline-start" />
                  新建商品
                </Button>
              </>
            ) : debouncedQuery && (items ?? []).length === 0 ? (
              <span>没有找到与「{debouncedQuery}」相关的商品。</span>
            ) : (
              <span>本页没有该状态的商品。</span>
            )}
          </div>
        ) : (
          <ul role="list" className="divide-y divide-border">
            {visibleItems.map((p) => (
              <ProductRow
                key={p.id}
                product={p}
                categoryName={
                  p.category_id != null
                    ? categoryNameById.get(p.category_id)
                    : undefined
                }
                skus={skusByProductId.get(p.id)}
                addons={addonsByProductId.get(p.id) ?? []}
                currencies={currencies}
                onPreview={() => handlePreview(p)}
                onToggleHidden={() =>
                  hiddenMutation.mutate({ id: p.id, hidden: !p.is_hidden })
                }
                onDelete={() => void handleDelete(p)}
                onAskSubmit={() => setSubmitFor(p)}
              />
            ))}
          </ul>
        )}
      </Card>

      {totalPages > 1 ? (
        <nav
          aria-label="分页"
          className="flex items-center justify-between gap-3 text-sm"
        >
          <span className="text-muted-foreground tabular-nums">
            第 {page} / {totalPages} 页
          </span>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={page <= 1}
              onClick={() => setPage((p) => p - 1)}
            >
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
      <ListingSubmitDialog
        product={submitFor}
        open={!!submitFor}
        onOpenChange={(o) => !o && setSubmitFor(null)}
      />
    </div>
  )
}

// ============== 列表行 ==============

/**
 * 一个商品一行。网格随列表宽度切换：
 * - 窄（< 56rem）：[封面 | 名称/状态 | ⋯]，价格/库存折到名称下面，规格/增项占满整行；
 * - 宽（≥ 56rem）：[封面 | 名称/状态 | 价格·库存 | 编辑 ⋯]，规格/增项对齐到名称下方。
 */
function ProductRow({
  product: p,
  categoryName,
  skus,
  addons,
  currencies,
  onPreview,
  onToggleHidden,
  onDelete,
  onAskSubmit,
}: {
  product: Product
  categoryName?: string
  skus: SkuView[] | undefined
  addons: AddonGroupView[]
  currencies: CurrencyLookup
  onPreview: () => void
  onToggleHidden: () => void
  onDelete: () => void
  onAskSubmit: () => void
}) {
  const editTo = `/owner/mall/products/${p.id}`
  // 还没满足上架条件的草稿 / 下架商品：「继续设置」回到新建向导，按步骤补全。
  const needsSetup =
    (p.status === "draft" || p.status === "delisted") && (p.readiness?.blockers ?? 0) > 0
  const setupTo = `/owner/mall/products/${p.id}/setup`
  const rejected = rejectionNote(p)
  return (
    <li className="grid grid-cols-[auto_minmax(0,1fr)_auto] gap-x-3 gap-y-3 p-3 @2xl/list:gap-x-4 @2xl/list:p-4 @4xl/list:grid-cols-[auto_minmax(0,1fr)_minmax(11rem,15rem)_auto]">
      <ProductThumb
        product={p}
        onClick={onPreview}
        className="col-start-1 row-span-2 row-start-1 @4xl/list:row-span-1"
      />

      <div className="col-start-2 row-start-1 flex min-w-0 flex-col gap-1.5">
        <button
          type="button"
          onClick={onPreview}
          className="line-clamp-2 text-left leading-snug font-medium text-pretty underline-offset-2 hover:underline"
          title={p.name}
        >
          {p.name}
        </button>
        <span className="inline-flex min-w-0 items-center gap-1 text-xs text-muted-foreground tabular-nums">
          <span className="truncate">{p.code}</span>
          <CopyButton value={p.code} successMessage="已复制商品 code" />
        </span>
        <div className="flex flex-wrap items-center gap-1">
          <ProductStatusBadges product={p} />
          <ReadinessChip product={p} />
          {p.is_hidden ? (
            <Badge
              variant="outline"
              title="不出现在列表/搜索/分类，但链接可访问"
            >
              <EyeOffIcon />
              不展示
            </Badge>
          ) : null}
          <ProductTypeBadge type={p.product_type} />
          {categoryName ? (
            <Badge variant="secondary">{categoryName}</Badge>
          ) : null}
        </div>
        {rejected ? (
          <p className="text-xs text-pretty text-destructive">
            驳回原因：{rejected}
          </p>
        ) : null}
      </div>

      <SkuStats
        skus={skus}
        currencies={currencies}
        className="col-span-2 col-start-2 row-start-2 @4xl/list:col-span-1 @4xl/list:col-start-3 @4xl/list:row-start-1"
      />

      <div className="col-start-3 row-start-1 flex items-start justify-end gap-1 @4xl/list:col-start-4">
        {needsSetup ? (
          <Button size="sm" asChild className="hidden @2xl/list:inline-flex">
            <Link to={setupTo}>
              <ListChecksIcon data-icon="inline-start" />
              继续设置
            </Link>
          </Button>
        ) : null}
        <Button
          variant="outline"
          size="sm"
          asChild
          className="hidden @2xl/list:inline-flex"
        >
          <Link to={editTo}>
            <PencilIcon data-icon="inline-start" />
            编辑
          </Link>
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon-sm" aria-label="更多操作">
              <MoreHorizontalIcon />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuGroup>
              {needsSetup ? (
                <DropdownMenuItem asChild>
                  <Link to={setupTo}>
                    <ListChecksIcon /> 继续设置（还差 {p.readiness?.blockers} 项）
                  </Link>
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem asChild>
                <Link to={editTo}>
                  <PencilIcon /> 编辑
                </Link>
              </DropdownMenuItem>
              <DropdownMenuItem asChild>
                <Link to={`/p/${p.code}`} target="_blank">
                  <ExternalLinkIcon /> 查看前台
                </Link>
              </DropdownMenuItem>
              <ListingMenuItem product={p} onAskSubmit={onAskSubmit} />
              <DropdownMenuItem onClick={onToggleHidden}>
                {p.is_hidden ? (
                  <>
                    <EyeIcon /> 恢复展示
                  </>
                ) : (
                  <>
                    <EyeOffIcon /> 设为不展示
                  </>
                )}
              </DropdownMenuItem>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={onDelete}>
              <Trash2Icon /> 删除
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      <div className="col-span-full row-start-3 flex min-w-0 flex-col gap-2 @4xl/list:col-span-3 @4xl/list:col-start-2 @4xl/list:row-start-2">
        <VariantLine label="规格">
          {skus === undefined ? (
            <Skeleton className="h-7 w-48 rounded-md" />
          ) : skus.length === 0 ? (
            <span className="inline-flex h-7 items-center gap-2 text-xs text-muted-foreground">
              还没有 SKU，买家无法下单
              <Link
                to={`${setupTo}?step=2`}
                className="text-foreground underline underline-offset-2"
              >
                设置价格
              </Link>
            </span>
          ) : (
            <SkuChips skus={skus} currencies={currencies} />
          )}
        </VariantLine>
        {addons.some((g) => g.Options.length > 0) ? (
          <VariantLine label="增项">
            <AddonChips groups={addons} currencies={currencies} />
          </VariantLine>
        ) : null}
      </div>
    </li>
  )
}

function ProductListSkeleton() {
  return (
    <ul role="list" aria-busy className="divide-y divide-border">
      {Array.from({ length: 4 }).map((_, i) => (
        <li key={i} className="flex gap-3 p-3 @2xl/list:gap-4 @2xl/list:p-4">
          <Skeleton className="size-16 shrink-0 rounded-lg @2xl/list:size-20" />
          <div className="flex min-w-0 flex-1 flex-col gap-2 pt-1">
            <Skeleton className="h-4 w-2/3 max-w-80" />
            <Skeleton className="h-3 w-24" />
            <Skeleton className="h-5 w-40" />
            <Skeleton className="h-7 w-full max-w-md" />
          </div>
        </li>
      ))}
    </ul>
  )
}

function ProductTypeBadge({ type }: { type?: Product["product_type"] }) {
  return type === "virtual" ? (
    <Badge
      variant="outline"
      className="border-emerald-500/30 bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300"
    >
      虚拟
    </Badge>
  ) : (
    <Badge
      variant="outline"
      className="border-sky-500/30 bg-sky-50 text-sky-700 dark:bg-sky-500/10 dark:text-sky-300"
    >
      实体
    </Badge>
  )
}

function ProductThumb({
  product,
  onClick,
  className,
}: {
  product: Product
  onClick: () => void
  className?: string
}) {
  const src = resolveFileUrl(product.cover_url)
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "group relative size-16 shrink-0 overflow-hidden rounded-lg bg-muted ring-1 ring-foreground/5 transition-[transform,box-shadow] hover:-translate-y-px hover:shadow-[0_2px_6px_-3px_rgba(0,0,0,0.15)] active:scale-[0.97] @2xl/list:size-20",
        className
      )}
      aria-label={`查看 ${product.name}`}
    >
      {src ? (
        <AuthImage
          src={src}
          alt=""
          className="size-full object-cover outline outline-[1px] -outline-offset-1 outline-black/5"
          wrapperClassName="size-full"
        />
      ) : (
        <span className="flex size-full items-center justify-center text-[10px] text-muted-foreground/60">
          无封面
        </span>
      )}
    </button>
  )
}

// ============== 价格 / 库存摘要 ==============

function SkuStats({
  skus,
  currencies,
  className,
}: {
  skus: SkuView[] | undefined
  currencies: CurrencyLookup
  className?: string
}) {
  if (skus === undefined) {
    return (
      <div className={cn("flex flex-col gap-1.5", className)}>
        <Skeleton className="h-4 w-36" />
      </div>
    )
  }
  // 没有 SKU 时下面的「规格」行已经写了「还没有 SKU」，这里不再放一排「—」
  if (skus.length === 0) return null
  const s = summarizeSkus(skus, currencies)
  return (
    <dl
      className={cn(
        "flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs @4xl/list:grid @4xl/list:grid-cols-[auto_minmax(0,1fr)] @4xl/list:content-start @4xl/list:gap-x-3 @4xl/list:gap-y-1.5",
        className
      )}
    >
      <Stat label="价格">
        {s.prices.length > 0 ? (
          // 每个币种一段：窄时同一行用「/」隔开，宽时各占一行
          <span className="inline-flex flex-wrap gap-x-1.5 @4xl/list:flex-col">
            {s.prices.map((text, i) => (
              <span key={i} className="whitespace-nowrap">
                {i > 0 ? (
                  <span className="mr-1.5 text-muted-foreground @4xl/list:hidden">
                    /
                  </span>
                ) : null}
                {text}
              </span>
            ))}
          </span>
        ) : (
          <span className="text-amber-600 dark:text-amber-400">未配价</span>
        )}
      </Stat>
      <Stat label="库存">
        <span
          className={
            s.stock === 0 ? "text-amber-600 dark:text-amber-400" : undefined
          }
        >
          {s.stock.toLocaleString()}
        </span>
      </Stat>
      <Stat label="在售规格">{`${s.active} / ${s.count}`}</Stat>
    </dl>
  )
}

/** 窄时「标签 值」排成一行；宽时 display: contents，标签与值落进外层两列网格。 */
function Stat({
  label,
  children,
}: {
  label: string
  children: React.ReactNode
}) {
  return (
    <div className="flex min-w-0 items-baseline gap-1.5 @4xl/list:contents">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 font-medium text-foreground tabular-nums @4xl/list:text-sm">
        {children}
      </dd>
    </div>
  )
}

/** 价格区间按币种分别统计（不跨币种比较）；隐藏的 SKU 不计入价格与库存，全隐藏时退回全部。 */
function summarizeSkus(skus: SkuView[], currencies: CurrencyLookup) {
  const shown = skus.filter((s) => s.status !== "hidden")
  const pool = shown.length > 0 ? shown : skus
  const ranges = new Map<
    number,
    { min: number; max: number; minText: string; maxText: string; n: number }
  >()
  for (const s of pool) {
    for (const pr of s.prices ?? []) {
      if (!pr.is_enabled) continue
      const n = Number(pr.price)
      if (!Number.isFinite(n)) continue
      const r = ranges.get(pr.currency_id)
      if (!r) {
        ranges.set(pr.currency_id, {
          min: n,
          max: n,
          minText: pr.price,
          maxText: pr.price,
          n: 1,
        })
        continue
      }
      r.n++
      if (n < r.min) {
        r.min = n
        r.minText = pr.price
      }
      if (n > r.max) {
        r.max = n
        r.maxText = pr.price
      }
    }
  }
  const prices = [...ranges.entries()]
    .sort((a, b) => b[1].n - a[1].n)
    .map(([cid, r]) =>
      r.min === r.max
        ? formatMoney(r.minText, currencies.byId.get(cid))
        : `${formatMoney(r.minText, currencies.byId.get(cid))} – ${formatMoney(r.maxText, currencies.byId.get(cid))}`
    )
  return {
    prices,
    stock: pool.reduce(
      (sum, s) => sum + Math.max(0, s.stock_total - s.stock_reserved),
      0
    ),
    active: skus.filter((s) => s.status === "active").length,
    count: skus.length,
  }
}

// ============== 规格 / 增项：可换行的小标签 ==============

const CHIP_LIMIT = 6

function VariantLine({
  label,
  children,
}: {
  label: string
  children: React.ReactNode
}) {
  return (
    <div className="flex min-w-0 items-start gap-2">
      <span className="flex h-7 w-8 shrink-0 items-center text-xs text-muted-foreground">
        {label}
      </span>
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  )
}

/** 超过 CHIP_LIMIT 个时先收起，末尾给一个「+N」展开。 */
function useChipLimit(count: number) {
  const [expanded, setExpanded] = React.useState(false)
  const limit = expanded || count <= CHIP_LIMIT + 1 ? count : CHIP_LIMIT
  const toggle =
    count > CHIP_LIMIT + 1 ? (
      <li>
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="inline-flex h-7 items-center rounded-md px-2 text-xs text-muted-foreground tabular-nums hover:bg-muted hover:text-foreground"
        >
          {expanded ? "收起" : `+${count - CHIP_LIMIT} 个`}
        </button>
      </li>
    ) : null
  return { limit, toggle }
}

const chipClass =
  "inline-flex h-7 max-w-full min-w-0 items-center gap-1.5 rounded-md border border-border bg-background px-2 text-xs"

function SkuChips({
  skus,
  currencies,
}: {
  skus: SkuView[]
  currencies: CurrencyLookup
}) {
  const { limit, toggle } = useChipLimit(skus.length)
  return (
    <ul role="list" className="flex flex-wrap gap-1.5">
      {skus.slice(0, limit).map((s) => {
        const cover = resolveFileUrl(
          s.cover_url || s.media_urls?.[0] || undefined
        )
        const price = formatSkuPrice(s, currencies)
        // 没有规格的商品只有一个默认 SKU：显示「默认规格」，编码放在悬停提示里
        const label = s.spec_label || (skus.length === 1 ? "默认规格" : s.code)
        return (
          <li
            key={s.id}
            className={cn(chipClass, s.status === "hidden" && "opacity-60")}
            title={s.spec_label ? `${s.spec_label}（${s.code}）` : s.code}
          >
            {cover ? (
              <AuthImage
                src={cover}
                alt=""
                className="size-4 rounded-sm object-cover"
                wrapperClassName="size-4 shrink-0 rounded-sm"
              />
            ) : null}
            {/* 显示用户设置的规格名；没有规格（单规格商品）时回退到编码 */}
            <span className="min-w-0 truncate font-medium">{label}</span>
            <span
              className={cn(
                "shrink-0 tabular-nums",
                !price && "text-amber-600 dark:text-amber-400"
              )}
            >
              {price || "未配价"}
            </span>
            <span className="shrink-0 text-muted-foreground tabular-nums">
              {s.stock_total - s.stock_reserved}/{s.stock_total}
            </span>
            {s.status !== "active" ? (
              <span
                className={cn(
                  "inline-flex h-4 shrink-0 items-center rounded-sm px-1 text-[10px] font-medium",
                  s.status === "sold_out"
                    ? "bg-amber-500/15 text-amber-700 dark:text-amber-300"
                    : "bg-zinc-500/15 text-zinc-600 dark:text-zinc-300"
                )}
              >
                {s.status === "sold_out" ? "售罄" : "隐藏"}
              </span>
            ) : null}
          </li>
        )
      })}
      {toggle}
    </ul>
  )
}

function AddonChips({
  groups,
  currencies,
}: {
  groups: AddonGroupView[]
  currencies: CurrencyLookup
}) {
  const options = React.useMemo(
    () =>
      groups.flatMap((g) =>
        g.Options.map((o, i) => ({ ...o, groupName: g.Name, first: i === 0 }))
      ),
    [groups]
  )
  const { limit, toggle } = useChipLimit(options.length)
  const multiGroup = groups.filter((g) => g.Options.length > 0).length > 1
  return (
    <ul role="list" className="flex flex-wrap gap-1.5">
      {options.slice(0, limit).map((o) => {
        const cover = resolveFileUrl(o.cover_url || o.media_urls?.[0])
        const price =
          o.price_delta_mode === "fixed"
            ? formatAddonFixed(o.price_delta_amount, currencies)
            : formatAddonRate(o.price_delta_rate)
        return (
          <React.Fragment key={o.id}>
            {/* 多个增项组时，在每组第一个选项前标出组名 */}
            {multiGroup && o.first ? (
              <li className="inline-flex h-7 items-center pl-1 text-xs text-muted-foreground">
                {o.groupName}：
              </li>
            ) : null}
            <li className={chipClass} title={`${o.groupName} · ${o.label}`}>
              {cover ? (
                <AuthImage
                  src={cover}
                  alt=""
                  className="size-4 rounded-sm object-cover"
                  wrapperClassName="size-4 shrink-0 rounded-sm"
                />
              ) : o.color_hex ? (
                <span
                  className="size-3 shrink-0 rounded-full ring-1 ring-foreground/10"
                  style={{ background: o.color_hex }}
                  aria-hidden
                />
              ) : null}
              <span className="min-w-0 truncate font-medium">{o.label}</span>
              <span className="shrink-0 tabular-nums">{price || "—"}</span>
              <span className="shrink-0 text-muted-foreground tabular-nums">
                {typeof o.stock === "number" ? `库存 ${o.stock}` : "不限量"}
              </span>
            </li>
          </React.Fragment>
        )
      })}
      {toggle}
    </ul>
  )
}

// ============== 金额格式化 ==============

type CurrencyLookup = {
  byId: Map<number, Currency>
  byCode: Map<string, Currency>
}

function buildCurrencyLookup(list?: Currency[]): CurrencyLookup {
  const byId = new Map<number, Currency>()
  const byCode = new Map<string, Currency>()
  for (const c of list ?? []) {
    byId.set(c.id, c)
    byCode.set(c.code.toUpperCase(), c)
  }
  return { byId, byCode }
}

/** 有符号用符号前缀（¥25.00），否则后缀币种代码（2500 PT）；币种未知时只显示数字。 */
function formatMoney(amount: string, c?: Currency, fallbackCode?: string) {
  if (c?.symbol) return `${c.symbol}${amount}`
  const code = c?.code ?? fallbackCode
  return code ? `${amount} ${code}` : amount
}

/** SKU 的启用价目：多币种时按币种排序取前两个。 */
function formatSkuPrice(sku: SkuView, currencies: CurrencyLookup): string {
  const enabled = (sku.prices ?? []).filter((p) => p.is_enabled)
  if (enabled.length === 0) return ""
  const order = (cid: number) => currencies.byId.get(cid)?.sort_order ?? 0
  return [...enabled]
    .sort((a, b) => order(a.currency_id) - order(b.currency_id))
    .slice(0, 2)
    .map((p) =>
      formatMoney(p.price, currencies.byId.get(p.currency_id), p.currency_code)
    )
    .join(" / ")
}

function formatAddonFixed(
  jsonStr: string | undefined,
  currencies: CurrencyLookup
): string {
  if (!jsonStr) return ""
  try {
    const obj = JSON.parse(jsonStr) as Record<string, number>
    const entries = Object.entries(obj)
    if (entries.length === 0) return ""
    return entries
      .map(
        ([code, n]) =>
          `${n >= 0 ? "+" : "-"}${formatMoney(String(Math.abs(n)), currencies.byCode.get(code.toUpperCase()), code)}`
      )
      .join(" / ")
  } catch {
    return jsonStr
  }
}

function formatAddonRate(rateStr?: string): string {
  const r = Number(rateStr ?? 0)
  if (!Number.isFinite(r) || r === 0) return "无加价"
  const pct = r * 100
  const rounded = Math.abs(pct % 1) < 1e-9 ? pct.toFixed(0) : pct.toFixed(1)
  return r > 0 ? `+${rounded}%` : `${rounded}%`
}

/** 上架 / 下架 / 提交上架审核 / 撤回申请（商家上架要经平台审核，见 listing-review.tsx）。 */
function ListingMenuItem({
  product,
  onAskSubmit,
}: {
  product: Product
  onAskSubmit: () => void
}) {
  const { primary, busy, listed } = useListingActions(product, { onAskSubmit })
  return (
    <DropdownMenuItem disabled={busy} onClick={() => void primary.run()}>
      {listed ? <EyeOffIcon /> : <EyeIcon />} {primary.label}
    </DropdownMenuItem>
  )
}
