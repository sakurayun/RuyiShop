import { Link } from "react-router"

/** 购买前提供简短提示，并链接到完整的收费与退款规则。 */
export function PurchaseTermsNotice() {
  return (
    <p className="my-3 text-xs leading-6 text-muted-foreground">
      价格、授权时长以所选商品规格和结算信息为准。请在购买前阅读
      <Link
        to="/legal/terms"
        target="_blank"
        rel="noopener noreferrer"
        className="underline underline-offset-4"
      >
        《用户协议》中的收费与退款规则
      </Link>
      。
    </p>
  )
}
