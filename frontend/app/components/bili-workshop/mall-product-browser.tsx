import * as React from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, SearchIcon } from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { workshopApi } from "~/lib/api/bili-workshop"
import { merchantApi, productApi, type Product } from "~/lib/api/mall"

const PAGE = 20

const STATUS_LABEL: Record<Product["status"], string> = {
  listed: "已上架",
  draft: "草稿",
  delisted: "已下架",
  pending_review: "审核中",
}

function useDebounced<T>(value: T, ms: number) {
  const [v, setV] = React.useState(value)
  React.useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

/** 每个商城商品已有的B站绑定数（规格数 / 店铺数），按商品与商城店铺汇总。 */
function useBindingCounts() {
  const q = useQuery({
    queryKey: ["bili-workshop", "admin", "binding-counts"],
    queryFn: () => workshopApi.adminBindingCounts(),
    retry: false,
  })
  return React.useMemo(() => {
    const byProduct = new Map<number, { bindings: number; accounts: number }>()
    const byMerchant = new Map<number, number>()
    for (const c of q.data ?? []) {
      byProduct.set(c.product_id, {
        bindings: c.bindings,
        accounts: c.accounts,
      })
      byMerchant.set(c.merchant_id, (byMerchant.get(c.merchant_id) ?? 0) + 1)
    }
    return { byProduct, byMerchant }
  }, [q.data])
}

/**
 * MallProductBrowser 超管挑一个商城商品来做B站绑定：列出全部商城店铺，展开即看到店铺的全部商品（分页），
 * 也可以跨店铺按名称 / 编码搜索。已有B站绑定的商品标出绑定数。
 */
export function MallProductBrowser({
  selectedID,
  onSelect,
}: {
  selectedID: number
  onSelect: (p: Product, merchantName: string) => void
}) {
  const [keyword, setKeyword] = React.useState("")
  const search = useDebounced(keyword.trim(), 300)
  const [expanded, setExpanded] = React.useState<Set<number>>(new Set())
  const merchants = useQuery({
    queryKey: ["bili-workshop", "admin", "merchants"],
    queryFn: () => merchantApi.adminList({ page: 1, size: 200 }),
  })
  const counts = useBindingCounts()
  const merchantName = React.useMemo(() => {
    const m = new Map<number, string>()
    for (const x of merchants.data?.items ?? []) m.set(x.id, x.name)
    return m
  }, [merchants.data])
  const list = merchants.data?.items ?? []
  const allOpen = list.length > 0 && list.every((m) => expanded.has(m.id))

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[240px] flex-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            className="pl-9"
            value={keyword}
            placeholder="在全部商城店铺里搜索商品名称或编码"
            onChange={(e) => setKeyword(e.target.value)}
          />
        </div>
        {!search && list.length > 0 && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() =>
              setExpanded(allOpen ? new Set() : new Set(list.map((m) => m.id)))
            }
          >
            {allOpen ? "全部收起" : "全部展开"}
          </Button>
        )}
      </div>

      {search ? (
        <ProductList
          query={{ q: search }}
          selectedID={selectedID}
          counts={counts.byProduct}
          merchantName={merchantName}
          showMerchant
          onSelect={onSelect}
        />
      ) : merchants.isPending ? (
        <div className="flex flex-col gap-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-12 w-full rounded-lg" />
          ))}
        </div>
      ) : merchants.error ? (
        <p role="alert" className="text-sm text-destructive">
          {merchants.error.message}
        </p>
      ) : list.length === 0 ? (
        <p className="text-sm text-muted-foreground">还没有商城店铺。</p>
      ) : (
        <div className="flex flex-col divide-y rounded-lg border">
          {list.map((m) => {
            const open = expanded.has(m.id)
            const bound = counts.byMerchant.get(m.id) ?? 0
            return (
              <div key={m.id}>
                <button
                  type="button"
                  aria-expanded={open}
                  onClick={() =>
                    setExpanded((s) => {
                      const next = new Set(s)
                      if (next.has(m.id)) next.delete(m.id)
                      else next.add(m.id)
                      return next
                    })
                  }
                  className="flex w-full items-center gap-3 px-3 py-2.5 text-left text-sm hover:bg-accent/60"
                >
                  <ChevronRightIcon
                    className={`size-4 shrink-0 text-muted-foreground transition-transform ${open ? "rotate-90" : ""}`}
                  />
                  {m.logo_url ? (
                    <img
                      src={m.logo_url}
                      alt=""
                      width={28}
                      height={28}
                      className="size-7 shrink-0 rounded-md object-cover"
                    />
                  ) : (
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-muted text-xs">
                      {m.name.slice(0, 1)}
                    </span>
                  )}
                  <span className="min-w-0 flex-1 truncate font-medium">
                    {m.name}
                    <span className="ml-2 text-xs font-normal text-muted-foreground">
                      {m.code}
                    </span>
                  </span>
                  {!m.is_enabled && <Badge variant="outline">已停用</Badge>}
                  {bound > 0 && (
                    <Badge variant="secondary">{bound} 件商品已绑定B站</Badge>
                  )}
                </button>
                {open && (
                  <div className="border-t bg-muted/20 px-3 py-2">
                    <ProductList
                      query={{ merchant_id: m.id }}
                      selectedID={selectedID}
                      counts={counts.byProduct}
                      merchantName={merchantName}
                      onSelect={onSelect}
                    />
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

function ProductList({
  query: base,
  selectedID,
  counts,
  merchantName,
  showMerchant,
  onSelect,
}: {
  query: { q?: string; merchant_id?: number }
  selectedID: number
  counts: Map<number, { bindings: number; accounts: number }>
  merchantName: Map<number, string>
  showMerchant?: boolean
  onSelect: (p: Product, merchantName: string) => void
}) {
  const [page, setPage] = React.useState(1)
  React.useEffect(() => setPage(1), [base.q, base.merchant_id])
  const q = useQuery({
    queryKey: ["bili-workshop", "admin", "mall-products", base, page],
    queryFn: () => productApi.adminList({ ...base, page, size: PAGE }),
    placeholderData: keepPreviousData,
  })
  if (q.isPending)
    return <p className="py-2 text-sm text-muted-foreground">正在读取商品…</p>
  if (q.error)
    return (
      <p role="alert" className="py-2 text-sm text-destructive">
        {q.error.message}
      </p>
    )
  const items = q.data.items
  const pages = Math.max(1, Math.ceil(q.data.total / PAGE))
  if (items.length === 0)
    return (
      <p className="py-2 text-sm text-muted-foreground">
        {base.q ? "没有匹配的商品" : "这家店铺还没有商品"}
      </p>
    )
  return (
    <div
      className={`flex flex-col gap-1.5 transition-opacity ${q.isFetching ? "opacity-60" : ""}`}
    >
      {items.map((p) => {
        const c = counts.get(p.id)
        const selected = p.id === selectedID
        const shop = merchantName.get(p.merchant_id) ?? `店铺 #${p.merchant_id}`
        return (
          <button
            key={p.id}
            type="button"
            aria-pressed={selected}
            onClick={() => onSelect(p, shop)}
            className={`flex items-center gap-3 rounded-lg border bg-background p-2 text-left transition-colors hover:bg-accent ${
              selected ? "border-primary bg-accent" : ""
            }`}
          >
            {p.cover_url ? (
              <img
                src={p.cover_url}
                alt=""
                width={40}
                height={40}
                loading="lazy"
                className="size-10 shrink-0 rounded-md object-cover"
              />
            ) : (
              <div className="size-10 shrink-0 rounded-md bg-muted" />
            )}
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm font-medium">{p.name}</p>
              <p className="truncate text-xs text-muted-foreground">
                {showMerchant ? `${shop} · ` : ""}
                {p.code}
              </p>
            </div>
            <div className="flex shrink-0 flex-wrap justify-end gap-1">
              {c && (
                <Badge variant="secondary">
                  已绑 {c.bindings} 个B站规格 · {c.accounts} 家店
                </Badge>
              )}
              <Badge variant="outline">
                {STATUS_LABEL[p.status] ?? p.status}
              </Badge>
              {p.is_hidden && <Badge variant="outline">不展示</Badge>}
            </div>
          </button>
        )
      })}
      {pages > 1 && (
        <div className="flex items-center justify-end gap-2 pt-1 text-xs">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={page <= 1 || q.isFetching}
            onClick={() => setPage((x) => x - 1)}
          >
            上一页
          </Button>
          <span className="text-muted-foreground tabular-nums">
            {page} / {pages} · 共 {q.data.total} 件
          </span>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={page >= pages || q.isFetching}
            onClick={() => setPage((x) => x + 1)}
          >
            下一页
          </Button>
        </div>
      )}
    </div>
  )
}
