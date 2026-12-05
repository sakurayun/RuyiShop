import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import { useBreadcrumbLeaf } from "~/components/site-header"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Field, FieldLabel } from "~/components/ui/field"
import { apiFetch } from "~/lib/api"

type EmailSettings = {
  enabled: boolean
  host: string
  port: number
  username: string
  from: string
}
type EmailView = EmailSettings & {
  password_configured: boolean
  source: "config" | "settings"
  ready: boolean
  problem?: string
}
type EmailInput = EmailSettings & { password: string; clear_password: boolean }
const endpoint = "/api/v1/admin/system/settings/email-auth"
const key = ["settings", "email-auth"] as const

export default function SystemEmailAuthPage() {
  return (
    <SuperAdminGate>
      <EmailSettingsLoader />
    </SuperAdminGate>
  )
}

function EmailSettingsLoader() {
  useBreadcrumbLeaf("邮箱注册与邮件")
  const query = useQuery({
    queryKey: key,
    queryFn: () => apiFetch<EmailView>(endpoint),
  })
  if (query.isPending)
    return (
      <p className="p-6" role="status">
        正在加载邮件配置…
      </p>
    )
  if (query.isError)
    return (
      <div className="space-y-3 p-6" role="alert">
        <p className="text-sm text-destructive">
          无法加载邮件配置：{query.error.message}
        </p>
        <Button variant="outline" onClick={() => void query.refetch()}>
          重新加载
        </Button>
      </div>
    )
  return <EmailSettingsEditor initial={query.data} />
}

function toInput(value: EmailView): EmailInput {
  return {
    enabled: value.enabled,
    host: value.host,
    port: value.port,
    username: value.username,
    from: value.from,
    password: "",
    clear_password: false,
  }
}

/** 密码不回填；保存成功重置密码输入，避免页面保留明文。 */
function EmailSettingsEditor({ initial }: { initial: EmailView }) {
  const client = useQueryClient()
  const [view, setView] = React.useState(initial)
  const [form, setForm] = React.useState(() => toInput(initial))
  const [recipient, setRecipient] = React.useState("")
  const test = useMutation({
    mutationFn: () =>
      apiFetch<{ message: string }>(`${endpoint}/test`, {
        method: "POST",
        body: JSON.stringify({ ...form, recipient }),
      }),
  })
  const save = useMutation({
    mutationFn: () =>
      apiFetch<EmailView>(endpoint, {
        method: "PUT",
        body: JSON.stringify(form),
      }),
    onSuccess: (next) => {
      client.setQueryData(key, next)
      void client.invalidateQueries({ queryKey: ["auth", "email-config"] })
      setView(next)
      setForm(toInput(next))
      test.reset()
      toast.success("邮件配置已保存，无需重启")
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const change = (patch: Partial<EmailInput>) => {
    test.reset()
    setForm((current) => ({ ...current, ...patch }))
  }
  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-5 p-4 md:p-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">
          邮箱注册与邮件
        </h1>
        <p className="mt-1 text-sm text-muted-foreground">
          配置商城的邮箱注册验证码邮件。保存后对后续请求生效，无需重启服务。
        </p>
      </header>
      <Card className="gap-2 p-5">
        <h2 className="font-semibold">
          {view.ready
            ? "邮箱注册已开放"
            : view.enabled
              ? "邮件配置待完善"
              : "邮箱注册已关闭"}
        </h2>
        <p className="text-sm text-muted-foreground">
          {view.source === "settings"
            ? "当前使用后台配置。后续修改请在本页保存。"
            : "当前读取服务端配置文件或环境变量；首次保存后，以本页配置为准。"}
        </p>
        {view.problem && (
          <p role="alert" className="text-sm text-destructive">
            {view.problem}
          </p>
        )}
      </Card>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <Card className="gap-5 p-5">
          <fieldset
            className="flex min-w-0 flex-col gap-5"
            disabled={save.isPending || test.isPending}
          >
            <label className="flex items-center gap-2 text-sm font-medium">
              <input
                id="email-enabled"
                type="checkbox"
                checked={form.enabled}
                onChange={(e) =>
                  change({ enabled: e.target.checked, clear_password: false })
                }
              />
              开启邮箱注册
            </label>
            <p className="text-sm text-muted-foreground">
              关闭后隐藏邮箱注册入口并停止发送注册验证码，已有用户仍可使用邮箱和密码登录。
            </p>
            <div className="grid gap-4 md:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="email-host">SMTP 服务器</FieldLabel>
                <Input
                  id="email-host"
                  required={form.enabled}
                  maxLength={253}
                  placeholder="smtp.example.com"
                  value={form.host}
                  onChange={(e) => change({ host: e.target.value })}
                />
                <p className="text-xs text-muted-foreground">
                  只填写主机名或 IP，不含 https:// 和端口。
                </p>
              </Field>
              <Field>
                <FieldLabel htmlFor="email-port">SMTP 端口</FieldLabel>
                <select
                  id="email-port"
                  className="h-9 w-full rounded-md border bg-background px-3 text-sm"
                  value={form.port}
                  onChange={(e) => change({ port: Number(e.target.value) })}
                >
                  <option value={465}>465 · TLS</option>
                  <option value={25}>25 · STARTTLS</option>
                  <option value={80}>80 · STARTTLS</option>
                  {![465, 25, 80].includes(form.port) && (
                    <option value={form.port}>
                      {form.port} · 请改为支持的端口
                    </option>
                  )}
                </select>
              </Field>
              <Field>
                <FieldLabel htmlFor="email-username">SMTP 账号</FieldLabel>
                <Input
                  id="email-username"
                  autoComplete="off"
                  required={form.enabled}
                  maxLength={320}
                  value={form.username}
                  onChange={(e) => change({ username: e.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="email-from">发信邮箱</FieldLabel>
                <Input
                  id="email-from"
                  type="email"
                  required={form.enabled}
                  maxLength={128}
                  placeholder="sender@example.com"
                  value={form.from}
                  onChange={(e) => change({ from: e.target.value })}
                />
              </Field>
            </div>
            <Field>
              <FieldLabel htmlFor="email-password">
                SMTP 密码或授权码
              </FieldLabel>
              <Input
                id="email-password"
                type="password"
                autoComplete="new-password"
                disabled={form.clear_password}
                maxLength={4096}
                required={form.enabled && !view.password_configured}
                value={form.password}
                placeholder={
                  view.password_configured
                    ? "已配置，留空保存表示不修改"
                    : "尚未配置"
                }
                onChange={(e) => change({ password: e.target.value })}
              />
              <p className="text-xs text-muted-foreground">
                {view.password_configured
                  ? "密码已配置，页面不显示原值。"
                  : "尚未保存 SMTP 密码。"}{" "}
                使用邮件服务商提供的 SMTP 密码或授权码。
              </p>
            </Field>
            <label className="flex items-center gap-2 text-sm text-muted-foreground">
              <input
                id="email-clear-password"
                type="checkbox"
                disabled={form.enabled}
                checked={form.clear_password}
                onChange={(e) =>
                  change({ clear_password: e.target.checked, password: "" })
                }
              />
              清除已保存密码（需先关闭邮箱注册）
            </label>
            <p className="text-sm text-muted-foreground">
              保存会检查配置格式，不会自动发送邮件。可在下方发送测试邮件验证当前填写的配置。
            </p>
            <div className="flex flex-wrap gap-3">
              <Button type="submit">
                {save.isPending ? "正在保存…" : "保存邮件配置"}
              </Button>
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setForm(toInput(view))
                  test.reset()
                }}
              >
                放弃修改
              </Button>
            </div>
          </fieldset>
        </Card>
      </form>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          if (!test.isPending && !save.isPending) test.mutate()
        }}
      >
        <Card className="gap-4 p-5">
          <h2 className="font-semibold">发送测试邮件</h2>
          <p className="text-sm text-muted-foreground">
            使用上方当前填写的 SMTP
            配置，密码留空时沿用已保存密码。无需先保存或开启邮箱注册，测试不会修改配置。
          </p>
          <Field>
            <FieldLabel htmlFor="email-test-recipient">收件邮箱</FieldLabel>
            <Input
              id="email-test-recipient"
              type="email"
              required
              maxLength={128}
              value={recipient}
              disabled={test.isPending || save.isPending}
              placeholder="recipient@example.com"
              onChange={(e) => {
                setRecipient(e.target.value)
                test.reset()
              }}
            />
          </Field>
          <Button type="submit" disabled={test.isPending || save.isPending}>
            {test.isPending ? "正在发送测试邮件…" : "发送测试邮件"}
          </Button>
          {test.isPending && (
            <p role="status" className="text-sm text-muted-foreground">
              正在连接 SMTP 服务器，最多等待约 30 秒…
            </p>
          )}
          {test.isSuccess && (
            <p role="status" className="text-sm break-words">
              发送成功：{test.data.message}
            </p>
          )}
          {test.isError && (
            <p role="alert" className="text-sm break-words text-destructive">
              发送失败：{test.error.message}
            </p>
          )}
        </Card>
      </form>
    </div>
  )
}
