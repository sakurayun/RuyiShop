import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  workshopApi,
  type WorkshopPoll,
  type WorkshopQR,
} from "~/lib/api/bili-workshop"
import { WorkshopCookieLogin } from "~/components/bili-workshop/cookie-login"

/** 扫码后可绑定的店铺：小店商家门户里的店铺，加上工坊店铺（与 Cookie 登录同一份列表）。 */
function pollChoices(poll: WorkshopPoll) {
  const out = poll.shops.map((s) => ({
    id: s.merchantId,
    label: `${s.shopName || "B站小店"}（小店 ${s.merchantId}）`,
  }))
  if (poll.mall_shop_id && !out.some((o) => o.id === poll.mall_shop_id))
    out.push({
      id: poll.mall_shop_id,
      label: `工坊店铺（${poll.mall_shop_id}）`,
    })
  return out
}

export function WorkshopAccountPanel({ merchantID }: { merchantID: number }) {
  const qc = useQueryClient()
  const [qr, setQR] = React.useState<WorkshopQR | null>(null)
  const [expired, setExpired] = React.useState(false)
  const [cookieMode, setCookieMode] = React.useState(false)
  const key = ["bili-workshop", "account", merchantID]
  const account = useQuery({
    queryKey: key,
    queryFn: () => workshopApi.account(merchantID),
    retry: false,
  })
  const poll = useQuery({
    queryKey: ["bili-workshop", "qr", merchantID, qr?.key],
    queryFn: () => workshopApi.poll(merchantID, qr!.key),
    enabled: !!qr && !expired,
    retry: false,
    refetchInterval: (q) =>
      q.state.error ||
      ["success", "expired"].includes(q.state.data?.status ?? "")
        ? false
        : 2500,
    refetchOnWindowFocus: false,
  })
  React.useEffect(() => {
    if (!qr) return
    const timer = setTimeout(
      () => setExpired(true),
      Math.max(0, qr.expires_at * 1000 - Date.now())
    )
    return () => clearTimeout(timer)
  }, [qr])
  const error = (e: Error) => toast.error(e.message)
  const login = useMutation({
    mutationFn: () => workshopApi.qr(merchantID),
    onSuccess: (next) => {
      setExpired(false)
      setQR(next)
    },
    onError: error,
  })
  const select = useMutation({
    mutationFn: (id: string) => workshopApi.select(merchantID, qr!.key, id),
    onSuccess: () => {
      setQR(null)
      qc.invalidateQueries({ queryKey: ["bili-workshop"] })
      toast.success("B站店铺已绑定")
    },
    onError: error,
  })
  const disconnect = useMutation({
    mutationFn: () => workshopApi.disconnect(merchantID),
    onSuccess: () => {
      setQR(null)
      qc.invalidateQueries({ queryKey: ["bili-workshop"] })
      toast.success("已断开，历史兑换记录保留")
    },
    onError: error,
  })
  const probe = useMutation({
    mutationFn: () => workshopApi.probe(merchantID),
    onSuccess: () => toast.success("B站登录会话有效"),
    onError: error,
  })
  return (
    <Card className="gap-4 p-6">
      <div>
        <h2 className="text-lg font-semibold">B站工坊订单兑换</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          店铺 owner 扫码绑定商家账号，再到商品编辑页配置工坊商品与规格。
        </p>
      </div>
      {account.isPending ? (
        <p>正在读取账号…</p>
      ) : account.error ? (
        <p role="alert" className="text-sm text-destructive">
          {account.error.message}
        </p>
      ) : (
        <>
          <p className="text-sm">
            {account.data.connected
              ? `已绑定 ${account.data.shop_name || account.data.shop_id} · B站 UID ${account.data.bili_uid}`
              : "尚未绑定B站店铺"}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
              onClick={() => login.mutate()}
              disabled={
                login.isPending || select.isPending || disconnect.isPending
              }
            >
              {login.isPending
                ? "正在获取…"
                : qr
                  ? "刷新二维码"
                  : "扫码登录B站"}
            </Button>
            <Button
              variant="outline"
              onClick={() => setCookieMode((v) => !v)}
              disabled={disconnect.isPending}
            >
              {cookieMode ? "收起 Cookie 登录" : "Cookie 登录"}
            </Button>
            {account.data.connected && (
              <>
                <Button
                  variant="outline"
                  onClick={() => probe.mutate()}
                  disabled={probe.isPending}
                >
                  检查连接
                </Button>
                <Button
                  variant="outline"
                  onClick={() => disconnect.mutate()}
                  disabled={disconnect.isPending || select.isPending}
                >
                  断开连接
                </Button>
              </>
            )}
          </div>
          {cookieMode && <WorkshopCookieLogin merchantID={merchantID} />}
          {qr && (
            <div className="flex flex-col items-start gap-3" aria-live="polite">
              {expired || poll.data?.status === "expired" ? (
                <p className="text-sm">二维码已过期，请刷新。</p>
              ) : poll.data?.status === "success" ? (
                <>
                  <p className="text-sm">扫码成功，请选择要绑定的B站店铺：</p>
                  {pollChoices(poll.data).length === 0 && (
                    <div className="text-sm text-destructive">
                      <p>
                        该账号下没有可用的B站店铺，请确认已开通B站小店或工坊。
                      </p>
                      {(poll.data.notes ?? []).map((n) => (
                        <p key={n} className="text-xs">
                          {n}
                        </p>
                      ))}
                    </div>
                  )}
                  {pollChoices(poll.data).map((c) => (
                    <Button
                      key={c.id}
                      variant="outline"
                      disabled={select.isPending}
                      onClick={() => select.mutate(c.id)}
                    >
                      {c.label}
                    </Button>
                  ))}
                </>
              ) : (
                <>
                  <img
                    src={qr.image}
                    alt="使用哔哩哔哩App扫描登录二维码"
                    width={240}
                    height={240}
                    className="rounded-xl bg-white"
                  />
                  <p className="text-sm">
                    {poll.data?.status === "scanned"
                      ? "已扫码，请在手机上确认登录。"
                      : "请使用B站App扫码，并在手机上确认。"}
                  </p>
                </>
              )}
              {poll.error && (
                <div role="alert" className="text-sm text-destructive">
                  {poll.error.message}
                  <Button variant="link" onClick={() => poll.refetch()}>
                    重试查询
                  </Button>
                </div>
              )}
              <Button variant="ghost" onClick={() => setQR(null)}>
                关闭二维码
              </Button>
            </div>
          )}
        </>
      )}
    </Card>
  )
}
