import * as React from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import {
  EyeIcon,
  EyeOffIcon,
  RotateCcwIcon,
  SaveIcon,
  SparkleIcon,
  TestTubeIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { Badge } from "~/components/ui/badge"
import { cn } from "~/lib/utils"

import {
  systemSettingApi,
  type AddressParserConfig,
  type LogisticsConfig,
} from "~/lib/api/system-setting"
import { logisticsApi } from "~/lib/api/logistics"
import { queryKeys } from "~/lib/query-keys"
import { ShipmentTimeline } from "~/components/shipment/shipment-timeline"
import {
  parseShipmentEvents,
  type Shipment,
} from "~/lib/api/mall"

const DEFAULTS: LogisticsConfig = {
  endpoint: "https://ali-deliver.showapi.com/showapi_expInfo",
  app_code: "",
  app_key: "",
  app_secret: "",
  timeout_ms: 8000,
  cache_ttl_minutes: 30,
  user_refresh_cooldown_seconds: 60,
  batch_refresh_size: 50,
  daily_quota: 2000,
}

export default function SystemLogisticsPage() {
  const cfgQuery = useQuery({
    queryKey: queryKeys.settings.logistics(),
    queryFn: systemSettingApi.getLogistics,
  })

  if (cfgQuery.isPending) {
    return (
      <div className="mx-auto flex max-w-3xl flex-col gap-4 p-6">
        <Skeleton className="h-7 w-56" />
        <Skeleton className="h-96 w-full rounded-2xl" />
      </div>
    )
  }
  if (cfgQuery.isError || !cfgQuery.data) {
    return (
      <div className="p-6 text-sm text-destructive">
        无法加载物流配置：
        {cfgQuery.error instanceof Error ? cfgQuery.error.message : ""}
      </div>
    )
  }
  return <Editor initial={cfgQuery.data} />
}

function Editor({ initial }: { initial: LogisticsConfig }) {
  const [cfg, setCfg] = React.useState<LogisticsConfig>(initial)
  const [showSecret, setShowSecret] = React.useState(false)

  const saveMut = useMutation({
    mutationFn: (next: LogisticsConfig) => systemSettingApi.putLogistics(next),
    onSuccess: () => toast.success("已保存物流配置"),
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  const dirty =
    JSON.stringify(cfg) !== JSON.stringify(initial)

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6 p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            物流接入配置
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            showapi.com 快递查询接口的密钥与缓存策略。修改保存后立即生效。
          </p>
        </div>
        {dirty && (
          <Badge variant="outline" className="border-amber-400/40 bg-amber-50 text-amber-700">
            有未保存的修改
          </Badge>
        )}
      </header>

      <Card className="p-6">
        <form
          onSubmit={(e) => {
            e.preventDefault()
            saveMut.mutate(cfg)
          }}
        >
          <FieldGroup>
            <Field>
              <FieldLabel>接口地址</FieldLabel>
              <Input
                value={cfg.endpoint}
                onChange={(e) =>
                  setCfg((s) => ({ ...s, endpoint: e.target.value }))
                }
                placeholder="https://ali-deliver.showapi.com/showapi_expInfo"
                className="font-mono"
              />
              <FieldDescription>
                showapi 文档建议使用 https。
              </FieldDescription>
            </Field>

            <Field>
              <FieldLabel>AppCode（鉴权）</FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  type={showSecret ? "text" : "password"}
                  value={cfg.app_code}
                  onChange={(e) =>
                    setCfg((s) => ({ ...s, app_code: e.target.value }))
                  }
                  className="font-mono"
                />
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  onClick={() => setShowSecret((v) => !v)}
                >
                  {showSecret ? <EyeOffIcon /> : <EyeIcon />}
                </Button>
              </div>
              <FieldDescription>
                请求头：
                <code className="ml-1 rounded bg-muted px-1 font-mono text-xs">
                  Authorization: APPCODE &lt;value&gt;
                </code>
                。没填 AppCode 时物流查询直接提示「未配置」，不会调用接口。
              </FieldDescription>
            </Field>

            <div className="grid grid-cols-2 gap-3">
              <Field>
                <FieldLabel>AppKey</FieldLabel>
                <Input
                  type={showSecret ? "text" : "password"}
                  value={cfg.app_key}
                  onChange={(e) =>
                    setCfg((s) => ({ ...s, app_key: e.target.value }))
                  }
                  className="font-mono"
                />
              </Field>
              <Field>
                <FieldLabel>AppSecret</FieldLabel>
                <Input
                  type={showSecret ? "text" : "password"}
                  value={cfg.app_secret}
                  onChange={(e) =>
                    setCfg((s) => ({ ...s, app_secret: e.target.value }))
                  }
                  className="font-mono"
                />
              </Field>
            </div>
            <FieldDescription>{CREDENTIAL_HINT}</FieldDescription>

            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              <NumField
                label="超时（ms）"
                value={cfg.timeout_ms}
                onChange={(v) => setCfg((s) => ({ ...s, timeout_ms: v }))}
              />
              <NumField
                label="缓存（分钟）"
                value={cfg.cache_ttl_minutes}
                onChange={(v) =>
                  setCfg((s) => ({ ...s, cache_ttl_minutes: v }))
                }
              />
              <NumField
                label="用户冷却（秒）"
                value={cfg.user_refresh_cooldown_seconds}
                onChange={(v) =>
                  setCfg((s) => ({ ...s, user_refresh_cooldown_seconds: v }))
                }
              />
              <NumField
                label="批量上限"
                value={cfg.batch_refresh_size}
                onChange={(v) =>
                  setCfg((s) => ({ ...s, batch_refresh_size: v }))
                }
              />
            </div>

            <Field>
              <FieldLabel>每日总额度（防刷）</FieldLabel>
              <Input
                type="number"
                min={0}
                value={cfg.daily_quota}
                onChange={(e) =>
                  setCfg((s) => ({
                    ...s,
                    daily_quota: Number(e.target.value || 0),
                  }))
                }
              />
              <FieldDescription>
                全站每天最多查询这么多次；留空或填 0 按默认 2000 次。每家店每天最多用其中的 25%。
              </FieldDescription>
            </Field>
          </FieldGroup>

          <div className="mt-6 flex items-center justify-end gap-2">
            <Button
              type="button"
              variant="ghost"
              onClick={() => setCfg(DEFAULTS)}
            >
              <RotateCcwIcon className="size-3.5" />
              重置默认
            </Button>
            <Button type="submit" disabled={saveMut.isPending || !dirty}>
              <SaveIcon />
              {saveMut.isPending ? "保存中…" : "保存"}
            </Button>
          </div>
        </form>
      </Card>

      <TestPanel />

      <AddressParserCard />
    </div>
  )
}

const CREDENTIAL_HINT =
  "已保存的凭据只显示后 4 位。留空或保持原样 = 沿用已保存的值；填入新值才会替换，填 __clear__ 清空。修改接口地址时必须重新填写 AppCode。"

// 阿里云市场「地址智能识别」：收货地址粘贴识别用。与物流共用阿里云市场账号时 AppCode 相同，但单独保存。
function AddressParserCard() {
  const query = useQuery({
    queryKey: queryKeys.settings.addressParser(),
    queryFn: systemSettingApi.getAddressParser,
  })
  if (query.isPending) {
    return <Skeleton className="h-48 w-full rounded-2xl" />
  }
  if (query.isError || !query.data) {
    return (
      <Card className="p-6 text-sm text-destructive">
        无法加载地址识别配置：
        {query.error instanceof Error ? query.error.message : ""}
      </Card>
    )
  }
  return <AddressParserEditor initial={query.data} />
}

function AddressParserEditor({ initial }: { initial: AddressParserConfig }) {
  const [cfg, setCfg] = React.useState<AddressParserConfig>(initial)
  const [saved, setSaved] = React.useState<AddressParserConfig>(initial)
  const saveMut = useMutation({
    mutationFn: (next: AddressParserConfig) =>
      systemSettingApi.putAddressParser(next),
    onSuccess: (next) => {
      setCfg(next)
      setSaved(next)
      toast.success("已保存地址识别配置")
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "保存失败"),
  })
  const dirty = JSON.stringify(cfg) !== JSON.stringify(saved)

  return (
    <Card className="p-6">
      <h2 className="mb-1 text-sm font-medium">地址智能识别</h2>
      <p className="mb-4 text-sm text-muted-foreground">
        用户粘贴收货地址时调用阿里云市场接口识别姓名、电话和省市区。没填 AppCode
        时识别按钮提示「暂未开通」，不会调用接口。
      </p>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          saveMut.mutate(cfg)
        }}
      >
        <FieldGroup>
          <Field>
            <FieldLabel>接口地址</FieldLabel>
            <Input
              value={cfg.endpoint}
              onChange={(e) =>
                setCfg((s) => ({ ...s, endpoint: e.target.value }))
              }
              className="font-mono"
            />
          </Field>
          <div className="grid grid-cols-[1fr_160px] gap-3">
            <Field>
              <FieldLabel>AppCode（鉴权）</FieldLabel>
              <Input
                type="password"
                value={cfg.app_code}
                onChange={(e) =>
                  setCfg((s) => ({ ...s, app_code: e.target.value }))
                }
                className="font-mono"
              />
            </Field>
            <NumField
              label="超时（ms）"
              value={cfg.timeout_ms}
              onChange={(v) => setCfg((s) => ({ ...s, timeout_ms: v }))}
            />
          </div>
          <FieldDescription>{CREDENTIAL_HINT}</FieldDescription>
        </FieldGroup>
        <div className="mt-6 flex justify-end">
          <Button type="submit" disabled={saveMut.isPending || !dirty}>
            <SaveIcon />
            {saveMut.isPending ? "保存中…" : "保存"}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function NumField({
  label,
  value,
  onChange,
}: {
  label: string
  value: number
  onChange: (v: number) => void
}) {
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      <Input
        type="number"
        min={0}
        value={value}
        onChange={(e) => onChange(Number(e.target.value || 0))}
        className="tabular-nums"
      />
    </Field>
  )
}

function TestPanel() {
  const [carrier, setCarrier] = React.useState("auto")
  const [num, setNum] = React.useState("")
  const [result, setResult] = React.useState<Shipment | null>(null)

  const testMut = useMutation({
    mutationFn: () =>
      logisticsApi.adminTest({ carrier_code: carrier, tracking_number: num }),
    onSuccess: (s) => {
      setResult(s)
      toast.success("已查询")
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "查询失败"),
  })

  return (
    <Card className="p-6">
      <h2 className="mb-3 flex items-center gap-2 text-sm font-medium">
        <TestTubeIcon className="size-4" />
        测试连接
      </h2>
      <div className="grid grid-cols-[160px_1fr_auto] gap-2">
        <Input
          value={carrier}
          onChange={(e) => setCarrier(e.target.value)}
          placeholder="快递编码（如 yuantong / auto）"
          className="font-mono"
        />
        <Input
          value={num}
          onChange={(e) => setNum(e.target.value)}
          placeholder="运单号"
          className="font-mono tabular-nums"
        />
        <Button
          type="button"
          onClick={() => testMut.mutate()}
          disabled={testMut.isPending || !num.trim()}
        >
          <SparkleIcon className={cn("size-3.5", testMut.isPending && "animate-pulse")} />
          {testMut.isPending ? "查询中…" : "查询"}
        </Button>
      </div>

      {result && (
        <div className="mt-4 flex flex-col gap-3 rounded-xl bg-muted/30 p-4">
          <div className="flex items-center gap-2 text-sm">
            <span className="font-medium">{result.carrier_name || result.carrier_code}</span>
            <code className="font-mono text-xs text-muted-foreground">
              {result.tracking_number}
            </code>
            {result.remote_msg && (
              <span className="ml-auto text-xs text-muted-foreground">
                {result.remote_msg}
              </span>
            )}
          </div>
          <ShipmentTimeline events={parseShipmentEvents(result)} />
        </div>
      )}
    </Card>
  )
}
