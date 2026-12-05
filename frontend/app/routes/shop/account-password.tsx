import * as React from "react"
import { Link, useNavigate } from "react-router"
import { useMutation } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  KeyRoundIcon,
  Loader2Icon,
  ShieldCheckIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Label } from "~/components/ui/label"
import { Button } from "~/components/ui/button"
import { Skeleton } from "~/components/ui/skeleton"
import { PasswordInput } from "~/components/password-input"
import { useAuth } from "~/lib/auth"
import { ApiError } from "~/lib/api"
import { accountApi } from "~/lib/api/users"
import { passwordStrength } from "~/lib/password"
import { cn } from "~/lib/utils"

/**
 * /shop/account/password — 移动端独立全屏的密码设置 / 修改页。
 * 业务逻辑与 PC /mall/account 的 PasswordCard 一致：
 *   - user.password_set === false：B 站登录但从未设过密码 → 隐藏旧密码字段
 *   - 否则：必填原密码 + 新密码 + 确认新密码
 *   - 强度条复用 lib/password.ts
 */
export default function ShopAccountPasswordPage() {
  const { user, loading, refresh } = useAuth()
  const navigate = useNavigate()

  React.useEffect(() => {
    if (!loading && !user) navigate("/login", { replace: true })
  }, [loading, user, navigate])

  const isFirstTime = user?.password_set === false

  const [oldPwd, setOldPwd] = React.useState("")
  const [newPwd, setNewPwd] = React.useState("")
  const [confirmPwd, setConfirmPwd] = React.useState("")
  const [showOld, setShowOld] = React.useState(false)
  const [showNew, setShowNew] = React.useState(false)
  const [showConfirm, setShowConfirm] = React.useState(false)

  const strength = passwordStrength(newPwd)
  const mismatch = !!confirmPwd && newPwd !== confirmPwd

  const mu = useMutation({
    mutationFn: () =>
      accountApi.changePassword({
        old_password: isFirstTime ? "" : oldPwd,
        new_password: newPwd,
      }),
    onSuccess: () => {
      toast.success(
        isFirstTime
          ? "密码已设置，下次登录可使用新密码"
          : "密码已更新，下次登录请使用新密码",
      )
      setOldPwd("")
      setNewPwd("")
      setConfirmPwd("")
      void refresh()
      // 留点时间让 toast 浮起，再回退
      window.setTimeout(() => navigate(-1), 200)
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "修改失败")
    },
  })

  const canSubmit =
    !!newPwd &&
    !!confirmPwd &&
    !mismatch &&
    newPwd.length >= 6 &&
    (isFirstTime || !!oldPwd) &&
    (isFirstTime || newPwd !== oldPwd)

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    if ((!isFirstTime && !oldPwd) || !newPwd || !confirmPwd) {
      toast.error("请填写完整")
      return
    }
    if (newPwd.length < 6) {
      toast.error("新密码至少 6 位")
      return
    }
    if (newPwd !== confirmPwd) {
      toast.error("两次输入的新密码不一致")
      return
    }
    if (!isFirstTime && newPwd === oldPwd) {
      toast.error("新密码不能与原密码相同")
      return
    }
    mu.mutate()
  }

  if (loading || !user) {
    return (
      <div className="min-h-svh bg-[#fafafa]">
        <style>{passwordCss}</style>
        <TopBar title="账号安全" />
        <div className="flex flex-col gap-3 px-4 pt-4">
          <Skeleton className="h-24 rounded-2xl" />
          <Skeleton className="h-40 rounded-2xl" />
        </div>
      </div>
    )
  }

  const title = isFirstTime ? "设置登录密码" : "修改密码"
  const subtitle = isFirstTime
    ? "B 站登录账号尚未设置密码，设置后可使用账号密码登录"
    : "输入原密码 + 两次新密码确认"
  const submitLabel = mu.isPending
    ? "提交中"
    : isFirstTime
      ? "设置密码"
      : "更新密码"

  return (
    <div className="flex min-h-svh flex-col bg-[#fafafa] text-foreground">
      <style>{passwordCss}</style>
      <TopBar title={title} />

      <main className="flex flex-1 flex-col gap-3 px-3 pt-3 pb-32">
        {/* 介绍卡 */}
        <section
          className="shop-pwd-enter relative flex items-center gap-3 overflow-hidden rounded-2xl bg-card p-4 shadow-[0_1px_2px_rgba(0,0,0,0.04)] border border-black/[0.03]"
          style={{ animationDelay: "0ms" }}
        >
          <span className="grid size-12 shrink-0 place-items-center rounded-2xl bg-primary/10 text-primary">
            <KeyRoundIcon className="size-6" strokeWidth={1.75} />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5 leading-tight">
            <h2 className="text-[15px] font-semibold">{title}</h2>
            <p className="text-[12px] text-muted-foreground">{subtitle}</p>
          </div>
        </section>

        {/* 表单卡 */}
        <form
          onSubmit={submit}
          className="shop-pwd-enter flex flex-col gap-4 rounded-2xl bg-card p-4 shadow-[0_1px_2px_rgba(0,0,0,0.04)] border border-black/[0.03]"
          style={{ animationDelay: "60ms" }}
        >
          {!isFirstTime && (
            <Field label="原密码">
              <PasswordInput
                value={oldPwd}
                onChange={setOldPwd}
                visible={showOld}
                onToggleVisible={() => setShowOld((v) => !v)}
                autoComplete="current-password"
                placeholder="请输入原密码"
                inputClassName="h-11"
              />
            </Field>
          )}

          <Field label="新密码">
            <PasswordInput
              value={newPwd}
              onChange={setNewPwd}
              visible={showNew}
              onToggleVisible={() => setShowNew((v) => !v)}
              autoComplete="new-password"
              placeholder="6-64 位，建议混合大小写、数字、符号"
              inputClassName="h-11"
            />
            <div
              className={cn(
                "grid overflow-hidden transition-[grid-template-rows,opacity] duration-200",
                newPwd
                  ? "grid-rows-[1fr] opacity-100"
                  : "grid-rows-[0fr] opacity-0",
              )}
            >
              <div className="min-h-0">
                <div className="mt-2 flex items-center gap-2">
                  <div className="flex h-1 flex-1 gap-1">
                    {[0, 1, 2, 3].map((i) => (
                      <div
                        key={i}
                        className={cn(
                          "flex-1 rounded-full transition-colors duration-200",
                          i <= strength.score ? strength.className : "bg-muted",
                        )}
                      />
                    ))}
                  </div>
                  <span
                    key={strength.label}
                    aria-live="polite"
                    className="w-12 text-right text-[11px] text-muted-foreground motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-1 motion-safe:duration-200"
                  >
                    {strength.label}
                  </span>
                </div>
              </div>
            </div>
          </Field>

          <Field label="确认新密码">
            <PasswordInput
              value={confirmPwd}
              onChange={setConfirmPwd}
              visible={showConfirm}
              onToggleVisible={() => setShowConfirm((v) => !v)}
              autoComplete="new-password"
              placeholder="再次输入新密码"
              invalid={mismatch}
              inputClassName="h-11"
            />
            <span
              role={mismatch ? "alert" : undefined}
              aria-live="polite"
              className={cn(
                "text-[11px] text-rose-600 transition-opacity duration-150 dark:text-rose-400",
                mismatch
                  ? "opacity-100"
                  : "pointer-events-none h-0 opacity-0",
              )}
            >
              {mismatch ? "两次输入不一致" : ""}
            </span>
          </Field>

          {/* 占位让底部 sticky 提交按钮不挡内容 */}
          <div aria-hidden className="h-2" />
        </form>
      </main>

      {/* 底部 sticky 提交按钮 */}
      <div
        className={cn(
          "sticky bottom-0 z-30 border-t border-black/[0.04] bg-white/95 backdrop-blur",
          "px-3 pt-3 pb-[max(12px,env(safe-area-inset-bottom))]",
        )}
      >
        <Button
          type="button"
          onClick={(e) => submit(e as unknown as React.FormEvent)}
          disabled={!canSubmit || mu.isPending}
          className={cn(
            "h-12 w-full rounded-xl text-[15px] font-medium",
            "transition-transform duration-150 active:scale-[0.985]",
          )}
        >
          {mu.isPending ? (
            <Loader2Icon className="animate-spin" />
          ) : (
            <ShieldCheckIcon />
          )}
          {submitLabel}
        </Button>
      </div>
    </div>
  )
}

function TopBar({ title }: { title: string }) {
  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-2 bg-white px-2">
      <Link
        to="/account"
        aria-label="返回"
        className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
      >
        <ArrowLeftIcon className="size-5" />
      </Link>
      <h1 className="flex-1 truncate text-center text-[15px] font-semibold leading-none">
        {title}
      </h1>
      <span aria-hidden className="size-10" />
    </header>
  )
}

function Field({
  label,
  children,
}: {
  label: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label className="text-[12px] font-medium text-muted-foreground">
        {label}
      </Label>
      {children}
    </div>
  )
}

const passwordCss = `
@keyframes shop-pwd-enter {
  from { opacity: 0; transform: translateY(8px); }
  to { opacity: 1; transform: translateY(0); }
}
.shop-pwd-enter {
  opacity: 0;
  animation: shop-pwd-enter 320ms cubic-bezier(0.22,1,0.36,1) forwards;
}
@media (prefers-reduced-motion: reduce) {
  .shop-pwd-enter {
    animation: none !important;
    opacity: 1 !important;
    transform: none !important;
  }
}
`
