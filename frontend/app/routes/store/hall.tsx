import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/hall"
import Mobile from "~/routes/shop"

/** 商城首页 / 与店铺 /:shopCode：宽屏桌面版、窄屏手机版。 */
const StoreHall = responsivePage(Desktop, Mobile)
export default StoreHall
