import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import {
  workshopApi,
  type WorkshopAccountRow,
  type WorkshopBindApi,
} from "~/lib/api/bili-workshop"

/** 默认走超管接口（系统设置页）；商品编辑页的商家绑定面板传自己的 api。 */
const superCheck: Pick<WorkshopBindApi, "key" | "checkAccount"> = {
  key: ["bili-workshop", "admin"],
  checkAccount: (id) => workshopApi.adminCheckAccount(id),
}

/**
 * AccountHealth 店铺账号两套后台的可用性：工坊（mall-up）与小店（mall-merchant），
 * 加一个「检测」按钮立即体检。小店会话失效时检测会先自动重新选店；SESSDATA 过期则两边都不可用。
 */
export function AccountHealth({
  account,
  compact = false,
  api = superCheck,
}: {
  account: WorkshopAccountRow
  compact?: boolean
  api?: Pick<WorkshopBindApi, "key" | "checkAccount">
}) {
  const qc = useQueryClient()
  const check = useMutation({
    mutationFn: () => api.checkAccount(account.id),
    onSuccess: (v) => {
      qc.invalidateQueries({ queryKey: api.key })
      if (v.workshop_ok && v.shop_ok) toast.success("工坊与小店接口都可用")
      else toast.warning(v.check_note || "部分接口不可用")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const checked = !!account.checked_at
  const mark = (ok: boolean, name: string) =>
    !checked ? (
      <Badge variant="outline" className="text-muted-foreground">
        {name} 未检测
      </Badge>
    ) : ok ? (
      <Badge variant="secondary">{name} 可用</Badge>
    ) : (
      <Badge variant="destructive">{name} 不可用</Badge>
    )
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center gap-1.5">
        {mark(account.workshop_ok, "工坊")}
        {mark(account.shop_ok, "小店")}
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-6 px-2 text-xs"
          disabled={check.isPending || !account.connected}
          onClick={() => check.mutate()}
        >
          {check.isPending ? "检测中…" : "检测"}
        </Button>
        {!compact && checked && (
          <span className="text-xs text-muted-foreground">
            {new Date(account.checked_at!).toLocaleString()}
          </span>
        )}
      </div>
      {checked && account.check_note && (
        <p className="text-xs text-destructive">{account.check_note}</p>
      )}
    </div>
  )
}

/** 店铺账号的显示名：备注 > 店铺名 > 店铺编号。 */
export function accountName(
  a: Pick<WorkshopAccountRow, "label" | "shop_name" | "shop_id">
) {
  return (
    a.label ||
    a.shop_name ||
    (a.shop_id ? `店铺 ${a.shop_id}` : "未登录的店铺账号")
  )
}
