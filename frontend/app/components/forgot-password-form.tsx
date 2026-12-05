import * as React from "react"
import { Link } from "react-router"
import { cn } from "~/lib/utils"
import { Button } from "~/components/ui/button"
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { useSmsCooldown } from "~/hooks/use-sms-cooldown"
import { normalizeMainlandPhone } from "~/lib/phone"

export type ForgotPasswordValues = {
  phone: string
  code: string
  new_password: string
}

export type ForgotPasswordFormProps = Omit<
  React.ComponentProps<"div">,
  "onSubmit"
> & {
  onSubmit?: (values: ForgotPasswordValues) => void | Promise<void>
  onSendSms?: (phone: string) => Promise<void>
  loading?: boolean
  error?: string | null
  success?: string | null
}

export function ForgotPasswordForm({
  className,
  onSubmit,
  onSendSms,
  loading,
  error,
  success,
  ...props
}: ForgotPasswordFormProps) {
  const [phone, setPhone] = React.useState("")
  const [code, setCode] = React.useState("")
  const [password, setPassword] = React.useState("")
  const [confirm, setConfirm] = React.useState("")
  const [localError, setLocalError] = React.useState<string | null>(null)
  const cooldown = useSmsCooldown()

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    setLocalError(null)
    if (!normalizeMainlandPhone(phone)) {
      setLocalError("请输入 11 位手机号")
      return
    }
    if (password !== confirm) {
      setLocalError("两次密码不一致")
      return
    }
    if (password.length < 6 || password.length > 64) {
      setLocalError("密码长度须为 6–64 位")
      return
    }
    if (onSubmit) await onSubmit({ phone, code, new_password: password })
  }

  const sendCode = () =>
    cooldown.send(async () => {
      setLocalError(null)
      if (!normalizeMainlandPhone(phone)) {
        throw new Error("请输入 11 位手机号")
      }
      if (!onSendSms) return
      await onSendSms(phone)
    })

  const displayError = localError || error

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader className="text-center">
          <CardTitle className="text-xl">重置密码</CardTitle>
          <CardDescription>
            使用已绑定手机号收取验证码，设置新密码后需重新登录
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleSubmit}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="phone">手机号</FieldLabel>
                <Input
                  id="phone"
                  type="tel"
                  inputMode="numeric"
                  autoComplete="tel"
                  placeholder="11 位手机号"
                  value={phone}
                  onChange={(e) => setPhone(e.target.value)}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="reset-code">验证码</FieldLabel>
                <div className="flex gap-2">
                  <Input
                    id="reset-code"
                    type="text"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                    required
                  />
                  <Button
                    type="button"
                    variant="outline"
                    disabled={cooldown.busy || loading}
                    onClick={() =>
                      void sendCode().catch((err) =>
                        setLocalError(
                          err instanceof Error ? err.message : "发送验证码失败",
                        ),
                      )
                    }
                    className="shrink-0"
                  >
                    {cooldown.left > 0
                      ? `${cooldown.left}s`
                      : cooldown.sending
                        ? "发送中"
                        : "获取验证码"}
                  </Button>
                </div>
              </Field>
              <Field>
                <Field className="grid grid-cols-2 gap-4">
                  <Field>
                    <FieldLabel htmlFor="password">新密码</FieldLabel>
                    <Input
                      id="password"
                      type="password"
                      autoComplete="new-password"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      required
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="confirm-password">确认密码</FieldLabel>
                    <Input
                      id="confirm-password"
                      type="password"
                      autoComplete="new-password"
                      value={confirm}
                      onChange={(e) => setConfirm(e.target.value)}
                      required
                    />
                  </Field>
                </Field>
                <FieldDescription>密码 6–64 位。重置成功后旧登录会话会失效。</FieldDescription>
              </Field>
              {displayError ? (
                <FieldDescription className="text-center text-destructive">
                  {displayError}
                </FieldDescription>
              ) : null}
              {success ? (
                <FieldDescription className="text-center text-emerald-600">
                  {success}
                </FieldDescription>
              ) : null}
              <Field>
                <Button type="submit" disabled={loading}>
                  {loading ? "重置中..." : "重置密码"}
                </Button>
                <FieldDescription className="text-center">
                  想起来了？ <Link to="/login">返回登录</Link>
                </FieldDescription>
              </Field>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
      <FieldDescription className="px-6 text-center">
        点击继续即表示您同意我们的<a href="/legal/terms">用户协议</a>和
        <a href="/legal/privacy">隐私政策</a>。
      </FieldDescription>
    </div>
  )
}
