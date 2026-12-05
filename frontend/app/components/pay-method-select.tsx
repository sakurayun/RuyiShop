import { useQuery } from "@tanstack/react-query"

import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { currencyApi } from "~/lib/api/mall"
import { currencyName } from "~/lib/currency"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

export type PayMethodSelection = {
  currencyCode: string
  payChannel: "wallet" | "offline"
  availableCurrencyCodes: string[]
  offlineEnabled: boolean
  offlineCurrencyCode: string
}

function walletCodes(item: PayMethodSelection): string[] {
  const codes = [...item.availableCurrencyCodes]
  if (
    item.payChannel !== "offline" &&
    item.currencyCode &&
    !codes.includes(item.currencyCode)
  ) {
    codes.unshift(item.currencyCode)
  }
  return codes
}

function encodePay(ch: "wallet" | "offline", code: string) {
  return `${ch}:${code}`
}

function decodePay(
  v: string,
): { ch: "wallet" | "offline"; code: string } | null {
  const i = v.indexOf(":")
  if (i <= 0) return null
  const ch = v.slice(0, i)
  const code = v.slice(i + 1)
  if ((ch !== "wallet" && ch !== "offline") || !code) return null
  return { ch, code }
}

export function PayMethodSelect({
  item,
  disabled,
  onSelect,
  variant = "mall",
  className,
  resetKey,
  emptyHint = "该规格暂无可结算方式",
}: {
  item: PayMethodSelection
  disabled?: boolean
  onSelect: (payChannel: "wallet" | "offline", currencyCode: string) => void
  variant?: "mall" | "shop"
  className?: string
  resetKey?: string | number
  emptyHint?: string
}) {
  const currenciesQuery = useQuery({
    queryKey: queryKeys.currencies.listEnabled(),
    queryFn: () => currencyApi.listEnabled(),
    staleTime: 5 * 60_000,
  })
  const currencies = currenciesQuery.data ?? []
  const codes = walletCodes(item)
  const showOffline = item.offlineEnabled || item.payChannel === "offline"
  const offlineCode =
    item.offlineCurrencyCode ||
    (item.payChannel === "offline" ? item.currencyCode : "")
  const encoded =
    item.currencyCode &&
    (item.payChannel === "offline" || item.payChannel === "wallet")
      ? encodePay(item.payChannel, item.currencyCode)
      : undefined

  if (codes.length === 0 && !showOffline) {
    return (
      <div className={cn(className)}>
        <div className="text-sm font-semibold">结算方式</div>
        <p className="mt-1 text-xs text-muted-foreground">
          {emptyHint}
        </p>
      </div>
    )
  }

  return (
    <div className={cn(className)}>
      <div className="mb-1 text-sm font-semibold tracking-tight">结算方式</div>
      <p className="mb-2 text-xs text-muted-foreground">
        使用所选货币结算
      </p>
      <Select
        key={String(resetKey ?? "pay")}
        value={encoded}
        disabled={disabled}
        onValueChange={(v) => {
          const parsed = decodePay(v)
          if (parsed) onSelect(parsed.ch, parsed.code)
        }}
      >
        <SelectTrigger
          className={cn(
            "h-11 w-full rounded-xl border-0 px-3 text-base font-medium shadow-none",
            variant === "shop"
              ? "bg-[var(--brand-primary)]/10"
              : "bg-muted/60",
          )}
        >
          <SelectValue placeholder="请选择结算方式" />
        </SelectTrigger>
        <SelectContent
          position="popper"
          align="start"
          className="z-[80] min-w-[var(--radix-select-trigger-width)]"
        >
          {codes.map((c) => (
            <SelectItem key={`wallet:${c}`} value={encodePay("wallet", c)}>
              {currencyName(c, currencies)}
            </SelectItem>
          ))}
          {showOffline && offlineCode ? (
            <SelectItem value={encodePay("offline", offlineCode)}>
              线下交易 · {currencyName(offlineCode, currencies)}
            </SelectItem>
          ) : null}
        </SelectContent>
      </Select>
    </div>
  )
}
