import { Navigate, useLocation } from "react-router"

/**
 * 旧地址：早先「新的商品上架申请」站内通知链接到了 /owner/system/listing-review，
 * 而上架审核页一直在 /owner/mall/listing-review。已经发出去的通知和收藏的链接都跳过去（保留查询参数）。
 */
export default function ListingReviewRedirect() {
  const { search } = useLocation()
  return <Navigate to={`/owner/mall/listing-review${search}`} replace />
}
