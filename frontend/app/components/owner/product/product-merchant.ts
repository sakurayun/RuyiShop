import { useQuery } from "@tanstack/react-query"

import { productApi } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"

/**
 * 商品所在店铺的 id。在商品里上传店铺交付文件（附件、安装包、虚拟礼物素材、商品内容里的富文本附件）时，
 * 文件要记到商品所在的店铺，而不是后台当前选中的店铺（X-Merchant-Id，见 filesApi.uploadWithProgress）。
 * 与商品页共用同一个查询缓存（queryKeys.products.detail），不会多发请求；商品所在店铺不会在编辑中途改变。
 */
export function useProductMerchantId(productID: number): number | undefined {
  const q = useQuery({
    queryKey: queryKeys.products.detail(productID),
    queryFn: () => productApi.adminGet(productID),
    enabled: productID > 0,
    staleTime: Infinity,
    select: (p) => p.merchant_id,
  })
  return q.data || undefined
}
