import { Outlet, useLocation } from "react-router"

import MallLayout from "~/routes/mall/_layout"
import { useNarrowStore } from "~/lib/shop-paths"
import { SiteFooter } from "~/components/site-footer"

/** 只有手机版的页面（收货地址、修改密码）：宽屏下也不套商城壳，和以前一样整页显示。 */
const BARE_PATHS = [/^\/address(\/|$)/, /^\/account\/password\/?$/]

/**
 * 买家前台（/、/:shopCode、/p/:code、/cart、/orders…）的外壳：宽屏是三段式商城壳，窄屏不套壳
 * （手机版页面自带顶栏与底栏）。页面本身由 components/store/responsive 按同一个断点选择桌面版或手机版。
 */
export default function StoreLayout() {
  const narrow = useNarrowStore()
  const { pathname } = useLocation()
  if (narrow || BARE_PATHS.some((re) => re.test(pathname))) {
    return (
      <>
        <Outlet />
        <SiteFooter className="pb-[calc(6rem+env(safe-area-inset-bottom))]" />
      </>
    )
  }
  return <MallLayout />
}
