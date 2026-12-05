import * as React from "react"
import { useOnlinePaymentAccess } from "~/lib/online-payment-access"
import { onlinePaymentApi, paymentTypeName } from "~/lib/api/online-payment"
import { PurchaseTermsNotice } from "~/components/purchase-terms-notice"
import { Link, useLocation, useNavigate } from "react-router"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import {
  Loader2Icon,
  MinusIcon,
  PlusIcon,
  ShoppingBagIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Checkbox } from "~/components/ui/checkbox"
import { ApiError } from "~/lib/api"
import { currencyApi, merchantApi, orderApi, type Merchant } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { isProductPath, storefrontCodeOf } from "~/lib/shop-paths"
import { useCart, groupCartForCheckout, type CartItem } from "~/components/cart-context"
import { PayMethodSelect } from "~/components/pay-method-select"
import {
  intersectCartPayOptions,
  unanimousCartPay,
  useCartSelection,
} from "~/lib/cart-selection"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { ShopIdentity } from "~/components/mall/shop-identity"
import { useAuth } from "~/lib/auth"
import { currencyLabel, formatAmount } from "~/lib/currency"
import { AddressPickerDialog } from "~/components/address/address-picker-dialog"
import type { UserAddress } from "~/lib/api/address"

type CartViewProps = {
  /** 结算流程结束 / 跳走前调用，通常用来关闭右侧面板。 */
  onAfterNavigate?: () => void
}

/**
 * 购物车主体视图：商品列表 + 结算栏。
 * 既被 /mall/cart 路由直接渲染，也被右侧 RightPanel 复用。
 */
export function CartView({ onAfterNavigate }: CartViewProps) {
  const cart = useCart()
  const { user } = useAuth()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const qc = useQueryClient()
  const [submitting, setSubmitting] = React.useState(false)
  const [addrPickerOpen, setAddrPickerOpen] = React.useState(false)
  const [pickedAddress, setPickedAddress] = React.useState<UserAddress | null>(null)
  const [payBusy, setPayBusy] = React.useState(false)
  const selection = useCartSelection(cart.items)
  const selectedItems = selection.selected
  const paymentAccess = useOnlinePaymentAccess(selectedItems.length > 0)
  const [onlineChoice, setOnlineChoice] = React.useState("")
  const checkoutRequest = React.useRef<{ selection: string; id: string } | null>(null)
  const selectedMerchantIds = [...new Set(selectedItems.map(i => i.merchantId))].sort((a,b) => a-b)
  const onlineOptions = useQuery({ queryKey: ["online-payment-options", paymentAccess.userId, selectedMerchantIds], queryFn: () => onlinePaymentApi.options(selectedMerchantIds), enabled: paymentAccess.allowed && selectedMerchantIds.length > 0, staleTime: 0 })
  const onlineChoices = (paymentAccess.allowed ? onlineOptions.data ?? [] : []).flatMap(g => g.pay_types.split(",").map(type => ({ value: `${g.id}:${type}`, label: `${g.name} · ${paymentTypeName[type] ?? type}` })))
  const isOnline = !!onlineChoice
  const onlineUnavailable = isOnline && !onlineChoices.some(o => o.value === onlineChoice)
  const onlineCurrencyConflict = isOnline && selectedItems.some(i => i.currencyCode.toUpperCase() !== "CNY")
  React.useEffect(() => { setOnlineChoice("") }, [selectedMerchantIds.join(",")])
  const payOptions = React.useMemo(
    () => intersectCartPayOptions(selectedItems),
    [selectedItems],
  )
  const selectedPay = React.useMemo(
    () => unanimousCartPay(selectedItems),
    [selectedItems],
  )

  const hasPhysical = React.useMemo(
    () => selectedItems.some((it) => it.productType === "physical"),
    [selectedItems],
  )

  // 按购物车里商品所属的店铺点名查：前台隐藏的店铺不在公开店铺列表里，但店名照常显示。
  const cartMerchantIds = React.useMemo(
    () =>
      [...new Set(cart.items.map((it) => it.merchantId))].sort((a, b) => a - b),
    [cart.items],
  )
  const merchantsQuery = useQuery({
    queryKey: queryKeys.merchants.publicByIds(cartMerchantIds),
    queryFn: () => merchantApi.publicByIds(cartMerchantIds),
    enabled: cartMerchantIds.length > 0,
    staleTime: 60_000,
  })
  const balancesQuery = useQuery({
    queryKey: queryKeys.balances.me(),
    queryFn: () => currencyApi.myBalances(),
    enabled: !!user,
  })
  const merchantById = React.useMemo(() => {
    const m = new Map<number, Merchant>()
    for (const row of merchantsQuery.data ?? []) m.set(row.id, row)
    return m
  }, [merchantsQuery.data])
  const itemsByMerchant = React.useMemo(() => {
    const m = new Map<number, CartItem[]>()
    for (const it of cart.items) {
      const arr = m.get(it.merchantId) ?? []
      arr.push(it)
      m.set(it.merchantId, arr)
    }
    return [...m.entries()]
  }, [cart.items])

  const totalsByCurrency = React.useMemo(() => {
    const m = new Map<string, number>()
    for (const it of selectedItems) {
      if (it.payChannel === "offline") continue
      m.set(
        it.currencyCode,
        (m.get(it.currencyCode) ?? 0) + Number(it.lineTotalSnapshot),
      )
    }
    return m
  }, [selectedItems])

  const offlineTotalsByCurrency = React.useMemo(() => {
    const m = new Map<string, number>()
    for (const it of selectedItems) {
      if (it.payChannel !== "offline") continue
      m.set(
        it.currencyCode,
        (m.get(it.currencyCode) ?? 0) + Number(it.lineTotalSnapshot),
      )
    }
    return m
  }, [selectedItems])

  // 余额是否覆盖每个钱包币种的应付金额。线下组不计入。
  const insufficient = React.useMemo(() => {
    if (!balancesQuery.data) return false
    const hasWallet = selectedItems.some((i) => i.payChannel !== "offline")
    if (!hasWallet) return false
    for (const [code, total] of totalsByCurrency.entries()) {
      const bal = balancesQuery.data.find((b) => b.currency_code === code)
      const balNum = Number(bal?.balance ?? "0")
      if (balNum < total) return true
    }
    return false
  }, [balancesQuery.data, totalsByCurrency, selectedItems])

  const hasOffline = selectedItems.some((i) => i.payChannel === "offline")
  const needAddress = hasPhysical && !pickedAddress
  const needPayMethod = selectedItems.length > 0 && !selectedPay && !isOnline
  const cantCheckout =
    submitting ||
    payBusy ||
    selectedItems.length === 0 ||
    needPayMethod ||
    needAddress ||
    onlineUnavailable ||
    onlineCurrencyConflict ||
    (insufficient && !hasOffline && !isOnline)

  const checkoutHint = selectedItems.length === 0
    ? "请勾选要结算的商品"
    : onlineUnavailable
      ? "所选结算方式已不可用，请重新选择"
    : onlineCurrencyConflict
      ? "无法同时勾选 USD 支付和人民币结算网关，请先为所有勾选商品选择 CNY 价格"
    : needPayMethod
      ? "请选择结算方式"
      : needAddress
        ? "请先选择收货地址"
        : insufficient && !hasOffline && !isOnline
          ? "余额不足，无法结算"
          : insufficient && hasOffline && !isOnline
            ? "余额不足以支付余额组；仍可结算，线下组会单独成单"
            : ""

  const goAndClose = (to: string) => {
    onAfterNavigate?.()
    navigate(to)
  }

  const checkout = async () => {
    if (!user) {
      goAndClose("/login?redirect=/cart")
      return
    }
    if (cart.items.length === 0) return
    if (selectedItems.length === 0) {
      toast.error("请勾选要结算的商品")
      return
    }
    if (!selectedPay && !isOnline) {
      toast.error("请选择结算方式")
      return
    }
    if (hasPhysical && !pickedAddress) {
      setAddrPickerOpen(true)
      return
    }
    if (isOnline) {
      if (onlineUnavailable) { toast.error("所选网关已不可用，请重新选择结算方式"); return }
      if (onlineCurrencyConflict) { toast.error("无法同时勾选 USD 支付和人民币结算网关；仅支持 CNY 商品"); return }
      const [gateway, payType] = onlineChoice.split(":")
      const selectionKey = JSON.stringify([selectedItems.map(i => [i.id, i.qty, i.currencyCode]), onlineChoice, pickedAddress?.id])
      if (checkoutRequest.current?.selection !== selectionKey) checkoutRequest.current = { selection: selectionKey, id: crypto.randomUUID() }
      setSubmitting(true)
      try {
        const payment = await onlinePaymentApi.create({ item_ids: selectedItems.map(i => i.id), gateway_id: Number(gateway), pay_type: payType, address_id: pickedAddress?.id, request_id: checkoutRequest.current.id })
        await qc.invalidateQueries({ queryKey: ["cart", "me"] })
        goAndClose(`/payments/${payment.code}`)
      } catch (e) { toast.error(e instanceof Error ? e.message : "创建支付单失败") }
      finally { setSubmitting(false) }
      return
    }
    setSubmitting(true)
    const snapshot = [...selectedItems]
    const groups = groupCartForCheckout(snapshot)
    const failures: string[] = []
    let lastOrderCode = ""
    let success = 0
    for (const group of groups) {
      const groupHasPhysical = group.items.some((it) => it.productType === "physical")
      try {
        const res = await orderApi.createBatch({
          currency_code: group.currencyCode,
          pay_channel: group.payChannel,
          items: group.items.map((it) => ({
            sku_code: it.skuCode,
            qty: it.qty,
            addon_option_codes: it.addonOptionCodes,
          })),
          ...(groupHasPhysical && pickedAddress
            ? { address_id: pickedAddress.id }
            : {}),
        })
        for (const it of group.items) {
          await cart.remove(it.id)
        }
        lastOrderCode = res.order.code
        success++
      } catch (e) {
        const msg = e instanceof ApiError ? e.message : "失败"
        failures.push(
          `${group.payChannel === "offline" ? "线下交易" : group.currencyCode} 订单：${msg}`,
        )
      }
    }
    setSubmitting(false)
    if (success > 0) {
      qc.invalidateQueries({ queryKey: queryKeys.balances.all })
    }
    if (failures.length > 0) {
      toast.error(`部分订单失败：${failures.join("；")}`)
    }
    if (success > 0) {
      toast.success(`已成功创建 ${success} 个订单`)
      if (failures.length === 0 && success === 1 && lastOrderCode) {
        goAndClose(`/orders/${lastOrderCode}`)
      } else if (failures.length === 0) {
        goAndClose("/orders")
      }
    }
  }

  if (cart.items.length === 0) {
    // 已经在商城大厅 / 商品详情页时，"去逛逛"是无意义的重复跳转——隐藏，
    // 改为只展示空购物车提示，避免引导用户跳到自己已经在的位置。
    const onShopRoute =
      pathname === "/" || storefrontCodeOf(pathname) != null || isProductPath(pathname)
    return (
      <Card className="flex flex-col items-center gap-3 p-12 text-center">
        <ShoppingBagIcon className="size-8 opacity-40" />
        <p className="text-sm text-muted-foreground">购物车空空如也</p>
        {!onShopRoute && (
          <Button onClick={() => goAndClose("/")}>去逛逛</Button>
        )}
      </Card>
    )
  }

  return (
    <div className="flex flex-col gap-4">
      {onlineUnavailable && <div role="alert" className="text-sm">所选结算方式已不可用。<Button variant="outline" onClick={() => setOnlineChoice("")}>重新选择余额或线下结算</Button></div>}
      {onlineChoices.length > 0 && <Card className="gap-3 p-4"><label className="space-y-2 text-sm"><span className="font-medium">人民币线上支付</span><select aria-label="人民币线上支付网关" className="mt-2 block w-full rounded-md border bg-background p-2" value={onlineChoice} onChange={e => setOnlineChoice(e.target.value)}><option value="">使用下方余额或线下结算方式</option>{onlineChoices.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}</select></label><p className="text-xs text-muted-foreground">按勾选商品人民币总价统一付款，各店铺分别生成订单。仅展示所有选中店铺共同授权并启用的网关。</p>{onlineCurrencyConflict && <p role="alert" className="text-sm text-destructive">无法同时勾选 USD 支付和人民币结算网关；只配置 USD 的商品不支持人民币线上结算。</p>}</Card>}
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-baseline gap-2">
          <h1 className="text-lg font-semibold tracking-tight">购物车</h1>
          <span className="text-xs text-muted-foreground tabular-nums">
            {cart.items.length} 个商品
          </span>
        </div>
        <label className="flex cursor-pointer items-center gap-2 text-sm">
          <Checkbox
            checked={
              selection.allSelected
                ? true
                : selection.someSelected
                  ? "indeterminate"
                  : false
            }
            onCheckedChange={() => selection.toggleAll()}
            disabled={!selection.hasSelectable}
            aria-label="全选"
          />
          全选
        </label>
      </div>
      <ul className="flex flex-col gap-5">
        {itemsByMerchant.map(([merchantId, list]) => (
          <li key={merchantId} className="flex flex-col gap-3">
            {(() => {
              const shop = merchantById.get(merchantId)
              return shop ? (
                <ShopIdentity
                  surface="mall"
                  code={shop.code}
                  name={shop.name}
                  logoUrl={shop.logo_url}
                  size="md"
                />
              ) : (
                <p className="text-xs font-medium text-muted-foreground">
                  店铺 #{merchantId}
                </p>
              )
            })()}
            <ul className="flex flex-col gap-3">
              {list.map((it, i) => (
                <CartItemRow
                  key={it.id}
                  item={it}
                  index={i}
                  cart={cart}
                  checked={selection.selectedIds.has(it.id)}
                  onCheckedChange={() => selection.toggle(it.id)}
                />
              ))}
            </ul>
          </li>
        ))}
      </ul>
      <style>{`
        @keyframes cart-row-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
      `}</style>

      <Card className="p-5">
        <h2 className="mb-3 text-sm font-medium tracking-tight">结算</h2>
        {selectedItems.length > 0 ? (
          <div className="mb-3">
            <PayMethodSelect
              resetKey={selectedItems.map((it) => it.id).join(",")}
              item={payOptions}
              emptyHint="所选商品没有共同的结算方式"
              disabled={payBusy}
              onSelect={async (ch, code) => {
                setPayBusy(true)
                try {
                  await cart.setPaymentMany(
                    selectedItems.map((it) => it.id),
                    code,
                    ch,
                  )
                } catch (e) {
                  toast.error(e instanceof ApiError ? e.message : "结算方式更新失败")
                } finally {
                  setPayBusy(false)
                }
              }}
            />
          </div>
        ) : (
          <p className="mb-3 text-sm text-muted-foreground">
            勾选商品后选择结算方式
          </p>
        )}
        {hasPhysical && (
          <div
            className="mb-3 rounded-lg px-3 py-2 text-xs transition-colors bg-white dark:bg-neutral-900"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="font-medium text-foreground">收货地址</span>
              <Button
                size="sm"
                variant={pickedAddress ? "ghost" : "outline"}
                className="h-8 px-2.5"
                onClick={() => setAddrPickerOpen(true)}
              >
                {pickedAddress ? "更换" : "选择地址"}
              </Button>
            </div>
            {pickedAddress ? (
              <div className="mt-1.5">
                <div className="font-medium text-foreground">
                  {pickedAddress.recipient_name} {pickedAddress.phone}
                </div>
                <div className="line-clamp-2 text-muted-foreground">
                  {pickedAddress.province}
                  {pickedAddress.city}
                  {pickedAddress.district}
                  {pickedAddress.street}
                  {pickedAddress.detail}
                </div>
              </div>
            ) : (
              <p className="mt-1 text-amber-900">
                含实体商品，需先选择收货地址
              </p>
            )}
          </div>
        )}
        <div className="flex flex-col gap-2">
          {isOnline && paymentAccess.allowed && <div className="rounded-lg bg-muted/40 px-3 py-3 text-sm"><span>人民币线上支付 · 合计 </span><strong>¥{selectedItems.reduce((sum, item) => sum + Number(item.lineTotalSnapshot), 0).toFixed(2)}</strong><p className="mt-1 text-xs text-muted-foreground">金额将在创建订单时重新核算，不扣账户余额。</p></div>}
          {!isOnline && Array.from(totalsByCurrency.entries()).map(([code, total]) => {
            const bal = balancesQuery.data?.find((b) => b.currency_code === code)
            const balNum = Number(bal?.balance ?? "0")
            const enough = balNum >= total
            return (
              <div
                key={code}
                className="rounded-lg bg-muted/40 px-3 py-2 text-sm"
              >
                <div className="flex items-center justify-between tabular-nums">
                  <span className="text-muted-foreground">
                    {currencyLabel(code)} 应付
                  </span>
                  <span className="font-medium">
                    {formatAmount(total.toFixed(2))}
                  </span>
                </div>
                <div className="mt-1 flex items-center justify-between text-xs tabular-nums">
                  <span className="text-muted-foreground">可用余额</span>
                  <span
                    className={
                      enough
                        ? "text-foreground"
                        : "text-rose-600 dark:text-rose-400"
                    }
                  >
                    {formatAmount(bal?.balance ?? "0")}
                  </span>
                </div>
              </div>
            )
          })}
          {!isOnline && Array.from(offlineTotalsByCurrency.entries()).map(([code, total]) => (
            <div
              key={`offline-${code}`}
              className="rounded-lg bg-muted/40 px-3 py-2 text-sm"
            >
              <div className="flex items-center justify-between tabular-nums">
                <span className="text-muted-foreground">
                  线下交易 · {currencyLabel(code)}
                </span>
                <span className="font-medium">
                  {formatAmount(total.toFixed(2))}
                </span>
              </div>
              <p className="mt-1 text-xs text-muted-foreground">
                不扣余额，下单后待商家确认
              </p>
            </div>
          ))}
        </div>
        <Button
          className="mt-4 w-full"
          size="lg"
          onClick={checkout}
          disabled={cantCheckout}
        >
          {submitting && <Loader2Icon className="animate-spin" />}
          {submitting ? "结算中…" : `确认结算（${selectedItems.length}）`}
        </Button>
        <PurchaseTermsNotice />
        <p className="mt-2 text-center text-xs text-muted-foreground">
          {checkoutHint || (isOnline ? "创建待付款订单后进入人民币收银台，确认收款后开始交付。" :
            (selectedItems.some((i) => i.payChannel === "offline") &&
            selectedItems.some((i) => i.payChannel !== "offline")
              ? "余额通道立即扣款；线下交易下单后待商家确认收款。"
              : selectedItems.some((i) => i.payChannel === "offline")
                ? "线下交易不扣余额，下单后请按提示完成。"
                : `金额将立即从余额扣除；订单进入"已完成"状态。`))}
        </p>
      </Card>
      <AddressPickerDialog
        open={addrPickerOpen}
        onOpenChange={setAddrPickerOpen}
        selectedId={pickedAddress?.id}
        onConfirm={(a) => {
          setPickedAddress(a)
          setAddrPickerOpen(false)
        }}
      />
    </div>
  )
}

type CartFacade = ReturnType<typeof useCart>

/**
 * 购物车行：右侧价格栏（金额 / 币种 / 单价）的高度通过 ResizeObserver 动态测量，
 * 然后赋给左侧封面，让封面始终与价格栏等高（16:9 比例同时保持）。
 */
function CartItemRow({
  item,
  index,
  cart,
  checked,
  onCheckedChange,
}: {
  item: CartItem
  index: number
  cart: CartFacade
  checked: boolean
  onCheckedChange: () => void
}) {
  const cover = resolveFileUrl(item.productCover)
  const priceRef = React.useRef<HTMLDivElement | null>(null)
  const [coverH, setCoverH] = React.useState<number | null>(null)

  React.useLayoutEffect(() => {
    const el = priceRef.current
    if (!el) return
    const measure = () => setCoverH(el.getBoundingClientRect().height)
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  return (
    <li
      className="grid grid-cols-[auto_auto_minmax(0,1fr)_auto] items-stretch gap-3 rounded-xl bg-surface p-3"
      style={{
        animation: "cart-row-in 280ms cubic-bezier(0.2,0,0,1) both",
        animationDelay: `${Math.min(index, 8) * 25}ms`,
      }}
    >
      <Checkbox
        checked={checked}
        disabled={!item.checkoutAllowed}
        onCheckedChange={() => onCheckedChange()}
        aria-label={`选择 ${item.productName}`}
        className="mt-1 size-5 shrink-0 self-start"
      />
      <Link
        to={`/p/${item.productCode}`}
        style={coverH ? { height: coverH } : undefined}
        className="aspect-video shrink-0 overflow-hidden rounded-md bg-muted"
      >
        {cover ? (
          <AuthImage
            src={cover}
            alt={item.productName}
            loading="lazy"
            decoding="async"
            className="size-full object-cover"
            wrapperClassName="size-full"
          />
        ) : (
          <div className="flex size-full items-center justify-center text-[10px] text-muted-foreground/60">
            no cover
          </div>
        )}
      </Link>
      <div className="flex flex-1 flex-col gap-1 min-w-0">
        <div className="flex flex-wrap items-center gap-2 min-w-0">
          <Link
            to={`/p/${item.productCode}`}
            className="truncate font-medium hover:underline"
          >
            {item.productName}
          </Link>
          {item.productType === "virtual" && (
            <span className="inline-flex h-5 items-center gap-1 rounded-full bg-emerald-50 px-2 text-[10px] font-medium text-emerald-800 ring-1 ring-inset ring-emerald-600/15 dark:bg-emerald-500/10 dark:text-emerald-300">
              虚拟
            </span>
          )}
          {item.productType === "physical" && (
            <span className="inline-flex h-5 items-center gap-1 rounded-full bg-sky-50 px-2 text-[10px] font-medium text-sky-800 ring-1 ring-inset ring-sky-600/15 dark:bg-sky-500/10 dark:text-sky-300">
              实体 · 需等待制作 · 凑整批发货
            </span>
          )}
        </div>
        <div className="text-xs text-muted-foreground tabular-nums">
          SKU · {item.skuCode}
        </div>
        {item.addonLabels.length > 0 && (
          <div className="flex flex-wrap gap-1 mt-1">
            {item.addonLabels.map((l) => (
              <Badge key={l} variant="secondary" className="text-[11px]">
                + {l}
              </Badge>
            ))}
          </div>
        )}
        <div className="mt-2 flex items-center gap-3">
          <div className="inline-flex items-center rounded-full border bg-background">
            <Button
              size="icon"
              variant="ghost"
              aria-label={`${item.productName} 数量减一`}
              onClick={() => cart.setQty(item.id, item.qty - 1)}
              disabled={item.qty <= 1}
              className="size-9 rounded-full"
            >
              <MinusIcon aria-hidden />
            </Button>
            <span
              aria-live="polite"
              className="w-9 text-center text-sm tabular-nums"
            >
              {item.qty}
            </span>
            <Button
              size="icon"
              variant="ghost"
              aria-label={`${item.productName} 数量加一`}
              onClick={() => cart.setQty(item.id, item.qty + 1)}
              className="size-9 rounded-full"
            >
              <PlusIcon aria-hidden />
            </Button>
          </div>
          <Button
            size="icon"
            variant="ghost"
            aria-label={`从购物车移除 ${item.productName}`}
            onClick={() => cart.remove(item.id)}
            className="size-9"
          >
            <Trash2Icon aria-hidden />
          </Button>
        </div>
      </div>
      <div ref={priceRef} className="self-start text-right">
        <div className="text-base font-medium tabular-nums">
          {formatAmount(item.lineTotalSnapshot)}
        </div>
        <div className="text-xs text-muted-foreground tabular-nums">
          {item.payChannel === "offline"
            ? "线下交易"
            : currencyLabel(item.currencyCode)}
        </div>
        <div className="mt-1 text-[11px] text-muted-foreground tabular-nums">
          单价 {formatAmount(item.unitPriceSnapshot)}
        </div>
      </div>
      {!item.checkoutAllowed && (
        <p className="col-span-full border-t border-border/50 pt-2 text-xs text-destructive">
          {item.checkoutBlockedReason}
        </p>
      )}
    </li>
  )
}
