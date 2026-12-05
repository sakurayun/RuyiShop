import { WorkshopBindings } from "~/components/bili-workshop/bindings"
import * as React from "react"
import { Link, useParams, useSearchParams } from "react-router"
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { AnimatePresence, motion } from "motion/react"
import {
  ArrowLeftIcon,
  CheckIcon,
  ClipboardListIcon,
  CoinsIcon,
  EyeIcon,
  EyeOffIcon,
  Loader2Icon,
  PackageIcon,
  PencilIcon,
  PlusIcon,
  SparklesIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import {
  AttachmentsTab,
  AttributesTab,
  DeliveryTab,
  MediaTab,
  QATab,
  ReviewsTab,
} from "~/components/owner/mall-content-tabs"
import { MallProductGiftPanel } from "~/components/owner/mall-product-gift-panel"
import {
  ProductStatusBadges,
  rejectionNote,
  useListingActions,
} from "~/components/owner/listing-review"
import {
  ChecklistCard,
  scrollToAnchor,
  useReadiness,
  useReadinessNavigator,
} from "~/components/owner/product/listing-checklist"
import {
  GenerateSkusDialog,
  SkuMatrix,
} from "~/components/owner/product/sku-matrix"
import { MallDeckPluginPanel } from "~/components/owner/mall-deck-plugin-panel"
import { MallApplicationPanel } from "~/components/owner/mall-application-panel"
import { MallApplicationDocs } from "~/components/owner/mall-application-docs"
import { MallProductOAuthPanel } from "~/components/owner/mall-product-oauth-panel"
import { MallProductAppGrantsPanel } from "~/components/owner/mall-product-app-grants-panel"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { ApiError } from "~/lib/api"
import { toLocalInput, toIsoWithOffset, tzOffset } from "~/lib/local-datetime"
import {
  addonApi,
  categoryApi,
  contentApi,
  currencyApi,
  merchantApi,
  productApi,
  skuApi,
  specApi,
  formatSpecValidity,
  type Addon,
  type AddonOption,
  type BulkSkuResult,
  type Product,
  type ProductCategory,
  type ProductMedia,
  type ReadinessItem,
  type SkuVerdict,
  type SkuView,
  type SpecAxis,
  type SpecOption,
} from "~/lib/api/mall"
import { useShop } from "~/lib/shop-context"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { CategoryTreeSelect } from "~/components/category-tree-select"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "~/components/ui/tooltip"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"
import { FileUploaderUrl } from "~/components/upload/file-uploader-url"
import { CopyButton } from "~/components/copy-button"
import { FormSchemaEditor } from "~/components/form-schema/form-schema-editor"
import { RichTextEditor } from "~/components/rich-text-editor"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"

// 与 ColorSwatch.sanitizeHex 保持一致：#RGB / #RRGGBB / #RRGGBBAA
const HEX_RE = /^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/

function categoryInReservedTree(
  rows: ProductCategory[],
  categoryId: number | null | undefined,
  code: string
): boolean {
  if (!categoryId) return false
  const byId = new Map(rows.map((row) => [row.id, row]))
  let cur = byId.get(categoryId)
  while (cur) {
    if (cur.code === code) return true
    cur = cur.parent_id ? byId.get(cur.parent_id) : undefined
  }
  return false
}

/** 旧 tab 值（书签、通知链接）→ 合并后的 tab。 */
const TAB_ALIASES: Record<string, string> = { media: "basic", attachments: "delivery" }

export default function MallProductDetailPage() {
  const { id } = useParams()
  const productID = Number(id)
  const [params, setParams] = useSearchParams()
  const productQuery = useQuery({
    queryKey: queryKeys.products.detail(productID),
    queryFn: () => productApi.adminGet(productID),
    enabled: !!productID,
  })
  const categoriesQuery = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
  })
  const initialTab = params.get("tab") ?? "basic"
  const [tab, setTab] = React.useState(TAB_ALIASES[initialTab] ?? initialTab)
  const cats = categoriesQuery.data ?? []
  const isApplication = categoryInReservedTree(
    cats,
    productQuery.data?.category_id,
    "application"
  )
  // 授权发放 / 接入文档：应用程序。
  const hasAppGrants = isApplication
  React.useEffect(() => {
    // 分类和商品加载出来之后才判断，免得 ?tab=updater-docs 在加载期间被提前重置
    if (
      categoriesQuery.data &&
      productQuery.data &&
      !hasAppGrants &&
      (tab === "updater-docs" || tab === "app-grants")
    )
      setTab("basic")
  }, [hasAppGrants, tab, categoriesQuery.data, productQuery.data])
  const readiness = useReadiness(productID)
  const goTo = useReadinessNavigator(productID, setTab)
  // 从清单 / 上架对话框跳来时（?tab=&anchor=）：切到 tab 并滚到对应位置，然后清掉参数。
  React.useEffect(() => {
    const anchor = params.get("anchor")
    if (!params.get("tab") && !anchor) return
    if (anchor && productQuery.data) scrollToAnchor(anchor)
    if (!productQuery.data) return
    const next = new URLSearchParams(params)
    next.delete("tab")
    next.delete("anchor")
    setParams(next, { replace: true })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [productQuery.data])
  const blockedTabs = React.useMemo(() => {
    const set = new Set<string>()
    for (const it of readiness.data?.items ?? []) if (it.level === "blocker") set.add(it.section)
    return set
  }, [readiness.data])
  const verdicts = React.useMemo(
    () => new Map((readiness.data?.skus ?? []).map((v) => [v.sku_id, v])),
    [readiness.data]
  )

  if (productQuery.isPending) {
    return (
      <div className="flex flex-col gap-6 p-6">
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-4 w-64" />
        <Skeleton className="h-96 w-full" />
      </div>
    )
  }

  if (productQuery.isError || !productQuery.data) {
    return (
      <div className="flex flex-col gap-3 p-6">
        <Button variant="ghost" size="sm" asChild className="w-fit">
          <Link to="/owner/mall/products">
            <ArrowLeftIcon /> 返回列表
          </Link>
        </Button>
        <Card className="p-6 text-center text-sm text-destructive">
          加载失败
        </Card>
      </div>
    )
  }

  const product = productQuery.data
  const isDeckPlugin = categoryInReservedTree(cats, product.category_id, "deck_plugin")
  const dot = (t: string) =>
    blockedTabs.has(t) ? (
      <span aria-label="有需要补全的项" className="ml-1 inline-block size-1.5 rounded-full bg-destructive" />
    ) : null
  return (
    <div className="flex flex-col gap-6 p-4 sm:p-6">
      <Header product={product} onGo={goTo} />
      <ChecklistCard product={product} readiness={readiness.data} onGo={goTo} />
      <Tabs value={tab} onValueChange={setTab}>
        <div className="-mx-1 overflow-x-auto px-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
          <TabsList className="inline-flex w-max">
            <TabsTrigger value="basic">基础信息{dot("basic")}</TabsTrigger>
            <TabsTrigger value="specs">规格与价格{dot("specs")}</TabsTrigger>
            <TabsTrigger value="delivery">交付{dot("delivery")}</TabsTrigger>
            <TabsTrigger value="addons">增项</TabsTrigger>
            <TabsTrigger value="attributes">参数</TabsTrigger>
            <TabsTrigger value="workshop">工坊兑换</TabsTrigger>
            {hasAppGrants ? (
              <TabsTrigger value="app-grants">授权发放</TabsTrigger>
            ) : null}
            {hasAppGrants ? (
              <TabsTrigger value="updater-docs">接入文档</TabsTrigger>
            ) : null}
            <TabsTrigger value="gifts">赠送</TabsTrigger>
            <TabsTrigger value="qa">Q&A</TabsTrigger>
            <TabsTrigger value="reviews">评价</TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value="basic" className="mt-4 flex flex-col gap-4">
          <BasicTab product={product} categories={cats} />
          <MediaTab productID={productID} />
        </TabsContent>
        <TabsContent value="specs" className="mt-4">
          <SpecsTab
            productID={productID}
            verdicts={verdicts}
            allowLicenseDuration={isDeckPlugin || isApplication}
            onOpenLicenseDocs={
              isApplication ? () => setTab("updater-docs") : undefined
            }
          />
        </TabsContent>
        <TabsContent value="addons" className="mt-4">
          <AddonsTab productID={productID} />
        </TabsContent>
        <TabsContent value="attributes" className="mt-4">
          <AttributesTab productID={productID} />
        </TabsContent>
        <TabsContent value="delivery" className="mt-4 flex flex-col gap-4">
          {isDeckPlugin ? (
            <div data-anchor="deck">
              <MallDeckPluginPanel productID={productID} />
            </div>
          ) : isApplication ? (
            <div data-anchor="app" className="flex flex-col gap-4">
              <MallProductOAuthPanel productID={productID} />
              <MallApplicationPanel
                productID={productID}
                onOpenDocs={() => setTab("updater-docs")}
              />
            </div>
          ) : null}
          <DeliveryTab productID={productID} />
          <AttachmentsTab productID={productID} />
        </TabsContent>
        <TabsContent value="workshop">
          <WorkshopBindings product={product} />
        </TabsContent>
        <TabsContent value="gifts" className="mt-4">
          <MallProductGiftPanel productID={productID} physical={product.product_type === "physical"} />
        </TabsContent>
        {hasAppGrants ? (
          <TabsContent value="app-grants" className="mt-4">
            <MallProductAppGrantsPanel productID={productID} />
          </TabsContent>
        ) : null}
        {isApplication ? (
          <TabsContent value="updater-docs" className="mt-4">
            <MallApplicationDocs
              productID={productID}
              productCode={product.code}
              productName={product.name}
            />
          </TabsContent>
        ) : null}
        <TabsContent value="qa" className="mt-4">
          <QATab productID={productID} productCode={product.code} />
        </TabsContent>
        <TabsContent value="reviews" className="mt-4">
          <ReviewsTab productID={productID} productCode={product.code} />
        </TabsContent>
      </Tabs>
    </div>
  )
}

// ============================ Header ============================

function Header({
  product,
  onGo,
}: {
  product: Product
  onGo?: (item: ReadinessItem) => void
}) {
  // 商家「上架」= 提交上架审核（平台超管审核后上架），审核中可以撤回；超管直接上架。都先看上架清单。
  const { primary, busy, listed, pending, dialog } = useListingActions(product, { onGo })
  const rejected = rejectionNote(product)

  return (
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div className="flex items-start gap-3">
        <Button variant="ghost" size="icon-sm" asChild className="mt-1">
          <Link to="/owner/mall/products">
            <ArrowLeftIcon />
          </Link>
        </Button>
        <div>
          <div className="flex items-center gap-2">
            <h1 className="text-2xl font-semibold tracking-tight text-balance">
              {product.name}
            </h1>
            <ProductStatusBadges product={product} />
          </div>
          <p className="flex items-center gap-1 text-sm text-muted-foreground tabular-nums">
            #{product.id} ·
            <span className="inline-flex items-center gap-1">
              {product.code}
              <CopyButton
                value={product.code}
                successMessage="已复制商品编码"
              />
            </span>
            · 商家 #{product.merchant_id}
          </p>
        </div>
      </div>
      <div className="flex items-center gap-2">
        <Button
          variant={listed || pending ? "outline" : "default"}
          size="sm"
          onClick={() => void primary.run()}
          disabled={busy}
        >
          {listed ? <EyeOffIcon /> : <EyeIcon />} {primary.label}
        </Button>
      </div>
      {pending ? (
        <p className="w-full rounded-lg border border-amber-500/30 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:bg-amber-500/10 dark:text-amber-200">
          已提交上架审核，平台审核通过后会自动上架；审核期间商品对买家不可见。
          {product.listing_review?.note ? `你的说明：${product.listing_review.note}` : ""}
        </p>
      ) : rejected ? (
        <p className="w-full rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive">
          上架审核未通过：{rejected}。修改后可以重新提交审核。
        </p>
      ) : null}
      {dialog}
    </header>
  )
}

// ============================ Basic ============================

function isBlankProductCopy(value: string) {
  return !value
    .replace(/<[^>]*>/g, "")
    .replace(/&nbsp;/gi, " ")
    .replace(/\u00a0/g, " ")
    .trim()
}

function BasicTab({
  product,
  categories = [],
}: {
  product: Product
  categories?: ProductCategory[]
}) {
  const qc = useQueryClient()
  const [name, setName] = React.useState(product.name)
  const [subtitle, setSubtitle] = React.useState(product.subtitle ?? "")
  const [categoryId, setCategoryId] = React.useState<number | null>(
    product.category_id ?? null
  )
  const [productType, setProductType] = React.useState<"virtual" | "physical">(
    (product.product_type as "virtual" | "physical") ?? "physical"
  )
  const [coverURL, setCoverURL] = React.useState(product.cover_url ?? "")
  const [brief, setBrief] = React.useState(product.brief ?? "")
  const [isHidden, setIsHidden] = React.useState(!!product.is_hidden)
  const [perUserLimit, setPerUserLimit] = React.useState(
    String(product.per_user_limit ?? 0)
  )
  const [biliOnly, setBiliOnly] = React.useState(!!product.bili_only)
  const [workshopStart, setWorkshopStart] = React.useState(
    () => toLocalInput(product.workshop_redeem_start_at)
  )
  const [detailMD, setDetailMD] = React.useState(product.detail_md ?? "")
  const [error, setError] = React.useState<string | null>(null)
  const isApplication = categoryInReservedTree(categories, categoryId, "application")

  React.useEffect(() => {
    setCoverURL((prev) => {
      const next = product.cover_url ?? ""
      if (!prev && next) return next
      return prev
    })
  }, [product.cover_url])
  React.useEffect(() => {
    setBrief((prev) => {
      const next = product.brief ?? ""
      if (isBlankProductCopy(prev) && next) return next
      return prev
    })
  }, [product.brief])
  React.useEffect(() => {
    setDetailMD((prev) => {
      const next = product.detail_md ?? ""
      if (isBlankProductCopy(prev) && next) return next
      return prev
    })
  }, [product.detail_md])

  const mutation = useMutation({
    mutationFn: () =>
      productApi.adminUpdate(product.id, {
        name,
        subtitle,
        category_id: categoryId ?? 0,
        product_type: productType,
        cover_url: coverURL,
        brief,
        detail_md: detailMD,
        is_hidden: isHidden,
        per_user_limit: Number(perUserLimit),
        bili_only: biliOnly,
        set_workshop_redeem_start_at: true,
        workshop_redeem_start_at: workshopStart
          ? toIsoWithOffset(new Date(workshopStart))
          : null,
      }),
    onSuccess: () => {
      qc.invalidateQueries({
        queryKey: queryKeys.products.detail(product.id),
      })
    },
    onError: (e) => setError(e instanceof ApiError ? e.message : "保存失败"),
  })

  return (
    <Card className="p-6">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          setError(null)
          const limit = Number(perUserLimit)
          if (workshopStart && !Number.isFinite(new Date(workshopStart).getTime())) {
            setError("请选择有效的兑换开始时间")
            return
          }
          if (!Number.isInteger(limit) || limit < 0 || limit > 9999) {
            setError("每人限购请填 0（不限）到 9999 之间的整数")
            return
          }
          mutation.mutate()
        }}
      >
        <FieldGroup>
          <Field>
            <FieldLabel>名称</FieldLabel>
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel>副标题</FieldLabel>
            <Input
              value={subtitle}
              onChange={(e) => setSubtitle(e.target.value)}
            />
          </Field>
          <Field data-anchor="category">
            <FieldLabel>分类</FieldLabel>
            <CategoryTreeSelect
              value={categoryId}
              onChange={setCategoryId}
              includeDisabled
              forProduct
              placeholder="不分类"
            />
          </Field>
          <Field>
            <FieldLabel>商品类型</FieldLabel>
            <ProductTypeToggle value={productType} onChange={setProductType} />
            <FieldDescription>
              {isApplication
                ? "应用程序请使用虚拟商品。安装包走订单下载与 Tauri 已购更新，不走物流或加密礼包。"
                : '虚拟商品下单后立即标记为"已完成"；实体礼物会进入待发货流程，需在订单页录入物流单号。'}
            </FieldDescription>
          </Field>
          <Field data-anchor="cover">
            <FieldLabel>封面图</FieldLabel>
            <FileUploaderUrl
              scene="mall"
              mode="image"
              ownerType={`mall.product.${product.id}.cover`}
              value={coverURL}
              onChange={setCoverURL}
            />
          </Field>
          <Field>
            <FieldLabel>列表摘要</FieldLabel>
            <Input value={brief} onChange={(e) => setBrief(e.target.value)} />
          </Field>
          <Field>
            <label className="flex items-start gap-3 text-sm">
              <Checkbox nativeButton
                checked={isHidden}
                onCheckedChange={(v) => setIsHidden(v === true)}
              />
              <span className="flex flex-col gap-0.5">
                <span className="font-medium">上架但不展示</span>
                <span className="text-muted-foreground">
                  用于专用渠道兑换：商品不出现在列表、搜索和分类里，但拿到链接仍能打开、能正常下单，工坊兑换照常生效。
                </span>
              </span>
            </label>
            <FieldDescription>
              出现在商城列表与商品页简介。上传 Deck 插件时会用 readme
              功能介绍刷新。
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel>每人限购</FieldLabel>
            <Input
              type="number"
              inputMode="numeric"
              min={0}
              max={9999}
              step={1}
              className="w-40 tabular-nums"
              value={perUserLimit}
              onChange={(e) => setPerUserLimit(e.target.value)}
            />
            <FieldDescription>
              每个用户最多能买几件（同一商品所有规格合计），0
              表示不限。赠送的不算，B站工坊 / 小店兑换到的计入；免费商品建议填
              1。
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="workshop-redeem-start">工坊兑换开始时间</FieldLabel>
            <Input
              id="workshop-redeem-start"
              type="datetime-local"
              value={workshopStart}
              onChange={(e) => setWorkshopStart(e.target.value)}
            />
            <FieldDescription>
              按当前时区 UTC{tzOffset()} 设置，留空表示立即开放。开始前，商品页和全局订单兑换均提示“尚未到兑换时间”。仅影响该商品的B站工坊 / 小店订单兑换。
            </FieldDescription>
          </Field>
          <Field>
            <label className="flex items-start gap-3 text-sm">
              <Checkbox nativeButton
                checked={biliOnly}
                onCheckedChange={(v) => setBiliOnly(v === true)}
              />
              <span className="flex flex-col gap-0.5">
                <span className="font-medium">仅在B站购买</span>
                <span className="text-muted-foreground">
                  商品绑定了B站工坊 / 小店商品时，商品页只显示B站购买二维码，付费规格不能在商城加购或下单，买家在B站买完用订单号兑换；0 元规格照常免费领取。没有绑定B站商品时不生效。不勾选时，有绑定的商品会同时显示B站购买二维码和商城下单入口。
                </span>
              </span>
            </label>
          </Field>
          <Field data-anchor="detail">
            <FieldLabel>详情</FieldLabel>
            <RichTextEditor
              value={detailMD}
              onChange={setDetailMD}
              minRows={8}
              placeholder="商品详细介绍，支持标题/列表/链接等。"
              attachmentScene="mall-attachment"
              uploadMerchantId={product.merchant_id}
            />
            <FieldDescription>
              上传 Deck 插件时会把 readme 里版本号之前的功能介绍写成详情。
            </FieldDescription>
          </Field>
        </FieldGroup>
        {error && (
          <FieldDescription className="text-destructive">
            {error}
          </FieldDescription>
        )}
        <div className="flex justify-end">
          <Button type="submit" disabled={mutation.isPending}>
            {mutation.isPending ? (
              "保存中..."
            ) : mutation.isSuccess ? (
              <>
                <CheckIcon /> 已保存
              </>
            ) : (
              "保存"
            )}
          </Button>
        </div>
      </form>
    </Card>
  )
}

// ============================ Specs + SKU ============================

function SpecsTab({
  productID,
  verdicts,
  allowLicenseDuration,
  onOpenLicenseDocs,
}: {
  productID: number
  verdicts?: Map<number, SkuVerdict>
  allowLicenseDuration?: boolean
  onOpenLicenseDocs?: () => void
}) {
  const axesQuery = useQuery({
    queryKey: queryKeys.specs.axes(productID),
    queryFn: () => specApi.listAxes(productID),
  })
  const skusQuery = useQuery({
    queryKey: queryKeys.skus.list(productID),
    queryFn: () => skuApi.list(productID),
  })
  const [genOpen, setGenOpen] = React.useState(false)
  const axes = axesQuery.data ?? []
  const skus = skusQuery.data ?? []
  const hasAxes = axes.some((a) => a.is_enabled)
  // 没有规格时只能建一个默认 SKU；已经有 SKU 了就不能再生成（先添加规格）。
  const canGenerate = hasAxes || skus.length === 0

  return (
    <div className="flex flex-col gap-6">
      <AxesSection
        productID={productID}
        axes={axes}
        allowLicenseDuration={allowLicenseDuration}
        onOpenLicenseDocs={onOpenLicenseDocs}
      />
      <div className="flex flex-col gap-4" data-anchor="skus">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-lg font-semibold tracking-tight">SKU 与价格</h2>
            <p className="text-sm text-pretty text-muted-foreground">
              买家下单时选的就是 SKU（一种规格组合）。每个 SKU 要
              <span className="font-medium text-foreground">在售、有价格、有库存</span>
              才能买；价格和库存可以直接在表格里改。
            </p>
          </div>
          <Button
            size="sm"
            onClick={() => setGenOpen(true)}
            disabled={!canGenerate}
            title={canGenerate ? undefined : "已经有 SKU 了：先添加规格，再按规格生成"}
          >
            <SparklesIcon />
            {hasAxes ? "生成缺少的 SKU" : "创建默认 SKU"}
          </Button>
        </div>
        {skusQuery.isPending ? (
          <Skeleton className="h-32 w-full" />
        ) : skus.length === 0 ? (
          <Card className="items-center gap-3 border-dashed p-6 text-center">
            <p className="text-sm font-medium">还没有 SKU，买家无法下单</p>
            <p className="max-w-md text-sm text-pretty text-muted-foreground">
              {hasAxes
                ? "规格已经设置好了，点「生成缺少的 SKU」按每种组合生成，顺便填上价格和库存。"
                : "只有一种规格（如一份电子资料）：直接「创建默认 SKU」。有颜色、尺码、版本等多种规格：先在上方添加规格。"}
            </p>
            <Button size="sm" onClick={() => setGenOpen(true)}>
              <SparklesIcon />
              {hasAxes ? "生成缺少的 SKU" : "创建默认 SKU"}
            </Button>
          </Card>
        ) : (
          <SkuList productID={productID} skus={skus} axes={axes} verdicts={verdicts} />
        )}
      </div>
      <GenerateSkusDialog
        productID={productID}
        open={genOpen}
        onOpenChange={setGenOpen}
        hasAxes={hasAxes}
      />
    </div>
  )
}

function AxesSection({
  productID,
  axes,
  allowLicenseDuration,
  onOpenLicenseDocs,
}: {
  productID: number
  axes: SpecAxis[]
  allowLicenseDuration?: boolean
  onOpenLicenseDocs?: () => void
}) {
  const qc = useQueryClient()
  const { open, close } = useRightPanel()
  const ask = useConfirm()

  const deleteAxis = useMutation({
    mutationFn: (axisID: number) => specApi.deleteAxis(productID, axisID),
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: queryKeys.specs.axes(productID) }),
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <Card className="p-6" data-anchor="specs">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold tracking-tight">规格</h2>
          <p className="text-sm text-muted-foreground">
            买家可以选的维度，如颜色、尺码、版本。只有一种规格的商品不用设置。
          </p>
          {onOpenLicenseDocs ? (
            <p className="mt-1 text-sm text-pretty text-muted-foreground">
              应用程序可设「许可证有效期」。桌面端用 OAuth 查询期限的写法见
              <button
                type="button"
                className="mx-1 text-primary underline-offset-4 hover:underline"
                onClick={onOpenLicenseDocs}
              >
                接入文档
              </button>
              。
            </p>
          ) : allowLicenseDuration ? (
            <p className="mt-1 text-sm text-pretty text-muted-foreground">
              可增设「许可证有效期」轴，下单时写入订单快照。
            </p>
          ) : null}
        </div>
        <Button
          size="sm"
          variant="outline"
          onClick={() =>
            open({
              title: "添加规格",
              content: (
                <AxisForm
                  productID={productID}
                  allowLicenseDuration={allowLicenseDuration}
                  onDone={close}
                />
              ),
            })
          }
        >
          <PlusIcon /> 添加规格
        </Button>
      </div>
      {axes.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          还没有规格。需要区分版本时，添加一个规格（如「版本」），再给它加选项（「标准版」「豪华版」）。
        </p>
      ) : (
        <ul className="flex flex-col gap-3">
          {axes.map((a) => (
            <AxisRow
              key={a.id}
              productID={productID}
              axis={a}
              onDelete={async () => {
                const ok = await ask({
                  title: `删除规格「${a.name}」？`,
                  description:
                    "已经有 SKU 用到这个规格时不能删除：先删掉相关 SKU，或者改为「停用」。",
                  tone: "destructive",
                })
                if (ok) deleteAxis.mutate(a.id)
              }}
            />
          ))}
        </ul>
      )}
    </Card>
  )
}

function AxisRow({
  productID,
  axis,
  onDelete,
}: {
  productID: number
  axis: SpecAxis
  onDelete: () => void
}) {
  const optionsQuery = useQuery({
    queryKey: queryKeys.specs.options(productID, axis.id),
    queryFn: () => specApi.listOptions(productID, axis.id),
  })
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()

  const deleteOption = useMutation({
    mutationFn: (optID: number) =>
      specApi.deleteOption(productID, axis.id, optID),
    onSuccess: () =>
      qc.invalidateQueries({
        queryKey: queryKeys.specs.options(productID, axis.id),
      }),
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })
  const toggleEnabled = useMutation({
    mutationFn: () => specApi.setAxisEnabled(productID, axis.id, !axis.is_enabled),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.specs.axes(productID) })
      toast.success(axis.is_enabled ? "已停用：买家不再看到这个规格" : "已启用")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })

  return (
    <li className={cn("rounded-lg border bg-muted/30 p-4", !axis.is_enabled && "opacity-70")}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium">{axis.name}</h3>
          {!axis.is_enabled ? <Badge variant="outline">已停用</Badge> : null}
          {axis.is_required ? (
            <Badge variant="secondary">必选</Badge>
          ) : (
            <Badge variant="outline">可空</Badge>
          )}
          {axis.display_mode === "color" && (
            <Badge variant="outline">颜色选择器</Badge>
          )}
          {axis.display_mode === "duration" && (
            <Badge variant="outline">有效期</Badge>
          )}
        </div>
        <div className="flex items-center gap-1">
          <Button
            size="sm"
            variant="ghost"
            onClick={() =>
              open({
                title: `添加 ${axis.name} 选项`,
                content: (
                  <OptionForm
                    productID={productID}
                    axisID={axis.id}
                    axisDisplayMode={axis.display_mode}
                    onDone={close}
                  />
                ),
              })
            }
          >
            <PlusIcon /> 选项
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            title="编辑规格"
            aria-label={`编辑规格 ${axis.name}`}
            onClick={() =>
              open({
                title: `编辑规格 · ${axis.name}`,
                content: <AxisForm productID={productID} axis={axis} onDone={close} />,
              })
            }
          >
            <PencilIcon />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={toggleEnabled.isPending}
            onClick={() => toggleEnabled.mutate()}
            title={axis.is_enabled ? "停用后买家看不到这个规格，已有 SKU 保留" : "重新启用这个规格"}
          >
            {axis.is_enabled ? <EyeOffIcon /> : <EyeIcon />}
            {axis.is_enabled ? "停用" : "启用"}
          </Button>
          <Button size="icon-sm" variant="ghost" onClick={onDelete} aria-label={`删除规格 ${axis.name}`}>
            <Trash2Icon />
          </Button>
        </div>
      </div>
      <div className="mt-3 flex flex-wrap gap-2">
        {optionsQuery.data?.length ? (
          optionsQuery.data.map((o) => (
            <span
              key={o.id}
              className="group inline-flex items-center gap-1 rounded-full border bg-background px-3 py-1 text-xs tabular-nums"
            >
              {axis.display_mode === "color" && o.color_hex && (
                <span
                  aria-hidden
                  className="inline-block size-3 rounded-full ring-1 ring-black/10"
                  style={{ background: o.color_hex }}
                />
              )}
              {o.label}
              {axis.display_mode === "duration" ? (
                <span className="text-muted-foreground">
                  ·{formatSpecValidity(o)}
                </span>
              ) : null}
              <button
                onClick={() =>
                  open({
                    title: `编辑 ${axis.name} 选项 · ${o.label}`,
                    content: (
                      <OptionForm
                        productID={productID}
                        axisID={axis.id}
                        axisDisplayMode={axis.display_mode}
                        option={o}
                        onDone={close}
                      />
                    ),
                  })
                }
                className="ml-1 rounded-full p-0.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                aria-label={`编辑 ${o.label}`}
              >
                <PencilIcon className="size-3" />
              </button>
              <button
                onClick={async () => {
                  const ok = await ask({
                    title: `删除选项 "${o.label}"？`,
                    tone: "destructive",
                  })
                  if (ok) deleteOption.mutate(o.id)
                }}
                className="rounded-full p-0.5 text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive"
                aria-label={`删除 ${o.label}`}
              >
                <Trash2Icon className="size-3" />
              </button>
            </span>
          ))
        ) : (
          <span className="text-xs text-muted-foreground">还没有选项</span>
        )}
      </div>
    </li>
  )
}

function AxisForm({
  productID,
  allowLicenseDuration,
  axis,
  onDone,
}: {
  productID: number
  allowLicenseDuration?: boolean
  /** 传入时为编辑（改名、简介、是否必选、呈现方式） */
  axis?: SpecAxis
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [name, setName] = React.useState(axis?.name ?? "")
  const [description, setDescription] = React.useState(axis?.description ?? "")
  const [isRequired, setIsRequired] = React.useState(axis?.is_required ?? true)
  const [displayMode, setDisplayMode] = React.useState<
    "text" | "color" | "duration"
  >(axis?.display_mode ?? "text")
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)
  const isDuration = displayMode === "duration"

  return (
    <form
      id="axis-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          const body = {
            name,
            description,
            is_required: isDuration ? true : isRequired,
            display_mode: displayMode,
            // 更新接口会覆盖排序：编辑时带上原值
            sort_order: axis?.sort_order ?? 0,
          }
          // 编码由后端生成
          if (axis) await specApi.updateAxis(productID, axis.id, body)
          else await specApi.addAxis(productID, body)
          qc.invalidateQueries({ queryKey: queryKeys.specs.axes(productID) })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>名称</FieldLabel>
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field>
          <FieldLabel>简介</FieldLabel>
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="可选，向用户解释该规格轴的用途"
            rows={2}
            className="min-h-16 w-full resize-y rounded-md border bg-background px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        </Field>
        <Field orientation="horizontal">
          <Checkbox nativeButton
            id="axis-required"
            checked={isDuration || isRequired}
            disabled={isDuration}
            onCheckedChange={(v) => setIsRequired(v === true)}
          />
          <FieldLabel htmlFor="axis-required">必选</FieldLabel>
        </Field>
        <Field>
          <FieldLabel>呈现方式</FieldLabel>
          <Select
            value={displayMode}
            onValueChange={(v) => {
              const next = v as "text" | "color" | "duration"
              setDisplayMode(next)
              if (next === "duration") {
                setIsRequired(true)
                if (!name) setName("有效期")
              }
            }}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="text">文字卡片</SelectItem>
              <SelectItem value="color">颜色圆形</SelectItem>
              {allowLicenseDuration || axis?.display_mode === "duration" ? (
                <SelectItem value="duration">许可证有效期</SelectItem>
              ) : null}
            </SelectContent>
          </Select>
          <FieldDescription>
            {isDuration
              ? "选项可设置为永久有效，或按天/时/分/秒指定许可证时长。每个商品只能有一条有效期轴。"
              : displayMode === "color"
                ? "该轴的选项会以无边框圆形色块呈现，需为每个选项填写 hex 色值。"
                : '选"颜色圆形"后，该轴的选项会以无边框圆形色块呈现。Deck 插件与应用程序商品还可选"许可证有效期"。'}
          </FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">
          {error}
        </FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="axis-form" disabled={submitting}>
          {submitting ? "保存中..." : axis ? "保存" : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function OptionForm({
  productID,
  axisID,
  axisDisplayMode,
  option,
  onDone,
}: {
  productID: number
  axisID: number
  axisDisplayMode?: "text" | "color" | "duration"
  /** 传入时为编辑模式；省略则创建新选项 */
  option?: SpecOption
  onDone: () => void
}) {
  const qc = useQueryClient()
  const isEdit = !!option
  const isColor = axisDisplayMode === "color"
  const isDuration = axisDisplayMode === "duration"
  const [permanent, setPermanent] = React.useState(
    option?.validity_permanent ?? true
  )
  const [days, setDays] = React.useState(String(option?.validity_days ?? 0))
  const [hours, setHours] = React.useState(String(option?.validity_hours ?? 0))
  const [minutes, setMinutes] = React.useState(
    String(option?.validity_minutes ?? 0)
  )
  const [seconds, setSeconds] = React.useState(
    String(option?.validity_seconds ?? 0)
  )
  const [labelManual, setLabelManual] = React.useState(!!option?.label)
  const [label, setLabel] = React.useState(
    option?.label ?? (axisDisplayMode === "duration" ? "永久有效" : "")
  )
  const [description, setDescription] = React.useState(
    option?.description ?? ""
  )
  const [colorHex, setColorHex] = React.useState(option?.color_hex ?? "#000000")
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  // 媒体：本地状态由 useEffect 同步自服务端（编辑模式）；创建模式默认空
  const [coverURL, setCoverURL] = React.useState<string>("")
  const [galleryURLs, setGalleryURLs] = React.useState<string[]>([])
  const [existingMedia, setExistingMedia] = React.useState<ProductMedia[]>([])

  // 仅编辑模式查询当前选项的媒体；按 sort_order/id 已由后端排序
  const mediaQuery = useQuery<ProductMedia[]>({
    queryKey: ["spec-option-media", productID, option?.id],
    queryFn: () => contentApi.listMedia(productID),
    enabled: isEdit,
  })
  React.useEffect(() => {
    if (!isEdit || !option || !mediaQuery.data) return
    const mine = mediaQuery.data.filter(
      (m) => m.scope === "spec_option" && m.spec_option_id === option.id
    )
    setExistingMedia(mine)
    const cover = mine.find((m) => m.kind === "cover")
    setCoverURL(cover?.url ?? "")
    setGalleryURLs(
      mine
        .filter((m) => m.kind === "gallery")
        .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
        .map((m) => m.url)
    )
  }, [isEdit, option, mediaQuery.data])

  React.useEffect(() => {
    if (!isDuration || labelManual) return
    const daysN = Math.max(0, Number.parseInt(days, 10) || 0)
    const hoursN = Math.max(0, Number.parseInt(hours, 10) || 0)
    const minutesN = Math.max(0, Number.parseInt(minutes, 10) || 0)
    const secondsN = Math.max(0, Number.parseInt(seconds, 10) || 0)
    if (!permanent && daysN + hoursN + minutesN + secondsN <= 0) {
      setLabel("")
      return
    }
    setLabel(
      formatSpecValidity({
        validity_permanent: permanent,
        validity_days: daysN,
        validity_hours: hoursN,
        validity_minutes: minutesN,
        validity_seconds: secondsN,
      })
    )
  }, [isDuration, labelManual, permanent, days, hours, minutes, seconds])

  // 单张轮播图的"新增槽"——临时存放未确认的 URL，FileUploader 完成后追加
  const [pendingGalleryURL, setPendingGalleryURL] = React.useState("")
  const addGalleryItem = () => {
    const v = pendingGalleryURL.trim()
    if (!v) return
    setGalleryURLs((arr) => [...arr, v])
    setPendingGalleryURL("")
  }
  const removeGalleryItem = (idx: number) =>
    setGalleryURLs((arr) => arr.filter((_, i) => i !== idx))
  const moveGalleryItem = (idx: number, dir: -1 | 1) =>
    setGalleryURLs((arr) => {
      const next = idx + dir
      if (next < 0 || next >= arr.length) return arr
      const out = arr.slice()
      ;[out[idx], out[next]] = [out[next], out[idx]]
      return out
    })

  /**
   * 提交：同步 SpecOption 主体 + 媒体 diff。
   * 注意子操作之间需要串行，避免后端短时间内同时收到多条媒体写入。
   */
  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (isColor && !HEX_RE.test(colorHex.trim())) {
      setError("颜色值需符合 #RGB / #RRGGBB / #RRGGBBAA 格式")
      return
    }
    const daysN = Math.max(0, Number.parseInt(days, 10) || 0)
    const hoursN = Math.max(0, Number.parseInt(hours, 10) || 0)
    const minutesN = Math.max(0, Number.parseInt(minutes, 10) || 0)
    const secondsN = Math.max(0, Number.parseInt(seconds, 10) || 0)
    if (isDuration && !permanent && daysN + hoursN + minutesN + secondsN <= 0) {
      setError("请设置有效期长度，或勾选永久有效")
      return
    }
    const validity = isDuration
      ? {
          validity_permanent: permanent,
          validity_days: permanent ? 0 : daysN,
          validity_hours: permanent ? 0 : hoursN,
          validity_minutes: permanent ? 0 : minutesN,
          validity_seconds: permanent ? 0 : secondsN,
        }
      : {}
    setSubmitting(true)
    setError(null)
    try {
      const targetID = isEdit
        ? option!.id
        : (
            await specApi.addOption(productID, axisID, {
              label,
              description,
              color_hex: isColor ? colorHex.trim() : undefined,
              ...validity,
            })
          ).id
      if (isEdit) {
        await specApi.updateOption(productID, axisID, option!.id, {
          label,
          description,
          color_hex: isColor ? colorHex.trim() : undefined,
          ...validity,
        })
      }

      // 同步媒体：基于 existingMedia 与 当前 (coverURL, galleryURLs) 求差异
      // 1) cover
      const existingCover = existingMedia.find((m) => m.kind === "cover")
      const desiredCover = coverURL.trim()
      if (existingCover && !desiredCover) {
        await contentApi.deleteMedia(productID, existingCover.id)
      } else if (existingCover && existingCover.url !== desiredCover) {
        await contentApi.updateMedia(productID, existingCover.id, {
          url: desiredCover,
        })
      } else if (!existingCover && desiredCover) {
        await contentApi.addMedia(productID, {
          kind: "cover",
          url: desiredCover,
          scope: "spec_option",
          spec_option_id: targetID,
          sort_order: 0,
        })
      }
      // 2) gallery diff（按 url 集合差）
      const existingGallery = existingMedia.filter((m) => m.kind === "gallery")
      const existingByURL = new Map(existingGallery.map((m) => [m.url, m]))
      const desiredSet = new Set(galleryURLs)
      // 删除不再存在的
      for (const m of existingGallery) {
        if (!desiredSet.has(m.url)) {
          await contentApi.deleteMedia(productID, m.id)
        }
      }
      // 按目标顺序：已存在则更新 sort_order；不存在则新增
      for (let i = 0; i < galleryURLs.length; i++) {
        const url = galleryURLs[i]
        const exist = existingByURL.get(url)
        if (exist) {
          if (exist.sort_order !== i) {
            await contentApi.updateMedia(productID, exist.id, { sort_order: i })
          }
        } else {
          await contentApi.addMedia(productID, {
            kind: "gallery",
            url,
            scope: "spec_option",
            spec_option_id: targetID,
            sort_order: i,
          })
        }
      }

      qc.invalidateQueries({
        queryKey: queryKeys.specs.options(productID, axisID),
      })
      qc.invalidateQueries({
        queryKey: ["spec-option-media", productID, targetID],
      })
      onDone()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "保存失败")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form
      id="option-form"
      className="flex flex-col gap-6"
      onSubmit={handleSubmit}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>显示名</FieldLabel>
          <Input
            value={label}
            onChange={(e) => {
              setLabelManual(true)
              setLabel(e.target.value)
            }}
            required
          />
          {isDuration && !labelManual ? (
            <FieldDescription>
              将随有效期自动填写，也可手动改成「周卡」等名称。
            </FieldDescription>
          ) : null}
        </Field>
        <Field>
          <FieldLabel>简介</FieldLabel>
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="可选，向用户介绍该选项的特点"
            rows={2}
            className="min-h-16 w-full resize-y rounded-md border bg-background px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        </Field>
        {isColor && (
          <Field>
            <FieldLabel>颜色</FieldLabel>
            <div className="flex items-center gap-3">
              <input
                type="color"
                value={colorHex}
                onChange={(e) => setColorHex(e.target.value)}
                className="h-9 w-12 cursor-pointer rounded-md border bg-background"
                aria-label="选择颜色"
              />
              <Input
                value={colorHex}
                onChange={(e) => setColorHex(e.target.value)}
                placeholder="#RRGGBB"
                className="font-mono"
              />
            </div>
            <FieldDescription>
              支持 #RGB / #RRGGBB / #RRGGBBAA。前台用于无边框圆形色块。
            </FieldDescription>
          </Field>
        )}
        {isDuration && (
          <Field>
            <FieldLabel>许可证有效期</FieldLabel>
            <div className="flex items-center gap-2">
              <Checkbox nativeButton
                id="option-permanent"
                checked={permanent}
                onCheckedChange={(v) => setPermanent(v === true)}
              />
              <FieldLabel htmlFor="option-permanent">永久有效</FieldLabel>
            </div>
            <div className="grid grid-cols-4 gap-2">
              {(
                [
                  ["天", days, setDays],
                  ["时", hours, setHours],
                  ["分", minutes, setMinutes],
                  ["秒", seconds, setSeconds],
                ] as const
              ).map(([unit, value, setValue]) => (
                <label key={unit} className="flex flex-col gap-1">
                  <span className="text-xs text-muted-foreground">{unit}</span>
                  <Input
                    type="number"
                    min={0}
                    inputMode="numeric"
                    disabled={permanent}
                    value={value}
                    onChange={(e) => setValue(e.target.value)}
                  />
                </label>
              ))}
            </div>
            <FieldDescription>
              未勾选永久时，天/时/分/秒至少一项大于 0。小时可不限于 24。
            </FieldDescription>
          </Field>
        )}

        {/* 封面图：单图。前台移动端按轴分组卡片网格的封面来源 */}
        <Field>
          <FieldLabel>封面图（单张）</FieldLabel>
          <FileUploaderUrl
            scene="mall"
            mode="image"
            ownerType={`mall.spec_option.${option?.id ?? "new"}.cover`}
            value={coverURL}
            onChange={setCoverURL}
          />
          <FieldDescription>
            前台移动端按"颜色 / 尺寸"轴分组的卡片封面优先使用此图；空时回退到
            swatch_url / SKU 封面。
          </FieldDescription>
        </Field>

        {/* 轮播图：多张，可增删 + 上下移动 */}
        <Field>
          <FieldLabel>轮播图（可多张）</FieldLabel>
          <div className="flex flex-col gap-2">
            {galleryURLs.length > 0 && (
              <ul className="grid grid-cols-3 gap-2">
                {galleryURLs.map((url, idx) => (
                  <li
                    key={`${url}-${idx}`}
                    className="group relative overflow-hidden rounded-md border bg-muted/30"
                  >
                    <div className="aspect-square w-full">
                      {/* 上传过的 URL 在管理端 reachable，直接 <img>；不用走鉴权（admin token 来自全局 fetch） */}
                      <img
                        src={url}
                        alt=""
                        className="size-full object-cover"
                      />
                    </div>
                    <div className="absolute inset-x-1 top-1 flex items-center justify-between gap-1 opacity-0 transition-opacity group-hover:opacity-100">
                      <div className="flex gap-1">
                        <button
                          type="button"
                          onClick={() => moveGalleryItem(idx, -1)}
                          disabled={idx === 0}
                          className="grid size-6 place-items-center rounded bg-black/55 text-[10px] text-white disabled:opacity-40"
                          aria-label="上移"
                        >
                          ◀
                        </button>
                        <button
                          type="button"
                          onClick={() => moveGalleryItem(idx, 1)}
                          disabled={idx === galleryURLs.length - 1}
                          className="grid size-6 place-items-center rounded bg-black/55 text-[10px] text-white disabled:opacity-40"
                          aria-label="下移"
                        >
                          ▶
                        </button>
                      </div>
                      <button
                        type="button"
                        onClick={() => removeGalleryItem(idx)}
                        className="grid size-6 place-items-center rounded bg-black/55 text-white hover:bg-destructive"
                        aria-label="移除"
                      >
                        <Trash2Icon className="size-3" />
                      </button>
                    </div>
                    <span className="absolute bottom-1 left-1 rounded bg-black/55 px-1 py-0.5 text-[10px] text-white tabular-nums">
                      #{idx + 1}
                    </span>
                  </li>
                ))}
              </ul>
            )}
            {/* 新增槽位：上传完毕后点击"加入"追加到列表 */}
            <div className="flex items-end gap-2">
              <div className="flex-1">
                <FileUploaderUrl
                  scene="mall"
                  mode="image"
                  ownerType={`mall.spec_option.${option?.id ?? "new"}.gallery`}
                  value={pendingGalleryURL}
                  onChange={setPendingGalleryURL}
                />
              </div>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={!pendingGalleryURL.trim()}
                onClick={addGalleryItem}
              >
                加入轮播
              </Button>
            </div>
          </div>
          <FieldDescription>
            上传一张图片，再点"加入轮播"追加。鼠标悬停可调整顺序或移除。
          </FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">
          {error}
        </FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="option-form" disabled={submitting}>
          {submitting ? "保存中..." : isEdit ? "保存" : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function SkuList({
  productID,
  skus,
  axes,
  verdicts,
}: {
  productID: number
  skus: SkuView[]
  axes: SpecAxis[]
  verdicts?: Map<number, SkuVerdict>
}) {
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const removeMu = useMutation({
    mutationFn: (skuID: number) => skuApi.remove(productID, skuID),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <SkuMatrix
      productID={productID}
      axes={axes}
      skus={skus}
      verdicts={verdicts}
      renderBulkBar={({ selectedIds, clear }) => (
        <BulkActionBar productID={productID} skus={skus} selectedIds={selectedIds} onClear={clear} />
      )}
      rowActions={(s) => (
        <div className="inline-flex items-center gap-0.5">
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            title="图片与备注"
            aria-label="编辑 SKU 图片与备注"
            onClick={() =>
              open({
                title: `${s.spec_label || s.code} · 图片与备注`,
                content: <SkuEditForm productID={productID} sku={s} onDone={close} />,
              })
            }
          >
            <PencilIcon />
          </Button>
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            title="多币种价格、原价、线下交易"
            aria-label="多币种价格"
            onClick={() =>
              open({
                title: `${s.spec_label || s.code} · 价格`,
                content: <PriceForm productID={productID} sku={s} onDone={close} />,
              })
            }
          >
            <CoinsIcon />
          </Button>
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            title="交付表单（下单时让买家填写的信息）"
            aria-label="交付表单"
            onClick={() =>
              open({
                title: `${s.spec_label || s.code} · 交付表单`,
                content: <FormSchemaEditor productID={productID} sku={{ id: s.id, code: s.code }} />,
              })
            }
          >
            <ClipboardListIcon />
          </Button>
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            title="删除 SKU"
            aria-label="删除 SKU"
            className="text-destructive hover:bg-destructive/10 hover:text-destructive"
            disabled={removeMu.isPending}
            onClick={async () => {
              const ok = await ask({
                title: "删除 SKU",
                description: `确认删除「${s.spec_label || s.code}」？已经有订单的 SKU 删除会失败，可以改为「停售」。`,
                confirmText: "删除",
                tone: "destructive",
              })
              if (ok) removeMu.mutate(s.id)
            }}
          >
            <Trash2Icon />
          </Button>
        </div>
      )}
    />
  )
}

// ============== 批量操作工具条 + 失败回执 ==============

function reportBulk(action: string, res: BulkSkuResult, skus: SkuView[]) {
  const ok = res.success?.length ?? 0
  const fail = res.failed?.length ?? 0
  if (fail === 0) {
    toast.success(`${action}完成：成功 ${ok} 条`)
    return
  }
  const codeOf = (id: number) => skus.find((s) => s.id === id)?.code ?? `#${id}`
  const lines = res.failed
    .slice(0, 8)
    .map((f) => `${codeOf(f.sku_id)}：${f.reason}`)
  const more =
    res.failed.length > 8 ? `\n…还有 ${res.failed.length - 8} 条` : ""
  toast.error(`${action}部分失败：成功 ${ok} 条 / 失败 ${fail} 条`, {
    description: lines.join("\n") + more,
    duration: 8000,
  })
}

function BulkActionBar({
  productID,
  skus,
  selectedIds,
  onClear,
}: {
  productID: number
  skus: SkuView[]
  selectedIds: Set<number>
  onClear: () => void
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const { open, close } = useRightPanel()

  const ids = React.useMemo(() => Array.from(selectedIds), [selectedIds])
  const visible = ids.length > 0

  const statusMu = useMutation({
    mutationFn: (status: "active" | "hidden") =>
      skuApi.bulkSetStatus(productID, ids, status),
    onSuccess: (res, status) => {
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
      reportBulk(status === "active" ? "开售" : "停售", res, skus)
      onClear()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })

  const runStatus = async (status: "active" | "hidden") => {
    if (ids.length === 0) return
    if (ids.length >= 5) {
      const ok = await ask({
        title: status === "active" ? "批量开售" : "批量停售",
        description: `将把 ${ids.length} 个 SKU 设为${status === "active" ? "在售" : "停售（买家看不到）"}。`,
        confirmText: status === "active" ? "开售" : "停售",
        tone: status === "hidden" ? "destructive" : undefined,
      })
      if (!ok) return
    }
    statusMu.mutate(status)
  }

  const openStock = () => {
    open({
      title: `批量改库存 · 已选 ${ids.length} 项`,
      content: (
        <BulkStockForm
          productID={productID}
          skus={skus.filter((s) => selectedIds.has(s.id))}
          onDone={() => {
            close()
            onClear()
          }}
        />
      ),
    })
  }
  const openPrices = () => {
    open({
      title: `批量改价格 · 已选 ${ids.length} 项`,
      content: (
        <BulkPriceForm
          productID={productID}
          skus={skus.filter((s) => selectedIds.has(s.id))}
          onDone={() => {
            close()
            onClear()
          }}
        />
      ),
    })
  }

  return (
    <AnimatePresence initial={false}>
      {visible && (
        <motion.div
          key="bulk-bar"
          initial={{ opacity: 0, y: -8, height: 0 }}
          animate={{ opacity: 1, y: 0, height: "auto" }}
          exit={{ opacity: 0, y: -8, height: 0 }}
          transition={{ duration: 0.18, ease: "easeOut" }}
          className="overflow-hidden"
        >
          <div className="sticky top-0 z-10 flex flex-wrap items-center gap-2 rounded-md border bg-background/95 px-3 py-2 backdrop-blur supports-[backdrop-filter]:bg-background/80">
            <span className="text-sm font-medium tabular-nums">
              已选 {ids.length} 项
            </span>
            <div className="ml-auto flex flex-wrap items-center gap-1.5">
              <Button
                size="sm"
                variant="outline"
                disabled={statusMu.isPending}
                onClick={() => runStatus("active")}
              >
                <EyeIcon /> 开售
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={statusMu.isPending}
                onClick={() => runStatus("hidden")}
              >
                <EyeOffIcon /> 停售
              </Button>
              <Button size="sm" variant="outline" onClick={openStock}>
                <PackageIcon /> 改库存
              </Button>
              <Button size="sm" variant="outline" onClick={openPrices}>
                <CoinsIcon /> 改价格
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                onClick={onClear}
                aria-label="取消选择"
                title="取消选择 (Esc)"
              >
                <XIcon />
              </Button>
            </div>
          </div>
        </motion.div>
      )}
    </AnimatePresence>
  )
}

function SkuEditForm({
  productID,
  sku,
  onDone,
}: {
  productID: number
  sku: SkuView
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [memo, setMemo] = React.useState(sku.memo ?? "")
  const [coverUrl, setCoverUrl] = React.useState(sku.cover_url ?? "")
  const initialMedia = React.useMemo(
    () => sku.media_urls ?? [],
    [sku.media_urls]
  )
  const [mediaUrls, setMediaUrls] = React.useState<string[]>(initialMedia)
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  return (
    <form
      id="sku-edit-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          const memoChanged = memo !== (sku.memo ?? "")
          const coverChanged = coverUrl !== (sku.cover_url ?? "")
          const mediaChanged =
            mediaUrls.length !== initialMedia.length ||
            mediaUrls.some((u, i) => u !== initialMedia[i])
          if (!memoChanged && !coverChanged && !mediaChanged) {
            onDone()
            return
          }
          const body: Parameters<typeof skuApi.update>[2] = {}
          if (memoChanged) body.memo = memo
          if (coverChanged) body.cover_url = coverUrl
          if (mediaChanged) body.media_urls = mediaUrls.filter((u) => !!u)
          await skuApi.update(productID, sku.id, body)
          qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
          toast.success("已保存")
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>SKU 封面</FieldLabel>
          <FileUploaderUrl
            scene="mall"
            mode="image"
            ownerType="mall_product"
            value={coverUrl}
            onChange={setCoverUrl}
          />
          <FieldDescription>
            可选。用户选中此 SKU 时，前台轮播首图与封面优先展示该图。
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel>SKU 轮播图</FieldLabel>
          <MediaUrlList
            scene="mall"
            value={mediaUrls}
            onChange={setMediaUrls}
            ownerType="mall_product"
          />
          <FieldDescription>
            选中此 SKU 时替换商品默认轮播图。可添加多张，顺序即展示顺序。
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel>备注</FieldLabel>
          <textarea
            value={memo}
            onChange={(e) => setMemo(e.target.value)}
            placeholder="仅作内部记录使用，前台不展示"
            rows={5}
            className="min-h-28 w-full resize-y rounded-md border bg-background px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
          <FieldDescription>
            供仓管 / 运营人员记录该 SKU 的非业务说明，例如包装尺寸、备货周期等。
          </FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">
          {error}
        </FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="sku-edit-form" disabled={submitting}>
          {submitting ? "保存中..." : "保存"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function MediaUrlList({
  scene,
  value,
  onChange,
  ownerType,
}: {
  scene: string
  value: string[]
  onChange: (v: string[]) => void
  ownerType?: string
}) {
  const setAt = (i: number, v: string) => {
    const next = value.slice()
    next[i] = v
    onChange(next)
  }
  const removeAt = (i: number) => {
    onChange(value.filter((_, idx) => idx !== i))
  }
  const move = (i: number, dir: -1 | 1) => {
    const j = i + dir
    if (j < 0 || j >= value.length) return
    const next = value.slice()
    ;[next[i], next[j]] = [next[j]!, next[i]!]
    onChange(next)
  }
  return (
    <div className="flex flex-col gap-2">
      {value.map((url, i) => (
        <div key={i} className="flex items-start gap-2">
          <div className="flex-1">
            <FileUploaderUrl
              scene={scene}
              mode="image"
              ownerType={ownerType}
              value={url}
              onChange={(v) => setAt(i, v)}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={() => move(i, -1)}
              disabled={i === 0}
              aria-label="上移"
            >
              ↑
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={() => move(i, 1)}
              disabled={i === value.length - 1}
              aria-label="下移"
            >
              ↓
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="text-destructive hover:bg-destructive/10 hover:text-destructive"
              onClick={() => removeAt(i)}
              aria-label="删除"
            >
              <Trash2Icon />
            </Button>
          </div>
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        size="sm"
        onClick={() => onChange([...value, ""])}
      >
        <PlusIcon /> 添加图片
      </Button>
    </div>
  )
}

function PriceForm({
  productID,
  sku,
  onDone,
}: {
  productID: number
  sku: SkuView
  onDone: () => void
}) {
  const qc = useQueryClient()
  const { currentMerchantId } = useShop()
  const currenciesQuery = useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
  })
  const phrasesQuery = useQuery({
    queryKey: queryKeys.merchants.offlinePhrases(currentMerchantId ?? 0),
    queryFn: () => merchantApi.listOfflinePhrases(),
    enabled: !!currentMerchantId,
  })

  const currentByCurrency = React.useMemo(() => {
    const m: Record<number, { price: string; compareAt: string }> = {}
    for (const p of sku.prices) {
      m[p.currency_id] = {
        price: p.price,
        compareAt: p.compare_at_price ?? "",
      }
    }
    return m
  }, [sku.prices])

  const [drafts, setDrafts] = React.useState<
    Record<number, { price: string; compareAt: string; enabled: boolean }>
  >({})
  const [offlineOn, setOfflineOn] = React.useState(!!sku.offline_enabled)
  const [offlineCurrencyCode, setOfflineCurrencyCode] = React.useState("")
  const [phrasePick, setPhrasePick] = React.useState<string>("__default__")
  const [newPhrase, setNewPhrase] = React.useState("")

  React.useEffect(() => {
    if (!currenciesQuery.data) return
    const init: typeof drafts = {}
    for (const c of currenciesQuery.data) {
      const cur = currentByCurrency[c.id]
      init[c.id] = {
        price: cur?.price ?? "",
        compareAt: cur?.compareAt ?? "",
        enabled: !!cur,
      }
    }
    setDrafts(init)
    const bound = currenciesQuery.data.find(
      (c) => c.id === sku.offline_currency_id
    )
    setOfflineCurrencyCode(bound?.code ?? "")
  }, [currenciesQuery.data, currentByCurrency, sku.offline_currency_id])

  React.useEffect(() => {
    if (sku.offline_phrase_id) {
      setPhrasePick(String(sku.offline_phrase_id))
    } else {
      setPhrasePick("__default__")
    }
  }, [sku.offline_phrase_id])

  const enabledCodes = React.useMemo(() => {
    const list = currenciesQuery.data ?? []
    return list
      .filter((c) => drafts[c.id]?.enabled && drafts[c.id]?.price.trim())
      .map((c) => c.code)
  }, [currenciesQuery.data, drafts])

  React.useEffect(() => {
    if (
      offlineOn &&
      offlineCurrencyCode &&
      !enabledCodes.includes(offlineCurrencyCode)
    ) {
      setOfflineCurrencyCode(enabledCodes[0] ?? "")
    }
    if (offlineOn && !offlineCurrencyCode && enabledCodes.length > 0) {
      setOfflineCurrencyCode(enabledCodes[0]!)
    }
  }, [offlineOn, offlineCurrencyCode, enabledCodes])

  const phrases = phrasesQuery.data ?? []
  const newTrimmed = newPhrase.trim()
  const hasDefaultPhrase = phrases.some((p) => p.is_default)
  const offlineReady =
    !offlineOn ||
    (!!offlineCurrencyCode &&
      enabledCodes.includes(offlineCurrencyCode) &&
      !phrasesQuery.isPending &&
      (phrasePick === "__new__"
        ? newTrimmed.length > 0 && newTrimmed.length <= 2000
        : phrasePick !== "__default__" || hasDefaultPhrase))

  const submitMutation = useMutation({
    mutationFn: async () => {
      const prices = (currenciesQuery.data ?? [])
        .filter((c) => drafts[c.id]?.enabled && drafts[c.id]?.price)
        .map((c) => ({
          currency_code: c.code,
          price: drafts[c.id]!.price,
          compare_at_price: drafts[c.id]!.compareAt || undefined,
          is_enabled: true,
        }))
      await skuApi.setPrices(productID, sku.id, prices)
      const body: {
        enabled: boolean
        currency_code?: string
        phrase_id?: number
        new_phrase?: { body: string; is_default?: boolean }
      } = { enabled: offlineOn }
      if (offlineOn) {
        body.currency_code = offlineCurrencyCode
        if (phrasePick === "__new__") {
          body.new_phrase = {
            body: newTrimmed,
            is_default: phrases.length === 0,
          }
        } else if (phrasePick !== "__default__") {
          body.phrase_id = Number(phrasePick)
        }
      }
      await skuApi.setOfflineTrade(productID, sku.id, body)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
      if (currentMerchantId) {
        qc.invalidateQueries({
          queryKey: queryKeys.merchants.offlinePhrases(currentMerchantId),
        })
      }
      toast.success("价格已保存")
      onDone()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  return (
    <div className="flex flex-col gap-6">
      <FieldDescription>
        勾选币种并填价格；未勾选的币种会被清除。
      </FieldDescription>
      <div className="flex flex-col gap-3">
        {(currenciesQuery.data ?? []).map((c) => {
          const d = drafts[c.id] ?? { price: "", compareAt: "", enabled: false }
          return (
            <div
              key={c.id}
              className="rounded-lg border bg-card p-3 transition-colors data-[on=true]:border-primary/40"
              data-on={d.enabled}
            >
              <label className="flex cursor-pointer items-center gap-2">
                <Checkbox nativeButton
                  checked={d.enabled}
                  onCheckedChange={(v) =>
                    setDrafts((p) => ({
                      ...p,
                      [c.id]: { ...d, enabled: v === true },
                    }))
                  }
                />
                <span className="font-medium tabular-nums">{c.code}</span>
                <span className="text-xs text-muted-foreground">{c.name}</span>
                {c.symbol && (
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {c.symbol}
                  </span>
                )}
              </label>
              {d.enabled && (
                <div className="mt-2 grid grid-cols-2 gap-2">
                  <Input
                    placeholder="售价"
                    value={d.price}
                    onChange={(e) =>
                      setDrafts((p) => ({
                        ...p,
                        [c.id]: { ...d, price: e.target.value },
                      }))
                    }
                    inputMode="decimal"
                  />
                  <Input
                    placeholder="划线价（可选）"
                    value={d.compareAt}
                    onChange={(e) =>
                      setDrafts((p) => ({
                        ...p,
                        [c.id]: { ...d, compareAt: e.target.value },
                      }))
                    }
                    inputMode="decimal"
                  />
                </div>
              )}
            </div>
          )
        })}
      </div>

      <div className="rounded-lg border p-3">
        <label className="flex items-center justify-between gap-3">
          <div>
            <div className="text-sm font-medium">线下交易</div>
            <p className="text-xs text-muted-foreground">
              开启后买家可不扣余额下单；需绑定一条已启用售价，并有店铺默认短语或指定短语。
            </p>
          </div>
          <Switch
            checked={offlineOn}
            onCheckedChange={(v) => setOfflineOn(!!v)}
          />
        </label>
        {offlineOn ? (
          <div className="mt-3 flex flex-col gap-3">
            <Field>
              <FieldLabel>绑定币种</FieldLabel>
              <Select
                value={offlineCurrencyCode || undefined}
                onValueChange={setOfflineCurrencyCode}
              >
                <SelectTrigger>
                  <SelectValue placeholder="选择已启用的售价币种" />
                </SelectTrigger>
                <SelectContent>
                  {enabledCodes.map((code) => (
                    <SelectItem key={code} value={code}>
                      {code}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {enabledCodes.length === 0 ? (
                <FieldDescription>
                  请先勾选并填写至少一种售价。
                </FieldDescription>
              ) : null}
            </Field>
            <Field>
              <FieldLabel>下单后提示</FieldLabel>
              <Select value={phrasePick} onValueChange={setPhrasePick}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__default__">店铺默认短语</SelectItem>
                  {phrases.map((p) => (
                    <SelectItem key={p.id} value={String(p.id)}>
                      {p.is_default ? "默认 · " : ""}
                      {p.body.length > 24 ? `${p.body.slice(0, 24)}…` : p.body}
                    </SelectItem>
                  ))}
                  <SelectItem value="__new__">新建短语…</SelectItem>
                </SelectContent>
              </Select>
              {phrasePick === "__default__" &&
              !phrases.some((p) => p.is_default) ? (
                <FieldDescription>
                  店铺还没有默认短语，请在下方新建或先到店铺设置添加。
                </FieldDescription>
              ) : null}
            </Field>
            {phrasePick === "__new__" ? (
              <Field>
                <FieldLabel>新短语正文</FieldLabel>
                <textarea
                  className="min-h-[5.5rem] w-full rounded-2xl border border-transparent bg-input/50 px-3 py-2 text-sm outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
                  value={newPhrase}
                  maxLength={2000}
                  placeholder="买家下单后看到的说明"
                  onChange={(e) => setNewPhrase(e.target.value)}
                />
              </Field>
            ) : null}
          </div>
        ) : null}
      </div>

      <RightPanelFooter>
        <Button variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button
          onClick={() => submitMutation.mutate()}
          disabled={submitMutation.isPending || !offlineReady}
        >
          {submitMutation.isPending ? "保存中..." : "保存价格"}
        </Button>
      </RightPanelFooter>
    </div>
  )
}

// ============== 批量改库存 / 批量改价格 ==============

function BulkStockForm({
  productID,
  skus,
  onDone,
}: {
  productID: number
  skus: SkuView[]
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [mode, setMode] = React.useState<"set" | "delta">("delta")
  const [valueStr, setValueStr] = React.useState("0")
  const value = Number(valueStr)
  const isValid =
    valueStr.trim() !== "" && Number.isFinite(value) && Number.isInteger(value)

  // 预览：每条 SKU 应用后的新库存（mode=set 直接=value；mode=delta=stock+value）
  const previews = React.useMemo(
    () =>
      skus.map((s) => {
        const next = mode === "set" ? value : s.stock_total + value
        const invalid = !isValid || next < s.stock_reserved || next < 0
        return { sku: s, next, invalid }
      }),
    [skus, mode, value, isValid]
  )
  const anyInvalid = previews.some((p) => p.invalid)

  const submitMu = useMutation({
    mutationFn: () =>
      skuApi.bulkSetStock(
        productID,
        skus.map((s) => s.id),
        mode,
        value
      ),
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
      reportBulk("批量改库存", res, skus)
      onDone()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "提交失败"),
  })

  return (
    <div className="flex flex-col gap-6">
      <FieldGroup>
        <Field>
          <FieldLabel>调整方式</FieldLabel>
          <div className="inline-flex rounded-md border p-0.5">
            {(["delta", "set"] as const).map((m) => (
              <button
                key={m}
                type="button"
                onClick={() => setMode(m)}
                className={cn(
                  "rounded px-3 py-1 text-sm transition-colors",
                  mode === m
                    ? "bg-primary text-primary-foreground"
                    : "text-muted-foreground hover:bg-muted"
                )}
              >
                {m === "delta" ? "增减 ±N" : "设为 X"}
              </button>
            ))}
          </div>
          <FieldDescription>
            {mode === "delta"
              ? "对每条 SKU 在原库存上加减；可填负数。"
              : "把所有选中 SKU 的总库存设为同一值。"}
          </FieldDescription>
        </Field>
        <Field data-invalid={!isValid ? "" : undefined}>
          <FieldLabel htmlFor="bulk-stock-value">
            {mode === "delta" ? "调整数量" : "目标库存"}
          </FieldLabel>
          <Input
            id="bulk-stock-value"
            value={valueStr}
            onChange={(e) => setValueStr(e.target.value)}
            inputMode="numeric"
            placeholder={mode === "delta" ? "+10 / -5" : "100"}
          />
        </Field>
      </FieldGroup>

      <div className="flex flex-col gap-1.5">
        <div className="text-xs font-medium text-muted-foreground">预览</div>
        <div className="max-h-[280px] divide-y overflow-y-auto rounded-md border">
          {previews.map(({ sku, next, invalid }) => (
            <div
              key={sku.id}
              className={cn(
                "flex items-center gap-3 px-3 py-2 text-sm",
                invalid && "bg-destructive/5"
              )}
            >
              <span className="flex-1 truncate font-mono text-xs">
                {sku.code}
              </span>
              <span className="text-muted-foreground tabular-nums">
                {sku.stock_total}
              </span>
              <span className="text-muted-foreground">→</span>
              <AnimatePresence mode="popLayout" initial={false}>
                <motion.span
                  key={`${sku.id}-${next}`}
                  initial={{ opacity: 0, y: 4 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -4 }}
                  transition={{ duration: 0.14 }}
                  className={cn(
                    "font-medium tabular-nums",
                    invalid && "text-destructive"
                  )}
                >
                  {next}
                </motion.span>
              </AnimatePresence>
              {invalid && (
                <span className="text-[11px] text-destructive">
                  {next < 0 ? "为负" : `< 锁定 ${sku.stock_reserved}`}
                </span>
              )}
            </div>
          ))}
        </div>
      </div>

      <RightPanelFooter>
        <Button variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button
          onClick={() => submitMu.mutate()}
          disabled={!isValid || anyInvalid || submitMu.isPending}
        >
          {submitMu.isPending ? "保存中..." : `保存 (${skus.length})`}
        </Button>
      </RightPanelFooter>
    </div>
  )
}

function BulkPriceForm({
  productID,
  skus,
  onDone,
}: {
  productID: number
  skus: SkuView[]
  onDone: () => void
}) {
  const qc = useQueryClient()
  const currenciesQuery = useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
  })

  // drafts: { [currencyId]: { picked, price, compareAt, enabled } }
  // picked = true 表示这一币种参与本次批量更新；false 则保持各 SKU 原值
  const [drafts, setDrafts] = React.useState<
    Record<
      number,
      { picked: boolean; price: string; compareAt: string; enabled: boolean }
    >
  >({})

  React.useEffect(() => {
    if (!currenciesQuery.data) return
    setDrafts((prev) => {
      const next: typeof prev = { ...prev }
      for (const c of currenciesQuery.data ?? []) {
        if (!next[c.id]) {
          next[c.id] = {
            picked: false,
            price: "",
            compareAt: "",
            enabled: true,
          }
        }
      }
      return next
    })
  }, [currenciesQuery.data])

  const submitMu = useMutation({
    mutationFn: () => {
      const currencies = (currenciesQuery.data ?? [])
        .filter((c) => drafts[c.id]?.picked && drafts[c.id]?.price)
        .map((c) => ({
          currency_code: c.code,
          price: drafts[c.id]!.price,
          compare_at_price: drafts[c.id]!.compareAt || undefined,
          is_enabled: drafts[c.id]!.enabled,
        }))
      return skuApi.bulkSetPrices(
        productID,
        skus.map((s) => s.id),
        currencies
      )
    },
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: queryKeys.skus.list(productID) })
      reportBulk("批量改价格", res, skus)
      onDone()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  const pickedCount = (currenciesQuery.data ?? []).filter(
    (c) => drafts[c.id]?.picked && drafts[c.id]?.price
  ).length

  return (
    <div className="flex flex-col gap-6">
      <FieldDescription>
        勾选要修改的币种并填入新价格；
        <span className="font-medium text-foreground">
          未勾选的币种不会被修改
        </span>
        。所选 {skus.length} 条 SKU 会被一并应用。
      </FieldDescription>

      <div className="flex flex-col gap-3">
        {(currenciesQuery.data ?? []).map((c) => {
          const d = drafts[c.id] ?? {
            picked: false,
            price: "",
            compareAt: "",
            enabled: true,
          }
          return (
            <div
              key={c.id}
              className="rounded-lg border bg-card p-3 transition-colors data-[on=true]:border-primary/40"
              data-on={d.picked}
            >
              <label className="flex cursor-pointer items-center gap-2">
                <Checkbox nativeButton
                  checked={d.picked}
                  onCheckedChange={(v) =>
                    setDrafts((p) => ({
                      ...p,
                      [c.id]: { ...d, picked: v === true },
                    }))
                  }
                />
                <span className="font-medium tabular-nums">{c.code}</span>
                <span className="text-xs text-muted-foreground">{c.name}</span>
                {c.symbol && (
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {c.symbol}
                  </span>
                )}
              </label>
              {d.picked && (
                <div className="mt-2 flex flex-col gap-2">
                  <div className="grid grid-cols-2 gap-2">
                    <Input
                      placeholder="售价"
                      value={d.price}
                      onChange={(e) =>
                        setDrafts((p) => ({
                          ...p,
                          [c.id]: { ...d, price: e.target.value },
                        }))
                      }
                      inputMode="decimal"
                    />
                    <Input
                      placeholder="划线价（可选）"
                      value={d.compareAt}
                      onChange={(e) =>
                        setDrafts((p) => ({
                          ...p,
                          [c.id]: { ...d, compareAt: e.target.value },
                        }))
                      }
                      inputMode="decimal"
                    />
                  </div>
                  <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
                    <Checkbox nativeButton
                      size="sm"
                      checked={d.enabled}
                      onCheckedChange={(v) =>
                        setDrafts((p) => ({
                          ...p,
                          [c.id]: { ...d, enabled: v === true },
                        }))
                      }
                    />
                    启用此币种价格
                  </label>
                </div>
              )}
            </div>
          )
        })}
      </div>

      <RightPanelFooter>
        <Button variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button
          onClick={() => submitMu.mutate()}
          disabled={pickedCount === 0 || submitMu.isPending}
        >
          {submitMu.isPending
            ? "保存中..."
            : `保存 ${pickedCount} 个币种 × ${skus.length} SKU`}
        </Button>
      </RightPanelFooter>
    </div>
  )
}

// ============================ Addons ============================

function AddonsTab({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const { open, close } = useRightPanel()
  const ask = useConfirm()
  const addonsQuery = useQuery({
    queryKey: queryKeys.addons.adminList(productID),
    queryFn: () => addonApi.adminList(productID),
  })

  const deleteAddon = useMutation({
    mutationFn: (id: number) => addonApi.deleteAddon(productID, id),
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: queryKeys.addons.adminList(productID) }),
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <Card className="p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h2 className="text-lg font-semibold tracking-tight">增项组</h2>
          <p className="text-sm text-muted-foreground tabular-nums">
            {addonsQuery.data?.length ?? 0} 组
          </p>
        </div>
        <Button
          size="sm"
          variant="outline"
          onClick={() =>
            open({
              title: "新增增项组",
              content: <AddonForm productID={productID} onDone={close} />,
            })
          }
        >
          <PlusIcon /> 新增组
        </Button>
      </div>
      {!addonsQuery.data?.length ? (
        <p className="text-sm text-muted-foreground">
          还没有增项。一组（如"加急"）可以包含多个选项（"3 天 / 1 天"）。
        </p>
      ) : (
        <ul className="flex flex-col gap-3">
          {addonsQuery.data.map((a) => (
            <AddonRow
              key={a.id}
              productID={productID}
              addon={a}
              onDelete={async () => {
                const ok = await ask({
                  title: `删除增项组 "${a.name}"？`,
                  description: "组下所有选项一并删除。",
                  tone: "destructive",
                })
                if (ok) deleteAddon.mutate(a.id)
              }}
            />
          ))}
        </ul>
      )}
    </Card>
  )
}

function AddonRow({
  productID,
  addon,
  onDelete,
}: {
  productID: number
  addon: Addon
  onDelete: () => void
}) {
  const optionsQuery = useQuery({
    queryKey: queryKeys.addons.options(productID, addon.id),
    queryFn: () =>
      addonApi.listOptions(productID, addon.id) as Promise<
        Array<import("~/lib/api/mall").AddonOption>
      >,
  })
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const deleteOption = useMutation({
    mutationFn: (id: number) => addonApi.deleteOption(productID, addon.id, id),
    onSuccess: () =>
      qc.invalidateQueries({
        queryKey: queryKeys.addons.options(productID, addon.id),
      }),
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <li className="rounded-lg border bg-muted/30 p-4">
      <div className="flex items-center justify-between">
        <div>
          <h3 className="font-medium">{addon.name}</h3>
          <p className="text-xs text-muted-foreground tabular-nums">
            {addon.select_mode === "single" ? "单选" : "可多选"}
            {addon.is_required ? " · 必选" : " · 可不选"}
            {addon.min_pick ? ` · 至少 ${addon.min_pick} 个` : ""}
            {addon.max_pick ? ` · 最多 ${addon.max_pick} 个` : ""}
            {addon.display_mode === "color" && " · 颜色选择器"}
          </p>
        </div>
        <div className="flex items-center gap-1">
          <Button
            size="sm"
            variant="ghost"
            onClick={() =>
              open({
                title: `添加 ${addon.name} 选项`,
                content: (
                  <AddonOptionForm
                    productID={productID}
                    addonID={addon.id}
                    addonDisplayMode={addon.display_mode}
                    onDone={close}
                  />
                ),
              })
            }
          >
            <PlusIcon /> 选项
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            title="编辑增项组"
            aria-label={`编辑增项组 ${addon.name}`}
            onClick={() =>
              open({
                title: `编辑增项组 · ${addon.name}`,
                content: <AddonForm productID={productID} addon={addon} onDone={close} />,
              })
            }
          >
            <PencilIcon />
          </Button>
          <Button size="icon-sm" variant="ghost" onClick={onDelete} aria-label={`删除增项组 ${addon.name}`}>
            <Trash2Icon />
          </Button>
        </div>
      </div>
      {optionsQuery.data?.length ? (
        <ul className="mt-3 flex flex-col gap-2">
          {optionsQuery.data.map((o) => (
            <li
              key={o.id}
              className="flex items-center justify-between rounded-md border bg-background px-3 py-2 text-sm"
            >
              <div className="flex items-center gap-2">
                {addon.display_mode === "color" && o.color_hex && (
                  <span
                    aria-hidden
                    className="inline-block size-4 rounded-full ring-1 ring-black/10"
                    style={{ background: o.color_hex }}
                  />
                )}
                <span className="font-medium">{o.label}</span>
                <Badge variant="outline">
                  {o.price_delta_mode === "fixed" ? "固定" : "倍率"}
                </Badge>
                {o.replaces_media && (
                  <Badge variant="secondary">替换轮播</Badge>
                )}
                {o.media_urls && o.media_urls.length > 0 && (
                  <Badge variant="outline">{o.media_urls.length} 图</Badge>
                )}
                <span className="text-muted-foreground tabular-nums">
                  {o.price_delta_mode === "fixed"
                    ? formatFixedAmount(o.price_delta_amount)
                    : `× (1 + ${o.price_delta_rate || "0"})`}
                </span>
              </div>
              <div className="flex items-center gap-1">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    open({
                      title: `${o.label} · 编辑`,
                      content: (
                        <AddonOptionForm
                          productID={productID}
                          addonID={addon.id}
                          addonDisplayMode={addon.display_mode}
                          option={o}
                          onDone={close}
                        />
                      ),
                    })
                  }
                  title="编辑选项"
                  aria-label="编辑选项"
                >
                  <PencilIcon /> 编辑
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    open({
                      title: `${o.label} · 交付表单`,
                      content: (
                        <FormSchemaEditor
                          productID={productID}
                          addon={{
                            addonID: addon.id,
                            optionID: o.id,
                            label: o.label,
                          }}
                        />
                      ),
                    })
                  }
                >
                  <ClipboardListIcon /> 交付表单
                </Button>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  onClick={async () => {
                    const ok = await ask({
                      title: `删除 "${o.label}"？`,
                      tone: "destructive",
                    })
                    if (ok) deleteOption.mutate(o.id)
                  }}
                >
                  <Trash2Icon />
                </Button>
              </div>
            </li>
          ))}
        </ul>
      ) : (
        <p className="mt-3 text-xs text-muted-foreground">还没有选项</p>
      )}
    </li>
  )
}

function AddonForm({
  productID,
  addon,
  onDone,
}: {
  productID: number
  /** 传入时为编辑 */
  addon?: Addon
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [name, setName] = React.useState(addon?.name ?? "")
  const [description, setDescription] = React.useState(addon?.description ?? "")
  const [mode, setMode] = React.useState<"single" | "multi">(addon?.select_mode ?? "multi")
  const [displayMode, setDisplayMode] = React.useState<"text" | "color">(addon?.display_mode ?? "text")
  const [required, setRequired] = React.useState(addon?.is_required ?? false)
  const [minPick, setMinPick] = React.useState(addon?.min_pick ? String(addon.min_pick) : "")
  const [maxPick, setMaxPick] = React.useState(addon?.max_pick ? String(addon.max_pick) : "")
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)
  const pick = (v: string) => (v.trim() ? Number(v) : null)

  return (
    <form
      id="addon-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        const min = pick(minPick)
        const max = pick(maxPick)
        if ((min != null && (!Number.isInteger(min) || min < 0)) || (max != null && (!Number.isInteger(max) || max < 1))) {
          setError("最少 / 最多选几个请填整数（不限就留空）")
          setSubmitting(false)
          return
        }
        if (min != null && max != null && min > max) {
          setError("「最少」不能大于「最多」")
          setSubmitting(false)
          return
        }
        try {
          const body = {
            name,
            description,
            select_mode: mode,
            display_mode: displayMode,
            is_required: required,
            min_pick: mode === "multi" ? min : null,
            max_pick: mode === "multi" ? max : null,
            sort_order: addon?.sort_order ?? 0,
          }
          // 编码由后端生成；更新会整体覆盖说明 / 排序 / 最少最多，所以都带上
          if (addon) await addonApi.updateAddon(productID, addon.id, body)
          else await addonApi.addAddon(productID, body)
          qc.invalidateQueries({
            queryKey: queryKeys.addons.adminList(productID),
          })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>组名</FieldLabel>
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="加急 / 文件格式"
            required
          />
        </Field>
        <Field>
          <FieldLabel>说明</FieldLabel>
          <Input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="可选，告诉买家这组怎么选"
          />
        </Field>
        <Field orientation="horizontal">
          <Checkbox nativeButton
            id="addon-required"
            checked={required}
            onCheckedChange={(v) => setRequired(v === true)}
          />
          <FieldLabel htmlFor="addon-required">必选（买家下单时必须选一项）</FieldLabel>
        </Field>
        <Field>
          <FieldLabel>模式</FieldLabel>
          <Select
            value={mode}
            onValueChange={(v) => setMode(v as "single" | "multi")}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="multi">多选</SelectItem>
              <SelectItem value="single">单选</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        {mode === "multi" ? (
          <Field>
            <FieldLabel>可选数量</FieldLabel>
            <div className="flex items-center gap-2 text-sm">
              至少
              <Input value={minPick} onChange={(e) => setMinPick(e.target.value)} inputMode="numeric" placeholder="不限" className="w-20 tabular-nums" />
              个，最多
              <Input value={maxPick} onChange={(e) => setMaxPick(e.target.value)} inputMode="numeric" placeholder="不限" className="w-20 tabular-nums" />
              个
            </div>
          </Field>
        ) : null}
        <Field>
          <FieldLabel>呈现方式</FieldLabel>
          <Select
            value={displayMode}
            onValueChange={(v) => setDisplayMode(v as "text" | "color")}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="text">文字卡片</SelectItem>
              <SelectItem value="color">颜色圆形</SelectItem>
            </SelectContent>
          </Select>
          <FieldDescription>
            选"颜色圆形"后，本组选项会以无边框圆形色块呈现。
          </FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">
          {error}
        </FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="addon-form" disabled={submitting}>
          {submitting ? "保存中..." : addon ? "保存" : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function AddonOptionForm({
  productID,
  addonID,
  addonDisplayMode,
  option,
  onDone,
}: {
  productID: number
  addonID: number
  addonDisplayMode?: "text" | "color"
  /** 传入则进入编辑模式，否则为新增 */
  option?: AddonOption
  onDone: () => void
}) {
  const qc = useQueryClient()
  const isEdit = option != null
  const currenciesQuery = useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
  })

  const [label, setLabel] = React.useState(option?.label ?? "")
  const [mode, setMode] = React.useState<"fixed" | "multiplier">(
    option?.price_delta_mode ?? "fixed"
  )
  // 各币种金额：{ currency_code: { enabled, amount } }
  const [amounts, setAmounts] = React.useState<
    Record<string, { enabled: boolean; amount: string }>
  >(() => {
    const init: Record<string, { enabled: boolean; amount: string }> = {}
    if (option?.price_delta_amount) {
      try {
        const obj = JSON.parse(option.price_delta_amount) as Record<
          string,
          number
        >
        for (const [k, v] of Object.entries(obj)) {
          init[k] = { enabled: true, amount: String(v) }
        }
      } catch {
        // ignore
      }
    }
    return init
  })
  const [rate, setRate] = React.useState(option?.price_delta_rate ?? "0")
  const [colorHex, setColorHex] = React.useState(option?.color_hex || "#000000")
  const [coverUrl, setCoverUrl] = React.useState(option?.cover_url ?? "")
  const [replacesMedia, setReplacesMedia] = React.useState(
    option?.replaces_media ?? false
  )
  const [mediaUrls, setMediaUrls] = React.useState<string[]>(
    option?.media_urls ?? []
  )
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)
  const isColor = addonDisplayMode === "color"

  // 币种字典加载完成后，补齐未出现的币种为禁用占位
  React.useEffect(() => {
    if (!currenciesQuery.data) return
    setAmounts((prev) => {
      const next = { ...prev }
      for (const c of currenciesQuery.data!) {
        if (!next[c.code]) {
          next[c.code] = { enabled: false, amount: "" }
        }
      }
      return next
    })
  }, [currenciesQuery.data])

  const buildAmountJSON = (): string => {
    const obj: Record<string, number> = {}
    for (const [k, v] of Object.entries(amounts)) {
      if (!v.enabled) continue
      const n = Number(v.amount)
      if (!Number.isFinite(n)) continue
      obj[k] = n
    }
    return JSON.stringify(obj)
  }

  return (
    <form
      id="addon-option-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          if (mode === "fixed") {
            const json = buildAmountJSON()
            if (json === "{}") {
              setError("请至少为一种币种填写金额")
              setSubmitting(false)
              return
            }
          }
          if (isEdit && option) {
            await addonApi.updateOption(productID, addonID, option.id, {
              label,
              price_delta_mode: mode,
              price_delta_amount:
                mode === "fixed" ? buildAmountJSON() : undefined,
              price_delta_rate: mode === "multiplier" ? rate : undefined,
              color_hex: isColor ? colorHex : "",
              replaces_media: replacesMedia,
              media_urls: mediaUrls.filter((u) => !!u),
              cover_url: coverUrl,
            } as Parameters<typeof addonApi.updateOption>[3])
          } else {
            await addonApi.addOption(productID, addonID, {
              label,
              price_delta_mode: mode,
              price_delta_amount:
                mode === "fixed" ? buildAmountJSON() : undefined,
              price_delta_rate: mode === "multiplier" ? rate : undefined,
              color_hex: isColor ? colorHex : undefined,
              replaces_media: replacesMedia,
              media_urls: mediaUrls.filter((u) => !!u),
              cover_url: coverUrl,
            })
          }
          qc.invalidateQueries({
            queryKey: queryKeys.addons.options(productID, addonID),
          })
          // 商品列表页的公共增项缓存（按 product code 索引）也要刷新
          qc.invalidateQueries({
            predicate: (q) =>
              q.queryKey[0] === "addons" && q.queryKey[1] === "public",
          })
          toast.success(isEdit ? "已保存" : "已添加")
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>显示名</FieldLabel>
          <Input
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            required
          />
        </Field>
        <Field>
          <FieldLabel>加价模式</FieldLabel>
          <Select
            value={mode}
            onValueChange={(v) => setMode(v as "fixed" | "multiplier")}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="fixed">固定金额</SelectItem>
              <SelectItem value="multiplier">倍率</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        {mode === "fixed" ? (
          <Field>
            <FieldLabel>各币种加价</FieldLabel>
            <FieldDescription>
              勾选要加价的币种并填金额；支持负数（如 -10 = 减 10）。
            </FieldDescription>
            <div className="flex flex-col gap-2">
              {(currenciesQuery.data ?? []).map((c) => {
                const row = amounts[c.code] ?? { enabled: false, amount: "" }
                return (
                  <div
                    key={c.id}
                    className="rounded-lg border bg-card p-3 transition-colors data-[on=true]:border-primary/40"
                    data-on={row.enabled}
                  >
                    <label className="flex cursor-pointer items-center gap-2">
                      <Checkbox nativeButton
                        checked={row.enabled}
                        onCheckedChange={(v) =>
                          setAmounts((p) => ({
                            ...p,
                            [c.code]: { ...row, enabled: v === true },
                          }))
                        }
                      />
                      <span className="font-medium tabular-nums">{c.code}</span>
                      <span className="text-xs text-muted-foreground">
                        {c.name}
                      </span>
                      {c.symbol && (
                        <span className="text-xs text-muted-foreground tabular-nums">
                          {c.symbol}
                        </span>
                      )}
                    </label>
                    {row.enabled && (
                      <Input
                        className="mt-2 tabular-nums"
                        placeholder="金额（可正可负）"
                        inputMode="decimal"
                        value={row.amount}
                        onChange={(e) =>
                          setAmounts((p) => ({
                            ...p,
                            [c.code]: { ...row, amount: e.target.value },
                          }))
                        }
                      />
                    )}
                  </div>
                )
              })}
            </div>
          </Field>
        ) : (
          <Field>
            <FieldLabel>倍率</FieldLabel>
            <Input
              value={rate}
              onChange={(e) => setRate(e.target.value)}
              placeholder="0.2 = +20%"
              inputMode="decimal"
            />
            <FieldDescription>
              范围 [-0.9, 10.0]；按 SKU 当前结算币种价乘倍率
            </FieldDescription>
          </Field>
        )}
        {isColor && (
          <Field>
            <FieldLabel>颜色</FieldLabel>
            <div className="flex items-center gap-3">
              <input
                type="color"
                value={colorHex}
                onChange={(e) => setColorHex(e.target.value)}
                className="h-9 w-12 cursor-pointer rounded-md border bg-background"
                aria-label="选择颜色"
              />
              <Input
                value={colorHex}
                onChange={(e) => setColorHex(e.target.value)}
                placeholder="#RRGGBB"
                className="font-mono"
              />
            </div>
          </Field>
        )}
        <Field orientation="horizontal">
          <Checkbox nativeButton
            id="addon-opt-replaces-media"
            checked={replacesMedia}
            onCheckedChange={(v) => setReplacesMedia(v === true)}
          />
          <FieldLabel htmlFor="addon-opt-replaces-media">
            选中后替换轮播图
          </FieldLabel>
        </Field>
        <Field>
          <FieldLabel>选项封面</FieldLabel>
          <FileUploaderUrl
            scene="mall"
            mode="image"
            ownerType="mall_product"
            value={coverUrl}
            onChange={setCoverUrl}
          />
          <FieldDescription>
            可选。商品列表/前台选项卡上展示的封面；空时回落到下方轮播图首张。
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel>选项轮播图</FieldLabel>
          <MediaUrlList
            scene="mall"
            ownerType="mall_product"
            value={mediaUrls}
            onChange={setMediaUrls}
          />
          <FieldDescription>
            勾选"选中后替换轮播图"时使用。可选多张，顺序即展示顺序。
          </FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">
          {error}
        </FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="addon-option-form" disabled={submitting}>
          {submitting ? "保存中..." : isEdit ? "保存" : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// 商品类型切换：实体 / 虚拟，使用 segmented control 风格
function ProductTypeToggle({
  value,
  onChange,
}: {
  value: "virtual" | "physical"
  onChange: (v: "virtual" | "physical") => void
}) {
  const opts: { value: "physical" | "virtual"; label: string; desc: string }[] =
    [
      { value: "physical", label: "实体礼物", desc: "需要发货 · 物流追踪" },
      { value: "virtual", label: "虚拟商品", desc: "下单即完成" },
    ]
  return (
    <div role="radiogroup" className="grid grid-cols-2 gap-2">
      {opts.map((o) => {
        const active = o.value === value
        return (
          <button
            key={o.value}
            type="button"
            role="radio"
            aria-checked={active}
            onClick={() => onChange(o.value)}
            className={[
              "group relative flex flex-col items-start gap-0.5 rounded-xl border px-3.5 py-2.5 text-left",
              "transition-all duration-200",
              active
                ? "border-foreground bg-foreground/[0.04] shadow-[inset_0_0_0_1px_rgba(0,0,0,0.06)]"
                : "border-border/70 hover:border-foreground/30 hover:bg-muted/40",
            ].join(" ")}
          >
            <span className="text-sm font-medium tracking-tight">
              {o.label}
            </span>
            <span className="text-[11px] text-muted-foreground">{o.desc}</span>
            {active && (
              <span
                aria-hidden
                className="pointer-events-none absolute top-2 right-2 size-1.5 rounded-full bg-foreground motion-safe:animate-in motion-safe:zoom-in-50"
              />
            )}
          </button>
        )
      })}
    </div>
  )
}

// 把 price_delta_amount JSON 渲染成可读形式：+50 CNY · -10 USD
function formatFixedAmount(jsonStr?: string): string {
  if (!jsonStr) return "—"
  try {
    const obj = JSON.parse(jsonStr) as Record<string, number>
    const parts = Object.entries(obj).map(
      ([code, n]) => `${n >= 0 ? "+" : ""}${n} ${code}`
    )
    return parts.length ? parts.join(" · ") : "—"
  } catch {
    return jsonStr
  }
}
