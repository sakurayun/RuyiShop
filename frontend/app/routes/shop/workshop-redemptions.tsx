import { MAppBar } from "~/components/shop/m-app-bar"
import { WorkshopRedeemAny } from "~/components/bili-workshop/redeem-any"
import { WorkshopRedemptions } from "~/components/bili-workshop/redemptions"

export default function ShopWorkshopRedemptionsPage() {
  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <MAppBar title="订单兑换" backTo="/orders" />
      <main
        className="px-2.5 pt-3"
        style={{ paddingBottom: "calc(env(safe-area-inset-bottom) + 24px)" }}
      >
        <div className="flex flex-col gap-3">
          <WorkshopRedeemAny surface="shop" />
          <WorkshopRedemptions surface="shop" />
        </div>
      </main>
    </div>
  )
}
