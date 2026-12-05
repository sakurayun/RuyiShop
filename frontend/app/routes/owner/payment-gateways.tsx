import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { Input } from "~/components/ui/input"
import {
  onlinePaymentApi,
  type Gateway,
  type GatewayInput,
  paymentTypeName,
} from "~/lib/api/online-payment"

export default function PaymentGatewaysPage() {
  return (
    <SuperAdminGate>
      <Gateways />
    </SuperAdminGate>
  )
}
function Gateways() {
  const query = useQuery({
    queryKey: ["payment-gateways"],
    queryFn: onlinePaymentApi.gateways,
  })
  const [edit, setEdit] = React.useState<Gateway | null | undefined>(undefined)
  return (
    <div className="mx-auto max-w-3xl space-y-5 p-5">
      <Link to="/owner/mall/shop?tab=online" className="text-sm underline">
        返回店铺配置
      </Link>
      <div className="flex items-center justify-between">
        <h1 className="text-xl font-semibold">平台支付网关</h1>
        <Button onClick={() => setEdit(null)}>新增网关</Button>
      </div>
      <p className="text-sm text-muted-foreground">
        使用平台的易支付商户号统一收款。添加网关后，仍需逐店授权，并在店铺设置中独立启用。
      </p>
      <PaymentBetaMode />
      {query.isPending && <p>正在加载…</p>}
      {query.isError && (
        <p role="alert">
          网关读取失败 <Button onClick={() => query.refetch()}>重试</Button>
        </p>
      )}
      {query.data?.map((g) => (
        <Card
          key={g.id}
          className="flex-row items-center justify-between gap-4 p-5"
        >
          <div>
            <h2 className="font-medium">
              {g.name} · {g.is_enabled ? "已启用" : "已停用"}
            </h2>
            <p className="text-xs break-all text-muted-foreground">
              {g.base_url} · 商户 {g.pid}
            </p>
          </div>
          <Button variant="outline" onClick={() => setEdit(g)}>
            编辑
          </Button>
        </Card>
      ))}
      {edit !== undefined && (
        <GatewayForm
          key={edit?.id ?? "new"}
          row={edit}
          close={() => setEdit(undefined)}
        />
      )}
    </div>
  )
}
function PaymentBetaMode() {
  const qc = useQueryClient()
  const query = useQuery({ queryKey: ["online-payment-settings"], queryFn: onlinePaymentApi.settings })
  const save = useMutation({
    mutationFn: onlinePaymentApi.saveSettings,
    onSuccess: (data) => {
      qc.setQueryData(["online-payment-settings"], data)
      for (const key of ["online-payment-access", "online-payment-options", "shop-online-payment", "online-payment", "online-payment-order"]) {
        qc.invalidateQueries({ queryKey: [key] })
      }
      toast.success(data.beta_mode ? "已开启支付内测模式，仅超管可见及使用线上支付" : "已关闭支付内测模式，恢复店铺原有支付配置")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  return <Card className="gap-3 p-5">
    <div className="flex items-center justify-between gap-4">
      <label htmlFor="payment-beta-mode" className="font-semibold">支付内测模式</label>
      <Switch id="payment-beta-mode" aria-label="支付内测模式" checked={query.data?.beta_mode ?? false} disabled={!query.data || save.isPending} onCheckedChange={(checked) => save.mutate(checked)} />
    </div>
    <p className="text-sm text-muted-foreground">全平台生效。开启后仅超管本人可以看到并使用线上支付，普通用户和店铺管理员均不可用。关闭后恢复各店铺的授权和网关配置。</p>
    {query.isPending && <p className="text-sm">正在读取开关…</p>}
    {query.isError && <p role="alert" className="text-sm">开关读取失败 <Button variant="outline" onClick={() => query.refetch()}>重试</Button></p>}
  </Card>
}
function GatewayForm({
  row,
  close,
}: {
  row: Gateway | null
  close: () => void
}) {
  const qc = useQueryClient()
  const [value, setValue] = React.useState<GatewayInput>({
    name: row?.name ?? "",
    base_url: row?.base_url ?? "",
    pid: row?.pid ?? "",
    key: "",
    site_url: row?.site_url ?? "",
    pay_types: row?.pay_types ?? "alipay,wxpay",
    is_enabled: row?.is_enabled ?? false,
  })
  const change = <K extends keyof GatewayInput>(key: K, val: GatewayInput[K]) =>
    setValue((v) => ({ ...v, [key]: val }))
  const save = useMutation({
    mutationFn: () => onlinePaymentApi.saveGateway(row?.id ?? null, value),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["payment-gateways"] })
      qc.invalidateQueries({ queryKey: ["shop-online-payment"] })
      toast.success("网关已保存")
      close()
    },
    onError: (e: Error) => toast.error(e.message),
  })
  return (
    <Card className="p-5">
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <h2 className="font-semibold">{row ? "编辑网关" : "新增网关"}</h2>
        {(
          [
            ["name", "网关名称", "例如：人民币收银台"],
            ["base_url", "易支付接口根地址", "https://pay.example.com"],
            ["pid", "平台商户号 PID", "平台统一收款商户号"],
            ["site_url", "商城公网根地址", "https://shop.example.com"],
            ["key", "商户密钥", row ? "留空保留原密钥" : "请输入易支付密钥"],
          ] as const
        ).map(([key, label, placeholder]) => (
          <label key={key} className="block space-y-1 text-sm">
            <span>{label}</span>
            <Input
              type={key === "key" ? "password" : "text"}
              autoComplete="off"
              required={key !== "key" || !row}
              value={value[key]}
              placeholder={placeholder}
              onChange={(e) => change(key, e.target.value)}
            />
          </label>
        ))}
        <fieldset className="space-y-2">
          <legend className="mb-2 text-sm">支持的付款方式</legend>
          {Object.entries(paymentTypeName).map(([key, label]) => (
            <label
              key={key}
              className="mr-4 inline-flex items-center gap-2 text-sm"
            >
              <input
                type="checkbox"
                checked={value.pay_types.split(",").includes(key)}
                onChange={(e) =>
                  change(
                    "pay_types",
                    (e.target.checked
                      ? [...value.pay_types.split(",").filter(Boolean), key]
                      : value.pay_types.split(",").filter((t) => t !== key)
                    ).join(",")
                  )
                }
              />
              {label}
            </label>
          ))}
        </fieldset>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={value.is_enabled}
            onChange={(e) => change("is_enabled", e.target.checked)}
          />
          启用网关
        </label>
        <p className="text-xs break-all text-muted-foreground">
          异步回调：{value.site_url || "商城公网根地址"}
          /api/v1/payments/epay/notify
        </p>
        <div className="flex gap-2">
          <Button type="submit" disabled={save.isPending}>
            保存
          </Button>
          <Button type="button" variant="outline" onClick={close}>
            取消
          </Button>
        </div>
      </form>
    </Card>
  )
}
