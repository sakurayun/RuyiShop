import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { workshopApi, type WorkshopCookieCheck } from "~/lib/api/bili-workshop"

type ShopChoice = { id: string; label: string }

/** 把门户店铺与工坊店铺合并成一份去重的可选列表。 */
function shopChoices(check: WorkshopCookieCheck): ShopChoice[] {
  const out: ShopChoice[] = check.shops.map((s) => ({
    id: s.merchantId,
    label: `${s.shopName || "B站小店"}（${s.merchantId}）`,
  }))
  if (check.mall_shop_id && !out.some((o) => o.id === check.mall_shop_id)) {
    out.push({
      id: check.mall_shop_id,
      label: `工坊店铺（${check.mall_shop_id}）`,
    })
  }
  return out
}

/**
 * WorkshopCookieLogin 扫码之外的备用登录方式：直接粘贴浏览器里的 Cookie。
 * 先「检测」跑一遍体检（账号、店铺、商品接口、订单接口），确认无误再保存。
 */
export function WorkshopCookieLogin({ merchantID }: { merchantID: number }) {
  const qc = useQueryClient()
  const [cookie, setCookie] = React.useState("")
  const [check, setCheck] = React.useState<WorkshopCookieCheck | null>(null)
  const [shopID, setShopID] = React.useState("")

  const inspect = useMutation({
    mutationFn: () => workshopApi.inspectCookie(merchantID, cookie),
    onSuccess: (next) => {
      setCheck(next)
      const choices = shopChoices(next)
      // 优先沿用当前已绑定的店铺，避免无意中换店让已有绑定失效。
      const keep = choices.find((c) => c.id === next.current_shop_id)
      setShopID(keep?.id ?? choices[0]?.id ?? "")
      toast.success("Cookie 检测完成")
    },
    onError: (e: Error) => {
      setCheck(null)
      toast.error(e.message)
    },
  })
  const save = useMutation({
    mutationFn: () => workshopApi.saveCookie(merchantID, cookie, shopID),
    onSuccess: () => {
      setCookie("")
      setCheck(null)
      qc.invalidateQueries({ queryKey: ["bili-workshop"] })
      toast.success("已用 Cookie 登录B站店铺")
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const choices = check ? shopChoices(check) : []
  const switching =
    !!check?.current_shop_id && !!shopID && check.current_shop_id !== shopID

  return (
    <div className="flex flex-col gap-3 rounded-lg border p-4">
      <div>
        <h3 className="text-sm font-medium">Cookie 登录</h3>
        <p className="mt-1 text-sm text-muted-foreground">
          在浏览器登录B站后打开开发者工具，复制任意一个请求的 Cookie
          请求头粘贴到这里。Cookie 仅保存在服务端，不会回显。
        </p>
      </div>
      <textarea
        aria-label="B站 Cookie"
        className="min-h-24 rounded-md border bg-background p-3 font-mono text-xs"
        placeholder="SESSDATA=...; bili_jct=...; buvid3=..."
        value={cookie}
        onChange={(e) => {
          setCookie(e.target.value)
          setCheck(null)
        }}
        spellCheck={false}
      />
      <div className="flex flex-wrap gap-2">
        <Button
          variant="outline"
          disabled={!cookie.trim() || inspect.isPending}
          onClick={() => inspect.mutate()}
        >
          {inspect.isPending ? "检测中…" : "检测"}
        </Button>
        <Button
          disabled={!check || !shopID || save.isPending}
          onClick={() => save.mutate()}
        >
          {save.isPending ? "保存中…" : "保存并登录"}
        </Button>
      </div>

      {check && (
        <div className="flex flex-col gap-3 text-sm" aria-live="polite">
          <div className="flex flex-wrap items-center gap-2">
            {check.bili_uid ? (
              <span className="text-muted-foreground">
                B站 UID {check.bili_uid}
              </span>
            ) : null}
            <Badge variant={check.item_api_ok ? "secondary" : "outline"}>
              商品接口{check.item_api_ok ? "可用" : "不可用"}
            </Badge>
            <Badge variant={check.order_api_ok ? "secondary" : "outline"}>
              订单接口{check.order_api_ok ? "可用" : "不可用"}
            </Badge>
          </div>
          {choices.length > 0 && (
            <fieldset className="flex flex-col gap-2">
              <legend className="text-sm">选择要绑定的店铺</legend>
              {choices.map((c) => (
                <label key={c.id} className="flex items-center gap-2">
                  <input
                    type="radio"
                    name="workshop-cookie-shop"
                    value={c.id}
                    checked={shopID === c.id}
                    onChange={() => setShopID(c.id)}
                  />
                  <span>{c.label}</span>
                  {c.id === check.current_shop_id && (
                    <Badge variant="secondary">当前已绑定</Badge>
                  )}
                </label>
              ))}
            </fieldset>
          )}
          {switching && (
            <p className="text-destructive">
              将从店铺 {check.current_shop_id} 切换到 {shopID}
              ，已有的工坊绑定会失效，需要重新绑定。
            </p>
          )}
          {check.notes.map((note) => (
            <p key={note} className="text-destructive">
              {note}
            </p>
          ))}
        </div>
      )}
    </div>
  )
}
