import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckIcon,
  CopyIcon,
  KeyRoundIcon,
  Loader2Icon,
  PlusIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Field, FieldDescription, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { ApiError } from "~/lib/api"
import { oauthApi, type ProductOAuth } from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"

const textareaClass =
  "min-h-[5.5rem] w-full rounded-2xl border border-transparent bg-input/50 px-3 py-2 text-sm transition-[color,box-shadow,background-color] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"

function parseRedirects(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean)
}

function parseMaxDevices(raw: string): number {
  const t = raw.trim()
  if (t === "") return 2
  const n = Number.parseInt(t, 10)
  if (!Number.isFinite(n) || n < 0) return 0
  return n
}

export function MallProductOAuthPanel({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const query = useQuery({
    queryKey: queryKeys.oauth.product(productID),
    queryFn: () => oauthApi.getProductOAuth(productID),
  })

  const [maxDevices, setMaxDevices] = React.useState("2")
  const [grantAll, setGrantAll] = React.useState(false)
  const [redirectText, setRedirectText] = React.useState("")
  const [copied, setCopied] = React.useState(false)

  React.useEffect(() => {
    const data = query.data
    if (!data) return
    setMaxDevices(String(data.oauth_max_devices))
    setGrantAll(data.grant_to_all_registered)
    setRedirectText((data.redirect_uris ?? []).join("\n"))
  }, [query.data])

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: queryKeys.oauth.product(productID) })
    qc.invalidateQueries({ queryKey: queryKeys.oauth.clients() })
    qc.invalidateQueries({ queryKey: queryKeys.products.detail(productID) })
  }

  const createMut = useMutation({
    mutationFn: () => oauthApi.createProductOAuth(productID),
    onSuccess: () => {
      toast.success("已创建 OAuth 登录")
      invalidate()
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "创建失败"),
  })

  const saveMut = useMutation({
    mutationFn: (input: Parameters<typeof oauthApi.updateProductOAuth>[1]) =>
      oauthApi.updateProductOAuth(productID, input),
    onSuccess: () => {
      toast.success("已保存登录与授权")
      invalidate()
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  const copyClientID = async (value: string) => {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      toast.success("Client ID 已复制")
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      toast.error("复制失败")
    }
  }

  const onSave = (data: ProductOAuth) => {
    if (data.bound && parseRedirects(redirectText).length === 0) {
      toast.error("请至少填写一个 Redirect URI")
      return
    }
    const body: Parameters<typeof oauthApi.updateProductOAuth>[1] = {
      oauth_max_devices: parseMaxDevices(maxDevices),
      grant_to_all_registered: grantAll,
    }
    if (data.bound) {
      body.redirect_uris = parseRedirects(redirectText)
    }
    saveMut.mutate(body)
  }

  if (query.isPending) {
    return <Skeleton className="h-64 w-full rounded-2xl" />
  }
  if (query.isError || !query.data) {
    return (
      <Card className="p-6 text-sm text-destructive">
        无法加载登录与授权配置
      </Card>
    )
  }

  const data = query.data
  const busy = createMut.isPending || saveMut.isPending

  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-lg font-semibold tracking-tight text-balance">
            登录与授权
          </h2>
          <p className="text-muted-foreground mt-1 text-sm text-pretty">
            绑定本商品的 OAuth 客户端。授权页图标使用商品当前封面。用户登录不要求已购买。
          </p>
        </div>
        {data.bound ? null : (
          <Button
            type="button"
            className="min-h-10 shrink-0 active:scale-[0.96]"
            disabled={busy}
            onClick={() => createMut.mutate()}
          >
            {createMut.isPending ? (
              <Loader2Icon className="animate-spin" />
            ) : (
              <PlusIcon />
            )}
            创建 OAuth 登录
          </Button>
        )}
      </div>

      <div className="flex flex-col gap-5">
        {data.bound && data.client_id ? (
          <div className="flex flex-col gap-1.5">
            <FieldLabel>Client ID</FieldLabel>
            <div className="flex items-stretch gap-2">
              <code className="min-w-0 flex-1 truncate rounded-xl bg-muted px-3 py-2 font-mono text-xs">
                {data.client_id}
              </code>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => copyClientID(data.client_id!)}
                className="shrink-0 active:scale-[0.96]"
              >
                {copied ? (
                  <CheckIcon data-icon="inline-start" className="text-emerald-600" />
                ) : (
                  <CopyIcon data-icon="inline-start" />
                )}
                {copied ? "已复制" : "复制"}
              </Button>
            </div>
            <FieldDescription>
              桌面端公共客户端 + PKCE，不要把密钥写进安装包。默认权限为
              profile 与 mall:app-license。
            </FieldDescription>
          </div>
        ) : (
          <p className="flex items-start gap-2 rounded-xl bg-muted/60 px-3 py-2 text-xs text-muted-foreground">
            <KeyRoundIcon className="mt-0.5 size-3.5 shrink-0" />
            尚未绑定客户端。创建后即可填写回调地址；设备上限与默认发放现在就能保存。
          </p>
        )}

        <Field>
          <FieldLabel htmlFor={`oauth-max-devices-${productID}`}>
            每用户设备上限
          </FieldLabel>
          <Input
            id={`oauth-max-devices-${productID}`}
            type="number"
            min={0}
            inputMode="numeric"
            value={maxDevices}
            onChange={(e) => setMaxDevices(e.target.value)}
          />
          <FieldDescription>
            每个用户同时登录的设备数，一次登录算一台设备，刷新令牌不占新名额。0
            表示不限制，默认 2。
          </FieldDescription>
        </Field>

        <label className="flex items-center justify-between gap-3 rounded-xl border p-3">
          <div className="min-w-0">
            <div className="text-sm font-medium">默认发放给所有已注册用户</div>
            <p className="text-xs text-pretty text-muted-foreground">
              开启后给存量用户与之后新建账号发放本商品许可证，不扣库存、不创建付款订单。关闭后停止新发，已发放的不收回。开启后无安装包也可上架。
            </p>
          </div>
          <Switch
            checked={grantAll}
            onCheckedChange={(v) => setGrantAll(!!v)}
          />
        </label>

        {data.bound ? (
          <Field>
            <FieldLabel htmlFor={`oauth-redirects-${productID}`}>
              Redirect URIs
            </FieldLabel>
            <textarea
              id={`oauth-redirects-${productID}`}
              className={textareaClass}
              value={redirectText}
              onChange={(e) => setRedirectText(e.target.value)}
              placeholder={"http://127.0.0.1:17890/callback\n每行一个"}
            />
            <FieldDescription>
              授权完成后只会跳转到这里登记的地址。本店允许 loopback 改端口，path
              必须一致。
            </FieldDescription>
          </Field>
        ) : null}

        <div className="flex justify-end">
          <Button
            type="button"
            disabled={busy}
            onClick={() => onSave(data)}
            className="active:scale-[0.96]"
          >
            {saveMut.isPending ? (
              <Loader2Icon data-icon="inline-start" className="animate-spin" />
            ) : null}
            保存
          </Button>
        </div>
      </div>
    </Card>
  )
}
