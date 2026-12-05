import * as React from "react"
import { SmartphoneIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { useConfirm } from "~/components/confirm-dialog"
import { useSmsCooldown } from "~/hooks/use-sms-cooldown"
import { ApiError, tokenStore } from "~/lib/api"
import { accountApi, type PhoneChangeResult } from "~/lib/api/users"
import { useAuth } from "~/lib/auth"
import { maskPhone, normalizeMainlandPhone } from "~/lib/phone"
import { cn } from "~/lib/utils"

type Mode = "idle" | "bind" | "rebind" | "unbind"
/** 换绑时证明持有当前账号的方式：当前号码的验证码，或（已设密码时）登录密码。 */
type Proof = "old_code" | "password"

function errMsg(err: unknown, fallback: string) {
  if (err instanceof ApiError) return err.message
  if (err instanceof Error) return err.message
  return fallback
}

export function PhoneBindCard({
  className,
  variant = "mall",
}: {
  className?: string
  variant?: "mall" | "shop"
}) {
  const { user, refresh } = useAuth()
  const ask = useConfirm()
  const bound = Boolean(user?.phone)
  const hasPassword = Boolean(user?.password_set)
  const [mode, setMode] = React.useState<Mode>("idle")
  const [draftPhone, setDraftPhone] = React.useState("")
  const [code, setCode] = React.useState("")
  const [proof, setProof] = React.useState<Proof>("old_code")
  const [oldCode, setOldCode] = React.useState("")
  const [password, setPassword] = React.useState("")
  const [submitting, setSubmitting] = React.useState(false)
  const cooldown = useSmsCooldown()
  const oldCooldown = useSmsCooldown()

  React.useEffect(() => {
    setMode("idle")
    setDraftPhone("")
    setCode("")
    setProof("old_code")
    setOldCode("")
    setPassword("")
  }, [user?.phone])

  if (!user) return null

  const reset = () => {
    setMode("idle")
    setDraftPhone("")
    setCode("")
    setProof("old_code")
    setOldCode("")
    setPassword("")
  }

  const sendCode = (scene: Exclude<Mode, "idle">) =>
    cooldown.send(async () => {
      if (scene === "unbind") {
        await accountApi.sendPhoneSms({ scene: "unbind" })
        toast.success("验证码已发送到当前绑定手机")
        return
      }
      const phone = normalizeMainlandPhone(draftPhone)
      if (!phone) throw new Error("请输入 11 位手机号")
      await accountApi.sendPhoneSms({ phone, scene })
      toast.success("验证码已发送")
    })

  const sendOldCode = () =>
    oldCooldown.send(async () => {
      await accountApi.sendPhoneSms({ scene: "rebind_old" })
      toast.success("验证码已发送到当前绑定手机")
    })

  // 绑定 / 换绑成功后服务端让所有旧登录失效，并给这次登录重新签发了令牌：先换上再刷新。
  const adoptToken = (res: PhoneChangeResult) => {
    if (res?.token?.access_token && res.token.refresh_token) {
      tokenStore.set(res.token.access_token, res.token.refresh_token)
    }
  }

  const startUnbind = async () => {
    const ok = await ask({
      title: "解绑手机号",
      description:
        "解绑后该号再登录会开新账号，无法回到当前账号。订单、积分与收货地址都不会转移。",
      confirmText: "继续解绑",
      cancelText: "取消",
      tone: "destructive",
    })
    if (!ok) return
    setMode("unbind")
    setCode("")
    try {
      await sendCode("unbind")
    } catch (err) {
      toast.error(errMsg(err, "发送验证码失败"))
    }
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (submitting) return
    setSubmitting(true)
    try {
      if (mode === "unbind") {
        await accountApi.unbindPhone(code.trim())
        toast.success("已解绑手机号")
      } else {
        const phone = normalizeMainlandPhone(draftPhone)
        if (!phone) throw new Error("请输入 11 位手机号")
        if (mode === "rebind") {
          const usePassword = proof === "password" && hasPassword
          if (usePassword ? !password : !oldCode.trim()) {
            throw new Error(
              usePassword ? "请输入登录密码" : "请填写当前手机号收到的验证码",
            )
          }
          const res = await accountApi.rebindPhone({
            phone,
            code: code.trim(),
            ...(usePassword
              ? { password }
              : { old_code: oldCode.trim() }),
          })
          adoptToken(res)
          toast.success("手机号已更换，其他设备上的登录已退出")
        } else {
          if (hasPassword && !password) throw new Error("请输入登录密码")
          const res = await accountApi.bindPhone({
            phone,
            code: code.trim(),
            ...(hasPassword ? { password } : {}),
          })
          adoptToken(res)
          toast.success("手机号已绑定，其他设备上的登录已退出")
        }
      }
      await refresh()
      reset()
    } catch (err) {
      toast.error(errMsg(err, "操作失败"))
    } finally {
      setSubmitting(false)
    }
  }

  const title = bound ? "手机号" : "绑定手机号"
  const subtitle = bound
    ? "可用于短信登录与重置密码"
    : "绑定后可用短信登录，也可找回密码"

  const codeButtonLabel = (cd: ReturnType<typeof useSmsCooldown>) =>
    cd.left > 0 ? `${cd.left}s` : cd.sending ? "发送中" : "获取验证码"

  const passwordField = (label: string, hint?: string) => (
    <label className="flex flex-col gap-1.5 text-xs text-muted-foreground">
      {label}
      <Input
        type="password"
        autoComplete="current-password"
        value={password}
        onChange={(e) => setPassword(e.target.value)}
        className="h-11 text-sm md:h-9"
        required
      />
      {hint ? <span className="text-[11px]">{hint}</span> : null}
    </label>
  )

  return (
    <section
      className={cn(
        variant === "shop"
          ? "shop-acc-enter overflow-hidden rounded-2xl border border-black/[0.03] bg-card shadow-[0_1px_2px_rgba(0,0,0,0.04)]"
          : "flex flex-col gap-3 rounded-2xl border bg-card p-5",
        className,
      )}
      style={variant === "shop" ? { animationDelay: "280ms" } : undefined}
      aria-label="手机号绑定"
    >
      <div
        className={cn(
          "flex items-center gap-2",
          variant === "shop" && "border-b border-black/[0.04] px-4 py-3",
        )}
      >
        <span className="grid size-8 place-items-center rounded-full bg-primary/10 text-primary">
          <SmartphoneIcon className="size-4" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col leading-tight">
          <h2 className="text-sm font-semibold">{title}</h2>
          <span className="text-[11px] text-muted-foreground">{subtitle}</span>
        </div>
        {bound && mode === "idle" ? (
          <span className="truncate text-sm tabular-nums">
            {maskPhone(user.phone!)}
          </span>
        ) : null}
      </div>

      <div className={cn(variant === "shop" && "px-4 pb-4 pt-3")}>
        {mode === "idle" && bound ? (
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              variant="outline"
              className="h-10 md:h-9"
              onClick={() => {
                reset()
                setMode("rebind")
              }}
            >
              换绑
            </Button>
            <Button
              type="button"
              variant="outline"
              className="h-10 md:h-9 text-destructive hover:text-destructive"
              onClick={() => void startUnbind()}
            >
              解绑
            </Button>
          </div>
        ) : mode === "idle" ? (
          <Button
            type="button"
            className="h-10 md:h-9"
            onClick={() => {
              reset()
              setMode("bind")
            }}
          >
            绑定手机号
          </Button>
        ) : (
          <form onSubmit={(e) => void submit(e)} className="flex flex-col gap-3">
            {mode === "rebind" ? (
              <fieldset className="flex flex-col gap-2 rounded-xl border border-dashed p-3">
                <legend className="px-1 text-xs font-medium">
                  第一步：验证当前账号
                </legend>
                {proof === "password" && hasPassword ? (
                  passwordField("登录密码")
                ) : (
                  <label className="flex flex-col gap-1.5 text-xs text-muted-foreground">
                    当前手机号 {maskPhone(user.phone ?? "")} 收到的验证码
                    <div className="flex gap-2">
                      <Input
                        type="text"
                        inputMode="numeric"
                        autoComplete="one-time-code"
                        value={oldCode}
                        onChange={(e) => setOldCode(e.target.value)}
                        className="h-11 text-sm md:h-9"
                        required
                      />
                      <Button
                        type="button"
                        variant="outline"
                        disabled={oldCooldown.busy || submitting}
                        onClick={() =>
                          void sendOldCode().catch((err) =>
                            toast.error(errMsg(err, "发送验证码失败")),
                          )
                        }
                        className="h-11 shrink-0 md:h-9"
                      >
                        {codeButtonLabel(oldCooldown)}
                      </Button>
                    </div>
                  </label>
                )}
                {hasPassword ? (
                  <button
                    type="button"
                    className="self-start text-[11px] text-primary underline-offset-2 hover:underline"
                    onClick={() => {
                      setProof(proof === "password" ? "old_code" : "password")
                      setOldCode("")
                      setPassword("")
                    }}
                  >
                    {proof === "password"
                      ? "改用当前手机号验证码"
                      : "当前手机号收不到验证码？改用登录密码"}
                  </button>
                ) : (
                  <span className="text-[11px] text-muted-foreground">
                    当前手机号已无法接收验证码时，请联系管理员处理。
                  </span>
                )}
              </fieldset>
            ) : null}
            {mode === "unbind" ? (
              <p className="text-xs text-muted-foreground">
                验证码将发到当前绑定号 {maskPhone(user.phone ?? "")}。解绑后该号再登录会开新账号。
              </p>
            ) : (
              <label className="flex flex-col gap-1.5 text-xs text-muted-foreground">
                {mode === "rebind" ? "第二步：新手机号" : "手机号"}
                <Input
                  type="tel"
                  inputMode="numeric"
                  autoComplete="tel"
                  placeholder="11 位手机号"
                  value={draftPhone}
                  onChange={(e) => setDraftPhone(e.target.value)}
                  className="h-11 text-sm md:h-9"
                  required
                />
              </label>
            )}
            <label className="flex flex-col gap-1.5 text-xs text-muted-foreground">
              {mode === "rebind" ? "新手机号收到的验证码" : "验证码"}
              <div className="flex gap-2">
                <Input
                  type="text"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  className="h-11 text-sm md:h-9"
                  required
                />
                <Button
                  type="button"
                  variant="outline"
                  disabled={cooldown.busy || submitting}
                  onClick={() =>
                    void sendCode(mode === "rebind" ? "rebind" : mode === "unbind" ? "unbind" : "bind").catch((err) =>
                      toast.error(errMsg(err, "发送验证码失败")),
                    )
                  }
                  className="h-11 shrink-0 md:h-9"
                >
                  {codeButtonLabel(cooldown)}
                </Button>
              </div>
            </label>
            {mode === "bind" && hasPassword
              ? passwordField("登录密码", "绑定后可用这个号码短信登录和找回密码，需要先确认是你本人。")
              : null}
            {mode === "bind" || mode === "rebind" ? (
              <p className="text-[11px] text-muted-foreground">
                完成后其他设备上的登录和应用会退出，需要重新登录。
              </p>
            ) : null}
            <div className="flex flex-wrap gap-2">
              <Button type="submit" disabled={submitting} className="h-10 md:h-9">
                {submitting
                  ? "提交中"
                  : mode === "unbind"
                    ? "确认解绑"
                    : mode === "rebind"
                      ? "确认换绑"
                      : "确认绑定"}
              </Button>
              <Button
                type="button"
                variant="ghost"
                className="h-10 md:h-9"
                disabled={submitting}
                onClick={reset}
              >
                取消
              </Button>
            </div>
          </form>
        )}
      </div>
    </section>
  )
}
