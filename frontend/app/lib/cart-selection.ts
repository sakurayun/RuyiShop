import * as React from "react"

import type { CartItem } from "~/components/cart-context"
import type { PayMethodSelection } from "~/components/pay-method-select"

export function unanimousCartPay(
  items: CartItem[],
): { ch: "wallet" | "offline"; code: string } | null {
  if (items.length === 0) return null
  const ch = items[0]!.payChannel === "offline" ? "offline" : "wallet"
  const code = items[0]!.currencyCode
  if (!code) return null
  if (items.every((it) => it.payChannel === ch && it.currencyCode === code)) {
    return { ch, code }
  }
  return null
}

export function intersectCartPayOptions(items: CartItem[]): PayMethodSelection {
  const empty: PayMethodSelection = {
    currencyCode: "",
    payChannel: "wallet",
    availableCurrencyCodes: [],
    offlineEnabled: false,
    offlineCurrencyCode: "",
  }
  if (items.length === 0) return empty

  const codesOf = (it: CartItem) => {
    const codes = it.availableCurrencyCodes ?? []
    if (codes.length > 0) return codes
    return it.currencyCode ? [it.currencyCode] : []
  }

  let codes = codesOf(items[0]!)
  for (const it of items.slice(1)) {
    const set = new Set(codesOf(it))
    codes = codes.filter((c) => set.has(c))
  }

  const offlineOk = items.every((it) => it.offlineEnabled)
  const offlineCodes = [
    ...new Set(
      items
        .map((it) => it.offlineCurrencyCode)
        .filter((c): c is string => !!c),
    ),
  ]
  const offlineCurrencyCode =
    offlineOk && offlineCodes.length === 1 ? offlineCodes[0]! : ""

  const pay = unanimousCartPay(items)
  return {
    currencyCode: pay?.code ?? "",
    payChannel: pay?.ch ?? "wallet",
    availableCurrencyCodes: codes,
    offlineEnabled: !!offlineCurrencyCode,
    offlineCurrencyCode,
  }
}

export function useCartSelection(items: CartItem[]) {
  const [selectedIds, setSelectedIds] = React.useState<Set<number>>(
    () => new Set(),
  )
  const knownRef = React.useRef<Set<number>>(new Set())

  React.useEffect(() => {
    setSelectedIds((prev) => {
      const next = new Set<number>()
      for (const it of items) {
        if (it.checkoutAllowed && (!knownRef.current.has(it.id) || prev.has(it.id))) next.add(it.id)
      }
      return next
    })
    knownRef.current = new Set(items.map((it) => it.id))
  }, [items])

  const selected = React.useMemo(
    () => items.filter((it) => it.checkoutAllowed && selectedIds.has(it.id)),
    [items, selectedIds],
  )
  const selectable = items.filter((it) => it.checkoutAllowed)
  const allSelected = selectable.length > 0 && selected.length === selectable.length
  const someSelected = selected.length > 0 && !allSelected

  const toggle = React.useCallback((id: number) => {
    if (!items.some((it) => it.id === id && it.checkoutAllowed)) return
    setSelectedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [items])

  const toggleAll = React.useCallback(() => {
    setSelectedIds(() => {
      if (allSelected) return new Set()
      return new Set(items.filter((it) => it.checkoutAllowed).map((it) => it.id))
    })
  }, [allSelected, items])

  return {
    selectedIds: new Set(selected.map((it) => it.id)),
    hasSelectable: selectable.length > 0,
    selected,
    allSelected,
    someSelected,
    toggle,
    toggleAll,
  }
}
