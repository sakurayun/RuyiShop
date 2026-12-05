import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/workshop-redemptions"
import Mobile from "~/routes/shop/workshop-redemptions"

/** 订单兑换 /workshop-redemptions：宽屏桌面版、窄屏手机版。 */
const StoreWorkshopRedemptions = responsivePage(Desktop, Mobile)
export default StoreWorkshopRedemptions
