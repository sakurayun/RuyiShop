import { useWorkshopAvailability, WorkshopRedeemSheet } from "~/components/bili-workshop/redeem"
import { EntitledAppDownloads } from "~/components/mall/app-delivery-panel"
import * as React from "react"
import { PurchaseTermsNotice } from "~/components/purchase-terms-notice"
import { Link, useNavigate, useParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  ArrowLeftIcon,
  CheckIcon,
  ChevronRightIcon,
  MapPinIcon,
  MinusIcon,
  PackageIcon,
  PlusIcon,
  ShoppingBagIcon,
  ShoppingCartIcon,
  SparklesIcon,
  TicketIcon,
  TruckIcon,
} from "lucide-react"

import { AuthImage } from "~/components/auth-image"
import { useCart } from "~/components/cart-context"
import { useAuth } from "~/lib/auth"
import { RichTextView } from "~/components/rich-text-editor"
import { ReleaseNotes } from "~/components/release-notes"
import {
  AppPlatformStrip,
  AppReleaseTimeline,
} from "~/components/mall/app-platforms"
import {
  Sheet,
  SheetContent,
  SheetTitle,
} from "~/components/ui/sheet"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import { addressApi } from "~/lib/api/address"
import {
  merchantApi,
  productApi,
  type ProductCategory,
  type ProductMedia,
  type ProductPluginUpdate,
  type PublicAppRelease,
  type SkuView,
  type SpecAxis,
  type SpecOption,
  formatSpecValidity,
  isPublicSku,
} from "~/lib/api/mall"
import { currencyLabel, formatAmount } from "~/lib/currency"
import {
  pickSkuDisplayPrice,
  skuOfflineCurrencyCode,
  type PayChannel,
} from "~/lib/pay-channel"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { ShopAvatar, ShopIdentity } from "~/components/mall/shop-identity"
import { PayMethodSelect } from "~/components/pay-method-select"
import { BiliBuyDock, BiliBuyPanel } from "~/components/mall/bili-buy"
import { usePurchaseLimit } from "~/components/mall/purchase-limit"

/**
 * /p/:code 与 /:shopCode/p/:code（窄屏）— 移动端商品详情页
 *
 * 布局自上而下：
 *  1. 顶部封面轮播（scroll-snap，可手动左右滑动 + dots 指示器）
 *  2. 主题色价格条（顶部圆角）：左 现价 + 划线价，右 店铺 logo
 *  3. 白色信息卡（顶/底圆角）：
 *     - SKU 行：左 当前 SKU 封面，右 "共 x 款 >" → 打开底部抽屉
 *     - 商品类型横幅（主题色渐变）
 *     - 物流信息卡（发货周期 / 默认地址 / 商品类型）
 *  4. 商品详情卡（有 detail_md 时显示）
 *  5. 固定底栏：返回购物车 + 加购 + 立即下单
 */
export default function ShopProductPage() {
  const { code = "", shopCode } = useParams()
  const navigate = useNavigate()
  const cart = useCart()
  const { user } = useAuth()

  const fullQuery = useQuery({
    queryKey: queryKeys.products.publicDetail(code, shopCode),
    queryFn: () => productApi.publicFull(code, shopCode),
    enabled: !!code,
  })
  const resolvedShop = shopCode || fullQuery.data?.product.merchant_code
  const shopQuery = useQuery({
    queryKey: queryKeys.merchants.publicDetail(resolvedShop ?? ""),
    queryFn: () => merchantApi.publicGet(resolvedShop!),
    enabled: !!resolvedShop,
  })
  const addrQuery = useQuery({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
    // 访客可以逛商城，但地址属于个人数据，未登录不请求。
    enabled: !!user,
  })

  const product = fullQuery.data?.product
  const axes = fullQuery.data?.axes ?? []
  const skus = React.useMemo(
    () => (fullQuery.data?.skus ?? []).filter(isPublicSku),
    [fullQuery.data?.skus],
  )
  const mediaBySku = fullQuery.data?.media_by_sku ?? {}

  // 默认选中最便宜的 SKU；若并列取第一个有库存的
  const initialSkuId = React.useMemo(() => {
    let bestId: number | null = null
    let bestVal = Number.POSITIVE_INFINITY
    for (const s of skus) {
      if (s.status === "hidden") continue
      const enabled = (s.prices ?? []).filter((p) => p.is_enabled)
      if (enabled.length === 0) continue
      const minP = Math.min(...enabled.map((p) => parseFloat(p.price)))
      if (Number.isFinite(minP) && minP < bestVal) {
        bestVal = minP
        bestId = s.id
      }
    }
    return bestId ?? skus[0]?.id ?? null
  }, [skus])
  const [selectedSkuId, setSelectedSkuId] = React.useState<number | null>(null)
  React.useEffect(() => {
    if (selectedSkuId == null && initialSkuId != null) {
      setSelectedSkuId(initialSkuId)
    }
  }, [initialSkuId, selectedSkuId])

  const selectedSku = React.useMemo<SkuView | null>(() => {
    if (!selectedSkuId) return null
    return skus.find((s) => s.id === selectedSkuId) ?? null
  }, [selectedSkuId, skus])

  // 顶部轮播图：SKU 媒体 → 商品级 media → 商品 cover_url
  const galleryUrls = React.useMemo<string[]>(() => {
    if (!product) return []
    if (selectedSku) {
      const skuMedias = mediaBySku[selectedSku.id]
      if (skuMedias && skuMedias.length > 0) {
        return sortedUrls(skuMedias)
      }
      if (selectedSku.cover_url) return [selectedSku.cover_url]
    }
    const productMedia = (fullQuery.data?.media ?? []).filter(
      (m) =>
        (m.scope ?? "product") === "product" &&
        (m.kind === "cover" || m.kind === "gallery"),
    )
    if (productMedia.length > 0) return sortedUrls(productMedia)
    if (product.cover_urls && product.cover_urls.length > 0) {
      return product.cover_urls
    }
    return product.cover_url ? [product.cover_url] : []
  }, [product, selectedSku, mediaBySku, fullQuery.data?.media])

  // 当前 SKU 结算方式 + 对应售价
  const availableCurrencyCodes = React.useMemo<string[]>(() => {
    if (!selectedSku) return []
    return (selectedSku.prices ?? [])
      .filter((p) => p.is_enabled && p.currency_code)
      .map((p) => p.currency_code as string)
  }, [selectedSku])

  const [payChannel, setPayChannel] = React.useState<PayChannel>("wallet")
  const [currencyCode, setCurrencyCode] = React.useState("")
  const offlineCurrencyCode = skuOfflineCurrencyCode(selectedSku)

  React.useEffect(() => {
    setPayChannel("wallet")
    setCurrencyCode("")
  }, [selectedSku?.id])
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

  const priceInfo = React.useMemo(() => {
    if (!currencyCode) return null
    return pickSkuDisplayPrice(selectedSku?.prices, {
      payChannel,
      preferredCode:
        payChannel === "offline" ? offlineCurrencyCode : currencyCode,
    })
  }, [selectedSku, payChannel, offlineCurrencyCode, currencyCode])

  // 数量
  const [qty, setQty] = React.useState(1)
  const available = selectedSku
    ? Math.max(0, selectedSku.stock_total - selectedSku.stock_reserved)
    : 0
  // 每人限购：数量最多到还能买的件数
  const limit = usePurchaseLimit(product, code, shopCode, !!user)

  // SKU 抽屉开关 + 触发意图（决定抽屉底部 CTA 的显示形态）
  const [skuSheetOpen, setSkuSheetOpen] = React.useState(false)
  // B站订单兑换抽屉：B站购买的商品由底栏「兑换」打开，其它能兑换的商品由主信息卡里的入口打开
  const [redeemOpen, setRedeemOpen] = React.useState(false)
  const redeemAvailable = useWorkshopAvailability(code)
  // 底部信息区的标签：商品详情 / 更新日志（应用版本）/ 更新说明（插件）
  const [infoTab, setInfoTab] = React.useState<InfoTabKey>("detail")
  const infoTabsRef = React.useRef<HTMLDivElement>(null)
  type SheetIntent = "pick" | "add" | "buy"
  const [sheetIntent, setSheetIntent] = React.useState<SheetIntent>("pick")
  const openSkuSheet = React.useCallback((intent: SheetIntent) => {
    setSheetIntent(intent)
    setSkuSheetOpen(true)
  }, [])

  const [busy, setBusy] = React.useState(false)
  const doAdd = async (): Promise<boolean> => {
    // 访客只能浏览：加购与下单都要先登录，登录后回到当前商品。
    if (!user) {
      toast.info("请先登录后再加入购物车或下单")
      navigate(
        `/login?redirect=${encodeURIComponent(window.location.pathname + window.location.search)}`
      )
      return false
    }
    if (!product || !selectedSku) {
      toast.error("商品未就绪")
      return false
    }
    if (!currencyCode || !priceInfo) {
      toast.error("请选择结算方式")
      return false
    }
    if (available <= 0) {
      toast.error("当前规格已售罄")
      return false
    }
    if (limit.remaining != null && qty > limit.remaining) {
      toast.error(
        limit.reached
          ? `${limit.note}，不能再买了`
          : `${limit.note}，最多还能买 ${limit.remaining} 件`
      )
      return false
    }
    setBusy(true)
    try {
      await cart.add({
        productCode: product.code,
        productName: product.name,
        productCover: product.cover_url ?? "",
        productType: product.product_type,
        skuCode: selectedSku.code,
        qty,
        addonOptionCodes: [],
        addonLabels: [],
        currencyCode: priceInfo.currency,
        payChannel,
        unitPriceSnapshot: priceInfo.price,
      })
      toast.success("已加入购物车")
      return true
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "加入购物车失败")
      return false
    } finally {
      setBusy(false)
    }
  }
  const buyNow = async () => {
    const ok = await doAdd()
    if (ok) navigate("/cart")
  }

  const defaultAddr = (addrQuery.data ?? []).find((a) => a.is_default)
    ?? (addrQuery.data ?? [])[0]

  if (fullQuery.isPending) {
    return (
      <div className="min-h-svh bg-[#fafafa]">
        <BackButton />
        <div className="aspect-square w-full animate-pulse bg-muted/60" />
        <div className="mx-3 mt-3 h-20 animate-pulse rounded-2xl bg-muted/60" />
        <div className="mx-3 mt-2 h-48 animate-pulse rounded-2xl bg-muted/60" />
      </div>
    )
  }
  if (fullQuery.isError || !product) {
    return (
      <div className="grid min-h-svh place-items-center bg-[#fafafa]">
        <BackButton />
        <div className="flex flex-col items-center gap-3 text-muted-foreground">
          <SparklesIcon className="size-8 opacity-50" />
          <p className="text-sm">商品不存在或已下架</p>
          <Link
            to="/"
            className="rounded-full bg-foreground px-4 py-2 text-sm font-medium text-background"
          >
            回到商城
          </Link>
        </div>
      </div>
    )
  }

  const hasDetail = !!product.detail_md?.trim()
  const appReleases = (fullQuery.data?.app_releases ?? []) as PublicAppRelease[]
  const pluginUpdates = fullQuery.data?.plugin_updates ?? []
  const infoTabs: { key: InfoTabKey; label: string }[] = [
    ...(hasDetail ? [{ key: "detail" as const, label: "商品详情" }] : []),
    ...(appReleases.length > 0 ? [{ key: "releases" as const, label: "更新日志" }] : []),
    ...(pluginUpdates.length > 0 ? [{ key: "plugin" as const, label: "更新说明" }] : []),
  ]
  const activeInfoTab = infoTabs.some((t) => t.key === infoTab) ? infoTab : infoTabs[0]?.key

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{detailCss}</style>

      <BackButton />

      {/* 1. 封面轮播 */}
      <CoverCarousel images={galleryUrls} title={product.name} />

      {/* 2. 主题色价格条（顶部圆角 24px ≤ 上叠 24px，圆角"缺口"完全落在封面上，不漏底） */}
      <PriceHeader
        priceInfo={priceInfo}
        payChannel={payChannel}
        logoUrl={shopQuery.data?.logo_url}
        shopName={shopQuery.data?.name ?? "商城"}
      />

      {/* 3a. 主信息卡：左右贴边、上叠 24px 到主题色条上，承载 SKU 行 + 标题 + 类型横幅 */}
      <section className="relative z-10 -mt-6 rounded-3xl bg-white p-3">
        {!fullQuery.data?.bili_only && redeemAvailable.data?.enabled ? (
          <button
            type="button"
            onClick={() => setRedeemOpen(true)}
            className="mb-3 flex w-full items-center gap-2.5 rounded-2xl bg-[var(--brand-primary)]/[0.06] px-3 py-2.5 text-left ring-1 ring-[var(--brand-primary)]/15 transition active:scale-[0.99]"
          >
            <TicketIcon className="size-4 shrink-0 text-[var(--brand-primary)]" strokeWidth={2} />
            <span className="min-w-0 flex-1 text-[13px] font-medium">在B站买过？用订单号兑换</span>
            <ChevronRightIcon className="size-4 shrink-0 text-muted-foreground" />
          </button>
        ) : null}
        <EntitledAppDownloads
          productCode={product.code}
          className="mb-3 rounded-2xl shadow-none ring-1 ring-foreground/6"
        />
        <SkuPickerRow
          skus={skus}
          selectedSkuId={selectedSkuId}
          fallbackCover={product.cover_url}
          productName={product.name}
          onSelect={(id) => setSelectedSkuId(id)}
          onOpenSheet={() => openSkuSheet("pick")}
        />

        {/* 商品标题：礼物类型胶囊上方 */}
        <h1 className="mt-3 px-0.5 text-[17px] font-semibold leading-snug tracking-tight text-balance text-foreground line-clamp-2">
          {product.name}
        </h1>
        {shopQuery.data ? (
          <div className="mt-1.5">
            <ShopIdentity
              surface="shop"
              code={shopQuery.data.code}
              name={shopQuery.data.name}
              logoUrl={shopQuery.data.logo_url}
              size="sm"
            />
          </div>
        ) : null}
        {product.subtitle && (
          <p className="mt-1 px-0.5 text-[12px] leading-snug text-muted-foreground line-clamp-2">
            {product.subtitle}
          </p>
        )}
        {(fullQuery.data?.app_releases?.length ?? 0) > 0 ? (
          <AppPlatformStrip
            compact
            releases={fullQuery.data!.app_releases!}
          />
        ) : null}

        <div className="mt-2.5">
          <ProductTypeBanner type={product.product_type} />
        </div>
      </section>

      {/* 3b. 物流信息卡：独立卡片，左右贴边、左上角浅绿光晕 */}
      <section className="relative mx-2.5 mt-2.5 overflow-hidden rounded-3xl bg-white p-3">
        {/* 左上角浅绿色光影 —— radial gradient 透出质感 */}
        <span
          aria-hidden
          className="pointer-events-none absolute -left-16 -top-10 h-24 w-80"
          style={{
            background:
              "radial-gradient(ellipse 60% 50% at 30% 50%, rgba(34,197,94,0.10), rgba(34,197,94,0.03) 55%, transparent 80%)",
          }}
        />
        <div className="relative">
          <LogisticsCard
            productType={product.product_type}
            deliveryNote={product.delivery_note}
            address={defaultAddr}
          />
        </div>
      </section>

      {/* 4. 信息区：商品详情 / 更新日志 / 更新说明，有两块以上时用居中的标签切换（滚动时吸顶），
             只有一块时显示分隔标题；内容都直接铺在页面底色上 */}
      <ProductInfoTabs
        tabs={infoTabs}
        active={activeInfoTab}
        anchorRef={infoTabsRef}
        onChange={(key) => {
          setInfoTab(key)
          // 已经往下翻过（标签吸在顶部）时，切换后回到新内容的开头
          const el = infoTabsRef.current
          if (el && el.getBoundingClientRect().top < 0) {
            window.scrollTo({ top: el.getBoundingClientRect().top + window.scrollY - 8 })
          }
        }}
      />
      {activeInfoTab === "detail" && hasDetail ? (
        <div role="tabpanel" id="info-panel-detail" className="px-3 pt-1 pb-4">
          <RichTextView
            html={product.detail_md!}
            className="shop-detail-rich max-w-none text-[13px] leading-relaxed text-foreground/85"
          />
        </div>
      ) : null}
      {activeInfoTab === "releases" && appReleases.length > 0 ? (
        <div role="tabpanel" id="info-panel-releases" className="px-3 pt-2 pb-4">
          <AppReleaseTimeline releases={appReleases} />
        </div>
      ) : null}
      {activeInfoTab === "plugin" && pluginUpdates.length > 0 ? (
        <div role="tabpanel" id="info-panel-plugin" className="flex flex-col gap-4 px-3 pt-2 pb-4">
          {pluginUpdates.map((row: ProductPluginUpdate) => (
            <section
              key={`${row.version}-${row.uploaded_at}`}
              className="flex flex-col gap-1.5"
            >
              <div className="flex flex-wrap items-baseline gap-2">
                <span className="text-[13px] font-semibold tabular-nums">
                  {row.version}
                </span>
                {row.is_latest ? (
                  <span className="text-[10px] text-[var(--brand-primary)]">
                    最新
                  </span>
                ) : null}
                <span className="text-[11px] tabular-nums text-muted-foreground">
                  {Number.isNaN(Date.parse(row.uploaded_at))
                    ? row.uploaded_at
                    : new Date(row.uploaded_at).toLocaleString("zh-CN")}
                </span>
              </div>
              <ReleaseNotes body={row.readme_md} />
            </section>
          ))}
        </div>
      ) : null}

      {!!fullQuery.data?.bili_buy?.length && !fullQuery.data.bili_only && (
        <section className="mx-3 mb-4 rounded-2xl border bg-card p-4">
          <BiliBuyPanel items={fullQuery.data.bili_buy} code={code} shopCode={shopCode} mobile />
        </section>
      )}
      <div className="px-3"><PurchaseTermsNotice /></div>
      {/* 底部留白：抵消固定 dock 高度（约 64px）+ 安全区 */}
      <div className="h-[calc(64px+env(safe-area-inset-bottom))]" aria-hidden />

      {/* 5. 固定底栏：两个 CTA 各自携带 intent 打开抽屉，决定抽屉底部 CTA 形态；
             只能在B站购买的商品只有一个「到B站购买」（二维码抽屉） */}
      {fullQuery.data?.bili_only && fullQuery.data.bili_buy?.length ? (
        <BiliBuyDock
          items={fullQuery.data.bili_buy}
          code={code}
          shopCode={shopCode}
          onRedeem={() => setRedeemOpen(true)}
        />
      ) : (
        <BottomDock
          cartCount={cart.items.reduce((s, it) => s + it.qty, 0)}
          priceInfo={priceInfo}
          disabled={busy || skus.length === 0 || limit.reached}
          limitReached={limit.reached}
          onAddIntent={() => openSkuSheet("add")}
          onBuyIntent={() => openSkuSheet("buy")}
        />
      )}

      <WorkshopRedeemSheet product={product} open={redeemOpen} onOpenChange={setRedeemOpen} />

      {/* SKU 选择抽屉：承载规格选择 + 数量 + 真正的"加入购物车 / 立即下单" CTA */}
      <Sheet open={skuSheetOpen} onOpenChange={setSkuSheetOpen}>
        <SheetContent
          side="bottom"
          showCloseButton={false}
          className="max-h-[88svh] rounded-t-3xl border-0 p-0"
          // 强制不透明纯白：把 .glass 用的 --glass-bg 锚到白色、--glass-opacity 拉满，
          // 同时显式覆盖 background-color 抵消其它继承样式。
          style={{
            ["--glass-bg" as never]: "#ffffff",
            ["--glass-opacity" as never]: "1",
            backgroundColor: "#ffffff",
            backdropFilter: "none",
          }}
        >
          <SheetTitle className="sr-only">规格选择</SheetTitle>
          <SkuPickerSheet
            intent={sheetIntent}
            axes={axes}
            skus={skus}
            mediaBySku={mediaBySku}
            mediaBySpecOption={fullQuery.data?.media_by_spec_option ?? {}}
            productCover={product.cover_url}
            productName={product.name}
            selectedSkuId={selectedSkuId}
            qty={qty}
            maxQty={limit.remaining}
            limitNote={limit.note}
            busy={busy}
            priceInfo={priceInfo}
            payChannel={payChannel}
            currencyCode={currencyCode}
            offlineCurrencyCode={offlineCurrencyCode}
            availableCurrencyCodes={availableCurrencyCodes}
            onSelectPayment={(ch, code) => {
              setPayChannel(ch)
              setCurrencyCode(code)
            }}
            onQtyChange={setQty}
            onSkuChange={setSelectedSkuId}
            onAddToCart={async () => {
              const ok = await doAdd()
              if (ok) setSkuSheetOpen(false)
            }}
            onBuyNow={() => void buyNow()}
          />
        </SheetContent>
      </Sheet>
    </div>
  )
}

/* ───────────────────────── Back button ───────────────────────── */
type InfoTabKey = "detail" | "releases" | "plugin"

/**
 * ProductInfoTabs 商品页底部信息区的标题：两块以上时是居中的胶囊标签（吸在顶部，翻到哪里都能切换），
 * 只有一块时是原来的「—— 商品详情 ——」分隔标题。
 */
function ProductInfoTabs({
  tabs,
  active,
  anchorRef,
  onChange,
}: {
  tabs: { key: InfoTabKey; label: string }[]
  active?: InfoTabKey
  anchorRef: React.RefObject<HTMLDivElement | null>
  onChange: (key: InfoTabKey) => void
}) {
  if (tabs.length === 0) return null
  if (tabs.length === 1) {
    return (
      <div
        ref={anchorRef}
        className="mt-3 flex items-center justify-center gap-3 pb-1"
        aria-label={tabs[0].label}
      >
        <span className="block h-px w-8 bg-foreground/25" />
        <h2 className="text-[13px] font-medium tracking-[0.08em] text-foreground/55">
          {tabs[0].label}
        </h2>
        <span className="block h-px w-8 bg-foreground/25" />
      </div>
    )
  }
  return (
    <>
      {/* 吸顶前的位置：切换标签时据此判断要不要滚回内容开头 */}
      <div ref={anchorRef} aria-hidden />
      <div className="sticky top-3 z-20 mt-3 mb-1 flex justify-center px-14">
        <div
          role="tablist"
          aria-label="商品信息"
          className="flex items-center gap-1 rounded-full bg-white/90 p-1 shadow-[0_2px_12px_rgba(0,0,0,0.06)] ring-1 ring-foreground/8 backdrop-blur-md"
        >
          {tabs.map((t) => (
            <button
              key={t.key}
              type="button"
              role="tab"
              aria-selected={t.key === active}
              aria-controls={`info-panel-${t.key}`}
              onClick={() => onChange(t.key)}
              className={cn(
                "h-8 rounded-full px-4 text-[13px] font-medium whitespace-nowrap transition-colors",
                t.key === active
                  ? "bg-[var(--brand-primary)] text-white"
                  : "text-foreground/60 active:bg-foreground/5"
              )}
            >
              {t.label}
            </button>
          ))}
        </div>
      </div>
    </>
  )
}

function BackButton() {
  const navigate = useNavigate()
  return (
    <button
      type="button"
      onClick={() => navigate(-1)}
      aria-label="返回"
      className="fixed left-3 top-3 z-30 grid size-10 place-items-center rounded-full bg-black/40 text-white backdrop-blur-md transition active:scale-90"
    >
      <ArrowLeftIcon className="size-5" />
    </button>
  )
}

/* ───────────────────────── Cover Carousel ───────────────────────── */
function CoverCarousel({ images, title }: { images: string[]; title: string }) {
  const ref = React.useRef<HTMLDivElement>(null)
  const [idx, setIdx] = React.useState(0)
  const onScroll = React.useCallback(() => {
    const el = ref.current
    if (!el) return
    const w = el.clientWidth || 1
    const next = Math.round(el.scrollLeft / w)
    setIdx((prev) => (prev === next ? prev : next))
  }, [])
  const multi = images.length > 1
  return (
    <div className="relative w-full aspect-square overflow-hidden bg-muted">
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
          <div className="grid h-full w-full place-items-center text-xs tracking-widest text-muted-foreground/70">
            NO COVER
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
                loading={i === 0 ? "eager" : "lazy"}
              />
            </div>
          ))
        )}
      </div>
      {multi && (
        <div
          className="pointer-events-none absolute inset-x-0 bottom-3 flex items-center justify-center gap-1.5"
          aria-hidden
        >
          {images.map((_, i) => (
            <span
              key={i}
              className={cn(
                "h-1.5 rounded-full bg-white/95 transition-all duration-300",
                i === idx ? "w-5" : "w-1.5 bg-white/55",
              )}
            />
          ))}
        </div>
      )}
      {multi && (
        <div className="pointer-events-none absolute right-3 bottom-9 rounded-full bg-white/95 px-2 py-0.5 text-[11px] font-medium tabular-nums text-foreground">
          {idx + 1}/{images.length}
        </div>
      )}
    </div>
  )
}

/* ───────────────────────── Theme-color Price Header ───────────────────────── */
function PriceHeader({
  priceInfo,
  payChannel,
  logoUrl,
  shopName,
}: {
  priceInfo: { price: string; compareAt: string | null; currency: string } | null
  payChannel: PayChannel
  logoUrl?: string
  shopName: string
}) {
  return (
    <div className="relative -mt-6 rounded-t-3xl px-4 pt-3 pb-8 text-white shop-brand-grad">
      <div className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 flex-1 flex-col gap-2">
          {priceInfo ? (
            <>
              <div className="flex items-baseline gap-1.5">
                <span className="text-[28px] font-bold leading-none tabular-nums tracking-tight">
                  {formatAmount(priceInfo.price)}
                </span>
                <span className="text-sm font-medium leading-none">
                  {currencyLabel(priceInfo.currency)}
                </span>
              </div>
              {priceInfo.compareAt &&
              parseFloat(priceInfo.compareAt) > parseFloat(priceInfo.price) ? (
                <div className="flex items-center gap-1.5 text-[12px] text-white/80">
                  <span>原价</span>
                  <s className="tabular-nums">
                    {formatAmount(priceInfo.compareAt)}{" "}
                    {currencyLabel(priceInfo.currency)}
                  </s>
                </div>
              ) : (
                <div className="text-[12px] text-white/75">
                  {payChannel === "offline" ? "线下交易" : "单价"}
                </div>
              )}
            </>
          ) : (
            <span className="text-base font-medium text-white/90">价格待定</span>
          )}
        </div>
        <ShopAvatar
          name={shopName}
          logoUrl={logoUrl}
          className="size-16 shrink-0 ring-2 ring-white/35"
        />
      </div>
    </div>
  )
}

/* ───────────────────────── SKU picker row ─────────────────────────
 * 横向滚动条：把每个 SKU 的封面以方块缩略图展示出来，尽可能多塞进一行。
 * 点击某个缩略图 = 直接切到该 SKU；点击末尾的箭头按钮 = 打开规格抽屉做轴选。
 */
function SkuPickerRow({
  skus,
  selectedSkuId,
  fallbackCover,
  productName,
  onSelect,
  onOpenSheet,
}: {
  skus: Array<SkuView>
  selectedSkuId: number | null
  fallbackCover?: string
  productName: string
  onSelect: (id: number) => void
  onOpenSheet: () => void
}) {
  // 用 cover_url 去重，避免同一张封面在不同 SKU 上重复出现
  const uniqueSkus = React.useMemo(() => {
    const seen = new Set<string>()
    const out: SkuView[] = []
    for (const s of skus) {
      const key = s.cover_url || `__sku_${s.id}`
      if (seen.has(key)) continue
      seen.add(key)
      out.push(s)
    }
    return out
  }, [skus])

  return (
    <div className="flex items-center gap-1.5">
      <div
        className="shop-scroll-x -mx-1 flex flex-1 items-center gap-1.5 overflow-x-auto px-1"
        role="listbox"
        aria-label="商品规格封面"
      >
        {uniqueSkus.map((s) => {
          const active = selectedSkuId === s.id
          const cover = s.cover_url || fallbackCover
          return (
            <button
              key={s.id}
              type="button"
              role="option"
              aria-selected={active}
              onClick={() => onSelect(s.id)}
              className={cn(
                "relative size-12 shrink-0 overflow-hidden rounded-md bg-muted",
                "transition-transform duration-200 active:scale-[0.94]",
                active && "opacity-100",
                !active && "opacity-85",
              )}
            >
              <AuthImage
                src={resolveFileUrl(cover) ?? cover}
                alt={productName}
                className="size-full object-cover"
                wrapperClassName="size-full"
                fallback={<PackageIcon className="size-4 text-muted-foreground" />}
              />
            </button>
          )
        })}
      </div>
      <button
        type="button"
        onClick={onOpenSheet}
        aria-label="选择规格"
        className="inline-flex shrink-0 items-center gap-0.5 rounded-full px-2 py-1 text-[11px] font-medium text-muted-foreground transition active:scale-95"
      >
        共 {skus.length} 类
        <ChevronRightIcon className="size-3.5" />
      </button>
    </div>
  )
}

/* ───────────────────────── Product type banner ───────────────────────── */
function ProductTypeBanner({ type }: { type?: "virtual" | "physical" }) {
  const text =
    type === "virtual"
      ? "虚拟礼物 · 下单后由商家直接发放至账户/卡密"
      : "实体礼物 · 我们将与你确认收货信息并发出实物"
  return (
    <div className="rounded-full bg-[#fafafa] px-3 py-1.5 text-[11px] font-medium leading-none text-muted-foreground">
      <span className="line-clamp-1">{text}</span>
    </div>
  )
}

/* ───────────────────────── Logistics card ───────────────────────── */
function LogisticsCard({
  productType,
  deliveryNote,
  address,
}: {
  productType?: "virtual" | "physical"
  deliveryNote?: string
  address?: {
    province: string
    city: string
    district?: string
    recipient_name?: string
    phone?: string
  } | null
}) {
  const cycleText =
    deliveryNote && deliveryNote.trim()
      ? deliveryNote.trim()
      : productType === "virtual"
      ? "下单后自动发货，1 分钟内到账"
      : "统计完成后，整批发货"

  const addrText = address
    ? `${address.province} ${address.city}${address.district ? " " + address.district : ""}`
    : "未设置默认收货地址"

  const typeText = productType === "virtual" ? "虚拟礼物 / 不寄送实体" : "实体礼物 / 包邮寄送"

  return (
    <div className="flex flex-col gap-1.5">
      {/* 发货周期：无标签、绿色文字 */}
      <LogiRow
        icon={<TruckIcon className="size-4 text-emerald-600" />}
        value={cycleText}
        valueClassName="text-emerald-600 font-semibold"
      />
      <LogiRow
        icon={<MapPinIcon className="size-4 text-foreground/70" />}
        label="收货地址"
        value={addrText}
        muted={!address}
      />
      <LogiRow
        icon={<PackageIcon className="size-4 text-foreground/70" />}
        label="商品类型"
        value={typeText}
      />
    </div>
  )
}

function LogiRow({
  icon,
  label,
  value,
  muted,
  valueClassName,
}: {
  icon: React.ReactNode
  label?: string
  value: string
  muted?: boolean
  valueClassName?: string
}) {
  return (
    <div className="flex items-center gap-2 text-[13px]">
      <span className="grid size-6 shrink-0 place-items-center">{icon}</span>
      {label && (
        <span className="w-14 shrink-0 text-muted-foreground">{label}</span>
      )}
      <span
        className={cn(
          "min-w-0 flex-1 truncate font-medium",
          muted ? "text-muted-foreground/70" : "text-foreground",
          valueClassName,
        )}
      >
        {value}
      </span>
    </div>
  )
}

/* ───────────────────────── Bottom dock ───────────────────────── */
function BottomDock({
  cartCount,
  priceInfo,
  disabled,
  limitReached,
  onAddIntent,
  onBuyIntent,
}: {
  cartCount: number
  priceInfo: { price: string; currency: string } | null
  disabled: boolean
  /** 已买满每人限购 */
  limitReached: boolean
  /** 加入购物车按钮 → 抽屉只显示"加入购物车" CTA */
  onAddIntent: () => void
  /** 立即下单按钮 → 抽屉只显示"立即下单" CTA */
  onBuyIntent: () => void
}) {
  return (
    <div
      className="fixed inset-x-0 bottom-0 z-40 bg-white/95 backdrop-blur supports-[backdrop-filter]:bg-white/80"
      style={{ paddingBottom: "env(safe-area-inset-bottom)" }}
    >
      <div className="mx-auto flex max-w-[640px] items-center gap-2 px-3 py-1.5">
        <Link
          to="/cart"
          aria-label={`购物车${cartCount > 0 ? `（${cartCount} 件）` : ""}`}
          className="relative grid size-10 shrink-0 place-items-center rounded-full text-foreground transition active:scale-90"
        >
          <ShoppingCartIcon className="size-[22px]" strokeWidth={1.75} />
          {cartCount > 0 && (
            <span className="absolute right-0 top-0 grid h-4 min-w-[16px] place-items-center rounded-full bg-[var(--brand-primary)] px-1 text-[10px] font-semibold leading-none text-white tabular-nums">
              {cartCount > 99 ? "99+" : cartCount}
            </span>
          )}
        </Link>

        <div className="flex min-w-0 flex-1 items-stretch gap-1.5">
          <button
            type="button"
            disabled={disabled}
            onClick={onAddIntent}
            className={cn(
              "flex h-10 flex-1 items-center justify-center gap-1.5 rounded-full px-3 text-[13px] font-semibold",
              "bg-[var(--brand-primary)]/10 text-[var(--brand-primary)]",
              "transition active:scale-[0.97] disabled:opacity-60 disabled:cursor-not-allowed",
            )}
          >
            <ShoppingBagIcon className="size-4" strokeWidth={2} />
            加入购物车
          </button>
          <button
            type="button"
            disabled={disabled}
            onClick={onBuyIntent}
            className={cn(
              "flex h-10 flex-1 flex-col items-center justify-center rounded-full px-3 text-white",
              "bg-[var(--brand-primary)]",
              "transition active:scale-[0.97] disabled:opacity-60 disabled:cursor-not-allowed",
            )}
          >
            {priceInfo ? (
              <span className="text-[12px] font-semibold leading-none tabular-nums">
                {formatAmount(priceInfo.price)}{" "}
                {currencyLabel(priceInfo.currency)}
              </span>
            ) : (
              <span className="text-[12px] font-semibold leading-none">--</span>
            )}
            <span className="mt-0.5 text-[10px] font-medium leading-none">
              {limitReached ? "已达限购" : "立即下单"}
            </span>
          </button>
        </div>
      </div>
    </div>
  )
}

/* ───────────────────────── SKU picker bottom sheet ───────────────────────── */
function SkuPickerSheet({
  intent,
  axes,
  skus,
  mediaBySku,
  mediaBySpecOption,
  productCover,
  productName,
  selectedSkuId,
  qty,
  maxQty,
  limitNote,
  busy,
  priceInfo,
  payChannel,
  currencyCode,
  offlineCurrencyCode,
  availableCurrencyCodes,
  onSelectPayment,
  onSkuChange,
  onQtyChange,
  onAddToCart,
  onBuyNow,
}: {
  intent: "pick" | "add" | "buy"
  axes: Array<SpecAxis & { options: SpecOption[] }>
  skus: Array<SkuView & { prices: Array<{ price: string; compare_at_price?: string; currency_code: string; is_enabled: boolean }> }>
  mediaBySku: Record<number, ProductMedia[]>
  mediaBySpecOption: Record<number, ProductMedia[]>
  productCover?: string
  productName: string
  selectedSkuId: number | null
  qty: number
  /** 每人限购还能买的件数；不限购为 null */
  maxQty: number | null
  /** 「每人限购 N 件，你已买 M 件」；不限购为 null */
  limitNote: string | null
  busy: boolean
  priceInfo: { price: string; compareAt: string | null; currency: string } | null
  payChannel: PayChannel
  currencyCode: string
  offlineCurrencyCode: string
  availableCurrencyCodes: string[]
  onSelectPayment: (ch: PayChannel, code: string) => void
  onSkuChange: (id: number) => void
  onQtyChange: (n: number) => void
  onAddToCart: () => void | Promise<void>
  onBuyNow: () => void | Promise<void>
}) {
  const selectedSku = React.useMemo(
    () => skus.find((s) => s.id === selectedSkuId) ?? null,
    [skus, selectedSkuId],
  )

  // 已选规格：axisId → optionId
  const picks = React.useMemo<Record<number, number | null>>(() => {
    const m: Record<number, number | null> = {}
    for (const a of axes) m[a.id] = null
    if (selectedSku?.options) {
      for (const so of selectedSku.options) {
        if (so.axis_id != null && so.option_id != null) {
          m[so.axis_id] = so.option_id
        }
      }
    }
    return m
  }, [axes, selectedSku])

  // 按用户操作切换某个轴的选项 → 找到匹配的新 SKU
  const handlePick = (axisId: number, optionId: number) => {
    const next = { ...picks, [axisId]: optionId }
    const match = skus.find(
      (s) =>
        (s.options ?? []).every(
          (so) => so.axis_id == null || next[so.axis_id] === so.option_id,
        ) &&
        axes.every((a) =>
          (s.options ?? []).some(
            (so) => so.axis_id === a.id && so.option_id === next[a.id],
          ),
        ),
    )
    if (match) onSkuChange(match.id)
  }

  // 单个选项的封面来源链：spec_option cover → spec_option gallery[0] → swatch_url → 第一个包含该选项的 SKU 封面
  const coverByOption = React.useCallback(
    (opt: SpecOption): string | undefined => {
      const arr = mediaBySpecOption[opt.id]
      if (arr && arr.length > 0) {
        const cover = arr.find((m) => m.kind === "cover")
        if (cover) return cover.url
        const gal = arr.find((m) => m.kind === "gallery")
        if (gal) return gal.url
      }
      if (opt.swatch_url) return opt.swatch_url
      for (const s of skus) {
        if (!s.cover_url) continue
        if ((s.options ?? []).some((so) => so.option_id === opt.id)) {
          return s.cover_url
        }
      }
      return undefined
    },
    [mediaBySpecOption, skus],
  )
  const axisHasCovers = React.useCallback(
    (axis: SpecAxis & { options: SpecOption[] }) =>
      (axis.options ?? []).some((o) => !!coverByOption(o)),
    [coverByOption],
  )

  // 选项可达性：在其他轴当前选择下，该选项是否存在合法 SKU 组合
  const isReachable = React.useCallback(
    (axisId: number, optionId: number) =>
      skus.some((s) => {
        const hasOpt = (s.options ?? []).some(
          (so) => so.axis_id === axisId && so.option_id === optionId,
        )
        if (!hasOpt) return false
        return axes.every((a) => {
          if (a.id === axisId) return true
          const need = picks[a.id]
          if (need == null) return true
          return (s.options ?? []).some(
            (so) => so.axis_id === a.id && so.option_id === need,
          )
        })
      }),
    [skus, axes, picks],
  )

  const available = selectedSku
    ? Math.max(0, selectedSku.stock_total - selectedSku.stock_reserved)
    : 0

  // 封面回退链（用 || 而非 ??：空字符串也需继续向下兜底）：
  // 1) 当前 SKU 自带封面
  // 2) 当前 SKU 关联媒体的第一张
  // 3) 已选轴选项的封面（任一可解析的）
  // 4) 商品级封面
  const skuCover = React.useMemo<string | undefined>(() => {
    const fromSku = selectedSku?.cover_url || undefined
    if (fromSku) return fromSku
    const fromSkuMedia = mediaBySku[selectedSku?.id ?? -1]?.[0]?.url || undefined
    if (fromSkuMedia) return fromSkuMedia
    for (const a of axes) {
      const oid = picks[a.id]
      if (oid == null) continue
      const opt = (a.options ?? []).find((o) => o.id === oid)
      if (opt) {
        const fromOpt = coverByOption(opt)
        if (fromOpt) return fromOpt
      }
    }
    return productCover || undefined
  }, [selectedSku, mediaBySku, axes, picks, coverByOption, productCover])

  // 已选标签 / 占位提示
  const allPicked = !!selectedSku && axes.every((a) => picks[a.id] != null)
  const pickedLabel = skuLabelOf(selectedSku ?? null, axes)
  const placeholderLabel = `请选择 ${axes.map((a) => a.name).join(" / ") || "规格"}`

  return (
    <div className="flex max-h-[88svh] flex-col">
      {/* ───── 1. 顶部商品信息区：封面 + 价格/库存/选项 + 数量 ───── */}
      <div className="px-4 pt-2 pb-3">
        <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-muted" />
        <div className="flex items-stretch gap-3">
          {/* 左：封面 */}
          <div className="size-24 shrink-0 overflow-hidden rounded-2xl bg-muted">
            <AuthImage
              src={(skuCover && (resolveFileUrl(skuCover) || skuCover)) || undefined}
              alt={productName}
              className="size-full object-cover"
              wrapperClassName="size-full"
              fallback={<PackageIcon className="size-6 text-muted-foreground" />}
            />
          </div>

          {/* 中：价格 / 库存 / 已选 */}
          <div className="flex min-w-0 flex-1 flex-col justify-center gap-1.5">
            {priceInfo ? (
              <div className="flex items-baseline gap-1.5">
                <span className="text-[22px] font-bold leading-none tabular-nums text-[var(--brand-primary)]">
                  {formatAmount(priceInfo.price)}
                </span>
                <span className="text-xs font-medium leading-none text-[var(--brand-primary)]">
                  {currencyLabel(priceInfo.currency)}
                </span>
                {priceInfo.compareAt &&
                  parseFloat(priceInfo.compareAt) >
                    parseFloat(priceInfo.price) && (
                    <s className="ml-0.5 text-[11px] leading-none tabular-nums text-muted-foreground/70">
                      {formatAmount(priceInfo.compareAt)}{" "}
                      {currencyLabel(priceInfo.currency)}
                    </s>
                  )}
              </div>
            ) : (
              <span className="text-sm text-muted-foreground">价格待定</span>
            )}
            <span className="text-[12px] text-muted-foreground">
              {available > 0 ? `库存 ${available} 件` : "已售罄"}
              {limitNote ? ` · ${limitNote}` : ""}
            </span>
            <span
              className={cn(
                "truncate text-[12px]",
                allPicked
                  ? "text-foreground/85"
                  : "text-muted-foreground/80",
              )}
            >
              {allPicked ? `已选 ${pickedLabel}` : placeholderLabel}
            </span>
          </div>

          {/* 右：紧凑数量选择器 */}
          <div className="flex shrink-0 flex-col items-center justify-center gap-1">
            <span className="text-[11px] leading-none text-muted-foreground">
              数量
            </span>
            <div className="flex items-center gap-1.5 rounded-full bg-muted/50 p-0.5">
              <button
                type="button"
                disabled={qty <= 1}
                onClick={() => onQtyChange(Math.max(1, qty - 1))}
                aria-label="减少"
                className="grid size-6 place-items-center rounded-full text-foreground transition active:scale-90 disabled:opacity-30"
              >
                <MinusIcon className="size-3.5" />
              </button>
              <span className="min-w-[1.4em] text-center text-[13px] font-semibold tabular-nums">
                {qty}
              </span>
              <button
                type="button"
                disabled={
                  (available > 0 && qty >= available) ||
                  (maxQty != null && qty >= maxQty)
                }
                onClick={() => onQtyChange(qty + 1)}
                aria-label="增加"
                className="grid size-6 place-items-center rounded-full text-foreground transition active:scale-90 disabled:opacity-30"
              >
                <PlusIcon className="size-3.5" />
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* ───── 2. 按 SKU 轴分组：有封面 → 3 列卡片网格；无封面 → chip / 色点 ───── */}
      <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-2">
        {axes.map((axis) => {
          const useCards = axisHasCovers(axis)
          return (
            <div key={axis.id} className="py-2.5">
              <div className="mb-2 flex items-center gap-1.5 text-[13px] font-medium text-foreground/85">
                <span>{axis.name}</span>
                {axis.display_mode === "duration" && (
                  <span className="text-[10px] font-normal text-muted-foreground">
                    许可证时长
                  </span>
                )}
                {axis.is_required && (
                  <span className="text-[10px] text-[var(--brand-primary)]">
                    必选
                  </span>
                )}
              </div>

              {useCards ? (
                /* 卡片网格：#fafafa 大卡 + 内封面 + 下方名称 */
                <div className="grid grid-cols-3 gap-2">
                  {(axis.options ?? []).map((opt) => {
                    const active = picks[axis.id] === opt.id
                    const reachable = isReachable(axis.id, opt.id)
                    const cover = coverByOption(opt)
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        disabled={!reachable}
                        onClick={() => handlePick(axis.id, opt.id)}
                        className={cn(
                          "relative flex flex-col items-stretch gap-1.5 rounded-2xl bg-[#fafafa] p-1.5 text-left",
                          "transition-[transform,outline-color] duration-200 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)] active:scale-[0.97]",
                          active
                            ? "outline outline-2 outline-[var(--brand-primary)] -outline-offset-2"
                            : "outline outline-1 outline-transparent",
                          !reachable && "opacity-40",
                        )}
                      >
                        <div className="aspect-square w-full overflow-hidden rounded-xl bg-white">
                          <AuthImage
                            src={resolveFileUrl(cover) ?? cover}
                            alt={opt.label}
                            className="size-full object-cover"
                            wrapperClassName="size-full"
                            fallback={
                              <PackageIcon className="size-4 text-muted-foreground" />
                            }
                          />
                        </div>
                        <span
                          className={cn(
                            "truncate px-0.5 text-[12px] font-medium leading-tight",
                            active
                              ? "text-[var(--brand-primary)]"
                              : "text-foreground/85",
                            !reachable && "line-through",
                          )}
                        >
                          {opt.label}
                          {axis.display_mode === "duration" &&
                          formatSpecValidity(opt) !== opt.label
                            ? ` · ${formatSpecValidity(opt)}`
                            : ""}
                        </span>
                      </button>
                    )
                  })}
                </div>
              ) : (
                /* chip 列表：有 color_hex 时前缀色点 */
                <div className="flex flex-wrap gap-2">
                  {(axis.options ?? []).map((opt) => {
                    const active = picks[axis.id] === opt.id
                    const reachable = isReachable(axis.id, opt.id)
                    const dotColor = opt.color_hex
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        disabled={!reachable}
                        onClick={() => handlePick(axis.id, opt.id)}
                        className={cn(
                          "inline-flex min-w-[3em] items-center gap-1.5 rounded-full px-3 py-1.5 text-[13px] font-medium leading-none",
                          "transition-[background-color,color,transform] duration-200 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)] active:scale-[0.94]",
                          active
                            ? "bg-[var(--brand-primary)] text-white"
                            : reachable
                            ? "bg-[#fafafa] text-foreground hover:bg-muted/60"
                            : "bg-[#fafafa]/60 text-muted-foreground/40 line-through",
                        )}
                      >
                        {dotColor && (
                          <span
                            aria-hidden
                            className="inline-block size-3 shrink-0 rounded-full ring-1 ring-inset ring-black/10"
                            style={{ backgroundColor: dotColor }}
                          />
                        )}
                        {opt.label}
                        {axis.display_mode === "duration" &&
                        formatSpecValidity(opt) !== opt.label ? (
                          <span className="text-[11px] font-normal opacity-70">
                            {formatSpecValidity(opt)}
                          </span>
                        ) : null}
                      </button>
                    )
                  })}
                </div>
              )}
            </div>
          )
        })}

        <div className="py-2.5">
          <PayMethodSelect
            variant="shop"
            resetKey={selectedSkuId ?? "none"}
            item={{
              currencyCode,
              payChannel,
              availableCurrencyCodes,
              offlineEnabled: !!offlineCurrencyCode,
              offlineCurrencyCode,
            }}
            onSelect={onSelectPayment}
          />
        </div>
      </div>

      <div className="shrink-0 px-4"><PurchaseTermsNotice /></div>
      {/* ───── 3. 底部 CTA：按 intent 切换形态（无顶部分割线） ───── */}
      <div
        className="bg-white px-4 py-3"
        style={{ paddingBottom: "calc(env(safe-area-inset-bottom) + 12px)" }}
      >
        <SheetCta
          intent={intent}
          disabled={busy || !selectedSku || available <= 0 || !currencyCode}
          onAddToCart={() => void onAddToCart()}
          onBuyNow={() => void onBuyNow()}
        />
      </div>
    </div>
  )
}

function SheetCta({
  intent,
  disabled,
  onAddToCart,
  onBuyNow,
}: {
  intent: "pick" | "add" | "buy"
  disabled: boolean
  onAddToCart: () => void
  onBuyNow: () => void
}) {
  // 单按钮形态（add / buy）父容器非 flex，需 w-full 撑满；双按钮形态用 flex-1 平分。
  const single = intent === "add" || intent === "buy"
  const widthCls = single ? "w-full" : "flex-1"
  const addBtn = (
    <button
      type="button"
      disabled={disabled}
      onClick={onAddToCart}
      className={cn(
        "flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-semibold",
        widthCls,
        "bg-[var(--brand-primary)]/10 text-[var(--brand-primary)]",
        "transition active:scale-[0.97] disabled:opacity-60 disabled:cursor-not-allowed",
      )}
    >
      <ShoppingBagIcon className="size-4" strokeWidth={2} />
      加入购物车
    </button>
  )
  const buyBtn = (
    <button
      type="button"
      disabled={disabled}
      onClick={onBuyNow}
      className={cn(
        "flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-semibold text-white",
        widthCls,
        "bg-[var(--brand-primary)]",
        "transition active:scale-[0.97] disabled:opacity-60 disabled:cursor-not-allowed",
      )}
    >
      <CheckIcon className="size-4" />
      立即下单
    </button>
  )
  if (intent === "add") return addBtn
  if (intent === "buy") return buyBtn
  return (
    <div className="flex items-stretch gap-2">
      {addBtn}
      {buyBtn}
    </div>
  )
}

/* ───────────────────────── helpers ───────────────────────── */

function sortedUrls(medias: ProductMedia[]): string[] {
  return medias
    .slice()
    .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
    .map((m) => m.url)
    .filter(Boolean)
}

function skuLabelOf(
  sku: SkuView | null,
  axes: Array<SpecAxis & { options: SpecOption[] }>,
): string {
  if (!sku) return "请选择规格"
  const labels: string[] = []
  for (const a of axes) {
    const so = (sku.options ?? []).find((x) => x.axis_id === a.id)
    if (!so?.option_id) continue
    const opt = (a.options ?? []).find((o) => o.id === so.option_id)
    if (opt) labels.push(opt.label)
  }
  return labels.length > 0 ? labels.join(" · ") : sku.code
}

// 满足 TS 未使用类型报错：保留 ProductCategory 占位
type _Unused = ProductCategory

const detailCss = `
.shop-scroll-x::-webkit-scrollbar { display: none; }
.shop-scroll-x { scrollbar-width: none; -ms-overflow-style: none; -webkit-overflow-scrolling: touch; overscroll-behavior-x: contain; }

/* 主题色顶部价格条：品牌主色到稍深 6% 的极轻渐变 */
.shop-brand-grad {
  background:
    linear-gradient(180deg, var(--brand-primary) 0%, color-mix(in srgb, var(--brand-primary) 92%, #000) 100%);
}
/* 商品类型横幅：主色 → 主色深 12% 的渐变 */
.shop-brand-gradient-deep {
  background:
    linear-gradient(135deg, var(--brand-primary) 0%, color-mix(in srgb, var(--brand-primary) 82%, #000) 100%);
}
/* 底栏加入购物车按钮：主色 → 深 4% */
.shop-brand-grad-cta-add {
  background:
    linear-gradient(180deg, color-mix(in srgb, var(--brand-primary) 96%, #fff) 0%, var(--brand-primary) 100%);
}
/* 底栏立即下单按钮：主色 → 深 18%（更重，强调"出 价"动作） */
.shop-brand-grad-cta-buy {
  background:
    linear-gradient(180deg, var(--brand-primary) 0%, color-mix(in srgb, var(--brand-primary) 78%, #000) 100%);
}
/* 商品详情：图片独占一行并上下留白，连续的图片之间、图片和文字之间都有间距（相邻外边距会合并成 12px） */
.shop-detail-rich img { display: block; margin: 12px auto; }
.shop-detail-rich > :first-child img:first-child { margin-top: 0; }
.shop-detail-rich > :last-child img:last-child { margin-bottom: 0; }
`
