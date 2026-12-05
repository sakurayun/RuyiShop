import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/product"
import Mobile from "~/routes/shop/product"

/** 商品 /p/:code 与 /:shopCode/p/:code：宽屏桌面版、窄屏手机版。 */
const StoreProduct = responsivePage(Desktop, Mobile)
export default StoreProduct
