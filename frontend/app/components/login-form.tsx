import * as React from "react"
import { Link } from "react-router"
import { cn } from "~/lib/utils"
import { Button } from "~/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "~/components/ui/card"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { Checkbox } from "~/components/ui/checkbox"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { AnimatedText } from "~/components/animated-text"
import { useSmsCooldown } from "~/hooks/use-sms-cooldown"
import { normalizeMainlandPhone } from "~/lib/phone"

export type LoginFormProps = Omit<React.ComponentProps<"div">, "onSubmit"> & {
  onSubmit?: (values: {
    username: string
    password: string
  }) => void | Promise<void>
  onSmsLogin?: (values: { phone: string; code: string }) => void | Promise<void>
  onSendSms?: (phone: string) => Promise<void>
  onSendEmail?: (email: string) => Promise<void>
  onEmailRegister?: (values: {
    email: string
    code: string
    username: string
    password: string
  }) => Promise<void>
  emailEnabled?: boolean
  loading?: boolean
  error?: string | null
  brand?: React.ReactNode
  signupEnabled?: boolean
  /** 后台是否开放手机号验证码登录；关闭时只显示密码登录。 */
  smsEnabled?: boolean
  /** 未注册号码验证后是否自动注册。 */
  smsRegisterEnabled?: boolean
}

export function LoginForm({
  className,
  onSubmit,
  onSmsLogin,
  onSendSms,
  onSendEmail,
  onEmailRegister,
  emailEnabled = false,
  loading,
  error,
  brand,
  signupEnabled,
  smsEnabled = true,
  smsRegisterEnabled = true,
  ...props
}: LoginFormProps) {
  const [username, setUsername] = React.useState("")
  const [password, setPassword] = React.useState("")
  const [phone, setPhone] = React.useState("")
  const [code, setCode] = React.useState("")
  const [email, setEmail] = React.useState("")
  const [emailCode, setEmailCode] = React.useState("")
  const [emailUsername, setEmailUsername] = React.useState("")
  const [emailPassword, setEmailPassword] = React.useState("")
  const [emailConfirm, setEmailConfirm] = React.useState("")
  const [emailNotice, setEmailNotice] = React.useState("")
  const emailCooldown = useSmsCooldown(60)
  const [localError, setLocalError] = React.useState<string | null>(null)
  // 《用户协议》《隐私政策》：默认不勾选，勾选后才能登录 / 注册。
  const [agreed, setAgreed] = React.useState(false)
  const cooldown = useSmsCooldown()
  const displayError = localError || error
  const termsError = "请先阅读并同意《用户协议》和《隐私政策》"

  const handlePassword = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    setLocalError(null)
    if (!agreed) {
      setLocalError(termsError)
      return
    }
    if (onSubmit) await onSubmit({ username, password })
  }

  const handleSms = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    setLocalError(null)
    if (!agreed) {
      setLocalError(termsError)
      return
    }
    if (!normalizeMainlandPhone(phone)) {
      setLocalError("请输入 11 位手机号")
      return
    }
    if (onSmsLogin) await onSmsLogin({ phone, code })
  }

  const sendCode = () =>
    cooldown.send(async () => {
      setLocalError(null)
      if (!normalizeMainlandPhone(phone)) {
        throw new Error("请输入 11 位手机号")
      }
      if (onSendSms) await onSendSms(phone)
    })

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card className="py-8 md:py-6">
        <CardHeader className="text-center">
          {brand ? (
            <div className="mb-3 flex justify-center md:mb-2">{brand}</div>
          ) : null}
          <CardTitle className="text-2xl md:text-xl">欢迎回来</CardTitle>
        </CardHeader>
        <CardContent>
          {/* 配置异步加载，开关变化时重挂载以切换默认标签。 */}
          <Tabs
            key={smsEnabled ? "sms" : "password"}
            defaultValue={smsEnabled ? "sms" : "password"}
          >
            {smsEnabled || emailEnabled ? (
              <TabsList className="mb-4 flex w-full">
                {smsEnabled ? (
                  <TabsTrigger className="flex-1" value="sms">
                    短信登录
                  </TabsTrigger>
                ) : null}
                <TabsTrigger value="password">密码登录</TabsTrigger>
                {emailEnabled ? (
                  <TabsTrigger className="flex-1" value="email">
                    邮箱注册
                  </TabsTrigger>
                ) : null}
              </TabsList>
            ) : null}
            <TabsContent value="password">
              <form onSubmit={handlePassword}>
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="username">用户名或邮箱</FieldLabel>
                    <Input
                      id="username"
                      name="username"
                      type="text"
                      value={username}
                      onChange={(e) => setUsername(e.target.value)}
                      required
                      className="h-12 md:h-9"
                    />
                  </Field>
                  <Field>
                    <div className="flex items-center">
                      <FieldLabel htmlFor="password">密码</FieldLabel>
                      <Link
                        to="/forgot-password"
                        className="-my-1 ml-auto py-1 text-sm underline-offset-4 hover:underline"
                      >
                        忘记密码？
                      </Link>
                    </div>
                    <Input
                      id="password"
                      name="password"
                      type="password"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      required
                      className="h-12 md:h-9"
                    />
                  </Field>
                  {displayError ? (
                    <FieldDescription className="text-center text-destructive">
                      {displayError}
                    </FieldDescription>
                  ) : null}
                  <Field>
                    <Button
                      type="submit"
                      disabled={loading}
                      className="h-12 touch-manipulation text-[15px] transition-[transform,background-color,box-shadow,color] active:scale-[0.98] md:h-9 md:text-sm"
                    >
                      <AnimatedText value={loading ? "登录中..." : "登录"} />
                    </Button>
                  </Field>
                </FieldGroup>
              </form>
            </TabsContent>
            <TabsContent value="sms">
              <form onSubmit={handleSms}>
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="phone">手机号</FieldLabel>
                    <Input
                      id="phone"
                      name="phone"
                      type="tel"
                      inputMode="numeric"
                      value={phone}
                      onChange={(e) => setPhone(e.target.value)}
                      required
                      className="h-12 md:h-9"
                      placeholder="11 位手机号"
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="sms-code">验证码</FieldLabel>
                    <div className="flex gap-2">
                      <Input
                        id="sms-code"
                        name="code"
                        type="text"
                        inputMode="numeric"
                        value={code}
                        onChange={(e) => setCode(e.target.value)}
                        required
                        className="h-12 md:h-9"
                      />
                      <Button
                        type="button"
                        variant="outline"
                        disabled={cooldown.busy || loading}
                        onClick={() =>
                          void sendCode().catch((err) =>
                            setLocalError(
                              err instanceof Error
                                ? err.message
                                : "发送验证码失败"
                            )
                          )
                        }
                        className="h-12 shrink-0 md:h-9"
                      >
                        {cooldown.left > 0
                          ? `${cooldown.left}s`
                          : cooldown.sending
                            ? "发送中"
                            : "获取验证码"}
                      </Button>
                    </div>
                  </Field>
                  {displayError ? (
                    <FieldDescription className="text-center text-destructive">
                      {displayError}
                    </FieldDescription>
                  ) : null}
                  <Field>
                    <Button
                      type="submit"
                      disabled={loading}
                      className="h-12 touch-manipulation text-[15px] active:scale-[0.98] md:h-9 md:text-sm"
                    >
                      <AnimatedText
                        value={
                          loading
                            ? "登录中..."
                            : smsRegisterEnabled
                              ? "登录/自动注册"
                              : "登录"
                        }
                      />
                    </Button>
                    <FieldDescription className="text-center">
                      {smsRegisterEnabled
                        ? "未注册的手机号验证后将自动创建账号"
                        : "仅限已绑定手机号的账号登录"}
                    </FieldDescription>
                  </Field>
                </FieldGroup>
              </form>
            </TabsContent>
            {emailEnabled ? (
              <TabsContent value="email">
                <form
                  onSubmit={async (e) => {
                    e.preventDefault()
                    setLocalError(null)
                    if (!agreed) {
                      setLocalError(termsError)
                      return
                    }
                    if (emailPassword !== emailConfirm) {
                      setLocalError("两次输入的密码不一致")
                      return
                    }
                    if (new TextEncoder().encode(emailPassword).length > 72) {
                      setLocalError("密码过长，请缩短后再试")
                      return
                    }
                    await onEmailRegister?.({
                      email: email.trim(),
                      code: emailCode.trim(),
                      username: emailUsername.trim(),
                      password: emailPassword,
                    })
                  }}
                >
                  <FieldGroup>
                    <Field>
                      <FieldLabel htmlFor="register-email">邮箱</FieldLabel>
                      <Input
                        id="register-email"
                        type="email"
                        autoComplete="email"
                        maxLength={128}
                        required
                        value={email}
                        onChange={(e) => {
                          setEmail(e.target.value)
                          setEmailNotice("")
                        }}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="email-code">邮箱验证码</FieldLabel>
                      <div className="flex gap-2">
                        <Input
                          id="email-code"
                          inputMode="numeric"
                          autoComplete="one-time-code"
                          pattern="[0-9]{6}"
                          maxLength={6}
                          required
                          value={emailCode}
                          onChange={(e) => setEmailCode(e.target.value)}
                        />
                        <Button
                          type="button"
                          variant="outline"
                          disabled={emailCooldown.busy || loading}
                          onClick={() =>
                            void emailCooldown
                              .send(async () => {
                                setLocalError(null)
                                if (
                                  !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(
                                    email.trim()
                                  )
                                )
                                  throw new Error("请输入有效的邮箱地址")
                                await onSendEmail?.(email.trim())
                                setEmailNotice(
                                  "验证码已发送，请查收邮箱（包括垃圾邮件文件夹）"
                                )
                              })
                              .catch((err) =>
                                setLocalError(
                                  err instanceof Error
                                    ? err.message
                                    : "发送失败"
                                )
                              )
                          }
                        >
                          {emailCooldown.sending
                            ? "发送中…"
                            : emailCooldown.left > 0
                              ? `${emailCooldown.left}s`
                              : "获取验证码"}
                        </Button>
                      </div>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="email-username">用户名</FieldLabel>
                      <Input
                        id="email-username"
                        autoComplete="username"
                        pattern="[A-Za-z0-9_]{3,32}"
                        placeholder="3–32 位字母、数字或下划线"
                        maxLength={32}
                        required
                        value={emailUsername}
                        onChange={(e) => setEmailUsername(e.target.value)}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="email-password">密码</FieldLabel>
                      <Input
                        id="email-password"
                        type="password"
                        autoComplete="new-password"
                        minLength={6}
                        maxLength={64}
                        required
                        value={emailPassword}
                        onChange={(e) => setEmailPassword(e.target.value)}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="email-confirm">确认密码</FieldLabel>
                      <Input
                        id="email-confirm"
                        type="password"
                        autoComplete="new-password"
                        required
                        value={emailConfirm}
                        onChange={(e) => setEmailConfirm(e.target.value)}
                      />
                    </Field>
                    {emailNotice ? (
                      <FieldDescription role="status">
                        {emailNotice}
                      </FieldDescription>
                    ) : null}
                    {displayError ? (
                      <FieldDescription
                        role="alert"
                        className="text-destructive"
                      >
                        {displayError}
                      </FieldDescription>
                    ) : null}
                    <Button
                      type="submit"
                      disabled={loading || emailCooldown.sending}
                    >
                      {loading ? "注册中…" : "注册并登录"}
                    </Button>
                  </FieldGroup>
                </form>
              </TabsContent>
            ) : null}
          </Tabs>
          <label className="mt-4 flex items-start justify-center gap-2 text-sm text-muted-foreground">
            <Checkbox
              checked={agreed}
              onCheckedChange={(v) => {
                setAgreed(v === true)
                if (v === true && localError === termsError) setLocalError(null)
              }}
              className="mt-0.5"
              aria-label="同意用户协议和隐私政策"
            />
            <span>
              我已阅读并同意
              <a
                href="/legal/terms"
                target="_blank"
                rel="noreferrer"
                className="text-foreground underline-offset-4 hover:underline"
              >
                《用户协议》
              </a>
              和
              <a
                href="/legal/privacy"
                target="_blank"
                rel="noreferrer"
                className="text-foreground underline-offset-4 hover:underline"
              >
                《隐私政策》
              </a>
            </span>
          </label>
          {signupEnabled ? (
            <FieldDescription className="mt-4 text-center">
              还没有账号？ <Link to="/signup">立即注册</Link>
            </FieldDescription>
          ) : null}
        </CardContent>
      </Card>
    </div>
  )
}
