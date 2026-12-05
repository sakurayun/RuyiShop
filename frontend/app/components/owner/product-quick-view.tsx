import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronDownIcon,
  ExternalLinkIcon,
  EyeOffIcon,
  PencilIcon,
} from "lucide-react"
import { toast } from "sonner"

import { AuthImage } from "~/components/auth-image"
import { CopyButton } from "~/components/copy-button"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { RichTextView } from "~/components/rich-text-editor"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Skeleton } from "~/components/ui/skeleton"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import {
  addonApi,
  categoryApi,
  productApi,
  skuApi,
  type Product,
  type SkuView,
} from "~/lib/api/mall"
import { useListingActions } from "~/components/owner/listing-review"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

const STATUS: Record<
  Product["status"],
  { label: string; dot: string; pill: string }
> = {
  listed: {
    label: "在售",
    dot: "bg-emerald-500",
    pill: "bg-emerald-500/90 text-white",
  },
  delisted: {
    label: "已下架",
    dot: "bg-zinc-400",
    pill: "bg-zinc-800/80 text-white",
  },
  draft: {
    label: "草稿",
    dot: "bg-amber-500",
    pill: "bg-amber-500/90 text-white",
  },
  pending_review: {
    label: "审核中",
    dot: "bg-sky-500",
    pill: "bg-sky-500/90 text-white",
  },
}

const SKU_STATUS: Record<SkuView["status"], { label: string; dot: string }> = {
  active: { label: "在售", dot: "bg-emerald-500" },
  sold_out: { label: "售罄", dot: "bg-amber-500" },
  hidden: { label: "隐藏", dot: "bg-zinc-400" },
}

/** 列表里最多直接列出的规格数，其余进编辑页看。 */
const SKU_PREVIEW = 8

/** SKU 的展示价：取最便宜的启用价目。 */
function skuPrice(
  sku: SkuView
): { price: number; text: string; currency: string } | null {
  const enabled = (sku.prices ?? []).filter((p) => p.is_enabled)
  let best: (typeof enabled)[number] | null = null
  for (const p of enabled) {
    if (!best || Number(p.price) < Number(best.price)) best = p
  }
  if (!best) return null
  return {
    price: Number(best.price),
    text: best.price,
    currency: best.currency_code ?? "",
  }
}

/** 全部 SKU 的价格区间（按出现最多的币种算，混币种时只标注该币种）。 */
function priceRange(skus: SkuView[]): string {
  const byCurrency = new Map<
    string,
    { min: number; max: number; minT: string; maxT: string; n: number }
  >()
  for (const s of skus) {
    const p = skuPrice(s)
    if (!p || !Number.isFinite(p.price)) continue
    const cur = byCurrency.get(p.currency)
    if (!cur) {
      byCurrency.set(p.currency, {
        min: p.price,
        max: p.price,
        minT: p.text,
        maxT: p.text,
        n: 1,
      })
      continue
    }
    cur.n++
    if (p.price < cur.min) Object.assign(cur, { min: p.price, minT: p.text })
    if (p.price > cur.max) Object.assign(cur, { max: p.price, maxT: p.text })
  }
  let pick:
    | [
        string,
        { minT: string; maxT: string; min: number; max: number; n: number },
      ]
    | null = null
  for (const e of byCurrency) if (!pick || e[1].n > pick[1].n) pick = e
  if (!pick) return "未配价"
  const [currency, r] = pick
  const body = r.min === r.max ? r.minT : `${r.minT} – ${r.maxT}`
  return currency ? `${body} ${currency}` : body
}

/**
 * 商品速览（商品列表点名称 / 封面时右侧弹出）。
 *
 * 目标是「不进编辑页就能回答运营最常问的问题」：卖多少钱、还剩多少、有哪些规格、
 * 现在是什么状态；常用操作（上下架、看前台、去编辑）放在底部。
 * 商品本身用 adminGet 订阅，上下架后这里跟着刷新；SKU / 增项复用列表页已拉好的缓存。
 */
export function ProductQuickView({
  product: initial,
  onClose,
}: {
  product: Product
  onClose: () => void
}) {
  const qc = useQueryClient()
  const productQ = useQuery({
    queryKey: queryKeys.products.detail(initial.id),
    queryFn: () => productApi.adminGet(initial.id),
    initialData: initial,
    staleTime: 30_000,
  })
  const product = productQ.data ?? initial
  const skusQ = useQuery({
    queryKey: queryKeys.skus.list(product.id),
    queryFn: () => skuApi.list(product.id),
    staleTime: 30_000,
  })
  const addonsQ = useQuery({
    queryKey: queryKeys.addons.publicList(product.code),
    queryFn: () => addonApi.publicListByCode(product.code),
    staleTime: 30_000,
  })
  const catQ = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
    enabled: product.category_id != null,
    staleTime: 60_000,
  })
  const category =
    product.category_id != null
      ? catQ.data?.find((c) => c.id === product.category_id)?.name
      : undefined

  // 商家「上架」= 提交上架审核；审核中可以撤回；超管直接上架（listing-review.tsx）。
  const listing = useListingActions(product)

  const skus = skusQ.data ?? []
  const activeSkus = skus.filter((s) => s.status === "active").length
  const remaining = skus.reduce(
    (n, s) => n + Math.max(0, s.stock_total - s.stock_reserved),
    0
  )
  const reserved = skus.reduce((n, s) => n + s.stock_reserved, 0)
  const addons = addonsQ.data ?? []
  const cover = resolveFileUrl(product.cover_url)
  const st = STATUS[product.status]

  return (
    <div className="flex flex-col gap-5">
      {/* 封面 + 状态角标 */}
      <div className="relative aspect-[4/3] w-full overflow-hidden rounded-xl bg-muted ring-1 ring-foreground/5">
        {cover ? (
          <AuthImage
            src={cover}
            alt=""
            className="size-full object-cover"
            wrapperClassName="size-full"
          />
        ) : (
          <div className="flex size-full items-center justify-center text-sm text-muted-foreground/60">
            未设置封面
          </div>
        )}
        <div className="absolute top-3 left-3 flex gap-1.5">
          <span
            className={cn(
              "inline-flex h-6 items-center rounded-full px-2.5 text-xs font-medium shadow-sm backdrop-blur",
              st.pill
            )}
          >
            {st.label}
          </span>
          {product.is_hidden && (
            <span className="inline-flex h-6 items-center gap-1 rounded-full bg-zinc-800/80 px-2.5 text-xs font-medium text-white shadow-sm backdrop-blur">
              <EyeOffIcon className="size-3" />
              前台隐藏
            </span>
          )}
        </div>
      </div>

      {/* 标题区 */}
      <div className="flex flex-col gap-1.5">
        {product.subtitle && (
          <p className="text-sm text-pretty text-muted-foreground">
            {product.subtitle}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span className="inline-flex items-center gap-1 rounded-md bg-muted px-1.5 py-0.5 font-mono">
            {product.code}
            <CopyButton value={product.code} successMessage="已复制商品编码" />
          </span>
          <span className="tabular-nums">ID {product.id}</span>
          {category && <Badge variant="secondary">{category}</Badge>}
          <Badge variant="outline">
            {product.product_type === "physical" ? "实物" : "虚拟"}
          </Badge>
        </div>
      </div>

      {/* 关键数字 */}
      <dl className="grid grid-cols-3 gap-2">
        <Stat label="售价" loading={skusQ.isPending}>
          <span className="text-sm">{priceRange(skus)}</span>
        </Stat>
        <Stat label="可售库存" loading={skusQ.isPending}>
          {remaining}
          {reserved > 0 && (
            <span className="ml-1 text-xs font-normal text-muted-foreground">
              占用 {reserved}
            </span>
          )}
        </Stat>
        <Stat label="规格" loading={skusQ.isPending}>
          {activeSkus}
          <span className="text-xs font-normal text-muted-foreground">
            {" "}
            / {skus.length} 在售
          </span>
        </Stat>
      </dl>

      {/* 规格 */}
      <Section
        title="规格"
        extra={
          skus.length > SKU_PREVIEW ? (
            <Link
              to={`/owner/mall/products/${product.id}`}
              className="text-xs text-muted-foreground underline-offset-4 hover:underline"
            >
              查看全部 {skus.length} 个
            </Link>
          ) : null
        }
      >
        {skusQ.isPending ? (
          <Skeleton className="h-24 w-full rounded-lg" />
        ) : skus.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            还没有规格，进入编辑页生成。
          </p>
        ) : (
          <ul className="divide-y rounded-lg border">
            {skus.slice(0, SKU_PREVIEW).map((s) => {
              const p = skuPrice(s)
              const left = s.stock_total - s.stock_reserved
              const ss = SKU_STATUS[s.status]
              return (
                <li
                  key={s.id}
                  className="flex items-center gap-3 px-3 py-2 text-sm"
                >
                  <span
                    className={cn("size-1.5 shrink-0 rounded-full", ss.dot)}
                    title={ss.label}
                  />
                  <span className="min-w-0 flex-1 truncate" title={s.code}>
                    {s.spec_label || s.code}
                  </span>
                  <span className="shrink-0 tabular-nums">
                    {p ? (
                      `${p.text}${p.currency ? ` ${p.currency}` : ""}`
                    ) : (
                      <span className="text-muted-foreground">未配价</span>
                    )}
                  </span>
                  <span
                    className={cn(
                      "w-14 shrink-0 text-right text-xs tabular-nums",
                      left <= 0 ? "text-destructive" : "text-muted-foreground"
                    )}
                  >
                    余 {left}
                  </span>
                </li>
              )
            })}
          </ul>
        )}
      </Section>

      {/* 增项 */}
      {addons.length > 0 && (
        <Section title="加价选项">
          <div className="flex flex-wrap gap-1.5">
            {addons.map((g) => (
              <Badge key={g.ID} variant="secondary" className="font-normal">
                {g.Name}
                <span className="text-muted-foreground">
                  {" "}
                  · {g.Options.length} 项{g.is_required ? " · 必选" : ""}
                </span>
              </Badge>
            ))}
          </div>
        </Section>
      )}

      {/* 简介与详情 */}
      {(product.brief || product.detail_md) && (
        <Section title="介绍">
          {product.brief && (
            <p className="text-sm text-pretty text-muted-foreground">
              {product.brief}
            </p>
          )}
          {product.detail_md && <DetailPreview html={product.detail_md} />}
        </Section>
      )}

      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          disabled={listing.busy}
          onClick={() => void listing.primary.run()}
        >
          {listing.primary.label}
        </Button>
        {listing.dialog}
        <Button variant="outline" asChild>
          <Link to={`/p/${product.code}`} target="_blank">
            <ExternalLinkIcon /> 前台
          </Link>
        </Button>
        <Button asChild>
          <Link to={`/owner/mall/products/${product.id}`} onClick={onClose}>
            <PencilIcon /> 编辑
          </Link>
        </Button>
      </RightPanelFooter>
    </div>
  )
}

function Stat({
  label,
  loading,
  children,
}: {
  label: string
  loading?: boolean
  children: React.ReactNode
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-lg bg-muted/50 px-3 py-2.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="truncate text-base font-semibold tabular-nums">
        {loading ? <Skeleton className="h-5 w-12" /> : children}
      </dd>
    </div>
  )
}

function Section({
  title,
  extra,
  children,
}: {
  title: string
  extra?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-sm font-medium">{title}</h3>
        {extra}
      </div>
      {children}
    </section>
  )
}

/** 详情默认折叠成一小段，点开再看全文，避免长详情把面板撑得很长。 */
function DetailPreview({ html }: { html: string }) {
  const [open, setOpen] = React.useState(false)
  return (
    <div className="relative rounded-lg border">
      <div
        className={cn("overflow-hidden px-3 py-2 text-sm", !open && "max-h-40")}
      >
        <RichTextView html={html} />
      </div>
      {!open && (
        <div className="pointer-events-none absolute inset-x-0 bottom-9 h-10 bg-gradient-to-t from-background to-transparent" />
      )}
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center justify-center gap-1 border-t py-2 text-xs text-muted-foreground hover:text-foreground"
      >
        {open ? "收起详情" : "展开详情"}
        <ChevronDownIcon
          className={cn("size-3.5 transition-transform", open && "rotate-180")}
        />
      </button>
    </div>
  )
}
