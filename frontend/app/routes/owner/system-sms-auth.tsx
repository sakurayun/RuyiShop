import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { SaveIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Checkbox } from "~/components/ui/checkbox"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import {
  systemSettingApi,
  type SmsAuthSettings,
  type SmsAuthSettingsInput,
} from "~/lib/api/system-setting"

const QK = ["settings", "sms-auth"] as const

const SCENES: { key: string; label: string }[] = [
  { key: "login", label: "登录 / 注册" },
  { key: "reset", label: "找回密码" },
  { key: "bind", label: "绑定手机号" },
  { key: "rebind", label: "换绑手机号（新号码）" },
  { key: "rebind_old", label: "换绑前验证原手机号" },
  { key: "unbind", label: "解绑手机号" },
]

/**
 * 系统设置 → 手机号登录与短信。
 *
 * 手机号验证码登录/自动注册的开关、阿里云号码认证「短信认证」的 AccessKey 与签名、
 * 阿里云验证码 2.0（人机验证）的参数都在这里维护，保存后立即生效，无需重启。
 * AccessKey Secret 加密存库，页面只显示「已填写」，留空保存表示不修改。
 */
export default function SystemSmsAuthPage() {
  // 短信服务商决定所有账号（含超管）的短信登录与找回：只有超管能看、能改（NV-08）。
  return (
    <SuperAdminGate>
      <SmsAuthLoader />
    </SuperAdminGate>
  )
}

function SmsAuthLoader() {
  const q = useQuery({ queryKey: QK, queryFn: systemSettingApi.getSmsAuth })
  if (q.isPending) {
    return (
      <div className="mx-auto flex max-w-3xl flex-col gap-4 p-6">
        <Skeleton className="h-7 w-56" />
        <Skeleton className="h-96 w-full rounded-2xl" />
      </div>
    )
  }
  if (q.isError || !q.data) {
    return (
      <div className="p-6 text-sm text-destructive" role="alert">
        无法加载短信配置：{q.error instanceof Error ? q.error.message : ""}
      </div>
    )
  }
  return <Editor initial={q.data} />
}

function toInput(v: SmsAuthSettings): SmsAuthSettingsInput {
  return {
    phone_login_enabled: v.phone_login_enabled,
    phone_register_enabled: v.phone_register_enabled,
    access_key_id: v.access_key_id,
    access_key_secret: "",
    clear_access_key: false,
    sign_name: v.sign_name,
    region: v.region,
    templates: { ...v.templates },
    captcha: {
      enabled: v.captcha.enabled,
      region: v.captcha.region,
      prefix: v.captcha.prefix,
      scene_id: v.captcha.scene_id,
      access_key_id: v.captcha.access_key_id,
      access_key_secret: "",
      clear_access_key: false,
    },
  }
}

function Editor({ initial }: { initial: SmsAuthSettings }) {
  const qc = useQueryClient()
  const [view, setView] = React.useState(initial)
  const [form, setForm] = React.useState(() => toInput(initial))
  const baseline = React.useMemo(() => JSON.stringify(toInput(view)), [view])
  const dirty = JSON.stringify(form) !== baseline

  const save = useMutation({
    mutationFn: () => systemSettingApi.putSmsAuth(form),
    onSuccess: (next) => {
      qc.setQueryData(QK, next)
      setView(next)
      setForm(toInput(next))
      toast.success("已保存，立即生效")
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  const set = (patch: Partial<SmsAuthSettingsInput>) =>
    setForm((f) => ({ ...f, ...patch }))
  const setCaptcha = (patch: Partial<SmsAuthSettingsInput["captcha"]>) =>
    setForm((f) => ({ ...f, captcha: { ...f.captcha, ...patch } }))

  const sourceLabel = {
    settings: "使用本页填写的 AccessKey",
    config: "本页未填写，使用 config.yaml 中的 dypns 配置",
    none: "尚未配置",
  }[view.credential_source]

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6 p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            手机号登录与短信
          </h1>
          <p className="mt-1 text-sm text-pretty text-muted-foreground">
            手机号验证码登录与注册、阿里云短信认证、人机验证。保存后立即生效，无需重启。
          </p>
        </div>
        {dirty && (
          <Badge
            variant="outline"
            className="border-amber-400/40 text-amber-700"
          >
            有未保存的修改
          </Badge>
        )}
      </header>

      <form
        className="flex flex-col gap-6"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <Card className="p-6">
          <h2 className="text-lg font-semibold">登录与注册</h2>
          <FieldGroup className="mt-4">
            <CheckField
              id="phone-login"
              checked={form.phone_login_enabled}
              onChange={(v) => set({ phone_login_enabled: v })}
              label="开放手机号验证码登录"
              hint="关闭后登录页只显示密码登录；已绑定手机号的账号仍可用短信找回密码。"
            />
            <CheckField
              id="phone-register"
              checked={form.phone_register_enabled}
              disabled={!form.phone_login_enabled}
              onChange={(v) => set({ phone_register_enabled: v })}
              label="未注册手机号验证后自动注册"
              hint="关闭后只有已绑定该手机号的账号能用验证码登录。为防止枚举号码，对未注册号码会提示发送成功但不实际发送。"
            />
            <p className="text-sm text-muted-foreground">
              发送限制：同一手机号每天（北京时间）最多 {view.daily_limit}{" "}
              条，所有场景合计；两次发送至少间隔 120 秒。
            </p>
          </FieldGroup>
        </Card>

        <Card className="p-6">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-lg font-semibold">阿里云短信认证</h2>
            <Badge variant={view.sms_ready ? "secondary" : "outline"}>
              {view.sms_ready ? "已就绪" : "未就绪"}
            </Badge>
          </div>
          <p className="mt-1 text-sm text-muted-foreground">
            使用阿里云「号码认证服务 →
            短信认证」（SendSmsVerifyCode），可直接用控制台赠送的签名与模板。
            {sourceLabel}。
          </p>
          {view.problem && (
            <p role="alert" className="mt-2 text-sm text-destructive">
              {view.problem}
            </p>
          )}
          <FieldGroup className="mt-4">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="sms-ak">AccessKey ID</FieldLabel>
                <Input
                  id="sms-ak"
                  value={form.access_key_id}
                  autoComplete="off"
                  className="font-mono"
                  onChange={(e) => set({ access_key_id: e.target.value })}
                />
              </Field>
              <SecretField
                id="sms-sk"
                label="AccessKey Secret"
                isSet={view.access_key_secret_set}
                value={form.access_key_secret}
                onChange={(v) => set({ access_key_secret: v })}
              />
            </div>
            <FieldDescription>
              建议使用 RAM 子账号 AccessKey，授予
              AliyunDypnsFullAccess；如同时用于人机验证，再授予
              AliyunYundunAFSFullAccess。
            </FieldDescription>
            {view.access_key_secret_set && (
              <CheckField
                id="sms-clear"
                checked={form.clear_access_key}
                onChange={(v) => set({ clear_access_key: v })}
                label="清空本页填写的 AccessKey（改用 config.yaml 配置）"
              />
            )}
            <div className="grid gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="sms-sign">短信签名</FieldLabel>
                <Input
                  id="sms-sign"
                  value={form.sign_name}
                  onChange={(e) => set({ sign_name: e.target.value })}
                  placeholder="控制台「赠送签名」或自有签名"
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="sms-region">地域</FieldLabel>
                <Input
                  id="sms-region"
                  value={form.region}
                  className="font-mono"
                  onChange={(e) => set({ region: e.target.value })}
                  placeholder="cn-hangzhou"
                />
              </Field>
            </div>
            <details className="rounded-lg border p-3 text-sm">
              <summary className="cursor-pointer select-none">
                短信模板（留空使用赠送模板）
              </summary>
              <div className="mt-3 grid gap-3 sm:grid-cols-2">
                {SCENES.map((s) => (
                  <Field key={s.key}>
                    <FieldLabel htmlFor={`tpl-${s.key}`}>{s.label}</FieldLabel>
                    <Input
                      id={`tpl-${s.key}`}
                      className="font-mono"
                      value={form.templates[s.key] ?? ""}
                      placeholder={view.default_templates[s.key]}
                      onChange={(e) =>
                        set({
                          templates: {
                            ...form.templates,
                            [s.key]: e.target.value,
                          },
                        })
                      }
                    />
                  </Field>
                ))}
              </div>
            </details>
          </FieldGroup>
        </Card>

        <Card className="p-6">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-lg font-semibold">
              人机验证（阿里云验证码 2.0）
            </h2>
            {form.captcha.enabled && (
              <Badge variant={view.captcha.ready ? "secondary" : "outline"}>
                {view.captcha.ready ? "已就绪" : "配置不完整"}
              </Badge>
            )}
          </div>
          <p className="mt-1 text-sm text-muted-foreground">
            开启后，用户点「获取验证码」时先弹出人机验证，通过后服务端再向阿里云核验，核验通过才发短信。
          </p>
          <FieldGroup className="mt-4">
            <CheckField
              id="captcha-on"
              checked={form.captcha.enabled}
              onChange={(v) => setCaptcha({ enabled: v })}
              label="发送短信验证码前进行人机验证"
            />
            {form.captcha.enabled && view.captcha.problem && (
              <p role="alert" className="text-sm text-destructive">
                {view.captcha.problem}
              </p>
            )}
            <div className="grid gap-3 sm:grid-cols-3">
              <Field>
                <FieldLabel htmlFor="cap-region">区域</FieldLabel>
                <div className="flex gap-2">
                  {(["cn", "sgp"] as const).map((r) => (
                    <Button
                      key={r}
                      type="button"
                      size="sm"
                      variant={
                        form.captcha.region === r ? "default" : "outline"
                      }
                      onClick={() => setCaptcha({ region: r })}
                    >
                      {r === "cn" ? "中国内地" : "新加坡"}
                    </Button>
                  ))}
                </div>
              </Field>
              <Field>
                <FieldLabel htmlFor="cap-prefix">身份标（prefix）</FieldLabel>
                <Input
                  id="cap-prefix"
                  className="font-mono"
                  value={form.captcha.prefix}
                  onChange={(e) => setCaptcha({ prefix: e.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="cap-scene">场景ID（SceneId）</FieldLabel>
                <Input
                  id="cap-scene"
                  className="font-mono"
                  value={form.captcha.scene_id}
                  onChange={(e) => setCaptcha({ scene_id: e.target.value })}
                />
              </Field>
            </div>
            <FieldDescription>
              身份标在验证码控制台「概览 →
              实例基本信息」；场景ID在「场景管理」，新建场景时选「弹出式」。
            </FieldDescription>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="cap-ak">AccessKey ID（可选）</FieldLabel>
                <Input
                  id="cap-ak"
                  className="font-mono"
                  autoComplete="off"
                  value={form.captcha.access_key_id}
                  placeholder="留空复用短信的 AccessKey"
                  onChange={(e) =>
                    setCaptcha({ access_key_id: e.target.value })
                  }
                />
              </Field>
              <SecretField
                id="cap-sk"
                label="AccessKey Secret（可选）"
                isSet={view.captcha.access_key_secret_set}
                value={form.captcha.access_key_secret}
                onChange={(v) => setCaptcha({ access_key_secret: v })}
              />
            </div>
            {view.captcha.access_key_secret_set && (
              <CheckField
                id="cap-clear"
                checked={form.captcha.clear_access_key}
                onChange={(v) => setCaptcha({ clear_access_key: v })}
                label="清空人机验证单独的 AccessKey（改为复用短信的）"
              />
            )}
          </FieldGroup>
        </Card>

        <div className="flex items-center gap-3">
          <Button type="submit" disabled={!dirty || save.isPending}>
            <SaveIcon />
            {save.isPending ? "保存中…" : "保存"}
          </Button>
          {dirty && (
            <Button
              type="button"
              variant="ghost"
              onClick={() => setForm(toInput(view))}
            >
              放弃修改
            </Button>
          )}
        </div>
      </form>
    </div>
  )
}

function CheckField({
  id,
  checked,
  onChange,
  label,
  hint,
  disabled,
}: {
  id: string
  checked: boolean
  onChange: (v: boolean) => void
  label: string
  hint?: string
  disabled?: boolean
}) {
  return (
    <div className="flex items-start gap-3">
      <Checkbox
        id={id}
        checked={checked}
        disabled={disabled}
        onCheckedChange={(v) => onChange(v === true)}
        className="mt-0.5"
      />
      <div className="flex flex-col gap-1">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
        {hint && <p className="text-sm text-muted-foreground">{hint}</p>}
      </div>
    </div>
  )
}

function SecretField({
  id,
  label,
  isSet,
  value,
  onChange,
}: {
  id: string
  label: string
  isSet: boolean
  value: string
  onChange: (v: string) => void
}) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type="password"
        autoComplete="new-password"
        className="font-mono"
        value={value}
        placeholder={isSet ? "已填写，留空不修改" : "未填写"}
        onChange={(e) => onChange(e.target.value)}
      />
    </Field>
  )
}
