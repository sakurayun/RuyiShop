import * as React from "react"
import { Link, useParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import {
  ArrowUpIcon,
  HomeIcon,
  MapPinIcon,
  ScrollTextIcon,
  SearchIcon,
  ShoppingCartIcon,
  SparklesIcon,
  WalletIcon,
  XIcon,
} from "lucide-react"

import { AuthImage } from "~/components/auth-image"
import ShutterText from "~/components/ui/shutter-text"
import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { ShopIdentity } from "~/components/mall/shop-identity"
import { StorefrontHero } from "~/components/mall/storefront-hero"
import { useCart } from "~/components/cart-context"
import { useAuth } from "~/lib/auth"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import {
  categoryApi,
  merchantApi,
  productApi,
  type Product,
  type ProductCategory,
} from "~/lib/api/mall"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { queryKeys } from "~/lib/query-keys"
import { productPath } from "~/lib/shop-paths"
import { cn } from "~/lib/utils"

/**
 * /shop — 移动端商城首页（与桌面端 /mall 解耦）。
 *
 * 复用全部 PC 端 API（productApi / categoryApi）+ AuthImage（鉴权图片），
 * 全新独立视觉与交互节奏：sticky 三段顶栏 + 两列瀑布流 + scroll-snap 轮播 + 回到顶部 FAB。
 */
export default function ShopPage() {
  const { shopCode } = useParams()
  // 页面刷新更换随机排列，当前浏览过程保持顺序稳定。
  const [sortSeed] = React.useState(() => crypto.randomUUID())
  const [query, setQuery] = React.useState("")
  const debouncedQuery = useDebounced(query, 250)
  const [categoryId, setCategoryId] = React.useState<number | null>(null)
  const tagStuck = useStuckSentinel(60)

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
      sort_seed: sortSeed,
      q: debouncedQuery,
      category_id: categoryId,
      merchant_code: shopCode,
    }),
    queryFn: () =>
      productApi.publicList({
        sort_seed: sortSeed,
        q: debouncedQuery || undefined,
        category_id: categoryId ?? undefined,
        merchant_code: shopCode,
        page: 1,
        size: 60,
      }),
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

  // 顶层分类（parent_id == null），首项是"全部"
  const topCats = React.useMemo<ProductCategory[]>(() => {
    const all = catQuery.data ?? []
    return all
      .filter((c) => c.parent_id == null && c.is_enabled !== false)
      .sort((a, b) => a.sort_order - b.sort_order)
  }, [catQuery.data])
  // 选中分类的祖先链：顶层 tag 高亮顶层祖先；链上每一层有子分组时下面各出一行子分组（如 应用程序 → 工具 → 直播工具），
  // 选到哪一层就展开到哪一层。
  const { topActiveId, subRows } = React.useMemo(() => {
    const all = catQuery.data ?? []
    const byId = new Map(all.map((c) => [c.id, c]))
    const chain: ProductCategory[] = []
    let cur = categoryId != null ? byId.get(categoryId) : undefined
    while (cur) {
      chain.unshift(cur)
      cur = cur.parent_id != null ? byId.get(cur.parent_id) : undefined
    }
    const childrenOf = (id: number) =>
      all.filter((c) => c.parent_id === id && c.is_enabled !== false).sort((a, b) => a.sort_order - b.sort_order)
    const rows: { parentId: number; cats: ProductCategory[]; activeId: number | null }[] = []
    for (let d = 0; d < chain.length; d++) {
      const kids = childrenOf(chain[d].id)
      if (kids.length === 0) break
      rows.push({ parentId: chain[d].id, cats: kids, activeId: chain[d + 1]?.id ?? null })
      if (!chain[d + 1]) break
    }
    return { topActiveId: chain[0]?.id ?? null, subRows: rows }
  }, [catQuery.data, categoryId])

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{shopCss}</style>

      {/* 第一层：搜索 + 购物车 —— sticky 钉顶（边界＝整页根容器） */}
      <div className="sticky top-0 z-30 bg-white">
        <div className="flex items-center gap-2 px-3 pt-3 pb-2">
          <SearchPill query={query} onQueryChange={setQuery} />
          <CartButton />
        </div>
      </div>

      {/* 第二层：5 个快捷入口 —— 跟随滚动消失，保留白底 + 底部圆角 */}
      <div className="rounded-b-3xl bg-white shadow-[0_2px_8px_-4px_rgba(0,0,0,0.06)]">
        <QuickActions />
      </div>

      {/* sentinel：用于检测下方 tag 是否已经粘附在搜索栏底部 */}
      <div ref={tagStuck.sentinelRef} aria-hidden className="h-0" />

      {/* 第三层：分类 tag —— 滚到搜索栏正下方时固定；固定后背景切到白色 */}
      <div
        className={cn(
          "sticky top-[60px] z-20",
          "transition-[background-color,box-shadow] duration-[360ms] [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]",
          tagStuck.stuck ? "bg-white shadow-[0_2px_8px_-6px_rgba(0,0,0,0.12)]" : "bg-[#fafafa]",
        )}
      >
        <CategoryTagBar
          cats={topCats}
          loading={catQuery.isPending}
          activeId={topActiveId}
          onChange={setCategoryId}
          compact={tagStuck.stuck}
        />
        {subRows.map((row) => (
          <SubCategoryBar
            key={row.parentId}
            cats={row.cats}
            activeId={row.activeId}
            onChange={(id) => setCategoryId(id ?? row.parentId)}
          />
        ))}
      </div>

      <main className="px-2 pt-2 pb-24">
        {/* /:shopCode 打错或店铺停用时（地址就是店铺 code，打错很常见）：说清楚，给回首页的入口 */}
        {shopCode && shopQuery.isError ? (
          <div className="mx-1 mb-3 rounded-2xl bg-white p-5 text-center text-sm shadow-[0_1px_2px_rgba(0,0,0,0.04)]">
            <p className="font-medium">店铺不存在或已停用</p>
            <p className="mt-1 text-muted-foreground">请检查链接里的店铺名是否正确</p>
            <Link to="/" className="mt-3 inline-block font-medium text-primary">
              去商城首页
            </Link>
          </div>
        ) : null}
        {!shopCode && (merchantsQuery.data?.length ?? 0) > 1 ? (
          <div className="mb-2 flex gap-2 overflow-x-auto px-1 pb-1">
            {(merchantsQuery.data ?? []).map((m) => (
              <ShopIdentity
                key={m.id}
                surface="shop"
                code={m.code}
                name={m.name}
                logoUrl={m.logo_url}
                size="sm"
                className="shrink-0 bg-white px-1.5 shadow-[0_1px_2px_rgba(0,0,0,0.04)]"
              />
            ))}
          </div>
        ) : null}
        {shopCode && shopQuery.data ? (
          <StorefrontHero shop={shopQuery.data} surface="shop" compact />
        ) : null}
        <WaterfallTwoCol
          products={productsQuery.data?.items ?? []}
          loading={productsQuery.isPending}
        />
        {productsQuery.isSuccess &&
          (productsQuery.data?.items ?? []).length === 0 && (
            <div className="mt-20 flex flex-col items-center gap-2 text-muted-foreground">
              <SparklesIcon className="size-8 opacity-50" />
              <p className="text-sm">没有找到符合条件的商品</p>
            </div>
          )}
      </main>

      <BackToTopFab />
    </div>
  )
}

/* ───────────────────────── 顶栏子组件 ───────────────────────── */

function SearchPill({
  query,
  onQueryChange,
}: {
  query: string
  onQueryChange: (v: string) => void
}) {
  return (
    <div className="flex h-10 min-w-0 flex-1 items-center gap-2 rounded-full bg-muted/80 px-4 transition-colors focus-within:bg-muted">
      <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
      <input
        type="search"
        value={query}
        onChange={(e) => onQueryChange(e.target.value)}
        placeholder="搜索商品..."
        // 16px 起防 iOS Safari 缩放
        className="min-w-0 flex-1 bg-transparent text-[16px] leading-none outline-none placeholder:text-muted-foreground"
      />
      {query && (
        <button
          type="button"
          aria-label="清空"
          onClick={() => onQueryChange("")}
          className="grid size-6 place-items-center rounded-full text-muted-foreground transition active:scale-90 hover:bg-foreground/10"
        >
          <XIcon className="size-3.5" />
        </button>
      )}
    </div>
  )
}

function CartButton() {
  const cart = useCart()
  const count = cart.items.reduce((s, it) => s + it.qty, 0)
  return (
    <Link
      to="/cart"
      aria-label={`购物车${count > 0 ? `（${count} 件）` : ""}`}
      className="relative grid size-10 shrink-0 place-items-center rounded-full text-foreground transition active:scale-90"
    >
      <ShoppingCartIcon className="size-7" strokeWidth={1.75} />
      {count > 0 && (
        <span className="absolute -right-0.5 -top-0.5 grid h-4 min-w-[16px] place-items-center rounded-full bg-[var(--brand-primary)] px-1 text-[10px] font-semibold leading-none text-white tabular-nums">
          {count > 99 ? "99+" : count}
        </span>
      )}
    </Link>
  )
}

const QUICK_ACTIONS: ReadonlyArray<{
  key: string
  label: string
  to: string
  icon: React.ComponentType<{ className?: string }>
}> = [
  { key: "home", label: "首页", to: "/home", icon: HomeIcon },
  { key: "orders", label: "我的订单", to: "/orders", icon: ScrollTextIcon },
  { key: "wallet", label: "我的钱包", to: "/wallet", icon: WalletIcon },
  { key: "address", label: "地址管理", to: "/address", icon: MapPinIcon },
]

function QuickActions() {
  const itemClass =
    "flex min-w-0 flex-1 basis-0 flex-col items-center gap-1.5 px-1 py-1.5 transition active:scale-[0.94]"
  return (
    <nav
      className="flex items-stretch px-2 pb-3 pt-0.5"
      aria-label="快捷入口"
    >
      {QUICK_ACTIONS.map((a) => {
        const Icon = a.icon
        return (
          <Link key={a.key} to={a.to} className={itemClass}>
            <span className="grid size-10 place-items-center text-foreground">
              <Icon className="size-6" />
            </span>
            <span className="text-[11px] leading-none text-foreground/80">
              {a.label}
            </span>
          </Link>
        )
      })}
      <UserQuickAction className={itemClass} />
    </nav>
  )
}

function UserQuickAction({ className }: { className: string }) {
  const { user } = useAuth()
  const name = user?.nickname || user?.username || ""
  const initial = (name || "?").slice(0, 1).toUpperCase()
  const avatarSrc = user?.avatar
    ? resolveFileUrl(user.avatar) ?? user.avatar
    : undefined
  const label = user ? "我的账号" : "登录"
  const to = user ? "/account" : "/login"

  return (
    <Link to={to} className={className} aria-label={label}>
      <span className="relative grid size-10 place-items-center">
        <Avatar className="size-10">
          {avatarSrc && <AvatarImage src={avatarSrc} alt={name} />}
          <AvatarFallback className="bg-muted text-foreground text-xs font-semibold">
            {initial}
          </AvatarFallback>
        </Avatar>
      </span>
      <span className="max-w-full truncate text-[11px] leading-none text-foreground/80">
        {label}
      </span>
    </Link>
  )
}

function CategoryTagBar({
  cats,
  loading,
  activeId,
  onChange,
  compact,
}: {
  cats: ProductCategory[]
  loading: boolean
  activeId: number | null
  onChange: (id: number | null) => void
  /** 已粘附到搜索栏底部时为 true：收紧上下内边距，让搜索栏与 tag 行更贴近 */
  compact?: boolean
}) {
  return (
    <div
      className={cn(
        "shop-scroll-x flex items-center gap-4 overflow-x-auto px-4",
        "transition-[padding-top,padding-bottom] duration-[360ms] [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]",
        compact ? "pt-0 pb-1" : "pt-3 pb-2",
      )}
      role="tablist"
      aria-label="商品分组"
    >
      <CatChip
        active={activeId === null}
        onClick={() => onChange(null)}
        label="全部"
      />
      {loading && cats.length === 0
        ? Array.from({ length: 5 }).map((_, i) => (
            <span
              key={i}
              className="h-5 w-10 shrink-0 animate-pulse rounded bg-foreground/10"
            />
          ))
        : cats.map((c) => (
            <CatChip
              key={c.id}
              active={activeId === c.id}
              onClick={() => onChange(c.id)}
              label={c.name}
            />
          ))}
    </div>
  )
}

/** 第二层：选中的顶层分类下的子分组（小号胶囊），首项「全部」= 整个顶层分类。 */
function SubCategoryBar({
  cats,
  activeId,
  onChange,
}: {
  cats: ProductCategory[]
  activeId: number | null
  onChange: (id: number | null) => void
}) {
  const chip = (key: React.Key, label: string, active: boolean, onClick: () => void) => (
    <button
      key={key}
      type="button"
      onClick={onClick}
      role="tab"
      aria-selected={active}
      className={cn(
        "shrink-0 rounded-full px-3 py-1 text-[12px] leading-none whitespace-nowrap transition-colors active:scale-[0.96]",
        active ? "bg-foreground font-medium text-background" : "bg-foreground/[0.06] text-foreground/70"
      )}
    >
      {label}
    </button>
  )
  return (
    <div className="shop-scroll-x flex items-center gap-2 overflow-x-auto px-4 pb-2" role="tablist" aria-label="子分组">
      {chip("all", "全部", activeId === null, () => onChange(null))}
      {cats.map((c) => chip(c.id, c.name, activeId === c.id, () => onChange(c.id)))}
    </div>
  )
}

function CatChip({
  label,
  active,
  onClick,
}: {
  label: string
  active: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      role="tab"
      aria-selected={active}
      className={cn(
        "relative shrink-0 bg-transparent px-0.5 py-1 leading-none whitespace-nowrap",
        "transition-[color,transform,font-size] duration-200 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)] active:scale-[0.94]",
        active
          ? "text-foreground text-[15px] font-semibold"
          : "text-muted-foreground/80 text-[13px] font-medium hover:text-foreground",
      )}
    >
      {label}
      <span
        aria-hidden
        className={cn(
          "pointer-events-none absolute left-1/2 -translate-x-1/2 -bottom-0.5 h-[3px] rounded-full bg-[var(--brand-primary)] transition-all duration-250",
          active ? "w-5 opacity-100" : "w-0 opacity-0",
        )}
      />
    </button>
  )
}

/* ───────────────────────── 瀑布流 + 商品卡 ───────────────────────── */

function WaterfallTwoCol({
  products,
  loading,
}: {
  products: Product[]
  loading: boolean
}) {
  // 两列等宽、卡片高度随封面比例变化：按顺序把每张卡放进当前估算更矮的一列，两列底部尽量齐平
  const cols = React.useMemo(() => {
    const buckets: [WaterfallItem[], WaterfallItem[]] = [[], []]
    const heights = [0, 0]
    products.forEach((product, index) => {
      const c = heights[1] < heights[0] ? 1 : 0
      buckets[c].push({ product, index })
      heights[c] += estimateCardHeight(product) + CARD_GAP
    })
    return buckets
  }, [products])

  if (loading && products.length === 0) {
    return (
      <div className="grid grid-cols-2 gap-1.5">
        {Array.from({ length: 6 }).map((_, i) => (
          <CardSkeleton key={i} delay={i * 40} />
        ))}
      </div>
    )
  }

  return (
    <div className="grid grid-cols-2 gap-1.5">
      {cols.map((bucket, ci) => (
        <div key={ci} className="flex min-w-0 flex-col gap-1.5">
          {bucket.map(({ product, index }) => (
            <ShopProductCard key={product.id} product={product} animIndex={index} />
          ))}
        </div>
      ))}
    </div>
  )
}

type WaterfallItem = { product: Product; index: number }

/** 列间距 gap-1.5（6px）折算成列宽的比例（手机上列宽约 180px），只用于分列估算。 */
const CARD_GAP = 6 / 180

/**
 * 估算卡片高度（以列宽为 1）：封面按原图比例；文字区 = 标题 1–2 行 + 价格 + 店铺。
 * 只决定卡片放进哪一列，估得不准只会让两列底部略有高低。
 */
function estimateCardHeight(p: Product): number {
  const cover =
    p.cover_width && p.cover_height ? p.cover_height / p.cover_width : 4 / 3
  // 一行约 12 个汉字；「新品」标记约占 3 个字的宽度
  const titleChars = p.name.length + (isNew(p.created_at) ? 3 : 0)
  const titleLines = titleChars > 12 ? 2 : 1
  const text = 0.25 + titleLines * 0.1 + (p.merchant_name ? 0.18 : 0)
  return cover + text
}

function CardSkeleton({ delay = 0 }: { delay?: number }) {
  return (
    <div
      className="flex flex-col overflow-hidden rounded-xl bg-card shadow-[0_1px_2px_rgba(0,0,0,0.04)]"
      style={{ opacity: 0, animation: `shop-fade-in 320ms ease forwards ${delay}ms` }}
    >
      <div className="aspect-[3/4] w-full animate-pulse rounded-xl bg-muted/60" />
      <div className="flex flex-col gap-2 px-2.5 pt-2 pb-2.5">
        <div className="h-3.5 w-3/4 animate-pulse rounded bg-muted/60" />
        <div className="h-3 w-1/2 animate-pulse rounded bg-muted/50" />
      </div>
    </div>
  )
}

function ShopProductCard({
  product,
  animIndex,
}: {
  product: Product
  animIndex: number
}) {
  const { shopCode } = useParams()
  const images = React.useMemo(() => {
    const list = product.cover_urls && product.cover_urls.length > 0
      ? product.cover_urls
      : product.cover_url
      ? [product.cover_url]
      : []
    return list
  }, [product.cover_urls, product.cover_url])

  // 后端回填的封面宽高；缺失（外链 / 老数据）时由轮播在首图加载后按原图比例确定
  const ratio =
    product.cover_width && product.cover_height
      ? `${product.cover_width} / ${product.cover_height}`
      : null

  // 划线原价（后端补字段后自动启用）
  const hasOriginal =
    !!product.original_price &&
    !!product.min_price &&
    parseFloat(product.original_price) > parseFloat(product.min_price)

  const animDelay = `${Math.min(animIndex, 10) * 30}ms`

  return (
    <Link
      to={productPath(product.code, product.merchant_code)}
      className="group/card flex flex-col overflow-hidden rounded-xl bg-card text-card-foreground shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-[box-shadow,transform] duration-200 active:scale-[0.985]"
      style={{
        opacity: 0,
        animation: `shop-fade-in 360ms cubic-bezier(0.22,1,0.36,1) forwards ${animDelay}`,
      }}
    >
      <CardCarousel images={images} title={product.name} ratio={ratio} />
      <div className="flex flex-col gap-1.5 px-2.5 pt-2 pb-2.5">
        <h3 className="text-[13px] font-medium leading-snug line-clamp-2">
          {isNew(product.created_at) && (
            <span className="mr-1 inline-flex h-[18px] -translate-y-[1px] items-center rounded-md bg-[var(--brand-primary)] px-1.5 align-middle text-[10px] font-semibold leading-none text-white">
              新品
            </span>
          )}
          {product.name}
        </h3>
        <div className="flex items-baseline gap-1.5">
          {product.min_price != null ? (
            <>
              <span className="text-[15px] font-semibold leading-none tabular-nums text-[var(--brand-primary)]">
                {formatAmount(product.min_price)}
              </span>
              <span className="text-[11px] font-medium leading-none text-[var(--brand-primary)]">
                {currencyLabel(product.min_price_currency)}
              </span>
              {hasOriginal && (
                <s className="ml-0.5 text-[11px] leading-none tabular-nums text-muted-foreground/70">
                  {formatAmount(product.original_price)}{" "}
                  {currencyLabel(
                    product.original_price_currency ??
                      product.min_price_currency,
                  )}
                </s>
              )}
            </>
          ) : (
            <span className="text-[12px] text-muted-foreground">—</span>
          )}
        </div>
        {product.merchant_name ? (
          <ShopIdentity
            surface="shop"
            code={product.merchant_code}
            name={product.merchant_name}
            logoUrl={product.merchant_logo_url}
            size="sm"
            embedded
            static={Boolean(shopCode && product.merchant_code === shopCode)}
          />
        ) : null}
      </div>
    </Link>
  )
}

/* ───────────────────────── 卡片轮播：scroll-snap + dots ───────────────────────── */

/**
 * 封面：宽度跟随卡片，高度按原图比例；四角圆角，与卡片边缘之间没有间距。
 * ratio 为 null（没有封面宽高）时先按 3:4 占位，首图加载后换成原图比例。
 */
function CardCarousel({
  images,
  title,
  ratio,
}: {
  images: string[]
  title: string
  ratio: string | null
}) {
  const ref = React.useRef<HTMLDivElement>(null)
  const [idx, setIdx] = React.useState(0)
  const [naturalRatio, setNaturalRatio] = React.useState<string | null>(null)
  const multi = images.length > 1

  const onFirstLoad = React.useCallback(
    (e: React.SyntheticEvent<HTMLImageElement>) => {
      const { naturalWidth, naturalHeight } = e.currentTarget
      if (naturalWidth && naturalHeight) {
        setNaturalRatio(`${naturalWidth} / ${naturalHeight}`)
      }
    },
    [],
  )

  const onScroll = React.useCallback(() => {
    const el = ref.current
    if (!el) return
    const w = el.clientWidth || 1
    const next = Math.round(el.scrollLeft / w)
    setIdx((prev) => (prev === next ? prev : next))
  }, [])

  return (
    // isolate：让 iOS Safari 在横向滑动时也按圆角裁切
    <div
      className="relative isolate w-full overflow-hidden rounded-xl bg-muted/40"
      style={{ aspectRatio: ratio ?? naturalRatio ?? "3 / 4" }}
    >
      <div
        ref={ref}
        onScroll={onScroll}
        className={cn(
          "h-full w-full",
          multi
            ? "shop-scroll-x flex snap-x snap-mandatory overflow-x-auto"
            : "flex",
        )}
      >
        {images.length === 0 ? (
          <div
            aria-hidden
            className="flex h-full w-full items-center justify-center bg-muted/40"
          >
            <ShutterText
              text="NO COVER"
              trigger="scroll"
              className="text-base tracking-widest"
            />
          </div>
        ) : (
          images.map((src, i) => (
            <div
              key={`${src}-${i}`}
              className={cn(
                "relative h-full w-full shrink-0",
                multi && "snap-center snap-always",
              )}
            >
              <AuthImage
                src={resolveFileUrl(src) ?? src}
                alt={title}
                className="h-full w-full object-cover"
                wrapperClassName="h-full w-full"
                loading="lazy"
                onLoad={i === 0 && !ratio ? onFirstLoad : undefined}
              />
            </div>
          ))
        )}
      </div>

      {multi && (
        <div
          className="pointer-events-none absolute inset-x-0 bottom-1.5 flex items-center justify-center gap-1"
          aria-hidden
        >
          {images.map((_, i) => (
            <span
              key={i}
              className={cn(
                "h-1 rounded-full bg-white/90 shadow-[0_0_0_1px_rgba(0,0,0,0.12)] transition-all duration-250",
                i === idx ? "w-3" : "w-1 bg-white/55",
              )}
            />
          ))}
        </div>
      )}
    </div>
  )
}

/* ───────────────────────── 回到顶部 FAB ───────────────────────── */

function BackToTopFab() {
  const [visible, setVisible] = React.useState(false)
  React.useEffect(() => {
    const onScroll = () => setVisible(window.scrollY > 600)
    onScroll()
    window.addEventListener("scroll", onScroll, { passive: true })
    return () => window.removeEventListener("scroll", onScroll)
  }, [])
  return (
    <button
      type="button"
      aria-label="回到顶部"
      onClick={() =>
        window.scrollTo({ top: 0, behavior: "smooth" })
      }
      className={cn(
        "fixed bottom-6 right-4 z-40 grid size-12 place-items-center rounded-full bg-foreground text-background shadow-[0_8px_24px_-8px_rgba(0,0,0,0.35)]",
        "transition-[opacity,transform] duration-250 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]",
        "active:scale-95",
        visible
          ? "opacity-100 translate-y-0 pointer-events-auto"
          : "opacity-0 translate-y-2 pointer-events-none",
      )}
    >
      <ArrowUpIcon className="size-5" />
    </button>
  )
}

/* ───────────────────────── Utils ───────────────────────── */

const NEW_BADGE_MS = 30 * 24 * 60 * 60 * 1000 // 30 天
function isNew(createdAt?: string): boolean {
  if (!createdAt) return false
  const t = Date.parse(createdAt)
  if (Number.isNaN(t)) return false
  return Date.now() - t < NEW_BADGE_MS
}

/**
 * useStuckSentinel：通过 1px 高的占位哨兵 + IntersectionObserver 判断
 * 紧随其后的 sticky 元素是否已经"粘附"到顶部。
 *
 * 工作原理：哨兵被自然布局放在 sticky 元素正上方，rootMargin 把视口顶部
 * 上移 stickyTop 像素；当哨兵的可见性切到 false 时，正好等价于 sticky 元素
 * 即将贴住 top:stickyTop 位置。返回值供调用方切换视觉态（如背景色）。
 */
function useStuckSentinel(stickyTop: number) {
  const sentinelRef = React.useRef<HTMLDivElement>(null)
  const [stuck, setStuck] = React.useState(false)
  React.useEffect(() => {
    const el = sentinelRef.current
    if (!el || typeof IntersectionObserver === "undefined") return
    const io = new IntersectionObserver(
      ([entry]) => setStuck(!entry.isIntersecting),
      { rootMargin: `-${stickyTop + 1}px 0px 0px 0px`, threshold: 0 },
    )
    io.observe(el)
    return () => io.disconnect()
  }, [stickyTop])
  return { sentinelRef, stuck }
}

function useDebounced<T>(value: T, ms: number): T {
  const [debounced, setDebounced] = React.useState(value)
  React.useEffect(() => {
    const t = setTimeout(() => setDebounced(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return debounced
}

const shopCss = `
@keyframes shop-fade-in {
  from { opacity: 0; transform: translateY(6px); }
  to { opacity: 1; transform: translateY(0); }
}
.shop-scroll-x::-webkit-scrollbar { display: none; }
.shop-scroll-x { scrollbar-width: none; -ms-overflow-style: none; -webkit-overflow-scrolling: touch; overscroll-behavior-x: contain; }
@media (prefers-reduced-motion: reduce) {
  [style*="shop-fade-in"] { animation: none !important; opacity: 1 !important; transform: none !important; }
}
`
