import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/order-detail"
import Mobile from "~/routes/shop/order-detail"

/** 订单详情 /orders/:code：宽屏桌面版、窄屏手机版。 */
const StoreOrderDetail = responsivePage(Desktop, Mobile)
export default StoreOrderDetail
