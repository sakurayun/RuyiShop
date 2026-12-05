import type { ReactNode } from "react"
import * as React from "react"
import { Link, useParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { TagIcon, XIcon } from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Skeleton } from "~/components/ui/skeleton"
import FuzzyText from "~/components/animate-ui/text/fuzzy-text"
import { categoryApi, merchantApi, productApi, type Product } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { productPath } from "~/lib/shop-paths"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { ShopIdentity } from "~/components/mall/shop-identity"
import { StorefrontHero } from "~/components/mall/storefront-hero"
import ShutterText from "~/components/ui/shutter-text"
import { useMallSearch } from "./_layout"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { buildTree, findPath, flattenTree } from "~/lib/category-tree"
import { systemSettingApi } from "~/lib/api/system-setting"
import { cn } from "~/lib/utils"

export default function MallHallPage() {
  const { shopCode } = useParams()
  const { debouncedQuery, categoryId, setCategoryId } = useMallSearch()
  // 每次进入页面生成新排列，筛选、重渲染和请求重试沿用同一个种子。
  const [sortSeed] = React.useState(() => crypto.randomUUID())
  const appearanceQuery = useQuery({
    queryKey: ["public", "appearance"],
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 5 * 60_000,
  })
  const layout: "by-category" | "waterfall" =
    appearanceQuery.data?.mall?.layout === "waterfall" ? "waterfall" : "by-category"
  const productSortSeed = layout === "waterfall" ? sortSeed : undefined
  const shopQuery = useQuery({
    queryKey: queryKeys.merchants.publicDetail(shopCode ?? ""),
    queryFn: () => merchantApi.publicGet(shopCode!),
    enabled: !!shopCode,
  })
  const merchantsQuery = useQuery({
    queryKey: queryKeys.merchants.publicList({ sort_seed: sortSeed }),
    queryFn: () => merchantApi.publicList({ sort_seed: sortSeed }),
    enabled: !shopCode,
    staleTime: 60_000,
  })
  const productsQuery = useQuery({
    queryKey: queryKeys.products.publicList({
      sort_seed: productSortSeed,
      q: debouncedQuery,
      category_id: categoryId,
      merchant_code: shopCode,
    }),
    queryFn: () =>
      productApi.publicList({
        sort_seed: productSortSeed,
        q: debouncedQuery || undefined,
        category_id: categoryId ?? undefined,
        merchant_code: shopCode,
        page: 1,
        size: 60,
      }),
    enabled: !appearanceQuery.isPending,
    placeholderData: (prev) => prev,
  })
  const catQuery = useQuery({
    queryKey: queryKeys.categories.publicList({
      merchant_id: shopQuery.data?.id,
    }),
    queryFn: () =>
      categoryApi.publicList({
        merchant_id: shopCode ? shopQuery.data?.id : undefined,
      }),
    enabled: !shopCode || !!shopQuery.data?.id,
  })

  const tree = React.useMemo(
    () => (catQuery.data ? buildTree(catQuery.data) : []),
    [catQuery.data],
  )
  const categoryById = React.useMemo(() => {
    const m = new Map<number, string>()
    catQuery.data?.forEach((c) => m.set(c.id, c.name))
    return m
  }, [catQuery.data])
  const breadcrumb = React.useMemo(
    () => (categoryId == null ? [] : findPath(tree, categoryId)),
    [tree, categoryId],
  )

  const products = productsQuery.data?.items ?? []

  // 在"全部商品"模式（未选具体分类）下，按分类把商品分段；具体分类页保持平铺
  type Section = {
    id: number | "unassigned"
    name: string
    products: Product[]
  }
  const groupedSections = React.useMemo<Section[]>(() => {
    if (categoryId !== null || products.length === 0) return []
    const buckets = new Map<number | "unassigned", Product[]>()
    for (const p of products) {
      const key: number | "unassigned" = p.category_id ?? "unassigned"
      const arr = buckets.get(key)
      if (arr) arr.push(p)
      else buckets.set(key, [p])
    }
    const out: Section[] = []
    // 按分类在系统中的排序输出：与后台分类管理的树一致（先父后子，同级按 sort_order）。
    // 不能直接按扁平列表的 sort_order：不同父分类下的子分类会交错。
    for (const c of flattenTree(tree)) {
      const arr = buckets.get(c.id)
      if (arr && arr.length > 0) {
        out.push({ id: c.id, name: c.name, products: arr })
      }
    }
    const orphans = buckets.get("unassigned")
    if (orphans && orphans.length > 0) {
      out.push({ id: "unassigned", name: "未分类", products: orphans })
    }
    return out
  }, [categoryId, products, tree])

  return (
    <div className="flex w-full flex-col gap-8 p-4">
      {/* 卡片入场关键帧：放页面级，避免每个 ProductCard 都注入一份 <style> */}
      <style>{`
        @keyframes mall-card-in {
          from { opacity: 0; transform: translateY(6px); }
          to   { opacity: 1; transform: translateY(0); }
        }
        .mall-card-in { animation: mall-card-in 360ms cubic-bezier(0.2,0,0,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .mall-card-in { animation: none !important; }
        }
      `}</style>
      {shopCode && shopQuery.isError ? (
        <p className="text-sm text-muted-foreground">店铺不存在或已停用。</p>
      ) : null}
      {!shopCode && (merchantsQuery.data?.length ?? 0) > 1 ? (
        <div className="flex flex-wrap gap-2">
          {(merchantsQuery.data ?? []).map((m) => (
            <ShopIdentity
              key={m.id}
              surface="mall"
              code={m.code}
              name={m.name}
              logoUrl={m.logo_url}
              size="sm"
              className="bg-muted/70 ring-1 ring-foreground/5 hover:bg-muted"
            />
          ))}
        </div>
      ) : null}
      {shopCode && shopQuery.data ? (
        <StorefrontHero shop={shopQuery.data} surface="mall" />
      ) : null}
      {breadcrumb.length > 0 && (
        <div
          className="mall-breadcrumb-in flex flex-wrap items-center gap-2"
          aria-live="polite"
        >
          <div className="inline-flex h-9 items-center gap-1.5 rounded-full bg-muted/60 pl-3 pr-1 text-sm ring-1 ring-foreground/5">
            <TagIcon
              aria-hidden
              className="size-3.5 shrink-0 text-muted-foreground"
            />
            <span className="text-muted-foreground">分类</span>
            <span aria-hidden className="text-muted-foreground/50">·</span>
            <span className="flex items-center gap-1 truncate max-w-[40ch]">
              {breadcrumb.map((n, i) => (
                <React.Fragment key={n.id}>
                  {i > 0 && (
                    <span aria-hidden className="text-muted-foreground/50">
                      /
                    </span>
                  )}
                  <span className="truncate font-medium text-foreground">
                    {n.name}
                  </span>
                </React.Fragment>
              ))}
            </span>
            <button
              type="button"
              onClick={() => setCategoryId(null)}
              aria-label="清除分类筛选"
              className="ml-1 grid size-7 shrink-0 place-items-center rounded-full text-muted-foreground transition-colors hover:bg-foreground/5 hover:text-foreground active:scale-95 motion-reduce:transition-none"
            >
              <XIcon className="size-3.5" />
            </button>
          </div>
        </div>
      )}
      <style>{`
        @keyframes mall-breadcrumb-in {
          from { opacity: 0; transform: translateY(-4px); }
          to   { opacity: 1; transform: translateY(0); }
        }
        .mall-breadcrumb-in { animation: mall-breadcrumb-in 240ms cubic-bezier(0.22,1,0.36,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .mall-breadcrumb-in { animation: none !important; }
        }
      `}</style>
      <section>
        {productsQuery.isPending ? (
          <Grid>
            {Array.from({ length: 6 }).map((_, i) => (
              <Skeleton key={i} className="h-64 w-full rounded-2xl" />
            ))}
          </Grid>
        ) : products.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-5 rounded-3xl bg-muted/30 px-6 py-16 text-center">
            <FuzzyText
              fontSize="clamp(1.5rem, 4vw, 2.5rem)"
              fontWeight={800}
              color="currentColor"
              baseIntensity={0.18}
              hoverIntensity={0.45}
              enableHover
              className="text-foreground/85"
            >
              {debouncedQuery ? "Nothing Found" : "Coming Soon"}
            </FuzzyText>
            <div className="text-sm font-medium text-foreground/70">
              {debouncedQuery ? "没有找到相关商品" : "暂无商品上架"}
            </div>
            <div className="text-xs text-muted-foreground">
              {debouncedQuery ? (
                <>
                  换个关键词试试，或清空搜索查看全部
                  <span className="ml-2 rounded-full bg-background px-2 py-0.5 font-mono text-[11px] text-foreground/70">
                    {debouncedQuery}
                  </span>
                </>
              ) : (
                "新品正在路上，先去逛逛别的吧"
              )}
            </div>
          </div>
        ) : layout === "waterfall" ? (
          // 主题设置 = waterfall：所有商品打通成瀑布流（封面宽度固定、高度等比缩放）
          <Waterfall
            items={products}
            categoryById={categoryById}
          />
        ) : categoryId === null ? (
          // "全部商品" + by-category：按分类分段渲染
          <div className="flex flex-col gap-10">
            {groupedSections.map((sec, sIdx) => (
              <section
                key={sec.id}
                className="mall-section-in flex flex-col gap-4"
                style={{
                  animationDelay: `${Math.min(sIdx, 6) * 60}ms`,
                }}
                aria-labelledby={`mall-sec-${sec.id}`}
              >
                <header className="flex items-baseline justify-between gap-3 border-b border-foreground/10 pb-2">
                  <div className="flex items-baseline gap-2">
                    <h2
                      id={`mall-sec-${sec.id}`}
                      className="text-lg font-semibold tracking-tight"
                    >
                      {sec.name}
                    </h2>
                    <span className="text-xs text-muted-foreground tabular-nums">
                      {sec.products.length} 个商品
                    </span>
                  </div>
                  {typeof sec.id === "number" && (
                    <button
                      type="button"
                      onClick={() => setCategoryId(sec.id as number)}
                      className="text-xs text-muted-foreground transition-colors hover:text-foreground motion-reduce:transition-none"
                    >
                      只看本分类 →
                    </button>
                  )}
                </header>
                <Grid>
                  {sec.products.map((p, i) => (
                    <ProductCard
                      key={p.id}
                      product={p}
                      index={i}
                      categoryName={
                        p.category_id != null ? categoryById.get(p.category_id) : undefined
                      }
                    />
                  ))}
                </Grid>
              </section>
            ))}
            <style>{`
              @keyframes mall-section-in {
                from { opacity: 0; transform: translateY(6px); }
                to   { opacity: 1; transform: translateY(0); }
              }
              .mall-section-in { animation: mall-section-in 320ms cubic-bezier(0.22,1,0.36,1) both; }
              @media (prefers-reduced-motion: reduce) {
                .mall-section-in { animation: none !important; }
              }
            `}</style>
          </div>
        ) : (
          // 选中具体分类：平铺一格
          <Grid>
            {products.map((p, i) => (
              <ProductCard
                key={p.id}
                product={p}
                index={i}
                categoryName={
                  p.category_id != null ? categoryById.get(p.category_id) : undefined
                }
              />
            ))}
          </Grid>
        )}
      </section>
    </div>
  )
}

function Grid({ children }: { children: ReactNode }) {
  return (
    <div className="@container">
      <div className="grid grid-cols-2 gap-4 @2xl:grid-cols-3 @4xl:grid-cols-4 @6xl:grid-cols-5">
        {children}
      </div>
    </div>
  )
}

function ProductCard({
  product,
  index,
  categoryName,
}: {
  product: Product
  index: number
  categoryName?: string
}) {
  const { shopCode } = useParams()
  const cover = resolveFileUrl(product.cover_url)
  const priceLabel = product.min_price
    ? `${product.min_price_symbol ?? ""}${formatAmount(product.min_price)}${product.min_price_symbol ? "" : ` ${currencyLabel(product.min_price_currency)}`} 起`
    : ""
  const shopName = product.merchant_name
  const onThisShop = Boolean(shopCode && product.merchant_code === shopCode)
  return (
    <Link
      to={productPath(product.code, product.merchant_code)}
      aria-label={`${product.name}${product.subtitle ? ` · ${product.subtitle}` : ""}${priceLabel ? ` · ${priceLabel}` : ""}`}
      className="mall-card-in group flex flex-col gap-3 overflow-hidden rounded-2xl bg-canvas p-3 transition-transform duration-200 [touch-action:manipulation] hover:-translate-y-0.5 active:scale-[0.99] outline-none focus-visible:ring-2 focus-visible:ring-foreground/40 focus-visible:ring-offset-2"
      style={{ animationDelay: `${Math.min(index, 12) * 35}ms` }}
    >
      <div className="aspect-video w-full overflow-hidden rounded-xl bg-muted">
        {cover ? (
          <AuthImage
            src={cover}
            alt={product.name}
            loading="lazy"
            decoding="async"
            className="size-full object-cover"
            wrapperClassName="size-full"
          />
        ) : (
          <div
            aria-hidden
            className="flex size-full items-center justify-center"
          >
            <ShutterText
              text="NO COVER"
              trigger="scroll"
              className="text-xl tracking-widest sm:text-4xl"
            />
          </div>
        )}
      </div>
      <div className="flex flex-col gap-1 px-1">
        <div className="flex items-center gap-2">
          <h3 className="flex-1 truncate text-base font-medium tracking-tight">
            {product.name}
          </h3>
          {categoryName && (
            <Badge variant="secondary" className="shrink-0">
              {categoryName}
            </Badge>
          )}
        </div>
        {shopName ? (
          <ShopIdentity
            surface="mall"
            code={product.merchant_code}
            name={shopName}
            logoUrl={product.merchant_logo_url}
            size="sm"
            embedded
            static={onThisShop}
          />
        ) : null}
        {product.subtitle && (
          <p className="text-sm text-muted-foreground text-pretty line-clamp-1">
            {product.subtitle}
          </p>
        )}
        {product.brief && (
          <p className="text-xs text-muted-foreground text-pretty line-clamp-2">
            {product.brief}
          </p>
        )}
        {(product.min_price || typeof product.available_stock === "number") && (
          <div
            aria-hidden
            className="mt-1 flex items-baseline justify-between gap-2 tabular-nums"
          >
            <span className="text-[11px] text-muted-foreground">
              {typeof product.available_stock === "number"
                ? product.available_stock > 0
                  ? `库存 ${product.available_stock.toLocaleString()}`
                  : "已售罄"
                : ""}
            </span>
            {product.min_price && (
              <div className="flex items-baseline gap-1">
                <span className="text-base font-semibold tracking-tight">
                  {formatAmount(product.min_price)}
                </span>
                <span className="text-base font-semibold tracking-tight">
                  {currencyLabel(product.min_price_currency)}
                </span>
                <span className="text-[11px] text-muted-foreground">起</span>
              </div>
            )}
          </div>
        )}
      </div>
    </Link>
  )
}

/**
 * Waterfall —— 多列瀑布流容器（"列模 N" 分配 + ResizeObserver 自适应列数）。
 *
 * 为什么不用 CSS columns：
 *   columns 按"内容顺序填到第 1 列、再第 2 列"工作。当数据里前段集中放了
 *   高图卡片、后段都是矮文字卡时，前 1~2 列被高图撑满，后面 3~5 列只剩文字
 *   ——视觉上会出现"图片全靠左"的塌陷感（用户实测复现）。
 *
 * 这里改成把 items[i] 放到 col[i % N]：
 *   - 图片 / 无封面卡按原顺序均匀打散到所有列
 *   - 每列内部按"出现顺序"自然堆叠，高度天然趋向接近
 *   - 完全 CSS-driven 渲染，不需要测量高度 / 二次回流
 *
 * 列数按容器宽度断点：< md 1 列 / md 2 / 2xl 3 / 4xl 4 / 6xl 5
 */
function Waterfall({
  items,
  categoryById,
}: {
  items: Product[]
  categoryById: Map<number, string>
}) {
  const containerRef = React.useRef<HTMLDivElement>(null)
  const [colCount, setColCount] = React.useState(3)

  // 与 Tailwind @container 断点保持同步：md=768 / 2xl=1536 / 4xl(自定义假设)≈1920 / 6xl≈2304
  // 这里用容器查询的真实宽度计算，与 CSS 端的 @container 同源，避免不一致
  React.useEffect(() => {
    const el = containerRef.current
    if (!el || typeof ResizeObserver === "undefined") return
    const compute = (w: number) => {
      if (w >= 1536) return 5
      if (w >= 1280) return 4
      if (w >= 960) return 3
      // 640 以下也走 2 列（移动端要求两列布局）
      return 2
    }
    setColCount(compute(el.clientWidth))
    const ro = new ResizeObserver(([entry]) => {
      setColCount(compute(entry.contentRect.width))
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  // 列模 N 分桶
  const cols = React.useMemo<Product[][]>(() => {
    const buckets: Product[][] = Array.from({ length: colCount }, () => [])
    items.forEach((p, i) => {
      buckets[i % colCount].push(p)
    })
    return buckets
  }, [items, colCount])

  return (
    <div ref={containerRef} className="flex w-full gap-3">
      {cols.map((bucket, ci) => (
        <div key={ci} className="flex min-w-0 flex-1 flex-col gap-3">
          {bucket.map((p) => {
            // 全局 index = items 里的实际位置，保留 stagger 入场节奏
            const globalIdx = items.indexOf(p)
            return (
              <WaterfallCard
                key={p.id}
                product={p}
                index={globalIdx}
                categoryName={
                  p.category_id != null ? categoryById.get(p.category_id) : undefined
                }
              />
            )
          })}
        </div>
      ))}
    </div>
  )
}

/**
 * WaterfallCard —— 瀑布流子项。
 *
 * 视觉：
 *   - 封面宽度由列宽锁定，高度按原图 aspect-ratio 等比缩放（无 aspect-video 强裁）
 *   - 卡片底色 bg-canvas，无描边，靠悬浮微抬起（hover -translate-y-0.5）形成层次
 *   - 悬浮时图片 1.04 微放大 + 半透明遮罩出现「分类 badge」+ 价格强调
 *   - 入场用与原 ProductCard 同款 `mall-card-in` keyframe，按 index 错峰
 *
 * 实现细节：
 *   - mb-3 等于父级 columns gap，让纵向间距与横向一致
 *   - block + w-full 确保 columns 内不被压扁
 */
function WaterfallCard({
  product,
  index,
  categoryName,
}: {
  product: Product
  index: number
  categoryName?: string
}) {
  const { shopCode } = useParams()
  const cover = resolveFileUrl(product.cover_url)
  const [coverLoaded, setCoverLoaded] = React.useState(false)
  const priceLabel = product.min_price
    ? `${product.min_price_symbol ?? ""}${formatAmount(product.min_price)}${product.min_price_symbol ? "" : ` ${currencyLabel(product.min_price_currency)}`} 起`
    : ""
  const onThisShop = Boolean(shopCode && product.merchant_code === shopCode)
  // 后端回填的封面宽高 → aspect-ratio 字符串；缺失（外链 / 老数据）回落到 16:9。
  // 加载前用该比例撑容器高度，加载后取消由 <img> 自然高度撑，理论上零跳变。
  const aspectStyle: React.CSSProperties = !coverLoaded
    ? {
        aspectRatio:
          product.cover_width && product.cover_height
            ? `${product.cover_width} / ${product.cover_height}`
            : "16 / 9",
      }
    : {}
  return (
    <Link
      to={productPath(product.code, product.merchant_code)}
      aria-label={`${product.name}${product.subtitle ? ` · ${product.subtitle}` : ""}${priceLabel ? ` · ${priceLabel}` : ""}`}
      className="mall-card-in group flex flex-col gap-3 rounded-2xl bg-canvas p-3 [touch-action:manipulation] active:scale-[0.99] transition-transform duration-150 outline-none focus-visible:ring-2 focus-visible:ring-foreground/40 focus-visible:ring-offset-2"
      style={{ animationDelay: `${Math.min(index, 16) * 28}ms` }}
    >
      {/* 内嵌圆角图片容器：与外卡同心圆角（外 rounded-2xl + p-3 → 内 rounded-xl）。
          加载前按 cover_width/height 的 aspect-ratio 撑出占位高度，加载完成后由 <img> 自然高度接管。 */}
      <div
        className="relative w-full overflow-hidden rounded-xl bg-muted"
        style={aspectStyle}
      >
        {(!cover || !coverLoaded) && (
          <div
            aria-hidden
            className="absolute inset-0 flex items-center justify-center"
          >
            <ShutterText
              text={cover ? "LOADING" : "NO COVER"}
              trigger="scroll"
              className="text-lg tracking-widest sm:text-3xl"
            />
          </div>
        )}
        {cover && (
          <AuthImage
            src={cover}
            alt={product.name}
            loading="lazy"
            decoding="async"
            onLoad={() => setCoverLoaded(true)}
            className={cn(
              "block w-full",
              coverLoaded
                ? "h-auto"
                : "pointer-events-none absolute inset-0 size-full object-cover opacity-0",
            )}
            wrapperClassName={cn(
              "block w-full",
              !coverLoaded && "pointer-events-none absolute inset-0 !bg-transparent",
            )}
          />
        )}
        {categoryName && (
          <Badge
            variant="secondary"
            className="absolute left-2 top-2 backdrop-blur-sm bg-background/70 shadow-sm"
          >
            {categoryName}
          </Badge>
        )}
      </div>
      <div className="flex flex-col gap-1 px-1">
        <h3 className="truncate text-base font-medium tracking-tight">
          {product.name}
        </h3>
        {product.merchant_name ? (
          <ShopIdentity
            surface="mall"
            code={product.merchant_code}
            name={product.merchant_name}
            logoUrl={product.merchant_logo_url}
            size="sm"
            embedded
            static={onThisShop}
          />
        ) : null}
        {product.subtitle && (
          <p className="text-sm text-muted-foreground text-pretty line-clamp-1">
            {product.subtitle}
          </p>
        )}
        {(product.min_price || typeof product.available_stock === "number") && (
          <div
            aria-hidden
            className="mt-1 flex items-baseline justify-between gap-2 tabular-nums"
          >
            <span className="text-[11px] text-muted-foreground">
              {typeof product.available_stock === "number"
                ? product.available_stock > 0
                  ? `库存 ${product.available_stock.toLocaleString()}`
                  : "已售罄"
                : ""}
            </span>
            {product.min_price && (
              <div className="flex items-baseline gap-1">
                <span className="text-base font-semibold tracking-tight">
                  {formatAmount(product.min_price)}
                </span>
                <span className="text-base font-semibold tracking-tight">
                  {currencyLabel(product.min_price_currency)}
                </span>
                <span className="text-[11px] text-muted-foreground">起</span>
              </div>
            )}
          </div>
        )}
      </div>
    </Link>
  )
}
