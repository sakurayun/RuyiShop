import * as React from "react"
import { Link, useNavigate, useParams, useSearchParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CheckIcon,
  ExternalLinkIcon,
  Layers3Icon,
  Loader2Icon,
  PackageCheckIcon,
  PlusIcon,
  SparklesIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "~/components/ui/field"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "~/components/ui/select"
import { CategoryTreeSelect } from "~/components/category-tree-select"
import { FileUploaderUrl } from "~/components/upload/file-uploader-url"
import { RichTextEditor } from "~/components/rich-text-editor"
import {
  ListingDialog,
  ReadinessList,
  useReadiness,
} from "~/components/owner/product/listing-checklist"
import { GenerateSkusDialog, SkuMatrix, useCurrencies } from "~/components/owner/product/sku-matrix"
import { KIND_DELIVERY_HINT, productKindOf, type ProductKind } from "~/components/owner/product/product-kind"
import { ApiError } from "~/lib/api"
import { useAuth } from "~/lib/auth"
import {
  categoryApi,
  productApi,
  skuApi,
  specApi,
  type Product,
  type ProductReadiness,
  type ReadinessItem,
  type SpecAxis,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"
import { cn } from "~/lib/utils"

/**
 * 新建商品向导：① 基本信息 → ② 规格与价格 → ③ 交付 → ④ 检查并上架。
 * 第一步「下一步」就建好草稿（之后刷新页面也能接着做），每一步都可以「稍后再说」去商品页。
 * 商品页（mall-product-detail）是完整的编辑页；向导只放上架必需的东西，复杂设置给出跳转。
 */

const STEPS = [
  { key: 1, label: "基本信息" },
  { key: 2, label: "规格与价格" },
  { key: 3, label: "交付" },
  { key: 4, label: "检查并上架" },
] as const

const SECTION_STEP: Record<string, number> = { basic: 1, specs: 2, delivery: 3 }

export default function MallProductSetupPage() {
  const { id } = useParams()
  const productID = id ? Number(id) : 0
  const [params, setParams] = useSearchParams()
  const step = Math.min(4, Math.max(1, Number(params.get("step")) || (productID ? 2 : 1)))
  const setStep = (n: number) => {
    const next = new URLSearchParams(params)
    next.set("step", String(n))
    setParams(next, { replace: true })
    window.scrollTo({ top: 0, behavior: "smooth" })
  }
  const productQuery = useQuery({
    queryKey: queryKeys.products.detail(productID),
    queryFn: () => productApi.adminGet(productID),
    enabled: productID > 0,
  })
  const catsQuery = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
  })
  const readiness = useReadiness(productID, productID > 0)
  const product = productQuery.data
  const kind = productKindOf(catsQuery.data, product?.category_id)

  if (productID && productQuery.isPending) {
    return (
      <div className="mx-auto flex w-full max-w-4xl flex-col gap-4 p-4 sm:p-6">
        <Skeleton className="h-8 w-56" />
        <Skeleton className="h-16 w-full" />
        <Skeleton className="h-96 w-full" />
      </div>
    )
  }
  if (productID && (productQuery.isError || !product)) {
    return (
      <div className="mx-auto flex w-full max-w-4xl flex-col gap-3 p-6">
        <Card className="p-6 text-center text-sm text-destructive">商品不存在或没有权限</Card>
        <Button variant="outline" asChild className="w-fit">
          <Link to="/owner/mall/products">返回商品列表</Link>
        </Button>
      </div>
    )
  }

  const stepDone = (n: number) => stepIsDone(n, product, readiness.data)
  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-5 p-4 sm:p-6">
      <header className="flex items-start gap-3">
        <Button variant="ghost" size="icon-sm" asChild className="mt-1">
          <Link to={product ? `/owner/mall/products/${product.id}` : "/owner/mall/products"} aria-label="返回">
            <ArrowLeftIcon />
          </Link>
        </Button>
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-2xl font-semibold tracking-tight">
            {product ? `设置「${product.name}」` : "新建商品"}
          </h1>
          <p className="text-sm text-muted-foreground">
            按步骤填完就能提交上架；每一步都会自动保存，可以随时离开、之后接着做。
          </p>
        </div>
        {product ? (
          <Button variant="outline" size="sm" asChild className="hidden sm:inline-flex">
            <Link to={`/owner/mall/products/${product.id}`}>完整编辑页</Link>
          </Button>
        ) : null}
      </header>

      <WizardStepper
        step={step}
        done={stepDone}
        onPick={product ? setStep : undefined}
      />

      {step === 1 ? (
        <StepBasics product={product} onSaved={() => setStep(2)} />
      ) : !product ? null : step === 2 ? (
        <StepSpecs product={product} readiness={readiness.data} onNext={() => setStep(3)} onBack={() => setStep(1)} />
      ) : step === 3 ? (
        <StepDelivery product={product} kind={kind} readiness={readiness.data} onNext={() => setStep(4)} onBack={() => setStep(2)} />
      ) : (
        <StepReview product={product} readiness={readiness.data} onGoStep={setStep} onBack={() => setStep(3)} />
      )}
    </div>
  )
}

function stepIsDone(n: number, product: Product | undefined, r: ProductReadiness | undefined): boolean {
  if (!product || !r) return false
  const blockers = (section: string) => r.items.some((it) => it.level === "blocker" && it.section === section)
  switch (n) {
    case 1:
      return !blockers("basic")
    case 2:
      return !blockers("specs")
    case 3:
      return !blockers("delivery")
    default:
      return product.status === "pending_review" || product.status === "listed"
  }
}

function WizardStepper({
  step,
  done,
  onPick,
}: {
  step: number
  done: (n: number) => boolean
  onPick?: (n: number) => void
}) {
  return (
    <ol className="grid grid-cols-4" aria-label="创建步骤">
      {STEPS.map((s, i) => {
        const active = s.key === step
        const ok = done(s.key)
        const clickable = !!onPick
        return (
          <li key={s.key} className="relative flex flex-col items-center text-center" aria-current={active ? "step" : undefined}>
            {i > 0 ? (
              <span aria-hidden className={cn("absolute top-3.5 right-1/2 h-0.5 w-full -translate-y-1/2", ok || active ? "bg-primary/60" : "bg-border")} />
            ) : null}
            <button
              type="button"
              disabled={!clickable}
              onClick={() => onPick?.(s.key)}
              className={cn(
                "relative z-10 flex size-7 items-center justify-center rounded-full text-xs font-semibold ring-4 ring-background transition-colors",
                active
                  ? "bg-primary text-primary-foreground"
                  : ok
                    ? "bg-primary/15 text-primary"
                    : "bg-muted text-muted-foreground",
                clickable && !active && "hover:bg-primary/25"
              )}
              aria-label={`第 ${s.key} 步：${s.label}`}
            >
              {ok && !active ? <CheckIcon className="size-3.5" strokeWidth={3} /> : s.key}
            </button>
            <span className={cn("mt-1.5 text-xs font-medium", !active && "text-muted-foreground")}>{s.label}</span>
          </li>
        )
      })}
    </ol>
  )
}

function StepFooter({
  onBack,
  next,
  product,
}: {
  onBack?: () => void
  next: React.ReactNode
  product?: Product
}) {
  return (
    <div className="flex flex-wrap items-center gap-2 border-t pt-4">
      {onBack ? (
        <Button type="button" variant="ghost" onClick={onBack}>
          <ArrowLeftIcon /> 上一步
        </Button>
      ) : null}
      {product ? (
        <Button type="button" variant="ghost" asChild className="text-muted-foreground">
          <Link to={`/owner/mall/products/${product.id}`}>稍后再说</Link>
        </Button>
      ) : null}
      <div className="ml-auto">{next}</div>
    </div>
  )
}

// ─────────────────────────── ① 基本信息 ───────────────────────────

function StepBasics({ product, onSaved }: { product?: Product; onSaved: () => void }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { currentMerchantId } = useShop()
  const catsQuery = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
  })
  const [name, setName] = React.useState(product?.name ?? "")
  const [categoryId, setCategoryId] = React.useState<number | null>(product?.category_id ?? null)
  const [productType, setProductType] = React.useState<"virtual" | "physical">(
    (product?.product_type as "virtual" | "physical") ?? "virtual"
  )
  const [cover, setCover] = React.useState(product?.cover_url ?? "")
  const [subtitle, setSubtitle] = React.useState(product?.subtitle ?? "")
  const [brief, setBrief] = React.useState(product?.brief ?? "")
  const [detail, setDetail] = React.useState(product?.detail_md ?? "")
  const [showDetail, setShowDetail] = React.useState(!!product?.detail_md)
  const [error, setError] = React.useState<string | null>(null)
  const kind = productKindOf(catsQuery.data, categoryId)
  const fixedVirtual = kind !== "generic"
  React.useEffect(() => {
    if (fixedVirtual) setProductType("virtual")
  }, [fixedVirtual])

  const save = useMutation({
    mutationFn: async () => {
      if (product) {
        // 更新接口会覆盖没传的介绍 / 发货说明 / 排序：一律带上原值。
        return productApi.adminUpdate(product.id, {
          name: name.trim(),
          subtitle,
          category_id: categoryId ?? 0,
          product_type: productType,
          cover_url: cover,
          brief,
          detail_md: showDetail ? detail : (product.detail_md ?? ""),
          delivery_note: product.delivery_note ?? "",
          sort_order: product.sort_order,
        })
      }
      return productApi.adminCreate({
        merchant_id: currentMerchantId ?? undefined,
        name: name.trim(),
        subtitle,
        category_id: categoryId ?? 0,
        product_type: productType,
        cover_url: cover,
        brief,
        detail_md: showDetail ? detail : "",
      })
    },
    onSuccess: (p) => {
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      if (!product) {
        toast.success("已创建草稿，接着设置规格和价格")
        navigate(`/owner/mall/products/${p.id}/setup?step=2`, { replace: true })
        return
      }
      onSaved()
    },
    onError: (e) => setError(e instanceof ApiError ? e.message : "保存失败"),
  })

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    if (!name.trim()) return setError("请填写商品名")
    if (!product && !currentMerchantId) return setError("请先在左上角选择店铺")
    save.mutate()
  }

  return (
    <Card className="p-5 sm:p-6">
      <form className="flex flex-col gap-5" onSubmit={submit}>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="p-name">商品名</FieldLabel>
            <Input id="p-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="买家在列表里看到的名字" autoFocus={!product} />
          </Field>
          <Field>
            <FieldLabel>分类</FieldLabel>
            <CategoryTreeSelect value={categoryId} onChange={setCategoryId} includeDisabled forProduct placeholder="选择分类" />
            <FieldDescription>
              {kind !== "generic" ? KIND_DELIVERY_HINT[kind] : "分类决定商品出现在哪里，以及交付方式（应用程序、Deck 插件等有专门的交付设置）。"}
            </FieldDescription>
          </Field>
          {!fixedVirtual ? (
            <Field>
              <FieldLabel>商品类型</FieldLabel>
              <div role="radiogroup" className="grid grid-cols-2 gap-2">
                {(
                  [
                    { value: "virtual", label: "虚拟商品", desc: "电子资料、服务等，付款即交付" },
                    { value: "physical", label: "实体商品", desc: "需要发货，在订单里填物流单号" },
                  ] as const
                ).map((o) => (
                  <button
                    key={o.value}
                    type="button"
                    role="radio"
                    aria-checked={productType === o.value}
                    onClick={() => setProductType(o.value)}
                    className={cn(
                      "flex flex-col items-start gap-0.5 rounded-xl border px-3.5 py-2.5 text-left transition-colors",
                      productType === o.value ? "border-foreground bg-foreground/[0.04]" : "border-border/70 hover:bg-muted/40"
                    )}
                  >
                    <span className="text-sm font-medium">{o.label}</span>
                    <span className="text-[11px] text-muted-foreground">{o.desc}</span>
                  </button>
                ))}
              </div>
            </Field>
          ) : null}
          <Field>
            <FieldLabel>封面图</FieldLabel>
            <FileUploaderUrl
              scene="mall"
              mode="image"
              ownerType={product ? `mall.product.${product.id}.cover` : "mall.product.new.cover"}
              value={cover}
              onChange={setCover}
            />
            <FieldDescription>
              上架必需。建议 4:3 或 1:1、清晰的商品图。
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="p-subtitle">副标题（可选）</FieldLabel>
            <Input id="p-subtitle" value={subtitle} onChange={(e) => setSubtitle(e.target.value)} placeholder="一句卖点" />
          </Field>
          <Field>
            <FieldLabel htmlFor="p-brief">简介</FieldLabel>
            <Input id="p-brief" value={brief} onChange={(e) => setBrief(e.target.value)} placeholder="出现在商品列表和商品页顶部" />
          </Field>
          {showDetail ? (
            <Field>
              <FieldLabel>详情图文</FieldLabel>
              <RichTextEditor
                value={detail}
                onChange={setDetail}
                minRows={6}
                placeholder="详细介绍：买到的是什么、怎么使用、注意事项…"
                attachmentScene="mall-attachment"
                // 附件记到商品所在的店铺；还没建好的新商品会建在当前店铺
                uploadMerchantId={product?.merchant_id ?? currentMerchantId ?? undefined}
              />
            </Field>
          ) : (
            <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => setShowDetail(true)}>
              <PlusIcon /> 写详情图文（可选，之后也能补）
            </Button>
          )}
        </FieldGroup>
        {error ? <p className="text-sm text-destructive">{error}</p> : null}
        <StepFooter
          product={product}
          next={
            <Button type="submit" disabled={save.isPending}>
              {save.isPending ? <Loader2Icon className="animate-spin" /> : null}
              {product ? "保存，下一步" : "创建草稿，下一步"} <ArrowRightIcon />
            </Button>
          }
        />
      </form>
    </Card>
  )
}

// ─────────────────────────── ② 规格与价格 ───────────────────────────

function StepSpecs({
  product,
  readiness,
  onNext,
  onBack,
}: {
  product: Product
  readiness?: ProductReadiness
  onNext: () => void
  onBack: () => void
}) {
  const pid = product.id
  const axesQuery = useQuery({ queryKey: queryKeys.specs.axes(pid), queryFn: () => specApi.listAxes(pid) })
  const skusQuery = useQuery({ queryKey: queryKeys.skus.list(pid), queryFn: () => skuApi.list(pid) })
  const axes = (axesQuery.data ?? []).filter((a) => a.is_enabled)
  const skus = skusQuery.data ?? []
  const [mode, setMode] = React.useState<"single" | "multi" | null>(null)
  const [genOpen, setGenOpen] = React.useState(false)
  const verdicts = React.useMemo(() => new Map((readiness?.skus ?? []).map((v) => [v.sku_id, v])), [readiness])
  const effectiveMode = mode ?? (axes.length > 0 ? "multi" : null)
  const skuItem = readiness?.items.find((it) => it.key === "skus")

  if (axesQuery.isPending || skusQuery.isPending) return <Skeleton className="h-80 w-full" />
  return (
    <Card className="gap-5 p-5 sm:p-6">
      {skus.length === 0 ? (
        <>
          <div>
            <h2 className="text-lg font-semibold">这个商品有几种规格？</h2>
            <p className="text-sm text-muted-foreground">规格就是买家下单时要选的东西，比如颜色、尺码、版本。</p>
          </div>
          <div role="radiogroup" className="grid gap-2 sm:grid-cols-2">
            {(
              [
                { value: "single", icon: PackageCheckIcon, title: "只有一种", desc: "一份资料、一款周边……直接填价格和库存" },
                { value: "multi", icon: Layers3Icon, title: "有多种规格", desc: "如 S / M / L、标准版 / 豪华版，每种组合单独定价" },
              ] as const
            ).map((o) => (
              <button
                key={o.value}
                type="button"
                role="radio"
                aria-checked={effectiveMode === o.value}
                disabled={o.value === "single" && axes.length > 0}
                onClick={() => setMode(o.value)}
                className={cn(
                  "flex items-start gap-3 rounded-xl border p-4 text-left transition-colors disabled:opacity-50",
                  effectiveMode === o.value ? "border-primary bg-primary/5" : "hover:bg-muted/40"
                )}
              >
                <o.icon className="mt-0.5 size-5 shrink-0 text-primary" />
                <span>
                  <span className="block font-medium">{o.title}</span>
                  <span className="block text-xs text-muted-foreground">{o.desc}</span>
                </span>
              </button>
            ))}
          </div>
          {effectiveMode === "single" ? <SingleSkuForm product={product} /> : null}
          {effectiveMode === "multi" ? <AxisBuilder product={product} axes={axes} /> : null}
        </>
      ) : (
        <>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="text-lg font-semibold">价格与库存</h2>
              <p className="text-sm text-muted-foreground">
                直接在表格里改，改完点底部「保存修改」。每个 SKU 要在售、有价格、有库存才能买。
              </p>
            </div>
            {axes.length > 0 ? (
              <Button size="sm" variant="outline" onClick={() => setGenOpen(true)}>
                <SparklesIcon /> 生成缺少的 SKU
              </Button>
            ) : null}
          </div>
          {axes.length > 0 ? <AxisBuilder product={product} axes={axes} compact /> : null}
          <SkuMatrix productID={pid} axes={axesQuery.data ?? []} skus={skus} verdicts={verdicts} compact />
          <GenerateSkusDialog productID={pid} open={genOpen} onOpenChange={setGenOpen} hasAxes={axes.length > 0} />
        </>
      )}
      {skuItem && skuItem.level !== "ok" && skus.length > 0 ? (
        <p className="rounded-lg bg-destructive/5 px-3 py-2 text-sm text-destructive">
          {skuItem.title}：{skuItem.detail}
        </p>
      ) : null}
      <StepFooter
        product={product}
        onBack={onBack}
        next={
          <Button onClick={onNext}>
            下一步 <ArrowRightIcon />
          </Button>
        }
      />
    </Card>
  )
}

/** 价格输入：币种（多个时可选）+ 金额。 */
function PriceInput({
  currencyCode,
  onCurrency,
  price,
  onPrice,
}: {
  currencyCode: string
  onCurrency: (c: string) => void
  price: string
  onPrice: (v: string) => void
}) {
  const currencies = useCurrencies()
  const list = React.useMemo(
    () => [...(currencies.data ?? [])].sort((a, b) => a.sort_order - b.sort_order || a.id - b.id),
    [currencies.data]
  )
  React.useEffect(() => {
    if (!currencyCode && list[0]) onCurrency(list[0].code)
  }, [list, currencyCode, onCurrency])
  const cur = list.find((c) => c.code === currencyCode)
  return (
    <div className="flex gap-2">
      {list.length > 1 ? (
        <Select value={currencyCode} onValueChange={onCurrency}>
          <SelectTrigger className="w-28">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {list.map((c) => (
              <SelectItem key={c.id} value={c.code}>
                {c.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      ) : null}
      <div className="relative flex-1">
        {cur?.symbol ? (
          <span className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-sm text-muted-foreground">{cur.symbol}</span>
        ) : null}
        <Input value={price} onChange={(e) => onPrice(e.target.value)} inputMode="decimal" placeholder="0.00" className={cn("tabular-nums", cur?.symbol && "pl-7")} />
      </div>
    </div>
  )
}

const PRICE_RE = /^\d+(\.\d{1,2})?$/

function SingleSkuForm({ product }: { product: Product }) {
  const qc = useQueryClient()
  const [currencyCode, setCurrencyCode] = React.useState("")
  const [price, setPrice] = React.useState("")
  const [stock, setStock] = React.useState(product.product_type === "physical" ? "10" : "999")
  const create = useMutation({
    mutationFn: () =>
      skuApi.rebuild(product.id, {
        defaults: { status: "active", stock_total: Number(stock), prices: [{ currency_code: currencyCode, price: price.trim() }] },
      }),
    onSuccess: () => {
      toast.success("已创建，可以卖了")
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(product.id) })
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "创建失败"),
  })
  const ok = PRICE_RE.test(price.trim()) && /^\d+$/.test(stock.trim()) && !!currencyCode
  return (
    <div className="grid gap-4 rounded-xl border bg-muted/20 p-4 sm:grid-cols-[1fr_10rem_auto] sm:items-end">
      <label className="flex flex-col gap-1.5 text-sm">
        <span className="font-medium">价格</span>
        <PriceInput currencyCode={currencyCode} onCurrency={setCurrencyCode} price={price} onPrice={setPrice} />
      </label>
      <label className="flex flex-col gap-1.5 text-sm">
        <span className="font-medium">库存</span>
        <Input value={stock} onChange={(e) => setStock(e.target.value)} inputMode="numeric" className="tabular-nums" />
      </label>
      <Button onClick={() => create.mutate()} disabled={!ok || create.isPending}>
        {create.isPending ? <Loader2Icon className="animate-spin" /> : <CheckIcon />} 确定
      </Button>
      <p className="text-xs text-muted-foreground sm:col-span-3">
        {product.product_type === "physical" ? "库存就是能卖的件数。" : "虚拟商品库存就是最多能卖几份，可以填大一点，之后随时改。"}
        免费商品填 0 元即可（买家可以直接领取）。
      </p>
    </div>
  )
}

type DraftAxis = { key: number; name: string; options: string[]; input: string }

/**
 * 规格编辑：已有的规格显示成选项标签，可以继续加选项；还可以加新规格。确认后按「每种组合一个 SKU」
 * 生成，同时填上默认价格和库存（之后在表格里逐个改）。
 */
function AxisBuilder({ product, axes, compact }: { product: Product; axes: SpecAxis[]; compact?: boolean }) {
  const qc = useQueryClient()
  const pid = product.id
  const [drafts, setDrafts] = React.useState<DraftAxis[]>(
    axes.length === 0 && !compact ? [{ key: 1, name: "", options: [], input: "" }] : []
  )
  const [extra, setExtra] = React.useState<Record<number, string[]>>({}) // 已有规格上新加的选项
  const [currencyCode, setCurrencyCode] = React.useState("")
  const [price, setPrice] = React.useState("")
  const [stock, setStock] = React.useState(product.product_type === "physical" ? "10" : "999")
  const [open, setOpen] = React.useState(!compact)
  const optionCounts = useAxisOptionCounts(pid, axes)

  const total = React.useMemo(() => {
    let n = 1
    let any = false
    for (const a of axes) {
      n *= (optionCounts[a.id] ?? 0) + (extra[a.id]?.length ?? 0) || 1
      any = true
    }
    for (const d of drafts) {
      if (d.name.trim() && d.options.length) {
        n *= d.options.length
        any = true
      }
    }
    return any ? n : 0
  }, [axes, drafts, extra, optionCounts])

  const run = useMutation({
    mutationFn: async () => {
      for (const a of axes) {
        for (const label of extra[a.id] ?? []) await specApi.addOption(pid, a.id, { label })
      }
      for (const d of drafts) {
        if (!d.name.trim() || d.options.length === 0) continue
        const axis = await specApi.addAxis(pid, { name: d.name.trim(), is_required: true, display_mode: "text" })
        for (const label of d.options) await specApi.addOption(pid, axis.id, { label })
      }
      return skuApi.rebuild(pid, {
        defaults: {
          status: "active",
          stock_total: Number(stock || 0),
          prices: price.trim() ? [{ currency_code: currencyCode, price: price.trim() }] : [],
        },
      })
    },
    onSuccess: (r) => {
      toast.success(r.created > 0 ? `已生成 ${r.created} 个 SKU，可以在表格里逐个改价` : "没有新的组合需要生成")
      setDrafts([])
      setExtra({})
      setOpen(false)
      qc.invalidateQueries({ queryKey: queryKeys.specs.axes(pid) })
      qc.invalidateQueries({ queryKey: ["specs", "options", pid] })
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(pid) })
    },
    onError: (e) => {
      toast.error(e instanceof ApiError ? e.message : "生成失败")
      qc.invalidateQueries({ queryKey: queryKeys.specs.axes(pid) })
      qc.invalidateQueries({ queryKey: ["specs", "options", pid] })
    },
  })

  if (compact && !open) {
    return (
      <Button type="button" variant="ghost" size="sm" className="w-fit" onClick={() => setOpen(true)}>
        <PlusIcon /> 加规格或选项
      </Button>
    )
  }
  const priceOK = !price.trim() || PRICE_RE.test(price.trim())
  const hasChange = drafts.some((d) => d.name.trim() && d.options.length) || Object.values(extra).some((l) => l.length)
  return (
    <div className="flex flex-col gap-4 rounded-xl border bg-muted/20 p-4">
      {axes.map((a) => (
        <OptionTagRow
          key={a.id}
          title={a.name}
          existing={<ExistingOptions productID={pid} axis={a} />}
          options={extra[a.id] ?? []}
          onChange={(list) => setExtra((prev) => ({ ...prev, [a.id]: list }))}
        />
      ))}
      {drafts.map((d, i) => (
        <div key={d.key} className="flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <Input
              value={d.name}
              onChange={(e) => setDrafts((prev) => prev.map((x) => (x.key === d.key ? { ...x, name: e.target.value } : x)))}
              placeholder={i === 0 && axes.length === 0 ? "规格名，如「尺码」「版本」" : "规格名"}
              className="max-w-56"
              aria-label="规格名"
            />
            <Button type="button" variant="ghost" size="icon-sm" aria-label="删除这个规格" onClick={() => setDrafts((prev) => prev.filter((x) => x.key !== d.key))}>
              <XIcon />
            </Button>
          </div>
          <OptionTagRow options={d.options} onChange={(list) => setDrafts((prev) => prev.map((x) => (x.key === d.key ? { ...x, options: list } : x)))} />
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="w-fit"
        onClick={() => setDrafts((prev) => [...prev, { key: Date.now(), name: "", options: [], input: "" }])}
      >
        <PlusIcon /> 添加规格
      </Button>
      <div className="grid gap-3 border-t pt-4 sm:grid-cols-[1fr_8rem]">
        <label className="flex flex-col gap-1.5 text-sm">
          <span className="font-medium">统一价格（之后可以逐个改）</span>
          <PriceInput currencyCode={currencyCode} onCurrency={setCurrencyCode} price={price} onPrice={setPrice} />
        </label>
        <label className="flex flex-col gap-1.5 text-sm">
          <span className="font-medium">每个的库存</span>
          <Input value={stock} onChange={(e) => setStock(e.target.value)} inputMode="numeric" className="tabular-nums" />
        </label>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <span className="text-sm text-muted-foreground">
          共 <span className="font-semibold text-foreground tabular-nums">{total}</span> 种组合
          {total > 200 ? <span className="ml-1 text-destructive">（太多了，建议拆成几个商品）</span> : null}
        </span>
        <Button
          type="button"
          className="ml-auto"
          onClick={() => run.mutate()}
          disabled={run.isPending || !priceOK || !/^\d+$/.test(stock.trim()) || (!hasChange && total === 0) || total > 500}
        >
          {run.isPending ? <Loader2Icon className="animate-spin" /> : <SparklesIcon />}
          生成 SKU
        </Button>
      </div>
    </div>
  )
}

function useAxisOptionCounts(productID: number, axes: SpecAxis[]) {
  const qc = useQueryClient()
  const [counts, setCounts] = React.useState<Record<number, number>>({})
  React.useEffect(() => {
    let alive = true
    Promise.all(
      axes.map((a) =>
        qc
          .fetchQuery({ queryKey: queryKeys.specs.options(productID, a.id), queryFn: () => specApi.listOptions(productID, a.id), staleTime: 10_000 })
          .then((opts) => [a.id, opts.filter((o) => o.is_enabled).length] as const)
      )
    ).then((rows) => alive && setCounts(Object.fromEntries(rows)))
    return () => {
      alive = false
    }
  }, [qc, productID, axes])
  return counts
}

function ExistingOptions({ productID, axis }: { productID: number; axis: SpecAxis }) {
  const q = useQuery({
    queryKey: queryKeys.specs.options(productID, axis.id),
    queryFn: () => specApi.listOptions(productID, axis.id),
  })
  return (
    <>
      {(q.data ?? [])
        .filter((o) => o.is_enabled)
        .map((o) => (
          <span key={o.id} className="inline-flex h-7 items-center rounded-full border bg-background px-3 text-xs">
            {o.label}
          </span>
        ))}
    </>
  )
}

/** 选项标签输入：回车 / 逗号添加，点 × 删除。 */
function OptionTagRow({
  title,
  existing,
  options,
  onChange,
}: {
  title?: string
  existing?: React.ReactNode
  options: string[]
  onChange: (list: string[]) => void
}) {
  const [input, setInput] = React.useState("")
  const add = () => {
    const parts = input
      .split(/[,，、\n]/)
      .map((s) => s.trim())
      .filter(Boolean)
    if (!parts.length) return
    onChange([...options, ...parts.filter((p) => !options.includes(p))])
    setInput("")
  }
  return (
    <div className="flex flex-col gap-1.5">
      {title ? <span className="text-sm font-medium">{title}</span> : null}
      <div className="flex flex-wrap items-center gap-1.5">
        {existing}
        {options.map((o) => (
          <span key={o} className="inline-flex h-7 items-center gap-1 rounded-full border border-primary/40 bg-primary/5 pr-1 pl-3 text-xs">
            {o}
            <button type="button" aria-label={`移除 ${o}`} className="rounded-full p-0.5 hover:bg-muted" onClick={() => onChange(options.filter((x) => x !== o))}>
              <XIcon className="size-3" />
            </button>
          </span>
        ))}
        <Input
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === ",") {
              e.preventDefault()
              add()
            }
          }}
          onBlur={add}
          placeholder={options.length || existing ? "再加一个选项，回车确认" : "输入选项，回车确认（如 S、M、L）"}
          className="h-7 w-48 text-xs"
          aria-label={title ? `${title} 的新选项` : "选项"}
        />
      </div>
    </div>
  )
}

// ─────────────────────────── ③ 交付 ───────────────────────────

function StepDelivery({
  product,
  kind,
  readiness,
  onNext,
  onBack,
}: {
  product: Product
  kind: ProductKind
  readiness?: ProductReadiness
  onNext: () => void
  onBack: () => void
}) {
  const detailTo = (anchor: string) => `/owner/mall/products/${product.id}?tab=delivery&anchor=${anchor}`
  const items = (readiness?.items ?? []).filter((it) => it.section === "delivery")
  return (
    <Card className="gap-5 p-5 sm:p-6">
      <div>
        <h2 className="text-lg font-semibold">买家付款后得到什么</h2>
        <p className="text-sm text-muted-foreground">
          {kind !== "generic"
            ? KIND_DELIVERY_HINT[kind]
            : product.product_type === "physical"
              ? "实体商品：买家下单后，在「订单」里填物流单号发货即可，这里不用设置。"
              : "虚拟商品：可以在商品页「交付」里添加下载附件或交付步骤说明（可选）。"}
        </p>
      </div>
      {items.length > 0 && readiness ? (
        <ReadinessList readiness={{ ...readiness, items }} dense />
      ) : null}
      {kind === "application" ? (
        <LinkCard to={detailTo("app")} title="发布版本与安装包" desc="在商品页「交付」里创建版本、上传安装包，并配置登录授权。" />
      ) : kind === "deck_plugin" ? (
        <LinkCard to={detailTo("deck")} title="上传 Deck 插件" desc="在商品页「交付」里上传插件包，封面和介绍会从插件里自动读取。" />
      ) : product.product_type === "virtual" ? (
        <LinkCard to={`/owner/mall/products/${product.id}?tab=delivery`} title="附件与交付说明（可选）" desc="上传买家付款后可下载的文件，或写下交付步骤。" />
      ) : null}
      <StepFooter
        product={product}
        onBack={onBack}
        next={
          <Button onClick={onNext}>
            下一步 <ArrowRightIcon />
          </Button>
        }
      />
    </Card>
  )
}

function LinkCard({ to, title, desc }: { to: string; title: string; desc: string }) {
  return (
    <Link to={to} className="flex items-center gap-3 rounded-xl border p-4 transition-colors hover:bg-muted/40">
      <span className="min-w-0 flex-1">
        <span className="block font-medium">{title}</span>
        <span className="block text-sm text-muted-foreground">{desc}</span>
      </span>
      <ExternalLinkIcon className="size-4 shrink-0 text-muted-foreground" />
    </Link>
  )
}

// ─────────────────────────── ④ 检查并上架 ───────────────────────────

function StepReview({
  product,
  readiness,
  onGoStep,
  onBack,
}: {
  product: Product
  readiness?: ProductReadiness
  onGoStep: (n: number) => void
  onBack: () => void
}) {
  const { isSuperAdmin } = useAuth()
  const navigate = useNavigate()
  const [listing, setListing] = React.useState(false)
  // 向导里能改的（封面、SKU）回到对应步骤；交付、详情图文、分类之类去商品页。
  const go = (it: ReadinessItem) => {
    if (it.section === "basic" && (it.anchor === "detail" || it.anchor === "category")) {
      navigate(`/owner/mall/products/${product.id}?tab=basic&anchor=${it.anchor}`)
      return
    }
    const n = SECTION_STEP[it.section]
    if (n && it.section !== "delivery") onGoStep(n)
    else navigate(`/owner/mall/products/${product.id}?tab=${it.section}${it.anchor ? `&anchor=${it.anchor}` : ""}`)
  }
  const status = product.status
  return (
    <Card className="gap-5 p-5 sm:p-6">
      <div>
        <h2 className="text-lg font-semibold">检查并上架</h2>
        <p className="text-sm text-muted-foreground">
          {status === "pending_review"
            ? "已提交上架审核，平台审核通过后会自动上架。"
            : status === "listed"
              ? "商品已在售。"
              : isSuperAdmin
                ? "下面全部打勾就可以上架。"
                : "下面全部打勾就可以提交上架审核，平台审核通过后自动上架。"}
        </p>
      </div>
      {!readiness ? (
        <Skeleton className="h-40 w-full" />
      ) : (
        <ReadinessList readiness={readiness} onGo={go} />
      )}
      <StepFooter
        product={product}
        onBack={onBack}
        next={
          status === "listed" || status === "pending_review" ? (
            <Button asChild>
              <Link to={`/owner/mall/products/${product.id}`}>完成，去商品页</Link>
            </Button>
          ) : (
            <Button onClick={() => setListing(true)} disabled={!readiness}>
              {isSuperAdmin ? "上架" : "提交上架审核"}
            </Button>
          )
        }
      />
      <ListingDialog product={product} open={listing} onOpenChange={setListing} onGo={go} />
    </Card>
  )
}
