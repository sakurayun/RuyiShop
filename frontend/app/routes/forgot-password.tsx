"use client"

import * as React from "react"
import { useNavigate } from "react-router"
import {
  ForgotPasswordForm,
  type ForgotPasswordValues,
} from "~/components/forgot-password-form"
import { authApi } from "~/lib/api"

export default function ForgotPasswordPage() {
  const navigate = useNavigate()
  const [error, setError] = React.useState<string | null>(null)
  const [success, setSuccess] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  const handleSendSms = async (phone: string) => {
    setError(null)
    try {
      await authApi.sendSms(phone, "reset")
    } catch (err) {
      const msg = err instanceof Error ? err.message : "发送验证码失败"
      setError(msg)
      throw err
    }
  }

  const handleSubmit = async (values: ForgotPasswordValues) => {
    setError(null)
    setSuccess(null)
    setSubmitting(true)
    try {
      await authApi.resetPassword(values)
      setSuccess("密码已重置，请使用新密码登录")
      setTimeout(() => navigate("/login", { replace: true }), 1200)
    } catch (err) {
      setError(err instanceof Error ? err.message : "重置失败")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <a
          href="/"
          className="inline-flex items-center gap-3 self-center text-2xl font-semibold text-[var(--brand-primary)] md:gap-2.5 md:text-xl"
        >
          <img
            src="/logo-rounded.png"
            alt="PointShop"
            className="size-12 md:size-10"
          />
          PointShop
        </a>
        <ForgotPasswordForm
          onSubmit={handleSubmit}
          onSendSms={handleSendSms}
          loading={submitting}
          error={error}
          success={success}
        />
      </div>
    </div>
  )
}
