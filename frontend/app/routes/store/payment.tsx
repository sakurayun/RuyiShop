import { Link, useParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { useAuth } from "~/lib/auth"
import { useOnlinePaymentAccess } from "~/lib/online-payment-access"
import { onlinePaymentApi, paymentStatusName } from "~/lib/api/online-payment"

export default function PaymentPage() {
  const { code = "" } = useParams()
  const { user, loading } = useAuth()
  const paymentAccess = useOnlinePaymentAccess()
  const qc = useQueryClient()
  const key = ["online-payment", user?.id, code]
  const query = useQuery({
    queryKey: key,
    queryFn: () => onlinePaymentApi.get(code),
    enabled: !!user && paymentAccess.allowed,
    refetchInterval: (q) => (q.state.data?.status === "pending" ? 5000 : false),
  })
  const refresh = useMutation({
    mutationFn: () => onlinePaymentApi.refresh(code),
    onSuccess: (data) => {
      qc.setQueryData(key, data)
      qc.invalidateQueries({ queryKey: ["online-payment-order"] })
      toast.success(data.status === "paid" ? "付款已确认" : "支付状态已更新")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const cancel = useMutation({
    mutationFn: () => onlinePaymentApi.cancel(code),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: key })
      toast.success("支付单已取消")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  if (loading) return <p className="p-6">正在加载…</p>
  if (!user)
    return (
      <div className="p-6">
        <Button asChild>
          <Link
            to={`/login?redirect=${encodeURIComponent(`/payments/${code}`)}`}
          >
            登录查看支付结果
          </Link>
        </Button>
      </div>
    )
  if (paymentAccess.loading) return <p className="p-6">正在加载…</p>
  if (!paymentAccess.allowed) return <div className="p-6">当前页面不可用。<Link className="ml-2 underline" to="/orders">返回我的订单</Link></div>
  if (query.isPending) return <p className="p-6">正在读取支付单…</p>
  if (query.isError || !query.data)
    return (
      <div className="p-6" role="alert">
        支付单不存在或无权访问{" "}
        <Button onClick={() => query.refetch()}>重试</Button>
      </div>
    )
  const p = query.data
  return (
    <div className="mx-auto max-w-2xl space-y-5 p-5">
      <Card className="gap-4 p-6">
        <h1 className="text-xl font-semibold">人民币线上支付</h1>
        <p className="text-3xl font-semibold tabular-nums">¥{p.amount}</p>
        <p>
          {p.gateway_name} · {paymentStatusName[p.status] ?? p.status}
        </p>
        <p className="text-xs break-all text-muted-foreground">
          支付单 {p.code}
          {p.trade_no && ` · 流水 ${p.trade_no}`}
        </p>
        {p.status === "pending" && (
          <>
            <p className="text-sm text-muted-foreground">
              付款完成后点击“查询支付结果”。以网关确认结果为准，请勿重复付款。
            </p>
            <div className="flex flex-wrap gap-2">
              {p.pay_url ? (
                <Button asChild>
                  <a href={p.pay_url}>前往付款</a>
                </Button>
              ) : (
                <p className="text-sm">
                  当前网关已停用或店铺授权已撤销，请联系商家；已付款仍可查询确认。
                </p>
              )}
              <Button
                variant="outline"
                disabled={refresh.isPending}
                onClick={() => refresh.mutate()}
              >
                {refresh.isPending ? "查询中…" : "查询支付结果"}
              </Button>
              <Button
                variant="ghost"
                disabled={cancel.isPending}
                onClick={() => cancel.mutate()}
              >
                取消未付款订单
              </Button>
            </div>
          </>
        )}
        {p.status === "cancelled" && (
          <>
            <p className="text-sm">
              已关闭订单并释放库存。如果取消前已付款，请查询并联系商家核对。
            </p>
            <Button
              variant="outline"
              disabled={refresh.isPending}
              onClick={() => refresh.mutate()}
            >
              查询支付结果
            </Button>
          </>
        )}
        {p.status === "review" && (
          <p role="alert" className="text-sm">
            已确认收款，但订单已关闭，请联系平台核对退款或交付。
          </p>
        )}
      </Card>
      <Card className="gap-3 p-5">
        <h2 className="font-semibold">按店铺拆分的订单</h2>
        {p.allocations.map((a) => (
          <Link
            key={a.id}
            to={`/orders/${a.order_code}`}
            className="flex flex-wrap justify-between gap-2 border-b py-3 text-sm"
          >
            <span className="break-all underline">{a.order_code}</span>
            <span>
              ¥{a.amount} · {paymentStatusName[a.status] ?? a.status}
            </span>
          </Link>
        ))}
      </Card>
      <Link to="/orders" className="text-sm underline">
        我的订单
      </Link>
    </div>
  )
}
