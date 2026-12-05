import { WorkshopRedeemAny } from "~/components/bili-workshop/redeem-any"
import { WorkshopRedemptions } from "~/components/bili-workshop/redemptions"

export default function MallWorkshopRedemptionsPage() {
  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 px-4 py-8">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight text-balance">
          订单兑换
        </h1>
        <p className="text-sm text-muted-foreground">
          用B站工坊 / 小店订单号兑换商品，并查看兑换过的记录。
        </p>
      </header>
      <WorkshopRedeemAny surface="mall" />
      <WorkshopRedemptions surface="mall" />
    </div>
  )
}
