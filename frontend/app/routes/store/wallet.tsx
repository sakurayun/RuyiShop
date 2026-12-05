import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/my-wallet"
import Mobile from "~/routes/shop/wallet"

/** 我的钱包 /wallet：宽屏桌面版、窄屏手机版。 */
const StoreWallet = responsivePage(Desktop, Mobile)
export default StoreWallet
