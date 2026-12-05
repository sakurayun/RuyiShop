import * as React from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import { useAuth } from "~/lib/auth"
import { merchantApi } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import {
  readStoredMerchantId,
  writeStoredMerchantId,
} from "~/lib/current-merchant"

export type ShopOption = {
  id: number
  code: string
  name: string
  is_enabled: boolean
  role?: string
}

type ShopContextValue = {
  shops: ShopOption[]
  currentMerchantId: number | null
  currentShop: ShopOption | null
  setCurrentMerchantId: (id: number) => void
  loading: boolean
}

const ShopContext = React.createContext<ShopContextValue | null>(null)

export function ShopProvider({ children }: { children: React.ReactNode }) {
  const { user, loading: authLoading, isSuperAdmin } = useAuth()
  const qc = useQueryClient()
  const [merchantId, setMerchantIdState] = React.useState<number | null>(() =>
    readStoredMerchantId(),
  )

  const adminListQ = useQuery({
    queryKey: queryKeys.merchants.adminList({ page: 1, size: 200 }),
    queryFn: () => merchantApi.adminList({ page: 1, size: 200 }),
    enabled: !!user && isSuperAdmin,
    staleTime: 30_000,
  })

  const shops = React.useMemo<ShopOption[]>(() => {
    if (isSuperAdmin) {
      return (adminListQ.data?.items ?? []).map((m) => ({
        id: m.id,
        code: m.code,
        name: m.name,
        is_enabled: m.is_enabled,
      }))
    }
    return (user?.merchant_memberships ?? []).map((m) => ({
      id: m.merchant_id,
      code: m.code,
      name: m.name,
      is_enabled: m.is_enabled,
      role: m.role,
    }))
  }, [isSuperAdmin, adminListQ.data, user?.merchant_memberships])

  React.useEffect(() => {
    if (authLoading || !user) return
    if (isSuperAdmin && adminListQ.isPending) return
    if (shops.length === 0) return
    const valid = shops.some((s) => s.id === merchantId)
    if (valid) return
    const next = shops.find((s) => s.is_enabled)?.id ?? shops[0].id
    writeStoredMerchantId(next)
    setMerchantIdState(next)
  }, [authLoading, user, isSuperAdmin, adminListQ.isPending, shops, merchantId])

  const setCurrentMerchantId = React.useCallback(
    (id: number) => {
      writeStoredMerchantId(id)
      setMerchantIdState(id)
      void qc.invalidateQueries({ queryKey: queryKeys.products.all })
      void qc.invalidateQueries({ queryKey: queryKeys.giftBatches.all })
      void qc.invalidateQueries({ queryKey: queryKeys.merchants.all })
      void qc.invalidateQueries({ queryKey: queryKeys.orders.all })
    },
    [qc],
  )

  const currentShop = shops.find((s) => s.id === merchantId) ?? null

  const value = React.useMemo<ShopContextValue>(
    () => ({
      shops,
      currentMerchantId: merchantId,
      currentShop,
      setCurrentMerchantId,
      loading: authLoading || (isSuperAdmin && adminListQ.isPending),
    }),
    [
      shops,
      merchantId,
      currentShop,
      setCurrentMerchantId,
      authLoading,
      isSuperAdmin,
      adminListQ.isPending,
    ],
  )

  return <ShopContext.Provider value={value}>{children}</ShopContext.Provider>
}

export function useShop(): ShopContextValue {
  const ctx = React.useContext(ShopContext)
  if (!ctx) throw new Error("useShop must be used within ShopProvider")
  return ctx
}
