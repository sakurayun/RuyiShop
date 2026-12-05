import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/cart"
import Mobile from "~/routes/shop/cart"

/** 购物车 /cart：宽屏桌面版、窄屏手机版。 */
const StoreCart = responsivePage(Desktop, Mobile)
export default StoreCart
