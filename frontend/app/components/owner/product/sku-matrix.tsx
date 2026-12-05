import * as React from "react"
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query"
import { Loader2Icon, SaveIcon, SparklesIcon, Undo2Icon, WandSparklesIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "~/components/ui/select"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { ApiError } from "~/lib/api"
import {
  currencyApi,
  skuApi,
  specApi,
  SKU_REASON_LABEL,
  type BulkSkuResult,
  type Currency,
  type Sku,
  type SkuRowUpdate,
  type SkuVerdict,
  type SkuView,
  type SpecAxis,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

/**
 * SKU 表格：价格（选定币种）、库存、状态都能直接改，改完一起保存；每行显示能不能买、为什么买不了
 * （判定来自后端的上架清单，和买家实际能不能下单一致）。商品页和新建向导共用。
 */

export const SKU_STATUS_LABEL: Record<Sku["status"], string> = {
  active: "在售",
  hidden: "停售",
  sold_out: "售罄",
}

type Draft = { price?: string; stock?: string; status?: Sku["status"] }

const PRICE_RE = /^\d+(\.\d{1,2})?$/

/** 已启用的币种（按排序），以及 SKU 上用得最多的那个作为默认改价币种。 */
export function useCurrencies() {
  return useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
    staleTime: 60_000,
  })
}

function pickCurrency(currencies: Currency[], skus: SkuView[]): Currency | undefined {
  const sorted = [...currencies].sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
  const count = new Map<number, number>()
  for (const s of skus) for (const p of s.prices ?? []) if (p.is_enabled) count.set(p.currency_id, (count.get(p.currency_id) ?? 0) + 1)
  let best: Currency | undefined
  let bestN = 0
  for (const c of sorted) {
    const n = count.get(c.id) ?? 0
    if (n > bestN) {
      best = c
      bestN = n
    }
  }
  return best ?? sorted[0]
}

export function reportBulk(action: string, res: BulkSkuResult, skus: SkuView[]) {
  const ok = res.success?.length ?? 0
  const fail = res.failed?.length ?? 0
  if (fail === 0) {
    toast.success(`${action}完成：${ok} 个 SKU`)
    return
  }
  const codeOf = (id: number) => skus.find((s) => s.id === id)?.code ?? `#${id}`
  const lines = res.failed.slice(0, 8).map((f) => `${codeOf(f.sku_id)}：${f.reason}`)
  const more = res.failed.length > 8 ? `\n…还有 ${res.failed.length - 8} 个` : ""
  toast.error(`${action}部分失败：成功 ${ok} 个 / 失败 ${fail} 个`, {
    description: lines.join("\n") + more,
    duration: 8000,
  })
}

/** 每条规格轴的选项名（axisID → optionID → label）。 */
export function useOptionLabels(productID: number, axes: SpecAxis[]) {
  const queries = useQueries({
    queries: axes.map((a) => ({
      queryKey: queryKeys.specs.options(productID, a.id),
      queryFn: () => specApi.listOptions(productID, a.id),
      staleTime: 30_000,
    })),
  })
  return React.useMemo(() => {
    const map = new Map<number, Map<number, string>>()
    axes.forEach((axis, idx) => {
      const inner = new Map<number, string>()
      for (const o of queries[idx]?.data ?? []) inner.set(o.id, o.label)
      map.set(axis.id, inner)
    })
    return map
  }, [axes, queries])
}

export function SellableBadge({ verdict }: { verdict?: SkuVerdict }) {
  if (!verdict) return null
  if (verdict.sellable) {
    return (
      <Badge className="border-emerald-500/30 bg-emerald-500/15 px-1.5 py-0 text-[10px] text-emerald-700 dark:text-emerald-300">
        可购买
      </Badge>
    )
  }
  return (
    <span className="flex flex-wrap gap-1">
      {(verdict.reasons ?? []).map((r) => (
        <Badge
          key={r}
          variant="outline"
          className={cn(
            "px-1.5 py-0 text-[10px]",
            r === "spec" ? "border-destructive/60 text-destructive" : "border-amber-500/50 text-amber-700 dark:text-amber-400"
          )}
        >
          {SKU_REASON_LABEL[r]}
        </Badge>
      ))}
    </span>
  )
}

export function SkuMatrix({
  productID,
  axes,
  skus,
  verdicts,
  rowActions,
  renderBulkBar,
  compact,
}: {
  productID: number
  axes: SpecAxis[]
  skus: SkuView[]
  verdicts?: Map<number, SkuVerdict>
  /** 行尾的操作按钮（商品页：编辑、交付表单、多币种价格、删除…） */
  rowActions?: (sku: SkuView) => React.ReactNode
  /** 勾选后的批量操作条；不传时不显示勾选列 */
  renderBulkBar?: (args: { selectedIds: Set<number>; clear: () => void }) => React.ReactNode
  compact?: boolean
}) {
  const qc = useQueryClient()
  const optionLabel = useOptionLabels(productID, axes)
  const currenciesQuery = useCurrencies()
  const currencies = React.useMemo(
    () => [...(currenciesQuery.data ?? [])].sort((a, b) => a.sort_order - b.sort_order || a.id - b.id),
    [currenciesQuery.data]
  )
  const [currencyID, setCurrencyID] = React.useState<number | null>(null)
  const currency =
    currencies.find((c) => c.id === currencyID) ?? (currencies.length ? pickCurrency(currencies, skus) : undefined)

  const [drafts, setDrafts] = React.useState<Map<number, Draft>>(new Map())
  const [selected, setSelected] = React.useState<Set<number>>(new Set())
  React.useEffect(() => {
    // 列表刷新后丢掉已经不存在的 SKU 的草稿与勾选
    const exist = new Set(skus.map((s) => s.id))
    setDrafts((prev) => {
      let changed = false
      const next = new Map(prev)
      for (const id of prev.keys()) if (!exist.has(id)) (next.delete(id), (changed = true))
      return changed ? next : prev
    })
    setSelected((prev) => {
      const next = new Set([...prev].filter((id) => exist.has(id)))
      return next.size === prev.size ? prev : next
    })
  }, [skus])

  const priceOf = (s: SkuView) => s.prices?.find((p) => p.currency_id === currency?.id)
  const setDraft = (id: number, patch: Draft) =>
    setDrafts((prev) => {
      const next = new Map(prev)
      const merged = { ...(prev.get(id) ?? {}), ...patch }
      const s = skus.find((x) => x.id === id)
      // 改回原值时去掉这一项，脏标记就准确
      if (s) {
        const p = priceOf(s)
        if (merged.price !== undefined && p?.is_enabled && Number(merged.price) === Number(p.price)) delete merged.price
        if (merged.stock !== undefined && Number(merged.stock) === s.stock_total) delete merged.stock
        if (merged.status !== undefined && merged.status === s.status) delete merged.status
      }
      if (Object.keys(merged).length === 0) next.delete(id)
      else next.set(id, merged)
      return next
    })

  const invalid = React.useMemo(() => {
    const bad = new Set<number>()
    for (const [id, d] of drafts) {
      if (d.price !== undefined && !PRICE_RE.test(d.price.trim())) bad.add(id)
      if (d.stock !== undefined && !/^\d+$/.test(d.stock.trim())) bad.add(id)
    }
    return bad
  }, [drafts])

  const save = useMutation({
    mutationFn: () => {
      const rows: SkuRowUpdate[] = []
      for (const [id, d] of drafts) {
        const row: SkuRowUpdate = { sku_id: id }
        if (d.status) row.status = d.status
        if (d.stock !== undefined) row.stock_total = Number(d.stock)
        if (d.price !== undefined && currency) {
          const old = skus.find((s) => s.id === id)?.prices?.find((p) => p.currency_id === currency.id)
          row.prices = [
            {
              currency_code: currency.code,
              price: d.price.trim(),
              compare_at_price: old?.compare_at_price ?? undefined,
              is_enabled: true,
            },
          ]
        }
        rows.push(row)
      }
      return skuApi.bulkUpdate(productID, rows)
    },
    onSuccess: (res) => {
      reportBulk("保存", res, skus)
      const failed = new Set(res.failed.map((f) => f.sku_id))
      setDrafts((prev) => new Map([...prev].filter(([id]) => failed.has(id))))
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  // 统一填：把价格 / 库存填到全部（或已勾选的）SKU
  const [fillPrice, setFillPrice] = React.useState("")
  const [fillStock, setFillStock] = React.useState("")
  const applyFill = () => {
    const targets = selected.size > 0 ? skus.filter((s) => selected.has(s.id)) : skus
    for (const s of targets) {
      const patch: Draft = {}
      if (fillPrice.trim()) patch.price = fillPrice.trim()
      if (fillStock.trim()) patch.stock = fillStock.trim()
      setDraft(s.id, patch)
    }
  }

  const selectable = !!renderBulkBar
  const allSelected = skus.length > 0 && selected.size === skus.length
  const dirty = drafts.size

  if (skus.length === 0) return null
  return (
    <div className="flex flex-col gap-3">
      {selectable && selected.size > 0 ? renderBulkBar!({ selectedIds: selected, clear: () => setSelected(new Set()) }) : null}
      <div className="flex flex-wrap items-end gap-2 rounded-lg border bg-muted/30 px-3 py-2">
        <span className="mr-1 self-center text-xs text-muted-foreground">
          {selected.size > 0 ? `给已选的 ${selected.size} 个统一填：` : "给全部 SKU 统一填："}
        </span>
        <Input
          value={fillPrice}
          onChange={(e) => setFillPrice(e.target.value)}
          inputMode="decimal"
          placeholder={`价格${currency ? `（${currency.symbol || currency.code}）` : ""}`}
          className="h-8 w-32 tabular-nums"
          aria-label="统一价格"
        />
        <Input
          value={fillStock}
          onChange={(e) => setFillStock(e.target.value)}
          inputMode="numeric"
          placeholder="库存"
          className="h-8 w-24 tabular-nums"
          aria-label="统一库存"
        />
        <Button type="button" size="sm" variant="outline" className="h-8" onClick={applyFill} disabled={!fillPrice.trim() && !fillStock.trim()}>
          <WandSparklesIcon /> 填入
        </Button>
        {currencies.length > 1 ? (
          <label className="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground">
            改价币种
            <Select value={String(currency?.id ?? "")} onValueChange={(v) => setCurrencyID(Number(v))}>
              <SelectTrigger size="sm" className="h-8 w-28 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {currencies.map((c) => (
                  <SelectItem key={c.id} value={String(c.id)}>
                    {c.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </label>
        ) : null}
      </div>
      <div className="overflow-x-auto rounded-lg border" data-anchor="sku-table">
        <table className="w-full min-w-[640px] text-sm">
          <thead className="bg-muted/50">
            <tr className="text-left">
              {selectable ? (
                <th className="w-10 px-3 py-2">
                  <Checkbox nativeButton
                    checked={allSelected}
                    indeterminate={selected.size > 0 && !allSelected}
                    onCheckedChange={() => setSelected(allSelected ? new Set() : new Set(skus.map((s) => s.id)))}
                    aria-label="全选 SKU"
                  />
                </th>
              ) : null}
              <th className="px-3 py-2 font-medium">{axes.length ? "规格" : "SKU"}</th>
              <th className="w-36 px-3 py-2 font-medium">
                价格{currency ? <span className="ml-1 font-normal text-muted-foreground">{currency.code}</span> : null}
              </th>
              <th className="w-28 px-3 py-2 font-medium">库存</th>
              <th className="w-28 px-3 py-2 font-medium">状态</th>
              <th className="px-3 py-2 font-medium">能否购买</th>
              {rowActions ? <th className="w-px px-3 py-2" /> : null}
            </tr>
          </thead>
          <tbody>
            {skus.map((s) => {
              const d = drafts.get(s.id) ?? {}
              const p = priceOf(s)
              const verdict = verdicts?.get(s.id)
              const labels = axes
                .map((a) => {
                  const oid = s.options?.find((o) => o.axis_id === a.id)?.option_id
                  return oid != null ? optionLabel.get(a.id)?.get(oid) : null
                })
                .filter(Boolean) as string[]
              const otherPrices = (s.prices ?? []).filter((x) => x.currency_id !== currency?.id && x.is_enabled).length
              const isDirty = drafts.has(s.id)
              const isBad = invalid.has(s.id)
              return (
                <tr
                  key={s.id}
                  className={cn(
                    "border-t transition-colors",
                    selected.has(s.id) && "bg-primary/5",
                    isDirty && "bg-amber-500/5",
                    isBad && "bg-destructive/5"
                  )}
                >
                  {selectable ? (
                    <td className="px-3 py-2">
                      <Checkbox nativeButton
                        checked={selected.has(s.id)}
                        onCheckedChange={() =>
                          setSelected((prev) => {
                            const next = new Set(prev)
                            if (next.has(s.id)) next.delete(s.id)
                            else next.add(s.id)
                            return next
                          })
                        }
                        aria-label={`选择 ${s.code}`}
                      />
                    </td>
                  ) : null}
                  <td className="px-3 py-2">
                    <div className="flex flex-col">
                      <span className="font-medium">{labels.length ? labels.join(" / ") : axes.length ? "规格不完整" : "默认规格"}</span>
                      {!compact ? <span className="font-mono text-[11px] text-muted-foreground">{s.code}</span> : null}
                    </div>
                  </td>
                  <td className="px-3 py-2">
                    <div className="relative">
                      <span className="pointer-events-none absolute top-1/2 left-2 -translate-y-1/2 text-xs text-muted-foreground">
                        {currency?.symbol || ""}
                      </span>
                      <Input
                        value={d.price ?? (p?.is_enabled ? p.price : "")}
                        onChange={(e) => setDraft(s.id, { price: e.target.value })}
                        inputMode="decimal"
                        placeholder={p && !p.is_enabled ? `${p.price}（停用）` : "未定价"}
                        aria-label={`${s.code} 价格`}
                        aria-invalid={d.price !== undefined && !PRICE_RE.test(d.price.trim())}
                        className={cn("h-8 tabular-nums", currency?.symbol ? "pl-6" : "", d.price !== undefined && "border-amber-500/60")}
                      />
                    </div>
                    {otherPrices > 0 ? <span className="text-[10px] text-muted-foreground">另有 {otherPrices} 个币种的价格</span> : null}
                  </td>
                  <td className="px-3 py-2">
                    <Input
                      value={d.stock ?? String(s.stock_total)}
                      onChange={(e) => setDraft(s.id, { stock: e.target.value })}
                      inputMode="numeric"
                      aria-label={`${s.code} 库存`}
                      aria-invalid={d.stock !== undefined && !/^\d+$/.test(d.stock.trim())}
                      className={cn("h-8 tabular-nums", d.stock !== undefined && "border-amber-500/60")}
                    />
                    {s.stock_reserved > 0 ? (
                      <span className="text-[10px] text-muted-foreground">已被订单占用 {s.stock_reserved}</span>
                    ) : null}
                  </td>
                  <td className="px-3 py-2">
                    <Select value={d.status ?? s.status} onValueChange={(v) => setDraft(s.id, { status: v as Sku["status"] })}>
                      <SelectTrigger size="sm" className={cn("h-8 w-24 text-xs", d.status && "border-amber-500/60")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="active">在售</SelectItem>
                        <SelectItem value="hidden">停售</SelectItem>
                        <SelectItem value="sold_out">售罄</SelectItem>
                      </SelectContent>
                    </Select>
                  </td>
                  <td className="px-3 py-2">
                    <SellableBadge verdict={verdict} />
                  </td>
                  {rowActions ? <td className="px-2 py-2 text-right whitespace-nowrap">{rowActions(s)}</td> : null}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {dirty > 0 ? (
        <div className="sticky bottom-3 z-10 flex flex-wrap items-center gap-2 rounded-xl border bg-background/95 px-3 py-2 shadow-lg backdrop-blur supports-[backdrop-filter]:bg-background/80">
          <span className="text-sm tabular-nums">
            改了 <span className="font-semibold">{dirty}</span> 个 SKU
            {invalid.size > 0 ? <span className="ml-2 text-destructive">有 {invalid.size} 个填写不正确（价格最多两位小数，库存为整数）</span> : null}
          </span>
          <div className="ml-auto flex gap-2">
            <Button type="button" size="sm" variant="ghost" onClick={() => setDrafts(new Map())} disabled={save.isPending}>
              <Undo2Icon /> 撤销
            </Button>
            <Button type="button" size="sm" onClick={() => save.mutate()} disabled={save.isPending || invalid.size > 0}>
              {save.isPending ? <Loader2Icon className="animate-spin" /> : <SaveIcon />}
              保存修改
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  )
}

/**
 * 「生成 SKU」：按规格组合补上缺的 SKU（没有规格时建一个默认 SKU），可以直接给价格、库存并开售，
 * 不用生成后再逐个改价、改库存、开售。
 */
export function GenerateSkusDialog({
  productID,
  open,
  onOpenChange,
  hasAxes,
  onDone,
}: {
  productID: number
  open: boolean
  onOpenChange: (open: boolean) => void
  hasAxes: boolean
  onDone?: (created: number) => void
}) {
  const qc = useQueryClient()
  const currenciesQuery = useCurrencies()
  const currencies = React.useMemo(
    () => [...(currenciesQuery.data ?? [])].sort((a, b) => a.sort_order - b.sort_order || a.id - b.id),
    [currenciesQuery.data]
  )
  const [currencyCode, setCurrencyCode] = React.useState("")
  const [price, setPrice] = React.useState("")
  const [stock, setStock] = React.useState("100")
  const [active, setActive] = React.useState(true)
  React.useEffect(() => {
    if (!currencyCode && currencies[0]) setCurrencyCode(currencies[0].code)
  }, [currencies, currencyCode])
  const preview = useQuery({
    queryKey: ["skus", "generate-preview", productID],
    queryFn: () => skuApi.rebuild(productID, { dry_run: true }),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  })
  const run = useMutation({
    mutationFn: () =>
      skuApi.rebuild(productID, {
        defaults: {
          status: active ? "active" : "hidden",
          stock_total: Number(stock || 0),
          prices: price.trim() ? [{ currency_code: currencyCode, price: price.trim() }] : [],
        },
      }),
    onSuccess: (r) => {
      toast.success(r.created > 0 ? `已生成 ${r.created} 个 SKU` : "没有需要新建的 SKU")
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
      onOpenChange(false)
      onDone?.(r.created)
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "生成失败"),
  })
  const priceOK = !price.trim() || PRICE_RE.test(price.trim())
  const stockOK = /^\d+$/.test(stock.trim())
  const would = preview.data?.would_create ?? 0
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{hasAxes ? "生成缺少的 SKU" : "创建默认 SKU"}</DialogTitle>
          <DialogDescription>
            {hasAxes
              ? "按规格的每种组合补上还没有的 SKU，已有的 SKU 不会被改动。"
              : "商品只有一种规格时，建一个默认 SKU 就能卖。有颜色、尺码等多种规格时，先在上方添加规格。"}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <div className="rounded-lg bg-muted/50 px-3 py-2 text-sm">
            {preview.isPending ? (
              <span className="flex items-center gap-2 text-muted-foreground">
                <Loader2Icon className="size-4 animate-spin" /> 计算中…
              </span>
            ) : preview.error ? (
              <span className="text-destructive">{preview.error instanceof ApiError ? preview.error.message : "无法预览"}</span>
            ) : (
              <span>
                将新建 <span className="font-semibold tabular-nums">{would}</span> 个 SKU
                {preview.data && preview.data.skipped > 0 ? (
                  <span className="text-muted-foreground">（已有 {preview.data.skipped} 个，保持不变）</span>
                ) : null}
              </span>
            )}
          </div>
          <div className="grid grid-cols-[auto_1fr] items-center gap-x-3 gap-y-3 text-sm">
            <span className="text-muted-foreground">价格</span>
            <div className="flex gap-2">
              {currencies.length > 1 ? (
                <Select value={currencyCode} onValueChange={setCurrencyCode}>
                  <SelectTrigger className="w-28">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {currencies.map((c) => (
                      <SelectItem key={c.id} value={c.code}>
                        {c.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              ) : null}
              <Input
                value={price}
                onChange={(e) => setPrice(e.target.value)}
                inputMode="decimal"
                placeholder="如 19.9（之后每个 SKU 还能单独改）"
                aria-invalid={!priceOK}
                className="tabular-nums"
              />
            </div>
            <span className="text-muted-foreground">库存</span>
            <Input value={stock} onChange={(e) => setStock(e.target.value)} inputMode="numeric" aria-invalid={!stockOK} className="w-32 tabular-nums" />
            <span className="text-muted-foreground">状态</span>
            <label className="flex items-center gap-2">
              <input type="checkbox" className="size-4 accent-primary" checked={active} onChange={(e) => setActive(e.target.checked)} />
              生成后直接在售
            </label>
          </div>
          {!price.trim() ? (
            <p className="text-xs text-amber-700 dark:text-amber-400">没填价格的 SKU 买家买不了，之后要在表格里补上。</p>
          ) : null}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button onClick={() => run.mutate()} disabled={run.isPending || !priceOK || !stockOK || would === 0}>
            {run.isPending ? <Loader2Icon className="animate-spin" /> : <SparklesIcon />}
            生成
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
