"use client"

import * as React from "react"
import { useNavigate, useSearchParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { LoginForm } from "~/components/login-form"
import { useAuth } from "~/lib/auth"
import { authApi } from "~/lib/api"
import { PublicShell } from "~/components/public-frame"
import { systemSettingApi } from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"
import { useIsMobile } from "~/hooks/use-mobile"
import { getSmsPublicConfig } from "~/lib/aliyun-captcha"

export default function LoginPage() {
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const { login, loginWithSession, user, loading, canEnterOwner } = useAuth()
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  // 登录后落点：显式 redirect 参数优先；否则手机端进 /shop，桌面端进 /mall。
  // redirect 只接受站内路径；无后台权限时忽略指向 /owner 的回跳，避免与后台守卫互跳。
  const isMobile = useIsMobile()
  const fallback = "/"
  const requested = params.get("redirect") || ""
  const redirectTo =
    !requested.startsWith("/") ||
    requested.startsWith("//") ||
    (/^\/owner(\/|\?|#|$)/.test(requested) && user && !canEnterOwner)
      ? fallback
      : requested

  const appearanceQuery = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })
  const siteName =
    appearanceQuery.data?.profile?.anchor_name?.trim() || "PointShop"

  // 注册入口仅在"空库 / 首位注册者"场景显示，否则隐藏。失败时保守为关闭。
  const bootstrapQ = useQuery({
    queryKey: ["auth", "bootstrap"] as const,
    queryFn: authApi.bootstrapStatus,
    staleTime: 60_000,
    retry: false,
  })
  const signupEnabled = bootstrapQ.data?.users_exist === false
  const emailQ = useQuery({
    queryKey: ["auth", "email-config"],
    queryFn: authApi.emailConfig,
    staleTime: 60_000,
    retry: false,
  })

  const handleEmailRegister = async (values: {
    email: string
    code: string
    username: string
    password: string
  }) => {
    setError(null)
    setSubmitting(true)
    try {
      await authApi.registerEmail({ ...values, agree_terms: true })
      try {
        await login(values.email, values.password, true)
        navigate(redirectTo, { replace: true })
      } catch {
        setError("注册成功，请切换到密码登录，使用邮箱和密码登录")
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "注册失败")
    } finally {
      setSubmitting(false)
    }
  }

  // 手机号登录/自动注册由后台「系统设置 → 手机号登录与短信」控制；读取失败时按开启处理，交给后端把关。
  const smsQ = useQuery({
    queryKey: ["auth", "sms-config"] as const,
    queryFn: () => getSmsPublicConfig(),
    staleTime: 60_000,
    retry: false,
  })
  const smsEnabled = smsQ.data?.phone_login_enabled ?? true
  const smsRegisterEnabled = smsQ.data?.phone_register_enabled ?? true

  React.useEffect(() => {
    if (!loading && user) navigate(redirectTo, { replace: true })
  }, [loading, user, navigate, redirectTo])

  const handleSubmit = async ({
    username,
    password,
  }: {
    username: string
    password: string
  }) => {
    setError(null)
    setSubmitting(true)
    try {
      // 表单在勾选《用户协议》《隐私政策》后才会提交。
      await login(username, password, true)
      navigate(redirectTo, { replace: true })
    } catch (err) {
      setError(err instanceof Error ? err.message : "登录失败")
    } finally {
      setSubmitting(false)
    }
  }

  const handleSmsLogin = async ({
    phone,
    code,
  }: {
    phone: string
    code: string
  }) => {
    setError(null)
    setSubmitting(true)
    try {
      const { user: u, token } = await authApi.loginBySms(phone, code, true)
      const fresh = await loginWithSession(u, token)
      // 新号（或资料不全的老号）先去补资料，补完再回 redirectTo。
      if (fresh?.needs_profile_setup) {
        navigate(`/setup-profile?redirect=${encodeURIComponent(redirectTo)}`, {
          replace: true,
        })
        return
      }
      navigate(redirectTo, { replace: true })
    } catch (err) {
      setError(err instanceof Error ? err.message : "登录失败")
    } finally {
      setSubmitting(false)
    }
  }

  const handleSendSms = async (phone: string) => {
    setError(null)
    try {
      await authApi.sendSms(phone, "login")
    } catch (err) {
      setError(err instanceof Error ? err.message : "发送验证码失败")
      throw err
    }
  }

  return (
    <PublicShell className="h-auto min-h-svh overflow-visible">
      <div className="relative flex min-h-[calc(100svh-1vw)] flex-col items-center justify-center gap-6 px-6 pt-6 pb-[max(1.5rem,env(safe-area-inset-bottom))] md:p-10">
        <div className="flex w-full max-w-sm flex-col gap-6">
          <LoginForm
            onSubmit={handleSubmit}
            onSmsLogin={handleSmsLogin}
            onSendSms={handleSendSms}
            emailEnabled={emailQ.data?.email_register_enabled === true}
            onSendEmail={async (email) => {
              setError(null)
              await authApi.sendEmailCode(email)
            }}
            onEmailRegister={handleEmailRegister}
            loading={submitting}
            error={error}
            signupEnabled={signupEnabled}
            smsEnabled={smsEnabled}
            smsRegisterEnabled={smsRegisterEnabled}
            brand={
              <a
                href="/"
                className="inline-flex items-center gap-3 self-center text-2xl font-semibold text-[var(--brand-primary)] md:gap-2.5 md:text-xl"
              >
                <img
                  src="/logo-rounded.png"
                  alt={siteName}
                  className="size-12 md:size-10"
                />
                {siteName}
              </a>
            }
          />
        </div>
      </div>
    </PublicShell>
  )
}
