import { Link } from "react-router"
import { ArrowLeftIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { CartView } from "~/components/cart-view"

/**
 * 独立的购物车页面：保留 /mall/cart 直链入口（如登录回跳、外部分享）。
 * 实际内容由 CartView 提供，与右侧抽屉打开时呈现的内容一致。
 */
export default function CartPage() {
  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-4 px-4 py-8">
      <Button variant="ghost" size="sm" asChild className="w-fit">
        <Link to="/">
          <ArrowLeftIcon /> 继续购物
        </Link>
      </Button>
      <CartView />
    </div>
  )
}
