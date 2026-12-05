import { Card } from "~/components/ui/card"
import { ProductBindEditor } from "~/components/bili-workshop/product-bind-editor"
import { useAuth } from "~/lib/auth-context"
import type { Product } from "~/lib/api/mall"

/**
 * 商品编辑页的「工坊商品绑定」，与系统设置里的跨店绑定共用 ProductBindEditor。
 * 超管：可用任意商家的B站店铺（跨店代售）。
 * 商家店主 / 管理员：只能用本店在「店铺设置」登录的B站店铺；超管配置的跨店代售绑定只读。员工只读。
 */
export function WorkshopBindings({ product }: { product: Product }) {
  const { isSuperAdmin, loading } = useAuth()
  if (loading) return <Card className="p-6">正在读取工坊配置…</Card>
  return (
    <Card className="gap-5 p-6">
      <div>
        <h2 className="text-lg font-semibold">工坊商品绑定</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          {isSuperAdmin
            ? "选店铺 → 选B站商品 → 给每个B站规格选对应的本商品规格 → 保存。同一个规格可以绑定多家店铺，用户拿任意一家的订单号都能兑换；"
            : "选本店的B站店铺（小店或工坊）→ 选商品 → 给每个B站规格选对应的本商品规格 → 保存。只能使用本店在「店铺设置 → B站工坊」登录的店铺；其它店铺代售的绑定由超级管理员配置，这里只能查看。"}
          订单数量决定兑换数量，不扣积分，一个订单仅可兑换一次。
        </p>
      </div>
      <ProductBindEditor
        productID={product.id}
        merchantID={product.merchant_id}
        scope={isSuperAdmin ? "super" : "merchant"}
      />
    </Card>
  )
}
