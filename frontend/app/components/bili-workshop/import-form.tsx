import * as React from "react"
import { useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Checkbox } from "~/components/ui/checkbox"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { CategoryTreeSelect } from "~/components/category-tree-select"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { AnimatedText } from "~/components/animated-text"
import {
  WorkshopItemPicker,
  workshopPriceText,
} from "~/components/bili-workshop/item-picker"
import { ApiError } from "~/lib/api"
import { currencyApi } from "~/lib/api/mall"
import {
  formatWorkshopFen,
  workshopApi,
  type WorkshopSource,
} from "~/lib/api/bili-workshop"
import { queryKeys } from "~/lib/query-keys"

const SOURCES: { source: WorkshopSource; label: string; note: string }[] = [
  {
    source: "workshop",
    label: "工坊",
    note: "从B站工坊商品目录导入，简介、主图、详情图最完整。",
  },
  {
    source: "shop",
    label: "小店",
    note: "从小店商家后台的商品列表导入：规格、价格、粉丝价、库存按小店；同一商品在工坊也读得到时，会补上工坊的简介与详情图。需要店铺已用小店商家账号登录。",
  },
]
// 记住上次选的来源（只是便利，读写失败就用默认值）。
const SOURCE_KEY = "bili-workshop-import-source"
function loadSource(): WorkshopSource {
  try {
    return localStorage.getItem(SOURCE_KEY) === "shop" ? "shop" : "workshop"
  } catch {
    return "workshop"
  }
}

/**
 * WorkshopImportForm 从B站工坊/小店商品一键创建商城草稿商品。
 * 价格、规格、库存、图片、简介由后端在单个事务里落库；图片默认转存到本地文件库。
 */
export function WorkshopImportForm({
  merchantID,
  onDone,
}: {
  merchantID: number
  onDone: () => void
}) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [source, setSourceState] = React.useState<WorkshopSource>(loadSource)
  const [itemID, setItemID] = React.useState("")
  const [name, setName] = React.useState("")
  const [categoryId, setCategoryId] = React.useState<number | null>(null)
  const [productType, setProductType] = React.useState<"physical" | "virtual">(
    "physical"
  )
  const [currencyCode, setCurrencyCode] = React.useState("")
  const [priceSource, setPriceSource] = React.useState<"origin" | "discount">(
    "origin"
  )
  const [priceRate, setPriceRate] = React.useState("1")
  const [skuStatus, setSkuStatus] = React.useState<"active" | "hidden">(
    "hidden"
  )
  const [syncStock, setSyncStock] = React.useState(true)
  const [syncImages, setSyncImages] = React.useState(true)
  const [syncDetail, setSyncDetail] = React.useState(true)
  const [autoBind, setAutoBind] = React.useState(true)
  const [error, setError] = React.useState<string | null>(null)

  const account = useQuery({
    queryKey: ["bili-workshop", "account", merchantID],
    queryFn: () => workshopApi.account(merchantID),
    retry: false,
  })
  const currencies = useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
  })
  React.useEffect(() => {
    if (!currencyCode && currencies.data?.length)
      setCurrencyCode(currencies.data[0].code)
  }, [currencies.data, currencyCode])

  const setSource = (v: WorkshopSource) => {
    if (v === source) return
    setSourceState(v)
    setItemID("")
    setError(null)
    try {
      localStorage.setItem(SOURCE_KEY, v)
    } catch {
      // 无痕模式等场景写不进去，忽略
    }
  }
  const shop = source === "shop"
  const sourceLabel = shop ? "小店" : "工坊"

  const preview = useQuery({
    queryKey: ["bili-workshop", "import-preview", merchantID, source, itemID],
    queryFn: () => workshopApi.importPreview(merchantID, itemID, source),
    enabled: !!itemID && (account.data?.connected ?? false),
    retry: false,
  })
  // 选中商品后把B站的名称填进表单，用户仍可改；商品编码由后端生成。
  React.useEffect(() => {
    if (!preview.data) return
    setName(preview.data.detail.name)
  }, [preview.data])

  const run = useMutation({
    mutationFn: () =>
      workshopApi.importItem(merchantID, {
        item_id: itemID,
        source,
        name: name.trim(),
        category_id: categoryId,
        product_type: productType,
        currency_code: currencyCode,
        price_source: priceSource,
        price_rate: priceRate.trim() || "1",
        sku_status: skuStatus,
        sync_stock: syncStock,
        sync_images: syncImages,
        sync_detail: syncDetail,
        auto_bind: autoBind,
      }),
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      qc.invalidateQueries({ queryKey: ["bili-workshop"] })
      toast.success(
        `已导入 ${res.product_code}：${res.sku_count} 个 SKU、${res.media_count} 张图${
          res.bound_count ? `、${res.bound_count} 条兑换绑定` : ""
        }`
      )
      res.warnings.forEach((w) => toast.warning(w))
      onDone()
      navigate(`/owner/mall/products/${res.product_id}`)
    },
    onError: (e: Error) =>
      setError(e instanceof ApiError ? e.message : "导入失败"),
  })

  const detail = preview.data?.detail
  const alreadyBound = new Set(preview.data?.bound_sku_ids ?? [])
  const connected = account.data?.connected ?? false

  return (
    <form
      id="workshop-import-form"
      className="flex flex-col gap-6"
      onSubmit={(e) => {
        e.preventDefault()
        setError(null)
        if (!itemID) {
          setError(`请先选择一个B站${sourceLabel}商品`)
          return
        }
        if (!currencyCode) {
          setError("请选择定价币种")
          return
        }
        run.mutate()
      }}
    >
      <section className="flex flex-col gap-3">
        <div
          role="tablist"
          aria-label="导入来源"
          className="inline-flex w-fit rounded-lg bg-muted p-1"
        >
          {SOURCES.map((s) => (
            <button
              key={s.source}
              type="button"
              role="tab"
              aria-selected={source === s.source}
              onClick={() => setSource(s.source)}
              className={`rounded-md px-4 py-1.5 text-sm font-medium transition-colors ${
                source === s.source
                  ? "bg-background text-foreground shadow-sm"
                  : "text-muted-foreground hover:text-foreground"
              }`}
            >
              从{s.label}导入
            </button>
          ))}
        </div>
        <h3 className="text-sm font-medium">
          1. 选择要导入的{sourceLabel}商品
        </h3>
        <p className="text-sm text-muted-foreground">
          {SOURCES.find((s) => s.source === source)?.note}
        </p>
        {account.isPending ? (
          <p className="text-sm text-muted-foreground">正在读取B站账号…</p>
        ) : (
          <WorkshopItemPicker
            key={source}
            merchantID={merchantID}
            source={source}
            selectedItemID={itemID}
            disabled={!connected}
            onSelect={(item) => setItemID(item.item_id)}
          />
        )}
      </section>

      {itemID && (
        <section className="flex flex-col gap-3">
          <h3 className="text-sm font-medium">2. 确认同步内容</h3>
          {preview.isPending ? (
            <p className="text-sm text-muted-foreground">正在读取商品详情…</p>
          ) : preview.error ? (
            <p role="alert" className="text-sm text-destructive">
              {preview.error.message}
            </p>
          ) : detail ? (
            <div className="flex flex-col gap-3 rounded-lg border p-3 text-sm">
              <div className="flex gap-3">
                {detail.cover ? (
                  <img
                    src={detail.cover}
                    alt=""
                    width={64}
                    height={64}
                    className="size-16 shrink-0 rounded-md object-cover"
                  />
                ) : null}
                <div className="min-w-0 flex-1">
                  <p className="font-medium wrap-anywhere">{detail.name}</p>
                  <p className="text-muted-foreground tabular-nums">
                    {shop
                      ? shopPriceRange(detail.skus.map((k) => k.price))
                      : `¥${formatWorkshopFen(detail.price)}${
                          detail.discount_price > 0 &&
                          detail.discount_price !== detail.price
                            ? ` · 优惠 ¥${formatWorkshopFen(detail.discount_price)}`
                            : ""
                        }`}
                    {` · 总库存 ${detail.stock}`}
                    {detail.sale_num ? ` · ${detail.sale_num}` : ""}
                  </p>
                  <p className="text-muted-foreground">
                    {detail.skus.length} 个规格 · {detail.main_images.length}{" "}
                    张主图 · {detail.detail_images.length} 张详情图
                    {detail.comment_count > 0
                      ? ` · ${detail.comment_count} 条B站评价（评价不导入）`
                      : ""}
                  </p>
                  {shop && !detail.description && (
                    <p className="text-xs text-muted-foreground">
                      工坊里读不到这个商品，简介与详情图需要导入后手动补充。
                    </p>
                  )}
                </div>
              </div>
              <ul className="grid gap-1">
                {detail.skus.map((sku) => (
                  <li
                    key={sku.sku_id}
                    className="flex flex-wrap items-center gap-2 tabular-nums"
                  >
                    <span className="min-w-0 wrap-anywhere">{sku.label}</span>
                    <span className="text-muted-foreground">
                      {shop
                        ? workshopPriceText(sku.price, sku.discount_price)
                        : `¥${formatWorkshopFen(sku.price)}`}{" "}
                      · 库存 {sku.stock}
                    </span>
                    {alreadyBound.has(sku.sku_id) && (
                      <Badge variant="outline">已被其它商品绑定</Badge>
                    )}
                  </li>
                ))}
              </ul>
              {autoBind && alreadyBound.size > 0 && (
                <p className="text-destructive">
                  存在已被绑定的规格，自动绑定会失败；请先解除旧绑定或关闭「自动建立兑换绑定」。
                </p>
              )}
            </div>
          ) : null}
        </section>
      )}

      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="wi-name">商品名</FieldLabel>
          <Input
            id="wi-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="留空用B站商品名"
          />
        </Field>
        <Field>
          <FieldLabel>分类</FieldLabel>
          <CategoryTreeSelect
            value={categoryId}
            onChange={setCategoryId}
            includeDisabled
            forProduct
          />
        </Field>
        <Field>
          <FieldLabel>商品类型</FieldLabel>
          <Select
            value={productType}
            onValueChange={(v) => setProductType(v as "physical" | "virtual")}
          >
            <SelectTrigger aria-label="商品类型" className="h-10 w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="physical">实体商品</SelectItem>
              <SelectItem value="virtual">虚拟商品</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel>定价币种</FieldLabel>
          {/* Radix Select 不接受 value=""，未选中时传 undefined 以显示占位 */}
          <Select
            value={currencyCode || undefined}
            onValueChange={setCurrencyCode}
          >
            <SelectTrigger aria-label="定价币种" className="h-10 w-full">
              <SelectValue placeholder="请选择币种" />
            </SelectTrigger>
            <SelectContent>
              {(currencies.data ?? []).map((c) => (
                <SelectItem key={c.id} value={c.code}>
                  {c.name}（{c.code}）
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel>取价</FieldLabel>
          <Select
            value={priceSource}
            onValueChange={(v) => setPriceSource(v as "origin" | "discount")}
          >
            <SelectTrigger aria-label="取价" className="h-10 w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="origin">B站原价</SelectItem>
              <SelectItem value="discount">
                {shop
                  ? "小店粉丝价（无粉丝价时用原价）"
                  : "B站优惠价（无优惠时用原价）"}
              </SelectItem>
            </SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel htmlFor="wi-rate">价格倍率</FieldLabel>
          <Input
            id="wi-rate"
            value={priceRate}
            onChange={(e) => setPriceRate(e.target.value)}
            inputMode="decimal"
            placeholder="1"
          />
          <FieldDescription>
            商城价 = B站价（元）× 倍率。例如 ¥198 × 10 = 1980 积分。
            {detail && currencyCode
              ? ` 当前首个规格约为 ${(
                  ((priceSource === "discount" && detail.skus[0].discount_price
                    ? detail.skus[0].discount_price
                    : detail.skus[0].price) /
                    100) *
                  (Number(priceRate) || 0)
                ).toFixed(2)} ${currencyCode}`
              : ""}
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel>导入后的 SKU 状态</FieldLabel>
          <Select
            value={skuStatus}
            onValueChange={(v) => setSkuStatus(v as "active" | "hidden")}
          >
            <SelectTrigger
              aria-label="导入后的 SKU 状态"
              className="h-10 w-full"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="hidden">隐藏（先核对再上架）</SelectItem>
              <SelectItem value="active">直接可售</SelectItem>
            </SelectContent>
          </Select>
          <FieldDescription>商品本身始终以草稿创建。</FieldDescription>
        </Field>
      </FieldGroup>

      <div className="flex flex-col gap-3">
        <ImportToggle
          id="wi-stock"
          checked={syncStock}
          onChange={setSyncStock}
          label="同步库存"
          hint="用B站店主视角的可用库存填 stock_total"
        />
        <ImportToggle
          id="wi-images"
          checked={syncImages}
          onChange={setSyncImages}
          label="同步图片"
          hint="封面与主图转存到本地文件库，失败时回退B站外链"
        />
        <ImportToggle
          id="wi-detail"
          checked={syncDetail}
          onChange={setSyncDetail}
          label="同步简介与详情图"
          hint="写入商品详情与发货说明"
        />
        <ImportToggle
          id="wi-bind"
          checked={autoBind}
          onChange={setAutoBind}
          label="自动建立兑换绑定"
          hint={`导入后即可用这家店的B站${sourceLabel}订单号兑换该商品（按订单里的规格兑换对应规格）`}
        />
      </div>

      {error && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">
            {error}
          </FieldDescription>
        </Field>
      )}

      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={run.isPending}
        >
          取消
        </Button>
        <Button
          type="submit"
          form="workshop-import-form"
          disabled={run.isPending || !itemID || !connected}
        >
          <AnimatedText
            value={run.isPending ? "导入中..." : "导入并创建草稿"}
          />
        </Button>
      </RightPanelFooter>
    </form>
  )
}

/** 小店各规格价差很大（如 ¥0.01 体验款与 ¥198 年卡），摘要只给价格区间，粉丝价看下面的规格列表。 */
function shopPriceRange(prices: number[]) {
  if (prices.length === 0) return "暂无规格"
  const lo = Math.min(...prices)
  const hi = Math.max(...prices)
  return lo === hi
    ? `¥${formatWorkshopFen(lo)}`
    : `¥${formatWorkshopFen(lo)} ~ ¥${formatWorkshopFen(hi)}`
}

function ImportToggle({
  id,
  checked,
  onChange,
  label,
  hint,
}: {
  id: string
  checked: boolean
  onChange: (v: boolean) => void
  label: string
  hint: string
}) {
  return (
    <label htmlFor={id} className="flex items-start gap-3 text-sm">
      <Checkbox
        id={id}
        checked={checked}
        onCheckedChange={(v) => onChange(v === true)}
      />
      <span className="flex flex-col gap-0.5">
        <span className="font-medium">{label}</span>
        <span className="text-muted-foreground">{hint}</span>
      </span>
    </label>
  )
}
