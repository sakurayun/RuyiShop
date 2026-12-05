import { PurchaseTermsNotice } from "~/components/purchase-terms-notice"
import {
  WorkshopRedeem,
  useWorkshopAvailability,
} from "~/components/bili-workshop/redeem"
import {
  EntitledAppDownloads,
  useEntitledApps,
} from "~/components/mall/app-delivery-panel"
import * as React from "react"
import { Link, useNavigate, useParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  Loader2Icon,
  PackageIcon,
  ShoppingBagIcon,
  SparklesIcon,
  TriangleAlertIcon,
} from "lucide-react"

import { animate, AnimatePresence, motion } from "motion/react"

import { Badge } from "~/components/ui/badge"
import ShutterText from "~/components/ui/shutter-text"
import { MotionNumber } from "~/components/motion-number"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { ApiError } from "~/lib/api"
import {
  addonApi,
  categoryApi,
  orderApi,
  productApi,
  qaApi,
  type AddonGroupView,
  type PreviewResult,
  type ProductAttribute,
  type ProductDeliveryStep,
  type ProductQA,
  type ProductReview,
  type SkuView,
  type SpecAxis,
  type SpecOption,
  type ProductPluginUpdate,
  type PublicAppRelease,
  formatSpecValidity,
  isPublicSku,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { useAuth } from "~/lib/auth"
import { toast } from "sonner"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage, useAuthImageUrl } from "~/components/auth-image"
import { ColorSwatch } from "~/components/mall/color-swatch"
import { ShopIdentity } from "~/components/mall/shop-identity"
import { useCart } from "~/components/cart-context"
import { useOpenCartPanel } from "~/routes/mall/_layout"
import { RichTextView } from "~/components/rich-text-editor"
import { ReleaseNotes } from "~/components/release-notes"
import { FormPreview } from "~/components/form-schema/form-preview"
import {
  AppPlatformStrip,
  AppReleaseTimeline,
} from "~/components/mall/app-platforms"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { HoloCard } from "~/components/ui/holo-card"
import { PayMethodSelect } from "~/components/pay-method-select"
import { BiliBuyPanel } from "~/components/mall/bili-buy"
import { usePurchaseLimit } from "~/components/mall/purchase-limit"
import { storefrontPath } from "~/lib/shop-paths"

export default function MallProductPage() {
  const { code, shopCode } = useParams()
  if (!code) return null
  return <ProductView code={code} shopCode={shopCode} />
}

function ProductView({ code, shopCode }: { code: string; shopCode?: string }) {
  const navigate = useNavigate()
  const { user } = useAuth()
  // 主图当前索引：提升到 ProductView，左侧独立的缩略图列与右侧大图共享同一份状态
  const [coverIndex, setCoverIndex] = React.useState(0)
  const fullQuery = useQuery({
    queryKey: queryKeys.products.publicDetail(code, shopCode),
    queryFn: () => productApi.publicFull(code, shopCode),
  })
  const product = fullQuery.data?.product

  const addonsQuery = useQuery({
    queryKey: queryKeys.addons.publicList(code, shopCode),
    queryFn: () => addonApi.publicListByCode(code, shopCode),
  })

  // 增项 option_code → label 映射（PriceBar 明细行展示中文名）
  const addonLabelByCode = React.useMemo(() => {
    const map = new Map<string, string>()
    for (const g of addonsQuery.data ?? []) {
      for (const o of g.Options) map.set(o.code, o.label)
    }
    return map
  }, [addonsQuery.data])

  const axes = fullQuery.data?.axes ?? []
  const skus = React.useMemo(
    () => (fullQuery.data?.skus ?? []).filter(isPublicSku),
    [fullQuery.data?.skus],
  )
  const currencies = fullQuery.data?.currencies ?? []

  // 同 axis 下的所有 option_id 集合（来自所有 active SKU）
  const optionsByAxis = React.useMemo(() => {
    const map = new Map<number, Set<number | "null">>()
    for (const a of axes) map.set(a.id, new Set())
    for (const sku of skus) {
      for (const so of sku.options ?? []) {
        const set = map.get(so.axis_id)
        if (!set) continue
        set.add(so.option_id ?? "null")
      }
    }
    return map
  }, [axes, skus])

  // option_id → 该选项参与的所有 SKU 中、启用价目的最低基础价（取最低数值，连同其币种 code）。
  // 同时携带对应 SkuPrice 的 compare_at_price（划线价），仅当数值大于现价时显示。
  const minPriceByOption = React.useMemo(() => {
    const map = new Map<
      number,
      {
        price: string
        num: number
        code: string
        compareAt?: string
      }
    >()
    for (const sku of skus) {
      const prices = (sku.prices ?? []).filter((p) => p.is_enabled)
      if (prices.length === 0) continue
      let minP: {
        num: number
        price: string
        code: string
        compareAt?: string
      } | null = null
      for (const p of prices) {
        const n = Number(p.price)
        if (!isFinite(n)) continue
        if (!minP || n < minP.num) {
          // compare_at 仅在严格大于现价时视为有效划线价
          let compareAt: string | undefined
          if (p.compare_at_price) {
            const cn = Number(p.compare_at_price)
            if (isFinite(cn) && cn > n) compareAt = p.compare_at_price
          }
          minP = {
            num: n,
            price: p.price,
            code: p.currency_code ?? "",
            compareAt,
          }
        }
      }
      if (!minP) continue
      for (const so of sku.options ?? []) {
        if (so.option_id == null) continue
        const cur = map.get(so.option_id)
        if (!cur || minP.num < cur.num) {
          map.set(so.option_id, {
            price: minP.price,
            num: minP.num,
            code: minP.code,
            compareAt: minP.compareAt,
          })
        }
      }
    }
    return map
  }, [skus])

  // 2) 已选选项
  const [picks, setPicks] = React.useState<Record<number, number | null>>({})

  // 当前已选规格的友好名称（多个轴用 " / " 连接），用于 PriceBar 单价行
  const skuLabel = React.useMemo(() => {
    if (axes.length === 0) return ""
    const parts: string[] = []
    for (const a of axes) {
      const optId = picks[a.id]
      if (optId == null) continue
      const opt = (a.options ?? []).find((o) => o.id === optId)
      if (opt) parts.push(opt.label)
    }
    return parts.join(" / ")
  }, [axes, picks])

  // 切到不同商品时重置
  React.useEffect(() => {
    setPicks({})
  }, [product?.id])

  // 3) 找到匹配的 SKU
  const matchedSku = React.useMemo<SkuView | null>(() => {
    if (axes.length === 0) return skus[0] ?? null
    if (axes.some((a) => picks[a.id] === undefined)) return null
    for (const sku of skus) {
      let ok = true
      for (const a of axes) {
        const want = picks[a.id]
        const got = (sku.options ?? []).find((o) => o.axis_id === a.id)
        const gotID = got?.option_id ?? null
        if (gotID !== want) {
          ok = false
          break
        }
      }
      if (ok) return sku
    }
    return null
  }, [axes, picks, skus])

  // 4) 选定 SKU 可用的币种交集
  const availableCurrencyCodes = React.useMemo<string[]>(() => {
    if (!matchedSku) return []
    const idSet = new Set(
      (matchedSku.prices ?? [])
        .filter((p) => p.is_enabled)
        .map((p) => p.currency_id),
    )
    return currencies.filter((c) => idSet.has(c.id)).map((c) => c.code)
  }, [matchedSku, currencies])

  const [currencyCode, setCurrencyCode] = React.useState<string>("")
  const [payChannel, setPayChannel] = React.useState<"wallet" | "offline">(
    "wallet",
  )
  const offlineCurrencyCode =
    matchedSku?.offline_enabled && matchedSku.offline_currency_code
      ? matchedSku.offline_currency_code
      : ""
  const [addonOptionCodes, setAddonOptionCodes] = React.useState<string[]>([])
  React.useEffect(() => {
    setPayChannel("wallet")
    setCurrencyCode("")
    setAddonOptionCodes([])
  }, [matchedSku?.id])
  React.useEffect(() => {
    // 唯一结算选项直接选中；多个渠道时保留用户选择。
    if (availableCurrencyCodes.length + Number(Boolean(offlineCurrencyCode)) === 1) {
      const channel = offlineCurrencyCode ? "offline" : "wallet"
      const code = offlineCurrencyCode || availableCurrencyCodes[0]
      if (payChannel !== channel) setPayChannel(channel)
      if (currencyCode !== code) setCurrencyCode(code)
      return
    }
    if (payChannel === "offline") {
      if (!offlineCurrencyCode) {
        setPayChannel("wallet")
        setCurrencyCode("")
        return
      }
      if (currencyCode && currencyCode !== offlineCurrencyCode) {
        setPayChannel("wallet")
        setCurrencyCode("")
      }
      return
    }
    if (currencyCode && !availableCurrencyCodes.includes(currencyCode)) {
      setCurrencyCode("")
    }
  }, [
    availableCurrencyCodes,
    currencyCode,
    payChannel,
    offlineCurrencyCode,
  ])

  // 6) Preview
  const [qty] = React.useState(1)
  const [preview, setPreview] = React.useState<PreviewResult | null>(null)
  const [previewError, setPreviewError] = React.useState<string | null>(null)
  const [previewing, setPreviewing] = React.useState(false)

  React.useEffect(() => {
    if (!matchedSku || !currencyCode) {
      setPreview(null)
      return
    }
    let cancelled = false
    const run = async () => {
      setPreviewing(true)
      setPreviewError(null)
      try {
        const res = await orderApi.preview({
          sku_code: matchedSku.code,
          qty,
          addon_option_codes: addonOptionCodes,
          currency_code: currencyCode,
          pay_channel: payChannel,
        })
        if (!cancelled) setPreview(res)
      } catch (e) {
        if (!cancelled) {
          setPreviewError(e instanceof ApiError ? e.message : "预览失败")
          setPreview(null)
        }
      } finally {
        if (!cancelled) setPreviewing(false)
      }
    }
    const id = window.setTimeout(run, 200)
    return () => {
      cancelled = true
      window.clearTimeout(id)
    }
  }, [matchedSku?.code, currencyCode, addonOptionCodes, qty, payChannel])

  // 7) 每人限购（已登录时查自己买过几件）+ 购物车 + 立即结账
  const limit = usePurchaseLimit(product, code, shopCode, !!user)
  const cart = useCart()
  const openCartPanel = useOpenCartPanel()
  const addToCart = async (): Promise<boolean> => {
    if (!user) {
      navigate(
        `/login?redirect=${encodeURIComponent(window.location.pathname + window.location.search)}`
      )
      toast.info("请先登录后再加入购物车或下单")
      return false
    }
    if (!matchedSku || !currencyCode) {
      toast.error("请先选择规格与结算方式")
      return false
    }
    if (!preview?.valid) {
      toast.error("当前规格暂不可下单")
      return false
    }
    if (limit.reached) {
      toast.error(`${limit.note}，不能再买了`)
      return false
    }
    const addonLabels: string[] = []
    for (const c of addonOptionCodes) {
      for (const g of addonsQuery.data ?? []) {
        const opt = g.Options.find((o) => o.code === c)
        if (opt) addonLabels.push(opt.label)
      }
    }
    try {
      await cart.add({
        productCode: code,
        productName: product?.name ?? code,
        productCover: product?.cover_url ?? "",
        skuCode: matchedSku.code,
        qty,
        addonOptionCodes,
        addonLabels,
        currencyCode,
        payChannel,
        unitPriceSnapshot: preview.unit_price_final,
      })
      toast.success("已加入购物车")
      // 加入成功后自动展开右侧购物车面板，便于继续下一步操作。
      openCartPanel()
      return true
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "加入购物车失败")
      return false
    }
  }
  const buyNow = async () => {
    // 加入成功后已展开结算面板，主区域继续保留商品详情。
    await addToCart()
  }

  // 每个 SpecOption 对应的封面：取该选项参与的第一个有 cover_url 的 SKU；
  // 否则回退到选项自身的 swatch_url。
  const coverByOption = React.useMemo(() => {
    const m = new Map<number, string>()
    for (const sku of skus) {
      if (!sku.cover_url) continue
      for (const so of sku.options ?? []) {
        if (so.option_id == null) continue
        if (m.has(so.option_id)) continue
        m.set(so.option_id, sku.cover_url)
      }
    }
    for (const a of axes) {
      for (const o of a.options ?? []) {
        if (m.has(o.id)) continue
        if (o.swatch_url) m.set(o.id, o.swatch_url)
      }
    }
    return m
  }, [skus, axes])

  // 每个 SpecOption 对应的"图集"：用于 HoloCard 翻面时切换轮播图。
  // 优先级：所有命中 SKU 的 cover_url + media_urls/media_by_sku，再 fallback 到选项 swatch_url。
  const imagesByOption = React.useMemo(() => {
    const m = new Map<number, string[]>()
    const pushTo = (id: number, raw?: string) => {
      const r = resolveFileUrl(raw)
      if (!r) return
      const arr = m.get(id) ?? []
      if (arr.includes(r)) return
      arr.push(r)
      m.set(id, arr)
    }
    for (const sku of skus) {
      const skuMedia = fullQuery.data?.media_by_sku?.[sku.id] ?? []
      const skuUrls =
        sku.media_urls && sku.media_urls.length > 0
          ? sku.media_urls
          : skuMedia
              .slice()
              .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
              .map((mm) => mm.url)
      for (const so of sku.options ?? []) {
        if (so.option_id == null) continue
        if (sku.cover_url) pushTo(so.option_id, sku.cover_url)
        for (const u of skuUrls) pushTo(so.option_id, u)
      }
    }
    for (const a of axes) {
      for (const o of a.options ?? []) {
        if (!m.has(o.id) && o.swatch_url) pushTo(o.id, o.swatch_url)
      }
    }
    return m
  }, [skus, axes, fullQuery.data?.media_by_sku])

  const coverImages = React.useMemo<string[]>(() => {
    const urls: string[] = []
    const seen = new Set<string>()
    const push = (u?: string) => {
      const r = resolveFileUrl(u)
      if (!r || seen.has(r)) return
      seen.add(r)
      urls.push(r)
    }

    // 优先级：addon(replaces_media) > sku > 商品默认
    const groups = addonsQuery.data ?? []
    const addonHits: Array<{ sortOrder: number; urls: string[] }> = []
    for (const g of groups) {
      for (const o of g.Options) {
        if (!addonOptionCodes.includes(o.code)) continue
        if (!o.replaces_media) continue
        if (!o.media_urls || o.media_urls.length === 0) continue
        addonHits.push({
          sortOrder: 0,
          urls: o.media_urls,
        })
      }
    }
    if (addonHits.length > 0) {
      // 选第一个命中（按 picked 顺序）
      for (const u of addonHits[0]!.urls) push(u)
      if (urls.length > 0) return urls
    }

    if (matchedSku) {
      push(matchedSku.cover_url)
      const skuMediaList = fullQuery.data?.media_by_sku?.[matchedSku.id] ?? []
      const skuUrls =
        matchedSku.media_urls && matchedSku.media_urls.length > 0
          ? matchedSku.media_urls
          : skuMediaList
              .slice()
              .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
              .map((m) => m.url)
      for (const u of skuUrls) push(u)
      if (urls.length > 0) return urls
    }

    const defaultMedia = fullQuery.data?.media ?? []
    const sorted = [...defaultMedia]
      .filter((m) => m.kind === "cover" || m.kind === "gallery")
      .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
    for (const m of sorted) if (m.kind === "cover") push(m.url)
    for (const m of sorted) if (m.kind === "gallery") push(m.url)
    if (urls.length === 0) push(product?.cover_url)
    return urls
  }, [
    addonsQuery.data,
    addonOptionCodes,
    matchedSku,
    fullQuery.data?.media,
    fullQuery.data?.media_by_sku,
    product?.cover_url,
  ])

  if (fullQuery.isPending) {
    return <ProductSkeleton />
  }
  if (fullQuery.isError || !product) {
    return (
      <div className="mx-auto max-w-4xl px-4 py-12">
        <Card className="p-12 text-center text-sm text-muted-foreground">
          商品不存在或已下架
        </Card>
      </div>
    )
  }

  return (
    <div className="flex w-full min-w-0 max-w-full items-start justify-center gap-3 overflow-x-clip md:gap-4">
      {/* 整页级别的左侧缩略图列：独立于中央 max-w-6xl 内容容器之外，
          通过 outer flex 的 justify-center 与 max-w-6xl 组成"居中分组"，
          让缩略图列贴着中央内容的左边缘（即整体右靠）。lg 及以下隐藏。 */}
      <div className="hidden shrink-0 pt-4 md:pt-8 lg:block">
        <div className="w-20 sm:w-24">
          <CoverThumbs
            images={coverImages}
            index={coverIndex}
            onSelect={setCoverIndex}
          />
        </div>
      </div>
      <div className="grid w-full min-w-0 max-w-6xl gap-6 md:gap-8 px-3 pt-4 pb-4 md:px-4 md:pt-8 lg:grid-cols-[minmax(0,1fr)_380px]">
      <div className="flex min-w-0 flex-col gap-6 lg:col-start-1 lg:row-start-1">
        <Cover
          product={product}
          images={coverImages}
          index={coverIndex}
          onIndexChange={setCoverIndex}
        />
      </div>

      {/* 价格条（桌面 sticky；移动端紧跟 Cover 后展示） */}
      <aside className="flex min-w-0 max-w-full flex-col gap-5 lg:col-start-2 lg:row-start-1 lg:row-span-2 lg:sticky lg:top-8 lg:self-start">
        {/* 工坊订单兑换、下载安装包在左侧 ContentTabs 里，各占一个标签 */}
        {/* 面包屑 */}
        <ProductBreadcrumb
          categoryId={product.category_id ?? null}
          productName={product.name}
          shopCode={shopCode}
        />

        {/* 标题区 */}
        <div className="flex flex-col gap-3">
          <h1 className="text-3xl font-semibold tracking-tight text-balance md:text-4xl">
            {product.name}
          </h1>
          <div className="flex flex-wrap items-center gap-2">
            <ProductTypeHint type={product.product_type} />
            {(fullQuery.data?.merchant || product.merchant_code) && (
              <ShopIdentity
                surface="mall"
                code={fullQuery.data?.merchant?.code ?? product.merchant_code}
                name={fullQuery.data?.merchant?.name ?? product.merchant_name ?? "店铺"}
                logoUrl={
                  fullQuery.data?.merchant?.logo_url ?? product.merchant_logo_url
                }
                size="md"
              />
            )}
          </div>
          {product.subtitle && (
            <p className="text-base text-muted-foreground text-pretty">
              {product.subtitle}
            </p>
          )}
          {product.brief && (
            <p className="text-sm text-muted-foreground text-pretty">
              {product.brief}
            </p>
          )}
          {(fullQuery.data?.app_releases?.length ?? 0) > 0 ? (
            <AppPlatformStrip releases={fullQuery.data!.app_releases!} />
          ) : null}
        </div>

        {/* 规格选择 */}
        {axes.length > 0 && (
          <section className="flex flex-col gap-3">
            {axes.map((a) => {
              const legal = optionsByAxis.get(a.id) ?? new Set()
              return (
                <div key={a.id} className="flex flex-col gap-2">
                  <div className="flex flex-col leading-tight">
                    <h2 className="text-sm font-medium tracking-tight">
                      {a.name}
                      {a.display_mode === "duration" ? (
                        <span className="ml-1.5 text-xs font-normal text-muted-foreground">
                          许可证时长
                        </span>
                      ) : null}
                    </h2>
                    {a.description && (
                      <p className="text-xs text-muted-foreground">
                        {a.description}
                      </p>
                    )}
                  </div>
                  <AxisRow
                    axis={a}
                    options={a.options ?? []}
                    legal={legal}
                    selected={picks[a.id]}
                    minPriceByOption={minPriceByOption}
                    coverByOption={coverByOption}
                    imagesByOption={imagesByOption}
                    onPick={(opt) =>
                      setPicks((prev) => ({ ...prev, [a.id]: opt }))
                    }
                  />
                </div>
              )
            })}
          </section>
        )}
        {addonsQuery.data && addonsQuery.data.length > 0 && (
          <section className="flex flex-col gap-2">
            <h2 className="text-sm font-medium tracking-tight">增项</h2>
            <AddonsBlock
              groups={addonsQuery.data}
              picked={addonOptionCodes}
              onPickedChange={setAddonOptionCodes}
              skuID={matchedSku?.id}
            />
          </section>
        )}
        {fullQuery.data?.bili_buy?.length ? (
          <Card className="p-5">
            <BiliBuyPanel
              items={fullQuery.data.bili_buy}
              code={code}
              shopCode={shopCode}
            />
          </Card>
        ) : null}
        {!fullQuery.data?.bili_only && (
          <PriceBar
            preview={preview}
            previewing={previewing}
            previewError={previewError}
            availableCurrencyCodes={availableCurrencyCodes}
            currencyCode={currencyCode}
            payChannel={payChannel}
            offlineCurrencyCode={offlineCurrencyCode}
            onSelectPayment={(ch, code) => {
              setPayChannel(ch)
              setCurrencyCode(code)
            }}
            matchedSku={matchedSku}
            axesNeeded={axes.length}
            axesPicked={Object.keys(picks).length}
            addonLabelByCode={addonLabelByCode}
            skuLabel={skuLabel}
            limitNote={limit.note}
            limitReached={limit.reached}
            onAddToCart={addToCart}
            onBuyNow={buyNow}
          />
        )}
      </aside>

      <div className="flex min-w-0 max-w-full flex-col gap-6 lg:col-start-1 lg:row-start-2">
        <ContentTabs
          product={product}
          code={code}
          shopCode={shopCode}
          attributes={fullQuery.data?.attributes ?? []}
          deliverySteps={fullQuery.data?.delivery_steps ?? []}
          pluginUpdates={fullQuery.data?.plugin_updates ?? []}
          appReleases={fullQuery.data?.app_releases ?? []}
          skuId={matchedSku?.id}
          skuCode={matchedSku?.code}
          addonOptionCodes={addonOptionCodes}
        />
      </div>
      </div>
    </div>
  )
}

function Cover({
  product,
  images,
  index: controlledIndex,
  onIndexChange,
}: {
  product: { cover_url?: string; name: string }
  images: string[]
  /** 受控索引：调用方持有 state 时传入，与左侧独立的缩略图列同步 */
  index?: number
  onIndexChange?: (i: number) => void
}) {
  const [uncontrolledIndex, setUncontrolledIndex] = React.useState(0)
  const isControlled = controlledIndex != null && !!onIndexChange
  const index = isControlled ? controlledIndex! : uncontrolledIndex
  const setIndex = (i: number) => {
    if (isControlled) onIndexChange!(i)
    else setUncontrolledIndex(i)
  }
  // 图集变化时（切换 SKU/加价）回退到第一张
  const sig = images.join("|")
  React.useEffect(() => {
    setIndex(0)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sig])

  const total = images.length
  const goto = (i: number) => {
    if (total === 0) return
    setIndex(((i % total) + total) % total)
  }

  // 触摸滑动
  const startX = React.useRef<number | null>(null)
  const onTouchStart = (e: React.TouchEvent) => {
    startX.current = e.touches[0]?.clientX ?? null
  }
  const onTouchEnd = (e: React.TouchEvent) => {
    if (startX.current == null) return
    const dx = (e.changedTouches[0]?.clientX ?? 0) - startX.current
    if (Math.abs(dx) > 40) goto(index + (dx < 0 ? 1 : -1))
    startX.current = null
  }

  if (total === 0) {
    return (
      <div className="aspect-video w-full overflow-hidden rounded-3xl bg-zinc-100 dark:bg-zinc-800/50">
        <div
          aria-hidden
          className="flex size-full items-center justify-center"
        >
          <ShutterText
            text="NO COVER"
            trigger="scroll"
            className="text-4xl tracking-widest"
          />
        </div>
      </div>
    )
  }

  return (
    <div
      className="group relative w-full min-w-0 max-w-full overflow-hidden rounded-3xl bg-zinc-100 dark:bg-zinc-800/50"
      onTouchStart={onTouchStart}
      onTouchEnd={onTouchEnd}
    >
        {/* 宽度固定（w-full），高度跟随当前图原始比例自适应。
            多图切换：用 key 触发 crossfade（替代原 translateX 滑条），新图直接定义容器高度。 */}
        <AnimatePresence mode="wait" initial={false}>
          <motion.div
            key={sig + ":" + index}
            initial={{ opacity: 0, scale: 1.015 }}
            animate={{ opacity: 1, scale: 1 }}
            exit={{ opacity: 0, scale: 0.99 }}
            transition={{ duration: 0.22, ease: [0.32, 0.72, 0, 1] }}
            className="w-full min-w-0 max-w-full"
          >
            {/* 显式锁死最大宽度：图片有自身固有尺寸，若上游某层 min-width:auto
                没被 min-w-0 抹掉，w-full 可能被 max-content 撑爆。max-w-full
                双保险，确保任何情况下不溢出列宽。 */}
            <AuthImage
              src={images[index]}
              alt={`${product.name} ${index + 1}`}
              draggable={false}
              className="block h-auto w-full max-w-full object-contain"
              wrapperClassName="block w-full max-w-full"
            />
          </motion.div>
        </AnimatePresence>

        {total > 1 && (
          <>
            <button
              type="button"
              aria-label="上一张"
              onClick={() => goto(index - 1)}
              className="absolute left-2 top-1/2 -translate-y-1/2 inline-flex size-9 items-center justify-center rounded-full bg-background/70 text-foreground shadow-sm backdrop-blur-md transition-opacity duration-150 opacity-0 group-hover:opacity-100 hover:bg-background active:scale-95"
            >
              <ChevronLeftIcon className="size-5" />
            </button>
            <button
              type="button"
              aria-label="下一张"
              onClick={() => goto(index + 1)}
              className="absolute right-2 top-1/2 -translate-y-1/2 inline-flex size-9 items-center justify-center rounded-full bg-background/70 text-foreground shadow-sm backdrop-blur-md transition-opacity duration-150 opacity-0 group-hover:opacity-100 hover:bg-background active:scale-95"
            >
              <ChevronRightIcon className="size-5" />
            </button>
            <div className="absolute right-2 top-2 rounded-full bg-foreground/60 px-2 py-0.5 text-[11px] font-medium tabular-nums text-background backdrop-blur">
              {index + 1} / {total}
            </div>
          </>
        )}
    </div>
  )
}

/**
 * 独立的左侧缩略图竖列。状态由 ProductView 提升上来，与 <Cover /> 共享 index。
 * 仅在 lg+ 屏幕显示，避免移动端布局变窄到不可用。
 */
function CoverThumbs({
  images,
  index,
  onSelect,
}: {
  images: string[]
  index: number
  onSelect: (i: number) => void
}) {
  if (images.length < 2) return null
  return (
    <div className="flex flex-col gap-3">
      {images.map((src, i) => (
        <button
          key={src + i}
          type="button"
          onClick={() => onSelect(i)}
          aria-label={`切换到第 ${i + 1} 张`}
          className={cn(
            "relative aspect-square w-full overflow-hidden rounded-2xl bg-zinc-100 transition-[opacity,scale] duration-150 active:scale-[0.96] dark:bg-zinc-800/50",
            i === index ? "opacity-100" : "opacity-80 hover:opacity-100",
          )}
        >
          <AuthImage
            src={src}
            alt=""
            className="size-full object-cover"
            wrapperClassName="size-full"
            draggable={false}
          />
        </button>
      ))}
    </div>
  )
}

function AxisRow({
  axis,
  options,
  legal,
  selected,
  minPriceByOption,
  coverByOption,
  imagesByOption,
  onPick,
}: {
  axis: SpecAxis
  options: SpecOption[]
  legal: Set<number | "null">
  selected: number | null | undefined
  minPriceByOption: Map<
    number,
    {
      price: string
      num: number
      code: string
      compareAt?: string
    }
  >
  coverByOption?: Map<number, string>
  imagesByOption?: Map<number, string[]>
  onPick: (optionID: number | null) => void
}) {
  // 展示该轴下所有启用选项。
  // - 若该轴已有任意 SKU 引用（legal 非空）：未被 SKU 覆盖的选项标灰禁用；
  // - 若 legal 为空（通常是 SKU 全为 hidden 或尚未生成）：全部可点，避免规格区"全灰"。
  // "不选"作为虚拟选项放在末尾（仅当轴 is_required=false）。
  const hasAnyLegal = legal.size > 0
  const items: Array<{
    id: number | null
    label: string
    description?: string
    available: boolean
  }> = options.map((o) => {
    const validity =
      axis.display_mode === "duration" ? formatSpecValidity(o) : ""
    const extra =
      validity && validity !== o.label ? validity : undefined
    return {
      id: o.id,
      label: o.label,
      description: o.description?.trim() || extra,
      available: hasAnyLegal ? legal.has(o.id) : true,
    }
  })
  if (!axis.is_required) {
    items.push({
      id: null,
      label: "不选",
      available: hasAnyLegal ? legal.has("null") : true,
    })
  }

  if (axis.display_mode === "color") {
    // 颜色选择器：无边框圆形色块，选中加 ring/shadow
    return (
      <div className="flex flex-wrap items-center gap-3 py-1">
        {items.map((it) => {
          const active = selected === it.id
          const disabled = !it.available
          const colorHex =
            it.id != null
              ? options.find((o) => o.id === it.id)?.color_hex
              : undefined
          return (
            <ColorSwatch
              key={String(it.id)}
              colorHex={colorHex}
              label={it.label}
              active={active}
              disabled={disabled}
              onClick={() => onPick(active ? (null as never) : it.id)}
            />
          )
        })}
      </div>
    )
  }

  // 把"有封面图的选项"渲染为 HoloCard 两列网格，其余仍走单列 PlanRow。
  const itemsWithImages = items.filter(
    (it) => it.id != null && (imagesByOption?.get(it.id)?.length ?? 0) > 0,
  )
  const itemsWithoutImages = items.filter(
    (it) => !(it.id != null && (imagesByOption?.get(it.id)?.length ?? 0) > 0),
  )

  const renderRow = (it: (typeof items)[number], asCard: boolean) => {
    const active = selected === it.id
    const disabled = !it.available
    const minPrice = it.id != null ? minPriceByOption.get(it.id) : undefined
    const subtitle = disabled
      ? "暂无对应规格组合"
      : it.description?.trim()
        ? it.description
        : minPrice
          ? "可下单"
          : "无可用价格"
    const coverRaw = it.id != null ? coverByOption?.get(it.id) : undefined
    const coverUrl = resolveFileUrl(coverRaw)
    const cardImages = it.id != null ? imagesByOption?.get(it.id) ?? [] : []
    const priceText = minPrice ? formatAmount(minPrice.price) : undefined
    const priceUnit = minPrice?.code ? currencyLabel(minPrice.code) : undefined
    const priceCompareAt = minPrice?.compareAt
      ? formatAmount(minPrice.compareAt)
      : undefined
    if (asCard && cardImages.length > 0) {
      return (
        <HoloPlanCard
          key={String(it.id)}
          active={active}
          disabled={disabled}
          title={it.label}
          subtitle={subtitle}
          price={priceText}
          priceUnit={priceUnit}
          priceCompareAt={priceCompareAt}
          priceTrailingHint={minPrice ? "起" : undefined}
          axisName={axis.name}
          images={cardImages}
          onPick={() => onPick(active ? (null as never) : it.id)}
        />
      )
    }
    return (
      <PlanRow
        key={String(it.id)}
        active={active}
        disabled={disabled}
        title={it.label}
        subtitle={subtitle}
        price={priceText}
        priceUnit={priceUnit}
        priceCompareAt={priceCompareAt}
        priceTrailingHint={minPrice ? "起" : undefined}
        imageUrl={coverUrl}
        onClick={() => onPick(active ? (null as never) : it.id)}
      />
    )
  }

  return (
    <div className="flex flex-col gap-3">
      {itemsWithImages.length > 0 && (
        <div className="grid grid-cols-2 gap-3">
          {itemsWithImages.map((it) => renderRow(it, true))}
        </div>
      )}
      {itemsWithoutImages.length > 0 && (
        <div className="flex flex-col gap-2">
          {itemsWithoutImages.map((it) => renderRow(it, false))}
        </div>
      )}
    </div>
  )
}

// HoloPlanCard：用 HoloCard 展示带封面的可选项；
// - 顶部左侧显示 axisName（作为"logo"），右侧显示价格
// - 底部显示 名称 + 简介 + logo
// - 每次点击翻面同时切换轮播图，并把当前选项设为已选中
function HoloPlanCard({
  active,
  disabled,
  title,
  subtitle,
  price,
  priceUnit,
  priceCompareAt,
  priceTrailingHint,
  axisName,
  images,
  onPick,
}: {
  active: boolean
  disabled?: boolean
  title: string
  subtitle?: string
  price?: string
  priceUnit?: string
  priceCompareAt?: string
  priceTrailingHint?: string
  axisName: string
  images: string[]
  onPick: () => void
}) {
  const [idx, setIdx] = React.useState(0)
  const cur = images[idx % images.length] ?? images[0]
  // 受保护图片：转成 blob URL 后再喂给 HoloCard 的 backgroundImage
  const { url: authUrl } = useAuthImageUrl(cur)
  // 卡片翻面状态：与外部 active 同步（被取消选中时会自动翻回正面）
  const [flipped, setFlipped] = React.useState(active)
  React.useEffect(() => {
    setFlipped(active)
  }, [active])
  const priceLabel = price
    ? `${price}${priceUnit ? ` ${priceUnit}` : ""}${
        priceTrailingHint ? ` ${priceTrailingHint}` : ""
      }`
    : "—"
  // 设计尺寸：内部按 160×224 排版；外层用 container query 把它等比缩放到列宽。
  const DESIGN_W = 160
  const DESIGN_H = 224
  return (
    <div
      className={cn(
        "transition-[opacity,filter] duration-150",
        disabled && "pointer-events-none opacity-40 grayscale",
      )}
    >
      <div
        className="relative w-full overflow-visible"
        style={{
          aspectRatio: `${DESIGN_W} / ${DESIGN_H}`,
          containerType: "inline-size",
        }}
      >
        <div
          className="absolute top-0 left-0 origin-top-left"
          style={{
            width: DESIGN_W,
            height: DESIGN_H,
            transform: `scale(calc(100cqw / ${DESIGN_W}))`,
          }}
        >
          <HoloCard
            data={{
              // 翻到背面时，底部卡片的文字直接换成"已选择"，且不展示副标题
              name: flipped ? "已选择" : title,
              subtitle: flipped ? undefined : subtitle,
              description: flipped ? undefined : subtitle,
              backgroundImage: authUrl || undefined,
              badge: priceLabel,
            }}
            width={DESIGN_W}
            height={DESIGN_H}
            mirrorBack
            compact
            showSparkles
            flipped={flipped}
            branding={{
              logoNode: (
                <span className="text-[11px] font-medium tracking-wide text-white/90">
                  {axisName}
                </span>
              ),
            }}
            onFlip={(next) => {
              if (disabled) return
              setFlipped(next)
              setIdx((n) =>
                images.length > 0 ? (n + 1) % images.length : 0,
              )
              onPick()
            }}
          />
        </div>
      </div>
      {priceCompareAt && (
        <div className="mt-1 text-center text-[11px] text-muted-foreground line-through tabular-nums">
          {priceCompareAt}
          {priceUnit && <span className="ml-0.5">{priceUnit}</span>}
        </div>
      )}
    </div>
  )
}

// 推断价格字符串原本的小数位（"100.00" → 2，"150" → 0）
function decimalsOf(s: string): number {
  const i = s.indexOf(".")
  return i < 0 ? 0 : s.length - i - 1
}

// useDescendingPrice：首次渲染（或 price/compareAt 变更）时，
// 1) 先把现价显示为 compareAt（划线原价），不展示划线
// 2) 短暂停顿后用 cubic ease 把数值动画到 price
// 3) 动画结束后切到 settled，由调用方在主价下方显示划线 compareAt
function useDescendingPrice(price?: string, compareAt?: string) {
  const [displayed, setDisplayed] = React.useState(price ?? "")
  const [settled, setSettled] = React.useState(true)

  React.useEffect(() => {
    if (!price) {
      setDisplayed("")
      setSettled(true)
      return
    }
    if (!compareAt) {
      setDisplayed(price)
      setSettled(true)
      return
    }
    const fromNum = Number(compareAt)
    const toNum = Number(price)
    if (!isFinite(fromNum) || !isFinite(toNum) || toNum >= fromNum) {
      setDisplayed(price)
      setSettled(true)
      return
    }
    const decimals = Math.max(decimalsOf(price), decimalsOf(compareAt))
    setSettled(false)
    setDisplayed(formatAmount(fromNum.toFixed(decimals)))
    let canceled = false
    const t = window.setTimeout(() => {
      if (canceled) return
      const controls = animate(fromNum, toNum, {
        duration: 0.85,
        ease: [0.22, 1, 0.36, 1],
        onUpdate: (v) => {
          if (canceled) return
          setDisplayed(formatAmount(v.toFixed(decimals)))
        },
        onComplete: () => {
          if (canceled) return
          setDisplayed(formatAmount(price))
          setSettled(true)
        },
      })
      return () => controls.stop()
    }, 1000)
    return () => {
      canceled = true
      window.clearTimeout(t)
    }
  }, [price, compareAt])

  return { displayed, settled }
}

function PlanRowPrice({
  price,
  priceUnit,
  priceCompareAt,
  priceTrailingHint,
}: {
  price: string
  priceUnit?: string
  priceCompareAt?: string
  priceTrailingHint?: string
}) {
  const { displayed, settled } = useDescendingPrice(price, priceCompareAt)
  return (
    <span className="flex shrink-0 flex-col items-end leading-tight">
      <span className="text-base font-semibold tabular-nums">
        {displayed}
        {priceUnit && <span className="ml-1">{priceUnit}</span>}
        {priceTrailingHint && settled && (
          <span className="ml-1 text-[11px] font-normal text-muted-foreground">
            {priceTrailingHint}
          </span>
        )}
      </span>
      <AnimatePresence initial={false}>
        {priceCompareAt && settled && (
          <motion.span
            key="compare-at"
            initial={{ opacity: 0, height: 0, marginTop: 0, y: -2 }}
            animate={{
              opacity: 1,
              height: "auto",
              marginTop: 2,
              y: 0,
              transition: {
                height: { duration: 0.35, ease: [0.22, 1, 0.36, 1] },
                marginTop: { duration: 0.35, ease: [0.22, 1, 0.36, 1] },
                y: { duration: 0.35, ease: [0.22, 1, 0.36, 1] },
                opacity: { duration: 0.45, delay: 0.15, ease: "easeOut" },
              },
            }}
            exit={{
              opacity: 0,
              height: 0,
              marginTop: 0,
              y: -2,
              transition: { duration: 0.2, ease: "easeIn" },
            }}
            className="block overflow-hidden text-[11px] font-normal text-muted-foreground/70 line-through tabular-nums"
          >
            {priceCompareAt}
            {priceUnit && <span className="ml-0.5">{priceUnit}</span>}
          </motion.span>
        )}
      </AnimatePresence>
    </span>
  )
}

// PlanRow：方案卡样式的可选项行 — 用于规格 / 增项
function PlanRow({
  active,
  disabled,
  title,
  subtitle,
  price,
  priceUnit,
  priceCompareAt,
  priceTrailingHint,
  imageUrl,
  onClick,
}: {
  active: boolean
  disabled?: boolean
  title: string
  subtitle?: string
  price?: string
  priceUnit?: string
  priceCompareAt?: string
  priceTrailingHint?: string
  /** 可选缩略图（如 SKU 封面、增项选项首图） */
  imageUrl?: string
  onClick: () => void
}) {
  return (
    <button
      type="button"
      disabled={disabled}
      title={disabled ? "暂不可选" : undefined}
      onClick={onClick}
      className={cn(
        "group/plan flex w-full items-center gap-4 rounded-2xl border bg-background px-4 py-3.5 text-left transition-[border-color,background-color,scale] duration-150 active:scale-[0.995]",
        active
          ? "border-foreground/80 ring-1 ring-foreground/80"
          : "border-input hover:border-foreground/40",
        disabled && "cursor-not-allowed opacity-40 hover:border-input",
      )}
    >
      {/* shadcn radio-group-item 视觉同款（非交互元素，由外层 button 控制点击） */}
      <span
        aria-hidden
        data-checked={active || undefined}
        className={cn(
          "relative flex aspect-square size-4 shrink-0 items-center justify-center rounded-full border border-transparent bg-input/90 transition-colors",
          "data-checked:bg-primary data-checked:text-primary-foreground dark:data-checked:bg-primary",
        )}
      >
        {active && (
          <span className="absolute top-1/2 left-1/2 size-2 -translate-x-1/2 -translate-y-1/2 rounded-full bg-primary-foreground dark:size-2.5" />
        )}
      </span>

      {imageUrl && (
        <span className="size-10 shrink-0 overflow-hidden rounded-lg bg-muted ring-1 ring-foreground/5">
          <AuthImage
            src={imageUrl}
            alt=""
            className="size-full object-cover"
            wrapperClassName="size-full"
            draggable={false}
          />
        </span>
      )}

      {/* 标题 + 副标题 */}
      <div className="flex min-w-0 flex-1 flex-col leading-tight">
        <span className="truncate text-sm font-semibold">{title}</span>
        {subtitle && (
          <span className="truncate text-xs text-muted-foreground">
            {subtitle}
          </span>
        )}
      </div>

      {/* 价格 */}
      {price && (
        <PlanRowPrice
          price={price}
          priceUnit={priceUnit}
          priceCompareAt={priceCompareAt}
          priceTrailingHint={priceTrailingHint}
        />
      )}
    </button>
  )
}

function AddonsBlock({
  groups,
  picked,
  onPickedChange,
  skuID,
}: {
  groups: AddonGroupView[]
  picked: string[]
  onPickedChange: (next: string[]) => void
  skuID: number | undefined
}) {
  const togglePick = (code: string, single: boolean, groupCodes: string[]) => {
    const isPicked = picked.includes(code)
    if (single) {
      // 同组内互斥
      const next = picked.filter((c) => !groupCodes.includes(c))
      onPickedChange(isPicked ? next : [...next, code])
    } else {
      onPickedChange(
        isPicked ? picked.filter((c) => c !== code) : [...picked, code],
      )
    }
  }

  return (
    <div className="flex flex-col gap-3">
      {groups.map((g) => {
        const groupCodes = g.Options.map((o) => o.code)
        if (g.display_mode === "color") {
          return (
            <div key={g.ID} className="flex flex-col gap-2">
              <div className="flex flex-col leading-tight">
                <span className="text-sm font-medium tracking-tight">
                  {g.Name}
                </span>
                {g.Description && (
                  <span className="text-xs text-muted-foreground">
                    {g.Description}
                  </span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-3 py-1">
                {g.Options.map((o) => {
                  const applicable = isApplicable(o.applicable_sku_ids, skuID)
                  const checked = picked.includes(o.code)
                  return (
                    <ColorSwatch
                      key={o.id}
                      colorHex={o.color_hex}
                      label={o.label}
                      active={checked}
                      disabled={!applicable}
                      onClick={() =>
                        togglePick(
                          o.code,
                          g.select_mode === "single",
                          groupCodes,
                        )
                      }
                    />
                  )
                })}
              </div>
            </div>
          )
        }
        return (
          <div key={g.ID} className="flex flex-col gap-2">
            {g.Options.map((o) => {
              const applicable = isApplicable(o.applicable_sku_ids, skuID)
              const checked = picked.includes(o.code)
              const priceText =
                o.price_delta_mode === "fixed"
                  ? renderFixedAmount(o.price_delta_amount)
                  : renderMultiplier(o.price_delta_rate)
              const coverUrl = resolveFileUrl(o.cover_url || o.media_urls?.[0])
              return (
                <PlanRow
                  key={o.id}
                  active={checked}
                  disabled={!applicable}
                  title={o.label}
                  subtitle={
                    !applicable
                      ? "当前规格不适用"
                      : g.select_mode === "single"
                        ? "组内单选"
                        : "可多选"
                  }
                  price={priceText || undefined}
                  imageUrl={coverUrl}
                  onClick={() =>
                    togglePick(o.code, g.select_mode === "single", groupCodes)
                  }
                />
              )
            })}
          </div>
        )
      })}
    </div>
  )
}

// 倍率加价的人性化展示：
//   0     → "无加价"
//   0.5   → "+50%"
//   -0.1  → "-10%"
//   0.125 → "+12.5%"（保留必要小数）
function renderMultiplier(rateStr: string | undefined): string {
  const r = Number(rateStr ?? 0)
  if (!isFinite(r) || r === 0) return "无加价"
  const pct = r * 100
  const rounded = Math.abs(pct % 1) < 1e-9 ? pct.toFixed(0) : pct.toFixed(1)
  return r > 0 ? `+${rounded}%` : `${rounded}%`
}

function renderFixedAmount(jsonStr: string | undefined): string {
  if (!jsonStr) return ""
  try {
    const m = JSON.parse(jsonStr) as Record<string, number>
    return Object.entries(m)
      .map(([k, v]) => `${v >= 0 ? "+" : ""}${v} ${k}`)
      .join(" / ")
  } catch {
    return jsonStr
  }
}

function isApplicable(
  jsonStr: string | undefined,
  skuID: number | undefined,
): boolean {
  if (!skuID) return true
  if (!jsonStr) return true
  try {
    const ids = JSON.parse(jsonStr) as number[]
    if (!Array.isArray(ids) || ids.length === 0) return true
    return ids.includes(skuID)
  } catch {
    return true
  }
}

// AnimatedNumber 已抽到 ~/components/motion-number 共享组件 MotionNumber

function PriceBar({
  preview,
  previewing,
  previewError,
  availableCurrencyCodes,
  currencyCode,
  payChannel,
  offlineCurrencyCode,
  onSelectPayment,
  matchedSku,
  axesNeeded,
  axesPicked,
  addonLabelByCode,
  skuLabel,
  limitNote,
  limitReached,
  onAddToCart,
  onBuyNow,
}: {
  preview: PreviewResult | null
  previewing: boolean
  previewError: string | null
  availableCurrencyCodes: string[]
  currencyCode: string
  payChannel: "wallet" | "offline"
  offlineCurrencyCode: string
  onSelectPayment: (ch: "wallet" | "offline", code: string) => void
  matchedSku: SkuView | null
  axesNeeded: number
  axesPicked: number
  addonLabelByCode: Map<string, string>
  skuLabel: string
  /** 「每人限购 N 件，你已买 M 件」；不限购时为 null */
  limitNote: string | null
  /** 已买满限购：两个按钮都不可用 */
  limitReached: boolean
  onAddToCart: () => void
  onBuyNow: () => void
}) {
  const incomplete = axesPicked < axesNeeded || !matchedSku
  return (
    <Card className="p-5">
      <div className="flex flex-col gap-4">
        {incomplete ? (
          <div>
            <div className="text-sm font-semibold">结算方式</div>
            <p className="mt-1 text-xs text-muted-foreground">
              请先选择规格后再选择结算货币
            </p>
          </div>
        ) : (
          <PayMethodSelect
            resetKey={matchedSku?.id ?? "none"}
            item={{
              currencyCode,
              payChannel,
              availableCurrencyCodes,
              offlineEnabled: !!offlineCurrencyCode,
              offlineCurrencyCode,
            }}
            onSelect={onSelectPayment}
          />
        )}

        {/* 价格 */}
        {(() => {
          const labelText = incomplete
            ? `请选择剩余 ${axesNeeded - axesPicked} 个规格`
            : !currencyCode
              ? "请选择结算方式"
              : previewing
                ? "计算中…"
                : "合计"
          return (
            <div className="flex flex-col gap-1">
              <div className="relative h-4 overflow-hidden text-xs text-muted-foreground">
                <AnimatePresence mode="wait" initial={false}>
                  <motion.span
                    key={labelText}
                    initial={{ y: 8, opacity: 0, filter: "blur(2px)" }}
                    animate={{ y: 0, opacity: 1, filter: "blur(0px)" }}
                    exit={{ y: -8, opacity: 0, filter: "blur(2px)" }}
                    transition={{ duration: 0.2, ease: "easeOut" }}
                    className="absolute inset-0 leading-4"
                  >
                    {labelText}
                  </motion.span>
                </AnimatePresence>
              </div>
          <div className="flex items-baseline gap-2">
            <MotionNumber
              value={preview ? formatAmount(preview.line_total) : "—"}
              className="text-3xl font-semibold tracking-tight"
            />
            <span className="text-sm text-muted-foreground tabular-nums">
              {currencyCode
                ? currencyLabel(preview?.currency_code ?? currencyCode)
                : ""}
            </span>
          </div>
            </div>
          )
        })()}

        {/* 明细 */}
        {preview && (preview.addon_breakdown.length > 0 || !preview.valid) && (
          <ul className="flex flex-col gap-1 rounded-lg bg-muted/50 px-3 py-2 text-xs tabular-nums">
            <li className="flex items-center justify-between gap-3">
              <span className="truncate text-muted-foreground">
                {skuLabel || "单价"}
              </span>
              <span className="shrink-0">{preview.unit_base_price}</span>
            </li>
            {preview.addon_breakdown.map((b) => (
              <li
                key={b.option_code}
                className="flex items-center justify-between"
              >
                <span className="text-muted-foreground">
                  {addonLabelByCode.get(b.option_code) ?? b.option_code}
                </span>
                <span>
                  {Number(b.delta_amount) >= 0 ? "+" : ""}
                  {b.delta_amount}
                </span>
              </li>
            ))}
            <li className="mt-1 flex items-center justify-between border-t pt-1">
              <span className="font-medium">合计单价</span>
              <span className="font-medium">{preview.unit_price_final}</span>
            </li>
          </ul>
        )}

        {/* 违例 */}
        {preview && preview.violations.length > 0 && (
          <ul className="flex flex-col gap-1.5">
            {preview.violations.map((v, i) => (
              <li
                key={i}
                className="flex items-start gap-2 rounded-md bg-amber-500/[0.08] px-3 py-2 text-xs text-amber-700 dark:text-amber-400"
              >
                <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0" />
                <span>{v.message}</span>
              </li>
            ))}
          </ul>
        )}

        {previewError && (
          <p className="text-xs text-destructive">{previewError}</p>
        )}

        {limitNote && (
          <p
            className={`text-xs tabular-nums ${limitReached ? "text-amber-700 dark:text-amber-400" : "text-muted-foreground"}`}
          >
            {limitReached ? `${limitNote}，已达到限购` : limitNote}
          </p>
        )}

        <PurchaseTermsNotice />
        <div className="grid grid-cols-2 gap-3">
          <Button
            size="lg"
            disabled={
              previewing ||
              !preview?.valid ||
              !matchedSku ||
              !currencyCode ||
              limitReached
            }
            onClick={onBuyNow}
            className="active:scale-[0.98] [transition-property:background-color,scale] [transition-duration:120ms]"
          >
            <ShoppingBagIcon /> {limitReached ? "已达限购" : "立即结算"}
          </Button>
          <Button
            size="lg"
            variant="secondary"
            disabled={
              previewing ||
              !preview?.valid ||
              !matchedSku ||
              !currencyCode ||
              limitReached
            }
            onClick={onAddToCart}
            className="active:scale-[0.98] [transition-property:background-color,scale] [transition-duration:120ms]"
          >
            加入购物车
          </Button>
        </div>
      </div>
    </Card>
  )
}

// ============================ Breadcrumb ============================

function ProductBreadcrumb({
  categoryId,
  productName,
  shopCode,
}: {
  categoryId: number | null
  productName: string
  shopCode?: string
}) {
  const catQuery = useQuery({
    queryKey: queryKeys.categories.publicList(),
    queryFn: () => categoryApi.publicList(),
  })
  const categoryName = React.useMemo(() => {
    if (categoryId == null) return null
    return catQuery.data?.find((c) => c.id === categoryId)?.name ?? null
  }, [catQuery.data, categoryId])

  return (
    <nav
      aria-label="面包屑"
      className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"
    >
      <Link
        to={storefrontPath(shopCode)}
        className="hover:text-foreground transition-colors"
      >
        商城
      </Link>
      {categoryName && (
        <>
          <ChevronRightIcon className="size-3.5 opacity-60" />
          <span className="hover:text-foreground transition-colors">
            {categoryName}
          </span>
        </>
      )}
      <ChevronRightIcon className="size-3.5 opacity-60" />
      <span className="truncate font-medium text-foreground">{productName}</span>
    </nav>
  )
}

// ============================ Content Tabs ============================

function ContentTabs({
  product,
  code,
  shopCode,
  attributes,
  deliverySteps,
  pluginUpdates,
  appReleases,
  skuId,
  skuCode,
  addonOptionCodes,
}: {
  product: React.ComponentProps<typeof WorkshopRedeem>["product"]
  code: string
  shopCode?: string
  attributes: ProductAttribute[]
  deliverySteps: ProductDeliveryStep[]
  pluginUpdates: ProductPluginUpdate[]
  appReleases: PublicAppRelease[]
  skuId?: number
  skuCode?: string
  addonOptionCodes: string[]
}) {
  const { user } = useAuth()
  // 与标签内的组件共用缓存：可兑换 / 有授权才出现对应标签
  const workshop = useWorkshopAvailability(product.code)
  const entitled = useEntitledApps(product.code)
  const tabs: Array<{
    value: string
    label: string
    show: boolean
    render: () => React.ReactNode
  }> = [
    {
      value: "detail",
      label: "详情",
      show: !!product.detail_md,
      render: () => <RichTextView html={product.detail_md ?? ""} />,
    },
    {
      value: "redeem",
      label: "工坊订单兑换",
      // 查询失败也显示，标签里给出错误和重试
      show: !!user && (!!workshop.data?.enabled || !!workshop.error),
      render: () => <WorkshopRedeem product={product} bare />,
    },
    {
      value: "download",
      label: "下载安装包",
      show: !!user && !!entitled.data?.entitled,
      render: () => (
        <EntitledAppDownloads productCode={product.code} bare />
      ),
    },
    {
      value: "delivery",
      label: "交付流程",
      show: !!product.delivery_note || deliverySteps.length > 0,
      render: () => (
        <DeliveryView note={product.delivery_note} steps={deliverySteps} />
      ),
    },
    {
      value: "forms",
      label: "下单需填",
      show: !!skuCode,
      render: () => (
        <FormPreview
          productCode={code}
          skuCode={skuCode}
          addonOptionCodes={addonOptionCodes}
          shopCode={shopCode}
        />
      ),
    },
    {
      value: "attributes",
      label: "参数",
      show: attributes.length > 0,
      render: () => <AttributesView attributes={attributes} />,
    },
    {
      value: "updates",
      label: "更新",
      show: pluginUpdates.length > 0 || appReleases.length > 0,
      render: () => (
        <div className="flex flex-col gap-8">
          {appReleases.length > 0 ? (
            <AppReleaseTimeline releases={appReleases} />
          ) : null}
          {pluginUpdates.length > 0 ? (
            <PluginUpdatesView updates={pluginUpdates} />
          ) : null}
        </div>
      ),
    },
    {
      value: "qa",
      label: "FAQ",
      show: true,
      render: () => <QASection code={code} shopCode={shopCode} />,
    },
    {
      value: "reviews",
      label: "评价",
      show: true,
      render: () => <ReviewsSection code={code} shopCode={shopCode} />,
    },
  ]
  const visible = tabs.filter((t) => t.show)
  if (visible.length === 0) return null
  return (
    <Tabs defaultValue={visible[0]!.value}>
      {/* 标签多时（最多 9 个）窄一些的桌面宽度放不下：换行而不是撑破布局或藏到滚动里。
          换行后容器高度不定，标签按钮要用固定高度、按内容宽度，否则 h-full / flex-1 会把它们撑变形。 */}
      <TabsList className="max-w-full flex-wrap justify-start self-start rounded-2xl group-data-horizontal/tabs:h-auto *:data-[slot=tabs-trigger]:h-[30px] *:data-[slot=tabs-trigger]:flex-none">
        {visible.map((t) => (
          <TabsTrigger key={t.value} value={t.value}>
            {t.label}
          </TabsTrigger>
        ))}
      </TabsList>
      {visible.map((t) => (
        <TabsContent
          key={t.value}
          value={t.value}
          className="pt-2 min-h-[480px]"
        >
          {t.render()}
        </TabsContent>
      ))}
    </Tabs>
  )
}

function PluginUpdatesView({ updates }: { updates: ProductPluginUpdate[] }) {
  return (
    <ol className="flex flex-col gap-5">
      {updates.map((row) => (
        <li key={`${row.version}-${row.uploaded_at}`} className="flex flex-col gap-2">
          <div className="flex flex-wrap items-baseline gap-2">
            <span className="text-sm font-semibold tabular-nums">{row.version}</span>
            {row.is_latest ? (
              <Badge variant="secondary">最新</Badge>
            ) : null}
            <span className="text-xs tabular-nums text-muted-foreground">
              {formatPluginUploadTime(row.uploaded_at)}
            </span>
          </div>
          <ReleaseNotes body={row.readme_md} />
        </li>
      ))}
    </ol>
  )
}

function formatPluginUploadTime(raw: string) {
  const t = Date.parse(raw)
  if (Number.isNaN(t)) return raw
  return new Date(t).toLocaleString("zh-CN")
}

function DeliveryView({
  note,
  steps,
}: {
  note?: string
  steps: ProductDeliveryStep[]
}) {
  return (
    <div className="flex flex-col gap-4">
      {steps.length > 0 && (
        <ol className="flex flex-col gap-2">
          {steps.map((s) => (
            <li
              key={s.id}
              className="flex gap-3 rounded-2xl bg-canvas p-4"
            >
              <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-foreground text-xs font-medium tabular-nums text-background">
                {s.step_no}
              </span>
              <div className="flex min-w-0 flex-col gap-1">
                <div className="flex flex-wrap items-baseline gap-2">
                  <span className="text-sm font-medium">{s.title}</span>
                  {s.expected_hours != null && (
                    <span className="text-xs tabular-nums text-muted-foreground">
                      ≈ {s.expected_hours} 小时
                    </span>
                  )}
                  {s.owner_role && (
                    <span className="text-xs text-muted-foreground">
                      · {s.owner_role}
                    </span>
                  )}
                </div>
                {s.description && (
                  <RichTextView
                    html={s.description}
                    className="text-sm text-muted-foreground"
                  />
                )}
              </div>
            </li>
          ))}
        </ol>
      )}
      {note && <RichTextView html={note} />}
      {steps.length === 0 && !note && (
        <p className="text-sm text-muted-foreground">暂无交付说明</p>
      )}
    </div>
  )
}

function AttributesView({ attributes }: { attributes: ProductAttribute[] }) {
  // 按 group 字段分组（空 group 归到一起）
  const groups = new Map<string, ProductAttribute[]>()
  for (const a of attributes) {
    const key = a.group ?? ""
    const arr = groups.get(key) ?? []
    arr.push(a)
    groups.set(key, arr)
  }
  return (
    <div className="flex flex-col gap-4">
      {Array.from(groups.entries()).map(([group, items]) => (
        <div
          key={group || "_default"}
          className="flex flex-col gap-2 rounded-2xl bg-canvas p-4"
        >
          {group && (
            <div className="text-xs font-medium text-muted-foreground">
              {group}
            </div>
          )}
          <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1.5 text-sm">
            {items.map((a) => (
              <React.Fragment key={a.id}>
                <dt className="text-muted-foreground">{a.name}</dt>
                <dd className="text-foreground text-pretty">{a.value}</dd>
              </React.Fragment>
            ))}
          </dl>
        </div>
      ))}
    </div>
  )
}

// ============================ FAQ ============================

function QASection({ code, shopCode }: { code: string; shopCode?: string }) {
  const list = useQuery({
    queryKey: queryKeys.qa.publicList(code, shopCode),
    queryFn: () => qaApi.publicListQA(code, { size: 50 }, shopCode),
  })

  const items = list.data?.items ?? []
  if (list.isPending) {
    return <p className="text-sm text-muted-foreground">加载中…</p>
  }
  if (items.length === 0) {
    return <p className="text-sm text-muted-foreground">暂无常见问答</p>
  }
  return (
    <>
      <ul className="flex flex-col gap-3">
        {items.map((q, i) => (
          <li
            key={q.id}
            style={{
              animation: "qa-in 280ms cubic-bezier(0.2,0,0,1) both",
              animationDelay: `${Math.min(i, 8) * 25}ms`,
            }}
          >
            <FAQEntry q={q} />
          </li>
        ))}
      </ul>
      <style>{`
        @keyframes qa-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
      `}</style>
    </>
  )
}

function FAQEntry({ q }: { q: ProductQA }) {
  return (
    <div className="rounded-2xl bg-canvas p-4 text-sm">
      <p className="font-medium text-pretty">Q · {q.question_text}</p>
      <div className="mt-1.5 flex gap-1 text-muted-foreground">
        <span className="shrink-0">A ·</span>
        <RichTextView html={q.answer_text ?? ""} className="flex-1" />
      </div>
    </div>
  )
}

// ============================ Reviews ============================

function ReviewsSection({ code, shopCode }: { code: string; shopCode?: string }) {
  const list = useQuery({
    queryKey: queryKeys.qa.publicReviews(code, {}, shopCode),
    queryFn: () => qaApi.publicListReviews(code, { size: 50 }, shopCode),
  })
  const items = list.data?.items ?? []
  const avg =
    items.length === 0
      ? null
      : items.reduce((s, r) => s + r.rating, 0) / items.length

  return (
    <div className="flex flex-col gap-3">
      {avg !== null && (
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <span className="text-base font-semibold tabular-nums text-foreground">
            {avg.toFixed(1)}
          </span>
          <Stars rating={Math.round(avg)} />
          <span className="tabular-nums">· {items.length}</span>
        </div>
      )}
      {items.length === 0 ? (
        <p className="text-sm text-muted-foreground">暂无评价</p>
      ) : (
        <ul className="flex flex-col gap-3">
          {items.map((r, i) => (
            <li
              key={r.id}
              className="rounded-lg bg-muted/30 p-3"
              style={{
                animation: "rv-in 320ms cubic-bezier(0.2,0,0,1) both",
                animationDelay: `${Math.min(i, 8) * 30}ms`,
              }}
            >
              <ReviewEntry r={r} />
            </li>
          ))}
        </ul>
      )}
      <style>{`
        @keyframes rv-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
      `}</style>
    </div>
  )
}

function ReviewEntry({ r }: { r: ProductReview }) {
  return (
    <div className="text-sm">
      <div className="flex items-center gap-2">
        <Stars rating={r.rating} />
        <span className="text-xs text-muted-foreground tabular-nums">
          {r.is_anonymous ? "匿名用户" : `#${r.reviewer_user_id}`}
          {r.created_at && ` · ${new Date(r.created_at).toLocaleString()}`}
        </span>
      </div>
      <RichTextView html={r.content} className="mt-1.5" />
      {r.reply_text && (
        <div className="mt-2.5 rounded-md bg-background px-3 py-2 ring-1 ring-foreground/5">
          <div className="text-xs text-muted-foreground">商家回复</div>
          <RichTextView html={r.reply_text} className="mt-0.5" />
        </div>
      )}
    </div>
  )
}

function Stars({ rating }: { rating: number }) {
  return (
    <span
      className="inline-flex items-center gap-0.5 text-sm tabular-nums"
      aria-label={`${rating} 星`}
    >
      {[1, 2, 3, 4, 5].map((i) => (
        <span
          key={i}
          aria-hidden
          className={i <= rating ? "text-amber-500" : "text-muted-foreground/25"}
        >
          ★
        </span>
      ))}
    </span>
  )
}

function ProductSkeleton() {
  return (
    <div className="mx-auto grid max-w-6xl gap-6 md:gap-8 px-3 md:px-4 pt-4 md:pt-8 pb-4 lg:grid-cols-[minmax(0,1fr)_380px]">
      <div className="flex flex-col gap-6">
        <Skeleton className="aspect-video w-full rounded-2xl" />
        <Skeleton className="h-8 w-2/3" />
        <Skeleton className="h-4 w-3/4" />
        <Skeleton className="h-32 w-full rounded-xl" />
      </div>
      <Skeleton className="h-64 w-full rounded-xl" />
    </div>
  )
}

function ProductCategoryBadge({ categoryId }: { categoryId: number | null }) {
  const catQuery = useQuery({
    queryKey: queryKeys.categories.publicList(),
    queryFn: () => categoryApi.publicList(),
    enabled: categoryId != null,
  })
  if (categoryId == null) return null
  const name = catQuery.data?.find((c) => c.id === categoryId)?.name
  if (!name) return null
  return <Badge variant="secondary">{name}</Badge>
}

function ProductTypeHint({ type }: { type?: "virtual" | "physical" }) {
  if (!type) return null
  if (type === "virtual") {
    return (
      <span
        className="inline-flex h-6 items-center gap-1 rounded-full bg-emerald-50 px-2.5 text-[11px] font-medium text-emerald-700 ring-1 ring-inset ring-emerald-600/15 dark:bg-emerald-500/10 dark:text-emerald-300"
        title="虚拟商品下单后立即标记为已完成，无需配送"
      >
        <SparklesIcon className="size-3" />
        虚拟 · 下单即得
      </span>
    )
  }
  return (
    <span
      className="inline-flex h-6 items-center gap-1 rounded-full bg-sky-50 px-2.5 text-[11px] font-medium text-sky-700 ring-1 ring-inset ring-sky-600/15 dark:bg-sky-500/10 dark:text-sky-300"
      title="实体礼物在商家发货后会通过快递配送，可在订单中查询物流"
    >
      <PackageIcon className="size-3" />
      实体礼物
    </span>
  )
}
