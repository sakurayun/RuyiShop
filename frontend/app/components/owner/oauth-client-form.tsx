import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckIcon,
  CopyIcon,
  KeyRoundIcon,
  ShieldAlertIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Label } from "~/components/ui/label"
import { Skeleton } from "~/components/ui/skeleton"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { useConfirm } from "~/components/confirm-dialog"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { ScopeChecklist } from "~/components/oauth/scope-checklist"
import { ApiError } from "~/lib/api"
import {
  oauthApi,
  oauthClientStatus,
  type OAuthClient,
  type OAuthClientInput,
  type OAuthClientSecret,
} from "~/lib/api/oauth"
import { queryKeys } from "~/lib/query-keys"

function errMsg(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback
}

const textareaClass =
  "min-h-[5.5rem] w-full rounded-2xl border border-transparent bg-input/50 px-3 py-2 text-sm transition-[color,box-shadow,background-color] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"

/** CopyField 单行只读凭据 + 一键复制（带短暂的「已复制」反馈）。 */
function CopyField({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = React.useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      setTimeout(() => setCopied(false), 1600)
    } catch {
      toast.error("复制失败，请手动选择")
    }
  }
  return (
    <div className="flex flex-col gap-1.5">
      <Label className="text-xs text-muted-foreground">{label}</Label>
      <div className="flex items-stretch gap-2">
        <code className="min-w-0 flex-1 truncate rounded-xl bg-muted px-3 py-2 font-mono text-xs">
          {value}
        </code>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={copy}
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
    </div>
  )
}

/** SecretPanel 创建 / 重置密钥后的一次性凭据展示。 */
function SecretPanel({
  data,
  onDone,
}: {
  data: OAuthClientSecret
  onDone: () => void
}) {
  return (
    <div className="flex flex-col gap-5 motion-safe:animate-in motion-safe:fade-in-0">
      <div className="flex items-start gap-3 rounded-2xl border border-amber-500/30 bg-amber-500/[0.07] p-3.5">
        <ShieldAlertIcon className="mt-0.5 size-5 shrink-0 text-amber-600 dark:text-amber-400" />
        <div className="flex flex-col gap-0.5">
          <p className="text-sm font-medium text-amber-700 dark:text-amber-300">
            client_secret 仅展示这一次
          </p>
          <p className="text-xs text-pretty text-amber-700/80 dark:text-amber-300/80">
            请立即复制并妥善保存。关闭后将无法再次查看，只能重置生成新的密钥。
          </p>
        </div>
      </div>

      <CopyField label="Client ID" value={data.client.client_id} />
      <CopyField label="Client Secret" value={data.secret} />

      <RightPanelFooter>
        <Button type="button" onClick={onDone} className="active:scale-[0.96]">
          <CheckIcon data-icon="inline-start" />
          我已保存，完成
        </Button>
      </RightPanelFooter>
    </div>
  )
}

export function OAuthClientForm({
  client,
  onDone,
}: {
  client?: OAuthClient
  onDone: () => void
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const editing = !!client

  const [name, setName] = React.useState(client?.name ?? "")
  const [description, setDescription] = React.useState(
    client?.description ?? "",
  )
  const [logoUrl, setLogoUrl] = React.useState(client?.logo_url ?? "")
  const [redirectText, setRedirectText] = React.useState(
    (client?.redirect_uris ?? []).join("\n"),
  )
  const [scopeCodes, setScopeCodes] = React.useState<string[]>(
    client?.scope_codes ?? [],
  )
  const [enabled, setEnabled] = React.useState(
    client ? client.status === oauthClientStatus.enabled : true,
  )
  const [err, setErr] = React.useState<string | null>(null)
  const [secret, setSecret] = React.useState<OAuthClientSecret | null>(null)

  const catalogQuery = useQuery({
    queryKey: queryKeys.oauth.scopes(),
    queryFn: () => oauthApi.scopes(),
  })

  const buildInput = (): OAuthClientInput => ({
    name: name.trim(),
    description: description.trim(),
    logo_url: logoUrl.trim(),
    redirect_uris: redirectText
      .split("\n")
      .map((s) => s.trim())
      .filter(Boolean),
    scope_codes: scopeCodes,
    status: enabled ? oauthClientStatus.enabled : oauthClientStatus.disabled,
  })

  const saveMutation = useMutation({
    mutationFn: (): Promise<OAuthClient | OAuthClientSecret> => {
      const input = buildInput()
      if (!input.name) throw new Error("应用名称必填")
      if (input.redirect_uris.length === 0)
        throw new Error("至少填写一个 redirect_uri")
      if (input.scope_codes.length === 0)
        throw new Error("至少勾选一个申请的权限节点")
      if (!client) {
        throw new Error("请在应用程序商品详情「登录与授权」创建客户端")
      }
      return oauthApi.updateClient(client.id, input)
    },
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: queryKeys.oauth.clients() })
      if (client) {
        toast.success("应用已更新")
        onDone()
      } else {
        // 新建：留在面板内展示一次性 client_secret。
        setSecret(res as OAuthClientSecret)
      }
    },
    onError: (e) =>
      setErr(e instanceof Error ? e.message : errMsg(e, "保存失败")),
  })

  const regenMutation = useMutation({
    mutationFn: () => oauthApi.regenerateSecret(client!.id),
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: queryKeys.oauth.clients() })
      setSecret(res)
    },
    onError: (e) => toast.error(errMsg(e, "重置失败")),
  })

  if (secret) {
    return <SecretPanel data={secret} onDone={onDone} />
  }

  const scopes = catalogQuery.data?.items ?? []

  return (
    <form
      id="oauth-client-form"
      className="flex flex-col gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        setErr(null)
        saveMutation.mutate()
      }}
    >
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="oc-name" className="text-xs">
          应用名称 <span className="text-destructive">*</span>
        </Label>
        <Input
          id="oc-name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="第三方应用对外展示的名称"
          autoFocus
          required
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="oc-desc" className="text-xs">
          应用简介
        </Label>
        <textarea
          id="oc-desc"
          className={textareaClass}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          placeholder="一句话说明这个应用的用途，将展示在用户授权页"
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="oc-logo" className="text-xs">
          Logo 链接
        </Label>
        <Input
          id="oc-logo"
          value={logoUrl}
          onChange={(e) => setLogoUrl(e.target.value)}
          placeholder="https://…（可空）"
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="oc-redirects" className="text-xs">
          Redirect URIs <span className="text-destructive">*</span>
        </Label>
        <textarea
          id="oc-redirects"
          className={`${textareaClass} font-mono`}
          value={redirectText}
          onChange={(e) => setRedirectText(e.target.value)}
          placeholder={"每行一个回调地址，授权时精确匹配\nhttps://app.example.com/oauth/callback"}
        />
        <p className="text-[11px] text-muted-foreground">
          授权完成后只会跳转到这里登记的地址，需完全一致。
        </p>
      </div>

      <div className="flex flex-col gap-2">
        <Label className="text-xs">
          申请的权限节点 <span className="text-destructive">*</span>
        </Label>
        <p className="text-[11px] text-muted-foreground">
          用户授权时可在此范围内勾选「全部或部分」。
        </p>
        {catalogQuery.isPending ? (
          <div className="flex flex-col gap-2">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-14 w-full rounded-xl" />
            ))}
          </div>
        ) : (
          <ScopeChecklist
            scopes={scopes}
            selected={scopeCodes}
            onChange={setScopeCodes}
            className="mt-1"
          />
        )}
      </div>

      {editing && (
        <>
          <label className="flex items-center justify-between gap-3 rounded-2xl border bg-muted/30 p-3.5">
            <span className="flex flex-col gap-0.5">
              <span className="text-sm font-medium">启用应用</span>
              <span className="text-xs text-muted-foreground">
                停用后，该应用无法发起授权或换取令牌
              </span>
            </span>
            <Switch
              checked={enabled}
              onCheckedChange={(v) => setEnabled(!!v)}
              aria-label="启用应用"
            />
          </label>

          <div className="flex items-center justify-between gap-3 rounded-2xl border bg-muted/30 p-3.5">
            <span className="flex flex-col gap-0.5">
              <span className="text-sm font-medium">重置 client_secret</span>
              <span className="text-xs text-muted-foreground">
                旧密钥立即失效，需要重新配置第三方
              </span>
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={regenMutation.isPending}
              className="shrink-0 active:scale-[0.96]"
              onClick={async () => {
                const ok = await ask({
                  title: "重置 client_secret？",
                  description: "旧密钥会立即失效，已接入的第三方需要更新配置。",
                  tone: "destructive",
                })
                if (ok) regenMutation.mutate()
              }}
            >
              <KeyRoundIcon data-icon="inline-start" />
              {regenMutation.isPending ? "重置中…" : "重置"}
            </Button>
          </div>
        </>
      )}

      {err && <div className="text-sm text-destructive">{err}</div>}

      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button
          type="submit"
          form="oauth-client-form"
          disabled={saveMutation.isPending}
          className="active:scale-[0.96]"
        >
          {saveMutation.isPending ? "保存中…" : editing ? "保存" : "创建应用"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}
