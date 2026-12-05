import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { cartApi, type CartItemDTO } from "~/lib/api/cart"
import { useAuth } from "~/lib/auth"

// 购物车 façade：对外保持与旧版 localStorage 实现相同的字段命名（驼峰），
// 内部用 React Query 同步后端持久化数据。未登录时 items 为空、写操作 no-op。

export type CartItem = {
  id: number
  merchantId: number
  productCode: string
  productName: string
  productCover?: string
  productType?: "virtual" | "physical"
  skuCode: string
  qty: number
  addonOptionCodes: string[]
  addonLabels: string[]
  currencyCode: string
  payChannel: "wallet" | "offline"
  availableCurrencyCodes: string[]
  offlineEnabled: boolean
  offlineCurrencyCode: string
  checkoutAllowed: boolean
  checkoutBlockedReason: string
  unitPriceSnapshot: string
  lineTotalSnapshot: string
}

type AddCartItemInput = Omit<
  CartItem,
  | "id"
  | "lineTotalSnapshot"
  | "merchantId"
  | "availableCurrencyCodes"
  | "offlineEnabled"
  | "offlineCurrencyCode"
  | "checkoutAllowed"
  | "checkoutBlockedReason"
> & {
  // lineTotalSnapshot 服务端会重新计算，前端无需传
  lineTotalSnapshot?: string
  skuSpecText?: string
}

type CartContextValue = {
  items: CartItem[]
  loading: boolean
  add: (item: AddCartItemInput) => Promise<void>
  remove: (id: number) => Promise<void>
  setQty: (id: number, qty: number) => Promise<void>
  setPayment: (
    id: number,
    currencyCode: string,
    payChannel: "wallet" | "offline",
  ) => Promise<void>
  setPaymentMany: (
    ids: number[],
    currencyCode: string,
    payChannel: "wallet" | "offline",
  ) => Promise<void>
  clear: () => Promise<void>
}

const CART_QK = ["cart", "me"] as const

function fromDTO(d: CartItemDTO): CartItem {
  let codes: string[] = []
  let labels: string[] = []
  try {
    if (d.addon_option_codes) codes = JSON.parse(d.addon_option_codes)
  } catch {}
  try {
    if (d.addon_labels) labels = JSON.parse(d.addon_labels)
  } catch {}
  return {
    id: d.id,
    merchantId: d.merchant_id,
    productCode: d.product_code,
    productName: d.product_name,
    productCover: d.product_cover,
    productType: d.product_type,
    skuCode: d.sku_code,
    qty: d.qty,
    addonOptionCodes: Array.isArray(codes) ? codes : [],
    addonLabels: Array.isArray(labels) ? labels : [],
    currencyCode: d.currency_code,
    payChannel: d.pay_channel === "offline" ? "offline" : "wallet",
    availableCurrencyCodes: Array.isArray(d.available_currency_codes)
      ? d.available_currency_codes
      : [],
    offlineEnabled: !!d.offline_enabled,
    offlineCurrencyCode: d.offline_currency_code ?? "",
    checkoutAllowed: d.checkout_allowed === true,
    checkoutBlockedReason: d.checkout_blocked_reason || "商家尚未配置可用的支付服务，暂不能选择或结算",
    unitPriceSnapshot: d.unit_price_snapshot,
    lineTotalSnapshot: d.line_total_snapshot,
  }
}

const CartContext = React.createContext<CartContextValue | null>(null)

export function CartProvider({ children }: { children: React.ReactNode }) {
  const { user, loading: authLoading } = useAuth()
  const qc = useQueryClient()

  const query = useQuery({
    queryKey: CART_QK,
    queryFn: () => cartApi.list(),
    enabled: !!user,
    staleTime: 5_000,
    // 返回页面时刷新店铺支付状态，撤权后清除失效选择。
    refetchOnWindowFocus: true,
  })

  const items = React.useMemo<CartItem[]>(
    () => (Array.isArray(query.data) ? query.data : []).map(fromDTO),
    [query.data],
  )

  // 仅在「auth 已加载完且确实未登录」时清缓存，避免刷新瞬间 user 暂为 null
  // 时把空数组写入缓存、再因 staleTime 阻止 enabled 变 true 后的 refetch。
  React.useEffect(() => {
    if (!authLoading && !user) qc.setQueryData(CART_QK, [])
  }, [authLoading, user, qc])

  const addMut = useMutation({
    mutationFn: (input: AddCartItemInput) =>
      cartApi.add({
        sku_code: input.skuCode,
        qty: input.qty,
        currency_code: input.currencyCode,
        pay_channel: input.payChannel ?? "wallet",
        addon_option_codes: input.addonOptionCodes,
        addon_labels: input.addonLabels,
        sku_spec_text: input.skuSpecText,
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: CART_QK }),
  })

  const removeMut = useMutation({
    mutationFn: (id: number) => cartApi.remove(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: CART_QK }),
  })

  const setQtyMut = useMutation({
    mutationFn: ({ id, qty }: { id: number; qty: number }) =>
      cartApi.setQty(id, qty),
    onSuccess: () => qc.invalidateQueries({ queryKey: CART_QK }),
  })

  const setPayMut = useMutation({
    mutationFn: ({
      id,
      currencyCode,
      payChannel,
    }: {
      id: number
      currencyCode: string
      payChannel: "wallet" | "offline"
    }) =>
      cartApi.setPayment(id, {
        currency_code: currencyCode,
        pay_channel: payChannel,
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: CART_QK }),
  })

  const setPayManyMut = useMutation({
    mutationFn: ({
      ids,
      currencyCode,
      payChannel,
    }: {
      ids: number[]
      currencyCode: string
      payChannel: "wallet" | "offline"
    }) =>
      cartApi.setPaymentMany({
        item_ids: ids,
        currency_code: currencyCode,
        pay_channel: payChannel,
      }),
    onSuccess: (rows) => {
      qc.setQueryData(CART_QK, rows)
    },
  })

  const clearMut = useMutation({
    mutationFn: () => cartApi.clear(),
    onSuccess: () => qc.invalidateQueries({ queryKey: CART_QK }),
  })

  const value = React.useMemo<CartContextValue>(
    () => ({
      items,
      loading: query.isPending && !!user,
      add: async (item) => {
        if (!user) return
        await addMut.mutateAsync(item)
      },
      remove: async (id) => {
        if (!user) return
        await removeMut.mutateAsync(id)
      },
      setQty: async (id, qty) => {
        if (!user || qty < 1) return
        await setQtyMut.mutateAsync({ id, qty })
      },
      setPayment: async (id, currencyCode, payChannel) => {
        if (!user) return
        await setPayMut.mutateAsync({ id, currencyCode, payChannel })
      },
      setPaymentMany: async (ids, currencyCode, payChannel) => {
        if (!user || ids.length === 0) return
        await setPayManyMut.mutateAsync({ ids, currencyCode, payChannel })
      },
      clear: async () => {
        if (!user) return
        await clearMut.mutateAsync()
      },
    }),
    [items, query.isPending, user, addMut, removeMut, setQtyMut, setPayMut, setPayManyMut, clearMut],
  )

  return <CartContext.Provider value={value}>{children}</CartContext.Provider>
}

export function useCart() {
  const ctx = React.useContext(CartContext)
  if (!ctx) throw new Error("useCart must be inside <CartProvider>")
  return ctx
}

/** 结算分组：同一店铺 + 同一币种 + 同一付款方式才能进一次 CreateBatch。 */
export function groupCartForCheckout<
  T extends {
    merchantId: number
    currencyCode: string
    payChannel?: "wallet" | "offline"
  },
>(
  items: T[],
): Array<{
  merchantId: number
  currencyCode: string
  payChannel: "wallet" | "offline"
  items: T[]
}> {
  const map = new Map<
    string,
    {
      merchantId: number
      currencyCode: string
      payChannel: "wallet" | "offline"
      items: T[]
    }
  >()
  for (const it of items) {
    const payChannel = it.payChannel === "offline" ? "offline" : "wallet"
    const key = `${it.merchantId}\0${it.currencyCode}\0${payChannel}`
    const g = map.get(key)
    if (g) g.items.push(it)
    else
      map.set(key, {
        merchantId: it.merchantId,
        currencyCode: it.currencyCode,
        payChannel,
        items: [it],
      })
  }
  return [...map.values()]
}

// 用于显式刷新（如下单成功后）
export const CART_QUERY_KEY = CART_QK
