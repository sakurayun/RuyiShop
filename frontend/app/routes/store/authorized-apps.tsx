import { responsivePage } from "~/components/store/responsive"
import Desktop from "~/routes/mall/authorized-apps"
import Mobile from "~/routes/shop/authorized-apps"

export { meta } from "~/routes/mall/authorized-apps"

/** 我授权的应用 /authorized-apps：宽屏桌面版、窄屏手机版。 */
const StoreAuthorizedApps = responsivePage(Desktop, Mobile)
export default StoreAuthorizedApps
