import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  formatWorkshopFen,
  workshopApi,
  type WorkshopBindApi,
  type WorkshopItemSku,
  type WorkshopItemSummary,
  type WorkshopSource,
} from "~/lib/api/bili-workshop"

// B站后台的标签页取值：tab=1 在售 / 2 草稿 / 3 下架，subTab 目前固定 1。
const TABS: { tab: number; label: string; count: keyof CountFields }[] = [
  { tab: 1, label: "在售", count: "on_sale_total" },
  { tab: 2, label: "草稿", count: "draft_total" },
  { tab: 3, label: "已下架", count: "off_sale_total" },
]
type CountFields = {
  on_sale_total: number
  draft_total: number
  off_sale_total: number
}
// 小店商品列表按 status 过滤：1 = 出售中，0 = 不限。
const SHOP_TABS: { status: number; label: string }[] = [
  { status: 1, label: "出售中" },
  { status: 0, label: "全部" },
]

function useDebounced<T>(value: T, ms: number) {
  const [v, setV] = React.useState(value)
  React.useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

/** 规格的短名：只取规格值（「包月」），比完整文案「开售首发：包月」更适合做标签。 */
export function workshopSkuShortLabel(sku: WorkshopItemSku) {
  const values = (sku.specs ?? []).map((s) => s.value_name).filter(Boolean)
  return values.length ? values.join(" / ") : sku.label
}

/** 「¥25.00 · 粉丝价 ¥20.00」；粉丝价与原价相同或缺失时只显示原价。 */
export function workshopPriceText(price: number, discount: number) {
  let s = `¥${formatWorkshopFen(price)}`
  if (discount > 0 && discount !== price)
    s += ` · 粉丝价 ¥${formatWorkshopFen(discount)}`
  return s
}

/**
 * WorkshopItemPicker 从已绑定的B站店铺里挑一个商品。
 * 绑定页和导入面板共用，避免两处各写一份列表。
 * 传 accountID 时按指定店铺账号浏览（绑定编辑器；api 决定走超管还是商家接口，默认超管），否则按商家的店铺。
 *
 * 工坊来源按「在售 / 草稿 / 已下架」分页浏览；小店来源用小店商家后台的商品列表，
 * 支持按商品名搜索，列表项直接带全部规格（价格、粉丝价、库存、销量），
 * boundSkuIDs 里的规格会标出「已绑定」。
 */
export function WorkshopItemPicker({
  merchantID = 0,
  accountID,
  selectedItemID,
  onSelect,
  disabled,
  source = "workshop",
  boundSkuIDs,
  api,
}: {
  merchantID?: number
  accountID?: number
  api?: Pick<WorkshopBindApi, "key" | "accountItems">
  selectedItemID?: string
  onSelect: (item: WorkshopItemSummary) => void
  disabled?: boolean
  source?: WorkshopSource
  boundSkuIDs?: ReadonlySet<string>
}) {
  const shop = source === "shop"
  const [tab, setTab] = React.useState(1)
  const [status, setStatus] = React.useState(1)
  const [page, setPage] = React.useState(1)
  const [keyword, setKeyword] = React.useState("")
  // 都在服务端搜索：小店直接按商品名查；工坊列表接口没有关键字参数，后端把在售 / 草稿 / 已下架逐页取回再匹配。
  const search = useDebounced(keyword.trim(), 400)
  React.useEffect(() => setPage(1), [search, source])
  const size = 20
  const query = useQuery({
    queryKey: accountID
      ? [
          ...(api?.key ?? ["bili-workshop", "admin"]),
          "account-items",
          accountID,
          source,
          tab,
          status,
          search,
          page,
        ]
      : [
          "bili-workshop",
          "items",
          merchantID,
          source,
          tab,
          status,
          search,
          page,
        ],
    queryFn: () => {
      const q = shop
        ? { source, status, q: search, page, size }
        : { source, tab, sub_tab: 1, q: search, page, size }
      if (!accountID) return workshopApi.items(merchantID, q)
      return api
        ? api.accountItems(accountID, q)
        : workshopApi.adminAccountItems(accountID, q)
    },
    enabled: !disabled,
    retry: false,
    placeholderData: (prev) => prev,
  })
  const visible = query.data?.items ?? []

  if (disabled)
    return (
      <p className="text-sm text-muted-foreground">
        请先扫码绑定B站店铺后再选择商品。
      </p>
    )
  const total = query.data?.total ?? 0
  const lastPage = Math.max(1, Math.ceil(total / size))
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {shop
          ? SHOP_TABS.map((t) => (
              <Button
                key={t.status}
                type="button"
                size="sm"
                variant={t.status === status ? "default" : "outline"}
                onClick={() => {
                  setStatus(t.status)
                  setPage(1)
                }}
              >
                {t.label}
                {t.status === status && query.data ? ` ${total}` : ""}
              </Button>
            ))
          : TABS.map((t) => (
              <Button
                key={t.tab}
                type="button"
                size="sm"
                // 搜索时结果来自全部标签页，标签不再高亮；点标签回到按标签浏览。
                variant={t.tab === tab && !search ? "default" : "outline"}
                onClick={() => {
                  setTab(t.tab)
                  setPage(1)
                  setKeyword("")
                }}
              >
                {t.label}
                {query.data ? ` ${query.data[t.count]}` : ""}
              </Button>
            ))}
        <Input
          className="ml-auto max-w-[220px]"
          placeholder={shop ? "搜索小店商品名…" : "搜索工坊商品名或商品ID…"}
          maxLength={60}
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
        />
      </div>
      {!shop && search && (
        <p className="text-xs text-muted-foreground">
          在工坊的全部商品（在售 / 草稿 / 已下架）中搜索「{search}」
          {query.data ? `，找到 ${total} 个` : "…"}
        </p>
      )}
      {query.isPending ? (
        <p className="text-sm text-muted-foreground">
          {shop ? "正在读取B站小店商品…" : "正在读取B站工坊商品…"}
        </p>
      ) : query.error ? (
        <p role="alert" className="text-sm text-destructive">
          {query.error.message}
        </p>
      ) : visible.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {search ? "没有搜到匹配的商品。" : "该标签页没有商品。"}
        </p>
      ) : (
        // grid-cols-1（minmax(0, 1fr)）：列宽跟着面板走，不被长商品名撑开。
        <div
          className={`grid grid-cols-1 gap-2 transition-opacity ${query.isFetching ? "opacity-60" : ""}`}
        >
          {visible.map((item) => (
            <ItemRow
              key={item.item_id}
              item={item}
              selected={item.item_id === selectedItemID}
              boundSkuIDs={boundSkuIDs}
              onSelect={() => onSelect(item)}
            />
          ))}
        </div>
      )}
      {lastPage > 1 && (
        <div className="flex items-center justify-between text-sm">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={page <= 1 || query.isFetching}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
          >
            上一页
          </Button>
          <span className="text-muted-foreground tabular-nums">
            {page} / {lastPage}
          </span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={page >= lastPage || query.isFetching}
            onClick={() => setPage((p) => p + 1)}
          >
            下一页
          </Button>
        </div>
      )}
    </div>
  )
}

function ItemRow({
  item,
  selected,
  boundSkuIDs,
  onSelect,
}: {
  item: WorkshopItemSummary
  selected: boolean
  boundSkuIDs?: ReadonlySet<string>
  onSelect: () => void
}) {
  const skus = item.skus ?? []
  const boundCount = boundSkuIDs
    ? skus.filter((s) => boundSkuIDs.has(s.sku_id)).length
    : 0
  return (
    <button
      type="button"
      onClick={onSelect}
      aria-pressed={selected}
      className={`flex w-full min-w-0 flex-col gap-2 rounded-lg border p-2 text-left transition-colors hover:bg-accent ${
        selected ? "border-primary bg-accent" : ""
      }`}
    >
      <div className="flex w-full items-center gap-3">
        {item.cover ? (
          <img
            src={item.cover}
            alt=""
            width={48}
            height={48}
            loading="lazy"
            className="size-12 shrink-0 rounded-md object-cover"
          />
        ) : (
          <div className="size-12 shrink-0 rounded-md bg-muted" />
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          {/* 商品名完整显示、自动换行（很长的英文 / 数字串也能断开） */}
          <span className="text-sm font-medium wrap-anywhere">{item.name}</span>
          <span className="text-xs text-muted-foreground tabular-nums">
            {skus.length > 0
              ? `${skus.length} 个规格 · 库存 ${item.stock}${item.sales ? ` · 已售 ${item.sales}` : ""}`
              : `¥${formatWorkshopFen(item.price)}${
                  item.discount_price > 0 && item.discount_price !== item.price
                    ? ` · 优惠 ¥${formatWorkshopFen(item.discount_price)}`
                    : ""
                } · 库存 ${item.stock} · ${item.sku_count} 个规格`}
          </span>
        </div>
        <div className="flex shrink-0 flex-col items-end gap-1">
          <div className="flex gap-1">
            {boundCount > 0 && (
              <Badge variant="secondary">
                已绑 {boundCount}/{skus.length}
              </Badge>
            )}
            <Badge variant={item.on_sale ? "secondary" : "outline"}>
              {item.status_text || (item.on_sale ? "在售" : "不可售")}
            </Badge>
          </div>
          <span className="text-xs text-muted-foreground tabular-nums">
            {item.item_id}
          </span>
        </div>
      </div>
      {skus.length > 0 && (
        <div className="flex flex-wrap gap-1.5 pl-[60px]">
          {skus.map((s) => {
            const bound = boundSkuIDs?.has(s.sku_id)
            return (
              <span
                key={s.sku_id}
                title={`${s.label} · 规格 ${s.sku_id}`}
                className={`inline-flex max-w-full flex-wrap items-center gap-x-1.5 rounded-md border px-2 py-0.5 text-xs tabular-nums ${
                  bound
                    ? "border-primary/40 bg-primary/10 text-foreground"
                    : "bg-background text-muted-foreground"
                }`}
              >
                <span className="min-w-0 font-medium wrap-anywhere text-foreground">
                  {workshopSkuShortLabel(s)}
                </span>
                {workshopPriceText(s.price, s.discount_price)}
                <span>· 库存 {s.stock}</span>
                {s.sold_count > 0 && <span>· 已售 {s.sold_count}</span>}
                {bound && <span className="text-primary">· 已绑定</span>}
              </span>
            )
          })}
        </div>
      )}
    </button>
  )
}
