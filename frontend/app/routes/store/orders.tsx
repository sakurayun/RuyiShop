import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/my-orders"
import Mobile from "~/routes/shop/my-orders"

/** 我的订单 /orders：宽屏桌面版、窄屏手机版。 */
const StoreOrders = responsivePage(Desktop, Mobile)
export default StoreOrders
