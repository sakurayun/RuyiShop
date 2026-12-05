import * as React from "react"
import { useOnlinePaymentAccess } from "~/lib/online-payment-access"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  onlinePaymentApi,
  paymentStatusName,
  type ShopPaymentConfig,
} from "~/lib/api/online-payment"

export function OrderPaymentPanel({
  code,
  online,
  buyer = true,
}: {
  code: string
  online: boolean
  buyer?: boolean
}) {
  const paymentAccess = useOnlinePaymentAccess(online)
  const query = useQuery({
    queryKey: ["online-payment-order", paymentAccess.userId, code],
    queryFn: () => onlinePaymentApi.order(code),
    refetchInterval: 10000,
    enabled: online && paymentAccess.allowed,
  })
  if (!online || !paymentAccess.allowed) return null
  if (query.isPending)
    return <p className="text-sm text-muted-foreground">正在读取支付记录…</p>
  if (query.isError)
    return (
      <div role="alert">
        支付记录读取失败{" "}
        <Button variant="outline" onClick={() => query.refetch()}>
          重试
        </Button>
      </div>
    )
  const row = query.data
  if (!row) return null
  return (
    <Card className="gap-4 p-5">
      <h2 className="font-semibold">支付与订单流程记录</h2>
      <p className="text-sm">
        {row.gateway_name} ·{" "}
        {paymentStatusName[row.payment_status] ?? row.payment_status}
      </p>
      <p className="text-sm">
        本店金额 ¥{row.allocation.amount} ·{" "}
        {paymentStatusName[row.allocation.status] ?? row.allocation.status}
      </p>
      {row.trade_no && (
        <p className="text-xs break-all text-muted-foreground">
          支付流水：{row.trade_no}
        </p>
      )}
      {buyer && (
        <Button asChild variant="outline">
          <Link to={`/payments/${row.payment_code}`}>查看支付单</Link>
        </Button>
      )}
      <ol className="space-y-4 border-l pl-4 text-sm">
        {row.events.map((event) => (
          <li key={event.id}>
            <p>{event.message}</p>
            <time className="text-xs text-muted-foreground">
              {new Date(event.created_at).toLocaleString()}
            </time>
          </li>
        ))}
      </ol>
    </Card>
  )
}

export function ShopOnlinePayment({
  merchantId,
  superAdmin,
}: {
  merchantId: number
  superAdmin: boolean
}) {
  const qc = useQueryClient()
  const key = ["shop-online-payment", merchantId]
  const query = useQuery({ queryKey: key, queryFn: onlinePaymentApi.shop })
  const authorize = useMutation({
    mutationFn: (enabled: boolean) =>
      onlinePaymentApi.authorize(merchantId, enabled),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: key })
      toast.success("店铺线上支付授权已更新")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  if (query.isPending) return <p>正在读取配置…</p>
  if (query.isError || !query.data)
    return (
      <p role="alert">
        配置读取失败 <Button onClick={() => query.refetch()}>重试</Button>
      </p>
    )
  return (
    <div className="space-y-5">
      <Card className="gap-4 p-5">
        <h2 className="font-semibold">人民币线上支付</h2>
        <p className="text-sm text-muted-foreground">
          平台统一收款，按订单记录本店应结算金额；实际打款另行处理。
        </p>
        {superAdmin && (
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              disabled={authorize.isPending}
              onClick={() => authorize.mutate(!query.data.config.authorized)}
            >
              {query.data.config.authorized
                ? "撤销本店线上支付授权"
                : "授权本店线上支付"}
            </Button>
            <Button asChild variant="outline">
              <Link to="/owner/mall/payment-gateways">管理平台支付网关</Link>
            </Button>
          </div>
        )}
        {query.data.config.authorized ? (
          <ShopConfigForm
            key={JSON.stringify(query.data)}
            data={query.data}
            merchantId={merchantId}
          />
        ) : (
          <p className="text-sm">
            本店尚未获超管授权，买家不会看到任何线上支付网关。
          </p>
        )}
      </Card>
      <SettlementRecords merchantId={merchantId} />
    </div>
  )
}

function ShopConfigForm({
  data,
  merchantId,
}: {
  data: ShopPaymentConfig
  merchantId: number
}) {
  const qc = useQueryClient()
  const [enabled, setEnabled] = React.useState(data.config.enabled)
  const [ids, setIds] = React.useState<number[]>(() => {
    try {
      return JSON.parse(data.config.gateway_ids)
    } catch {
      return []
    }
  })
  const save = useMutation({
    mutationFn: () => onlinePaymentApi.saveShop(enabled, ids),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["shop-online-payment", merchantId] })
      qc.invalidateQueries({ queryKey: ["online-payment-options"] })
      toast.success("线上支付配置已保存")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate()
      }}
    >
      <label className="flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(e) => setEnabled(e.target.checked)}
        />
        启用本店线上支付
      </label>
      <fieldset className="space-y-2">
        <legend className="mb-2 text-sm font-medium">本店允许使用的网关</legend>
        {data.gateways.map((g) => (
          <label key={g.id} className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={ids.includes(g.id)}
              onChange={(e) =>
                setIds(
                  e.target.checked
                    ? [...ids, g.id]
                    : ids.filter((id) => id !== g.id)
                )
              }
            />
            {g.name}
          </label>
        ))}
        {!data.gateways.length && (
          <p className="text-sm text-muted-foreground">
            暂无启用的网关，请联系平台管理员配置。
          </p>
        )}
      </fieldset>
      <p className="text-sm text-muted-foreground">
        仅已配置 CNY 价格的商品可用。USD 支付不能与人民币结算网关同时使用。
      </p>
      <Button type="submit" disabled={save.isPending}>
        {save.isPending ? "保存中…" : "保存配置"}
      </Button>
    </form>
  )
}

function SettlementRecords({ merchantId }: { merchantId: number }) {
  const [page, setPage] = React.useState(1)
  const q = useQuery({
    queryKey: ["online-settlements", merchantId, page],
    queryFn: () => onlinePaymentApi.settlements(page),
  })
  if (q.isPending) return <p>正在读取结算记录…</p>
  if (q.isError || !q.data)
    return (
      <p role="alert">
        结算记录读取失败 <Button onClick={() => q.refetch()}>重试</Button>
      </p>
    )
  return (
    <Card className="gap-4 p-5">
      <h2 className="font-semibold">商家应结算记录</h2>
      <p>累计应结算 ¥{q.data.payable_amount}</p>
      <p className="text-xs text-muted-foreground">
        此处仅记录收款归属，不代表已经打款或扣除线下已结算款项。关闭后的已收款订单标记为待核对。
      </p>
      <div className="overflow-x-auto">
        <table className="w-full text-left text-sm">
          <thead>
            <tr>
              <th className="p-2">订单</th>
              <th className="p-2">人民币金额</th>
              <th className="p-2">状态</th>
            </tr>
          </thead>
          <tbody>
            {q.data.rows.map((a) => (
              <tr key={a.id} className="border-t">
                <td className="p-2">
                  <Link
                    className="underline"
                    to={`/owner/mall/orders/${a.order_code}`}
                  >
                    {a.order_code}
                  </Link>
                </td>
                <td className="p-2">¥{a.amount}</td>
                <td className="p-2">
                  {paymentStatusName[a.status] ?? a.status}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!q.data.rows.length && (
        <p className="text-sm text-muted-foreground">暂无线上支付订单</p>
      )}
      <div className="flex items-center gap-3">
        <Button
          variant="outline"
          disabled={page === 1}
          onClick={() => setPage(page - 1)}
        >
          上一页
        </Button>
        <span>{page}</span>
        <Button
          variant="outline"
          disabled={page * 50 >= q.data.total}
          onClick={() => setPage(page + 1)}
        >
          下一页
        </Button>
      </div>
    </Card>
  )
}
