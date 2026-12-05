import { Link } from "react-router"
import { OrdersView } from "~/components/orders-view"

// 路由页保留：直接访问 /mall/orders 的深链仍可正常打开。
// 商城内部入口（侧栏 / 头像菜单）改用右侧抽屉打开同一份 OrdersView。
export default function MyOrdersPage() {
  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-8">
      <OrdersView showHeader />
      <Link
        to="/workshop-redemptions"
        className="self-start text-sm text-muted-foreground underline"
      >
        B站工坊 / 小店订单兑换与兑换记录
      </Link>
    </div>
  )
}
