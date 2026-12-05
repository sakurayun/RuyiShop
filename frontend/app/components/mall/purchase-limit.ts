import { useQuery } from "@tanstack/react-query"

import { productApi, type Product } from "~/lib/api/mall"

/**
 * 商品页的每人限购：商品设置了限购且已登录时查一次自己买过几件。
 * 只用于提前提示与禁用按钮，最终以下单 / 加购时服务端的核对为准。
 */
export function usePurchaseLimit(
  product: Product | undefined,
  code: string,
  shopCode: string | undefined,
  signedIn: boolean
) {
  const limit = product?.per_user_limit ?? 0
  const query = useQuery({
    queryKey: ["mall", "my-purchase", shopCode ?? "", code],
    queryFn: () => productApi.myPurchase(code, shopCode),
    enabled: signedIn && limit > 0,
    staleTime: 30_000,
    retry: false,
  })
  const bought = query.data?.bought ?? 0
  // 不限购为 null；还没查到时先按「一件没买」处理。
  const remaining = limit > 0 ? (query.data?.remaining ?? limit) : null
  return {
    limit,
    bought,
    remaining,
    reached: remaining === 0,
    /** 「每人限购 2 件，你已买 1 件」；不限购时为 null */
    note:
      limit > 0
        ? `每人限购 ${limit} 件${bought > 0 ? `，你已买 ${bought} 件` : ""}`
        : null,
  }
}
