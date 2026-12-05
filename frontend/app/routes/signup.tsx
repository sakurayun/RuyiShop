"use client"

import * as React from "react"
import { useNavigate } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import { SignupForm, type SignupValues } from "~/components/signup-form"
import { authApi } from "~/lib/api"
import { PublicShell } from "~/components/public-frame"
import { systemSettingApi } from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"

export default function SignupPage() {
  const navigate = useNavigate()
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  // 公开 endpoint：判断当前部署是否还是空库（即首位注册者会变超管）。
  // 失败时默认 users_exist=true（保守：不显示"你将成超管"的提示）。
  const bootstrapQ = useQuery({
    queryKey: ["auth", "bootstrap"] as const,
    queryFn: authApi.bootstrapStatus,
    staleTime: 60_000,
    retry: false,
  })
  const isFirstUser = bootstrapQ.data?.users_exist === false
  // 已存在用户：注册入口对外关闭，直接踢回登录页。
  React.useEffect(() => {
    if (bootstrapQ.data?.users_exist === true) {
      navigate("/login", { replace: true })
    }
  }, [bootstrapQ.data?.users_exist, navigate])

  const appearanceQuery = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })
  const shopName =
    appearanceQuery.data?.profile?.anchor_name?.trim() || "PointShop"

  const handleSubmit = async (values: SignupValues) => {
    setError(null)
    setSubmitting(true)
    try {
      const res = await authApi.register(values)
      if (res?.granted_super_admin) {
        toast.success("注册成功 · 你已获得超级管理员权限", {
          description: "登录后可在 /owner 进入管理后台。",
          duration: 6000,
        })
      } else {
        toast.success("注册成功")
      }
      navigate("/login?registered=1", { replace: true })
    } catch (err) {
      setError(err instanceof Error ? err.message : "注册失败")
    } finally {
      setSubmitting(false)
    }
  }

  // 只有"空库 / 首位注册者"场景才放行渲染；bootstrap 未返回或返回 users_exist=true 时
  // 不渲染表单（true 的分支会被上面的 effect 重定向走）。
  if (!isFirstUser) {
    return (
      <PublicShell className="h-auto min-h-svh overflow-visible">
        <div className="relative flex min-h-[calc(100svh-1vw)] items-center justify-center p-6" />
      </PublicShell>
    )
  }

  return (
    <PublicShell className="h-auto min-h-svh overflow-visible">
      <div className="relative flex min-h-[calc(100svh-1vw)] flex-col items-center justify-center gap-6 p-6 md:p-10">
        <div className="flex w-full max-w-sm flex-col gap-6">
          <SignupForm
            onSubmit={handleSubmit}
            loading={submitting}
            error={error}
            firstUserHint={isFirstUser}
            brand={
              <a
                href="/"
                className="inline-flex items-center gap-3 self-center text-2xl font-semibold text-[var(--brand-primary)] md:gap-2.5 md:text-xl"
              >
                <img
                  src="/logo-rounded.png"
                  alt={shopName}
                  className="size-12 md:size-10"
                />
                {shopName}
              </a>
            }
          />
        </div>
      </div>
    </PublicShell>
  )
}
