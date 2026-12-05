import * as React from "react"
import { useOnlinePaymentAccess } from "~/lib/online-payment-access"
import { onlinePaymentApi, paymentTypeName } from "~/lib/api/online-payment"
import { PurchaseTermsNotice } from "~/components/purchase-terms-notice"
import { Link, useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  AlertCircleIcon,
  ArrowLeftIcon,
  CheckCircle2Icon,
  ChevronRightIcon,
  Loader2Icon,
  MapPinIcon,
  MinusIcon,
  PackageIcon,
  PlusIcon,
  ShoppingCartIcon,
  Trash2Icon,
} from "lucide-react"

import { AuthImage } from "~/components/auth-image"
import { type CartItem, groupCartForCheckout, useCart } from "~/components/cart-context"
import { PayMethodSelect } from "~/components/pay-method-select"
import { Checkbox } from "~/components/ui/checkbox"
import { useConfirm } from "~/components/confirm-dialog"
import { AddressPickerDialog } from "~/components/address/address-picker-dialog"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import { addressApi, type UserAddress } from "~/lib/api/address"
import { currencyApi, merchantApi, orderApi, type Merchant } from "~/lib/api/mall"
import { useAuth } from "~/lib/auth"
import { currencyLabel, formatAmount } from "~/lib/currency"
import {
  intersectCartPayOptions,
  unanimousCartPay,
  useCartSelection,
} from "~/lib/cart-selection"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { ShopIdentity } from "~/components/mall/shop-identity"

/**
 * /shop/cart — 移动端购物车
 *
 * 自上而下：
 *  1. Header（返回 + 标题 + 清空）
 *  2. 物品列表（按 currencyCode 分组）
 *  3. 收货地址卡（含实体物品时显示）
 *  4. 结算汇总卡（每币种小计 + 余额对照）
 *  5. 固定底部 dock（合计 + 确认结算）
 *
 *  与 PC `CartView` 共享业务逻辑：按币种分组、批量下单、按币种独立扣款。
 */
export default function ShopCartPage() {
  const navigate = useNavigate()
  const cart = useCart()
  const { user } = useAuth()
  const qc = useQueryClient()
  const ask = useConfirm()

  /* ───── 数据 ───── */
  const balancesQuery = useQuery({
    queryKey: queryKeys.balances.me(),
    queryFn: () => currencyApi.myBalances(),
    enabled: !!user,
  })
  const addrQuery = useQuery({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
    enabled: !!user,
  })

  /* ───── 派生 ───── */
  const merchantsQuery = useQuery({
    queryKey: queryKeys.merchants.publicList(),
    queryFn: () => merchantApi.publicList(),
    staleTime: 60_000,
  })
  const merchantById = React.useMemo(() => {
    const m = new Map<number, Merchant>()
    for (const row of merchantsQuery.data ?? []) m.set(row.id, row)
    return m
  }, [merchantsQuery.data])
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
  const groups = React.useMemo<[number, CartItem[]][]>(() => {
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

  const offlineTotals = React.useMemo(() => {
    const m = new Map<string, { qty: number; total: number }>()
    for (const it of selectedItems) {
      if (it.payChannel !== "offline") continue
      const cur = m.get(it.currencyCode) ?? { qty: 0, total: 0 }
      cur.qty += it.qty
      cur.total += Number(it.lineTotalSnapshot)
      m.set(it.currencyCode, cur)
    }
    return [...m.entries()]
  }, [selectedItems])

  const balanceOf = React.useCallback(
    (code: string) => {
      const b = balancesQuery.data?.find((x) => x.currency_code === code)
      return Number(b?.balance ?? "0")
    },
    [balancesQuery.data],
  )

  const insufficient = React.useMemo(() => {
    if (!balancesQuery.data) return false
    const hasWallet = selectedItems.some((i) => i.payChannel !== "offline")
    if (!hasWallet) return false
    for (const [code, total] of totalsByCurrency) {
      if (balanceOf(code) < total) return true
    }
    return false
  }, [balancesQuery.data, totalsByCurrency, balanceOf, selectedItems])

  const hasPhysical = selectedItems.some((i) => i.productType === "physical")
  const hasOffline = selectedItems.some((i) => i.payChannel === "offline")
  const totalQty = selectedItems.reduce((s, it) => s + it.qty, 0)

  /* ───── 地址选择 ───── */
  const [pickerOpen, setPickerOpen] = React.useState(false)
  const [pickedId, setPickedId] = React.useState<number | null>(null)
  React.useEffect(() => {
    if (pickedId != null) return
    const list = addrQuery.data
    if (!list || list.length === 0) return
    const def = list.find((a) => a.is_default) ?? list[0]
    setPickedId(def.id)
  }, [addrQuery.data, pickedId])
  const pickedAddress: UserAddress | null = React.useMemo(
    () => (addrQuery.data ?? []).find((a) => a.id === pickedId) ?? null,
    [addrQuery.data, pickedId],
  )

  /* ───── 提交 ───── */
  const submitMu = useMutation({
    mutationFn: async () => {
      const snapshot = [...selectedItems]
      const checkoutGroups = groupCartForCheckout(snapshot)
      const successOrders: string[] = []
      const failures: string[] = []
      for (const group of checkoutGroups) {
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
          successOrders.push(res.order.code)
        } catch (e) {
          failures.push(
            `${merchantById.get(group.merchantId)?.name ?? "店铺"} ${group.payChannel === "offline" ? "线下交易" : currencyLabel(group.currencyCode) || group.currencyCode}：${e instanceof ApiError ? e.message : "失败"}`,
          )
        }
      }
      return { successOrders, failures }
    },
    onSuccess: ({ successOrders, failures }) => {
      qc.invalidateQueries({ queryKey: queryKeys.balances.all })
      if (failures.length > 0) {
        toast.error(`部分订单失败：${failures.join("；")}`)
      }
      if (successOrders.length > 0) {
        toast.success(`已创建 ${successOrders.length} 个订单`)
        if (failures.length === 0) {
          if (successOrders.length === 1) {
            navigate(`/orders/${successOrders[0]}`, { replace: true })
          } else {
            navigate("/orders", { replace: true })
          }
        }
      }
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "下单失败"),
  })

  /* ───── 可结算判断 ───── */
  const onlineMu = useMutation({
    mutationFn: async () => {
      const [gateway, payType] = onlineChoice.split(":")
      const selectionKey = JSON.stringify([selectedItems.map(i => [i.id, i.qty, i.currencyCode]), onlineChoice, pickedAddress?.id])
      if (checkoutRequest.current?.selection !== selectionKey) checkoutRequest.current = { selection: selectionKey, id: crypto.randomUUID() }
      return onlinePaymentApi.create({ item_ids: selectedItems.map(i => i.id), gateway_id: Number(gateway), pay_type: payType, address_id: pickedAddress?.id, request_id: checkoutRequest.current.id })
    },
    onSuccess: async payment => { await qc.invalidateQueries({ queryKey: ["cart", "me"] }); navigate(`/payments/${payment.code}`) },
    onError: (e: Error) => toast.error(e.message),
  })
  const needAddress = hasPhysical && !pickedAddress
  const needPayMethod = selectedItems.length > 0 && !selectedPay && !isOnline
  const cantCheckout =
    submitMu.isPending ||
    onlineMu.isPending ||
    onlineUnavailable ||
    onlineCurrencyConflict ||
    payBusy ||
    selectedItems.length === 0 ||
    needPayMethod ||
    needAddress ||
    (insufficient && !hasOffline && !isOnline)

  const onCheckout = async () => {
    if (!user) {
      navigate("/login?redirect=/cart")
      return
    }
    if (selectedItems.length === 0) {
      toast.error("请勾选要结算的商品")
      return
    }
    if (needPayMethod) {
      toast.error("请选择结算方式")
      return
    }
    if (needAddress) {
      setPickerOpen(true)
      return
    }
    if (isOnline) {
      if (onlineUnavailable || onlineCurrencyConflict) { toast.error("请检查人民币网关和商品 CNY 币种选择"); return }
      onlineMu.mutate()
    } else { submitMu.mutate() }
  }

  const onClearAll = async () => {
    const ok = await ask({
      title: "清空购物车？",
      description: `将移除 ${cart.items.length} 件商品`,
      tone: "destructive",
    })
    if (!ok) return
    try {
      await cart.clear()
      toast.success("已清空")
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "清空失败")
    }
  }

  /* ───── 底栏合计：勾选商品小计 ───── */
  const primaryPayOffline = selectedPay?.ch === "offline"
  const primaryCurrency = selectedPay?.code ?? ""
  const primaryTotal = selectedItems
    .reduce((s, it) => s + Number(it.lineTotalSnapshot), 0)
    .toFixed(2)

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{cartCss}</style>

      {/* Header */}
      <header className="sticky top-0 z-30 flex items-center justify-between gap-2 bg-white/85 px-3 py-2.5 backdrop-blur">
        <button
          type="button"
          aria-label="返回"
          onClick={() => navigate(-1)}
          className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
        >
          <ArrowLeftIcon className="size-5" />
        </button>
        <h1 className="text-[15px] font-semibold">
          购物车
          {cart.items.length > 0 && (
            <span className="ml-1.5 text-[12px] font-normal text-muted-foreground tabular-nums">
              {cart.items.length}
            </span>
          )}
        </h1>
        {cart.items.length > 0 ? (
          <button
            type="button"
            onClick={onClearAll}
            className="inline-flex h-9 items-center rounded-full px-3 text-[12px] font-medium text-rose-600 transition active:scale-95 hover:bg-rose-50"
          >
            清空
          </button>
        ) : (
          <span className="size-10" aria-hidden />
        )}
      </header>

      {/* 主体 */}
      <main className="pb-32">
        {onlineChoices.length > 0 && <section className="mx-2.5 mt-3 space-y-2 rounded-2xl bg-white p-4"><label className="block text-sm font-medium">人民币线上支付<select aria-label="人民币线上支付网关" className="mt-2 block w-full rounded-lg border bg-white p-2" value={onlineChoice} onChange={e => setOnlineChoice(e.target.value)}><option value="">使用余额或线下结算</option>{onlineChoices.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}</select></label><p className="text-xs text-muted-foreground">按人民币总价统一付款，各店铺分别生成订单，不扣钱包余额。</p>{onlineCurrencyConflict && <p role="alert" className="text-sm text-destructive">无法同时勾选 USD 支付和人民币结算网关；请先选择 CNY 价格，只配置 USD 的商品不支持人民币线上结算。</p>}</section>}
        {onlineUnavailable && <div role="alert" className="p-4 text-sm">所选结算方式已不可用。<button className="underline" onClick={() => setOnlineChoice("")}>重新选择余额或线下结算</button></div>}
        {cart.loading && cart.items.length === 0 ? (
          <CartSkeleton />
        ) : cart.items.length === 0 ? (
          <EmptyCart />
        ) : (
          <>
            <div className="mt-3 flex items-center justify-between px-3">
              <label className="flex cursor-pointer items-center gap-2 text-[13px]">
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
                  className="size-5"
                />
                全选
              </label>
              <span className="text-[12px] text-muted-foreground tabular-nums">
                已选 {selectedItems.length}/{cart.items.length}
              </span>
            </div>
            {groups.map(([merchantId, list], gi) => {
              return (
              <section key={merchantId} className="mt-3">
                <div className="flex items-center justify-between gap-2 px-3 pb-2">
                  {(() => {
                    const shop = merchantById.get(merchantId)
                    return shop ? (
                      <ShopIdentity
                        surface="shop"
                        code={shop.code}
                        name={shop.name}
                        logoUrl={shop.logo_url}
                        size="sm"
                      />
                    ) : (
                      <h2 className="text-[12px] font-medium text-muted-foreground">
                        店铺 #{merchantId}
                      </h2>
                    )
                  })()}
                  <span className="shrink-0 text-[11px] text-muted-foreground">
                    {list.length} 件
                  </span>
                </div>
                <ul className="mx-2.5 flex flex-col gap-2">
                  {list.map((it, i) => (
                    <li
                      key={it.id}
                      className="cart-row-in"
                      style={{
                        animationDelay: `${Math.min(gi * 8 + i, 12) * 25}ms`,
                      }}
                    >
                      <CartLine
                        item={it}
                        cart={cart}
                        checked={selection.selectedIds.has(it.id)}
                        onCheckedChange={() => selection.toggle(it.id)}
                      />
                    </li>
                  ))}
                </ul>
              </section>
              )
            })}

            {/* 收货地址卡 */}
            {hasPhysical && (
              <section className="mx-2.5 mt-3">
                <AddressCard
                  address={pickedAddress}
                  loading={addrQuery.isPending}
                  onPick={() => setPickerOpen(true)}
                />
              </section>
            )}

            {/* 结算汇总卡 */}
            <section className="mx-2.5 mt-3 overflow-hidden rounded-2xl bg-white p-4">
              {selectedItems.length > 0 ? (
                <div className="mb-3">
                  <PayMethodSelect
                    variant="shop"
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
                        toast.error(
                          e instanceof ApiError ? e.message : "结算方式更新失败",
                        )
                      } finally {
                        setPayBusy(false)
                      }
                    }}
                  />
                </div>
              ) : (
                <p className="mb-3 text-[13px] text-muted-foreground">
                  勾选商品后选择结算方式
                </p>
              )}
              <div className="flex items-center justify-between text-[12px] text-muted-foreground">
                <span>已选 {totalQty} 件</span>
                <span>预计支付</span>
              </div>
              <ul className="mt-2 flex flex-col divide-y divide-black/[0.04]">
                {isOnline && paymentAccess.allowed && <li className="py-2 text-sm">人民币线上支付：¥{primaryTotal}，不扣钱包余额</li>}
                {!isOnline && [...totalsByCurrency.entries()].map(([code, total]) => {
                  const qty = selectedItems
                    .filter(
                      (it) =>
                        it.currencyCode === code && it.payChannel !== "offline",
                    )
                    .reduce((s, it) => s + it.qty, 0)
                  const bal = balanceOf(code)
                  const lacked = total - bal
                  const isShort = lacked > 0
                  return (
                    <li
                      key={code}
                      className="flex items-baseline justify-between gap-2 py-2"
                    >
                      <span className="text-[13px] font-medium text-foreground/85">
                        {currencyLabel(code) || code}
                        <span className="ml-1.5 text-[11px] tabular-nums text-muted-foreground">
                          × {qty}
                        </span>
                      </span>
                      <span className="flex items-baseline gap-2">
                        <span className="text-[14px] font-semibold tabular-nums text-[var(--brand-primary)]">
                          {formatAmount(total.toFixed(2))}
                          <span className="ml-0.5 text-[11px] font-medium">
                            {currencyLabel(code)}
                          </span>
                        </span>
                        {balancesQuery.data ? (
                          isShort ? (
                            <span className="inline-flex items-center gap-0.5 rounded-full bg-rose-50 px-1.5 py-0.5 text-[10px] font-medium text-rose-600">
                              <AlertCircleIcon className="size-3" />
                              缺 {formatAmount(lacked.toFixed(2))}
                            </span>
                          ) : (
                            <span className="inline-flex items-center gap-0.5 rounded-full bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-600">
                              <CheckCircle2Icon className="size-3" />
                              余 {formatAmount((bal - total).toFixed(2))}
                            </span>
                          )
                        ) : null}
                      </span>
                    </li>
                  )
                })}
                {!isOnline && offlineTotals.map(([code, row]) => (
                  <li
                    key={`offline-${code}`}
                    className="flex items-baseline justify-between gap-2 py-2"
                  >
                    <span className="text-[13px] font-medium text-foreground/85">
                      线下交易
                      <span className="ml-1.5 text-[11px] text-muted-foreground">
                        {currencyLabel(code) || code} × {row.qty}
                      </span>
                    </span>
                    <span className="text-[14px] font-semibold tabular-nums text-[var(--brand-primary)]">
                      {formatAmount(row.total.toFixed(2))}
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          </>
        )}
      </main>

      <div className="px-4 pb-24"><PurchaseTermsNotice /></div>
      {/* 固定底部 dock */}
      {cart.items.length > 0 && (
        <div
          className="fixed inset-x-0 bottom-0 z-40 bg-white"
          style={{ paddingBottom: "env(safe-area-inset-bottom)" }}
        >
          <div className="flex items-center gap-3 px-3 py-2.5">
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="text-[10px] leading-none text-muted-foreground">
                合计{selectedItems.length > 0 ? ` · ${selectedItems.length} 件` : ""}
              </span>
              <div className="mt-1 flex items-baseline gap-1.5">
                <span className="text-[18px] font-bold leading-none tabular-nums text-[var(--brand-primary)]">
                  {formatAmount(primaryTotal)}
                </span>
                <span className="text-[11px] font-medium text-[var(--brand-primary)]">
                  {isOnline ? (paymentAccess.allowed ? "人民币线上支付" : "请选择结算方式") : needPayMethod
                    ? "待选结算"
                    : primaryPayOffline
                      ? "线下交易"
                      : currencyLabel(primaryCurrency)}
                </span>
              </div>
              {selectedItems.length === 0 && (
                <span className="mt-1 text-[10px] text-rose-600">
                  请勾选要结算的商品
                </span>
              )}
              {needPayMethod && selectedItems.length > 0 && (
                <span className="mt-1 text-[10px] text-rose-600">
                  请选择结算方式
                </span>
              )}
              {insufficient && !hasOffline && !isOnline && (
                <span className="mt-1 text-[10px] text-rose-600">
                  余额不足，无法结算
                </span>
              )}
              {insufficient && hasOffline && !isOnline && (
                <span className="mt-1 text-[10px] text-rose-600">
                  余额组不足；线下组仍可下单
                </span>
              )}
              {needAddress && !insufficient && (
                <span className="mt-1 text-[10px] text-rose-600">
                  请先选择收货地址
                </span>
              )}
            </div>
            <button
              type="button"
              disabled={cantCheckout}
              onClick={onCheckout}
              className={cn(
                "inline-flex h-11 min-w-32 items-center justify-center gap-1.5 rounded-full px-5 text-[14px] font-semibold text-white",
                "bg-[var(--brand-primary)] transition active:scale-[0.97]",
                "disabled:cursor-not-allowed disabled:opacity-50",
              )}
            >
              {submitMu.isPending || onlineMu.isPending ? (
                <Loader2Icon className="size-4 animate-spin" />
              ) : null}
              结算{selectedItems.length > 0 ? `（${selectedItems.length}）` : ""}
            </button>
          </div>
        </div>
      )}

      {/* 地址选择弹窗（复用 PC 组件） */}
      {hasPhysical && (
        <AddressPickerDialog
          open={pickerOpen}
          onOpenChange={setPickerOpen}
          selectedId={pickedId ?? undefined}
          title="选择收货地址"
          subtitle="实体礼物需要寄送，请确认收件信息"
          confirmText="使用此地址"
          onConfirm={(a) => {
            setPickedId(a.id)
            setPickerOpen(false)
          }}
        />
      )}
    </div>
  )
}

/* ───────────────────── 物品行 ───────────────────── */

function CartLine({
  item,
  cart,
  checked,
  onCheckedChange,
}: {
  item: CartItem
  cart: ReturnType<typeof useCart>
  checked: boolean
  onCheckedChange: () => void
}) {
  const ask = useConfirm()
  const [pendingQty, setPendingQty] = React.useState<number | null>(null)

  const setQty = async (next: number) => {
    if (next < 1 || next > 99) return
    setPendingQty(next)
    try {
      await cart.setQty(item.id, next)
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "数量更新失败")
    } finally {
      setPendingQty(null)
    }
  }

  const onRemove = async () => {
    const ok = await ask({
      title: "移除该商品？",
      description: item.productName,
      tone: "destructive",
    })
    if (!ok) return
    try {
      await cart.remove(item.id)
      toast.success("已移除")
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "移除失败")
    }
  }

  const displayQty = pendingQty ?? item.qty
  const cover = item.productCover
    ? resolveFileUrl(item.productCover) ?? item.productCover
    : undefined
  const isPhysical = item.productType === "physical"

  return (
    <article className="relative grid grid-cols-[auto_auto_minmax(0,1fr)] gap-3 rounded-2xl bg-white p-3">
      <Checkbox
        checked={checked}
        disabled={!item.checkoutAllowed}
        onCheckedChange={() => onCheckedChange()}
        aria-label={`选择 ${item.productName}`}
        className="mt-1 size-5 shrink-0"
      />
      <Link
        to={`/p/${item.productCode}`}
        aria-label={item.productName}
        className="size-20 shrink-0 overflow-hidden rounded-xl bg-muted"
      >
        <AuthImage
          src={cover}
          alt={item.productName}
          className="size-full object-cover"
          wrapperClassName="size-full"
          fallback={<PackageIcon className="size-5 text-muted-foreground" />}
        />
      </Link>
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex items-start gap-2">
          <h3 className="line-clamp-2 flex-1 text-[13px] font-medium leading-snug">
            {item.productName}
          </h3>
          <button
            type="button"
            onClick={onRemove}
            aria-label="移除"
            className="grid size-7 shrink-0 place-items-center rounded-full text-muted-foreground transition active:scale-90 hover:bg-rose-50 hover:text-rose-600"
          >
            <Trash2Icon className="size-3.5" />
          </button>
        </div>
        <div className="flex flex-wrap items-center gap-1">
          <span
            className={cn(
              "inline-flex items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium leading-none",
              isPhysical
                ? "bg-emerald-100 text-emerald-700"
                : "bg-sky-100 text-sky-700",
            )}
          >
            {isPhysical ? "实体" : "虚拟"}
          </span>
          {item.addonLabels.length === 0 ? (
            <span className="truncate text-[11px] text-muted-foreground">
              {item.skuCode}
            </span>
          ) : (
            <span className="truncate text-[11px] text-muted-foreground">
              {item.addonLabels.join(" · ")}
            </span>
          )}
        </div>
        <div className="mt-auto flex items-end justify-between gap-2 pt-1">
          <div className="inline-flex items-center gap-0.5 rounded-full bg-muted/60 p-0.5">
            <button
              type="button"
              disabled={displayQty <= 1 || pendingQty != null}
              onClick={() => setQty(displayQty - 1)}
              aria-label="减少"
              className="grid size-7 place-items-center rounded-full text-foreground transition active:scale-90 disabled:opacity-30"
            >
              <MinusIcon className="size-3.5" />
            </button>
            <span className="min-w-[1.5em] text-center text-[13px] font-semibold tabular-nums">
              {displayQty}
            </span>
            <button
              type="button"
              disabled={displayQty >= 99 || pendingQty != null}
              onClick={() => setQty(displayQty + 1)}
              aria-label="增加"
              className="grid size-7 place-items-center rounded-full text-foreground transition active:scale-90 disabled:opacity-30"
            >
              <PlusIcon className="size-3.5" />
            </button>
          </div>
          <div className="text-right">
            <div className="text-[13px] font-semibold tabular-nums text-[var(--brand-primary)]">
              {formatAmount(item.lineTotalSnapshot)}
              <span className="ml-0.5 text-[11px] font-medium">
                {item.payChannel === "offline"
                  ? "线下交易"
                  : currencyLabel(item.currencyCode)}
              </span>
            </div>
            <div className="text-[10px] tabular-nums text-muted-foreground">
              单价 {formatAmount(item.unitPriceSnapshot)}
            </div>
          </div>
        </div>
      </div>
      {!item.checkoutAllowed && (
        <p className="col-span-full border-t border-border/50 pt-2 text-xs text-destructive">
          {item.checkoutBlockedReason}
        </p>
      )}
    </article>
  )
}

/* ───────────────────── 地址卡 ───────────────────── */

function AddressCard({
  address,
  loading,
  onPick,
}: {
  address: UserAddress | null
  loading: boolean
  onPick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onPick}
      className="flex w-full items-start gap-3 rounded-2xl bg-white p-4 text-left transition active:scale-[0.99]"
    >
      <span
        className={cn(
          "grid size-9 shrink-0 place-items-center rounded-full",
          address ? "bg-emerald-100 text-emerald-700" : "bg-rose-100 text-rose-600",
        )}
      >
        <MapPinIcon className="size-4" />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        {loading ? (
          <>
            <span className="h-4 w-2/3 animate-pulse rounded bg-muted/60" />
            <span className="h-3 w-3/4 animate-pulse rounded bg-muted/50" />
          </>
        ) : address ? (
          <>
            <div className="flex items-center gap-2 text-[13px]">
              <span className="font-semibold">{address.recipient_name}</span>
              <span className="tabular-nums text-muted-foreground">
                {address.phone}
              </span>
              {address.is_default && (
                <span className="rounded-full bg-emerald-100 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700">
                  默认
                </span>
              )}
            </div>
            <p className="line-clamp-2 text-[12px] text-muted-foreground">
              {[
                address.province,
                address.city,
                address.district,
                address.street,
                address.detail,
              ]
                .filter(Boolean)
                .join(" ")}
            </p>
          </>
        ) : (
          <>
            <span className="text-[13px] font-medium text-rose-600">
              还没有收货地址
            </span>
            <span className="text-[11px] text-muted-foreground">
              实体礼物需要收货信息，点击添加或选择一个
            </span>
          </>
        )}
      </div>
      <ChevronRightIcon className="size-4 shrink-0 self-center text-muted-foreground" />
    </button>
  )
}

/* ───────────────────── 空态 / 骨架 ───────────────────── */

function EmptyCart() {
  return (
    <div className="mx-2.5 mt-10 flex flex-col items-center gap-3 rounded-2xl bg-white px-6 py-14 text-center">
      <span className="grid size-14 place-items-center rounded-full bg-muted/60 text-muted-foreground">
        <ShoppingCartIcon className="size-7" />
      </span>
      <p className="text-[14px] font-medium">购物车空空如也</p>
      <p className="text-[11px] text-muted-foreground">
        去逛逛，找点喜欢的吧
      </p>
      <Link
        to="/"
        className="mt-2 inline-flex h-10 items-center gap-1.5 rounded-full bg-[var(--brand-primary)] px-5 text-[13px] font-semibold text-white transition active:scale-95"
      >
        去商城逛逛
      </Link>
    </div>
  )
}

function CartSkeleton() {
  return (
    <ul className="mx-2.5 mt-3 flex flex-col gap-2">
      {Array.from({ length: 3 }).map((_, i) => (
        <li
          key={i}
          className="flex gap-3 rounded-2xl bg-white p-3"
        >
          <span className="size-20 shrink-0 animate-pulse rounded-xl bg-muted/60" />
          <div className="flex flex-1 flex-col gap-2">
            <span className="h-4 w-3/4 animate-pulse rounded bg-muted/60" />
            <span className="h-3 w-1/3 animate-pulse rounded bg-muted/50" />
            <span className="h-3 w-1/2 animate-pulse rounded bg-muted/50" />
            <span className="mt-auto h-7 w-full animate-pulse rounded bg-muted/40" />
          </div>
        </li>
      ))}
    </ul>
  )
}

const cartCss = `
.cart-row-in { animation: cart-row-in 320ms cubic-bezier(0.22,1,0.36,1) both; opacity: 0; }
@keyframes cart-row-in {
  from { opacity: 0; transform: translateY(4px); }
  to { opacity: 1; transform: translateY(0); }
}
@media (prefers-reduced-motion: reduce) {
  .cart-row-in { animation: none !important; opacity: 1 !important; transform: none !important; }
}
`
