import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/my-account"
import Mobile from "~/routes/shop/account"

/** 账号 /account：宽屏桌面版、窄屏手机版。 */
const StoreAccount = responsivePage(Desktop, Mobile)
export default StoreAccount
