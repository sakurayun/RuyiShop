import * as React from "react"
import { useNavigate, useSearchParams } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import { UserRoundIcon } from "lucide-react"

import { PublicShell } from "~/components/public-frame"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { PasswordInput } from "~/components/password-input"
import {
  AvatarEditButton,
  uploadAccountAvatar,
} from "~/components/account/avatar-edit-button"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import { accountApi } from "~/lib/api/users"
import { useAuth } from "~/lib/auth-context"
import { passwordStrength } from "~/lib/password"
import { looksLikePhone } from "~/lib/phone"
import { cn } from "~/lib/utils"

/** 与后端 UsernamePattern 保持一致，改一处要改两处。 */
const USERNAME_RE = /^[A-Za-z0-9_]{3,32}$/

/**
 * SetupProfilePage 手机号验证码登录后的第二步。
 * 短信只能证明号码是本人的，用户名/昵称/密码都还没有，必须在这里补齐才放行进商城；
 * 后端同样会拦（middleware.RequireProfileComplete），这里只是把流程做得能走通。
 */
export default function SetupProfilePage() {
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const { user, loading, refresh, needsProfileSetup } = useAuth()
  const redirectTo = params.get("redirect") || "/"

  const [username, setUsername] = React.useState("")
  const [nickname, setNickname] = React.useState("")
  const [password, setPassword] = React.useState("")
  const [confirm, setConfirm] = React.useState("")
  const [avatar, setAvatar] = React.useState("")
  const [uploading, setUploading] = React.useState(false)
  const [showPwd, setShowPwd] = React.useState(false)
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  const status = useQuery({
    queryKey: ["profile-setup-status"],
    queryFn: () => accountApi.profileSetupStatus(),
    enabled: !!user,
    retry: false,
  })
  // 预填后端已有的值；占位用户名（手机号）后端不会回显，输入框保持空。
  React.useEffect(() => {
    const d = status.data
    if (!d) return
    setUsername((v) => v || d.username)
    setNickname((v) => v || d.nickname)
    setAvatar((v) => v || d.avatar)
  }, [status.data])

  React.useEffect(() => {
    if (loading) return
    if (!user) {
      navigate(`/login?redirect=${encodeURIComponent("/setup-profile")}`, {
        replace: true,
      })
      return
    }
    // 已经完善过的用户不该停在这一页。
    if (!needsProfileSetup) navigate(redirectTo, { replace: true })
  }, [loading, user, needsProfileSetup, navigate, redirectTo])

  const onPickAvatar = async (file: File) => {
    setUploading(true)
    try {
      setAvatar(await uploadAccountAvatar(file))
      toast.success("头像已上传")
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "上传失败")
    } finally {
      setUploading(false)
    }
  }

  // 纯数字符合 USERNAME_RE，所以手机号要单独拦一道（后端同样会拦）。
  const usernameError = !username
    ? null
    : !USERNAME_RE.test(username)
      ? "只能用英文字母、数字和下划线，长度 3-32 位"
      : looksLikePhone(username)
        ? "用户名不能是手机号"
        : null
  const nicknameError = looksLikePhone(nickname) ? "昵称不能是手机号" : null
  // 存量账号可能只是缺昵称、密码早就设过了；强制再设一次没有道理。
  const passwordAlreadySet = status.data?.password_set ?? false
  const passwordRequired = !passwordAlreadySet
  const passwordError =
    password.length > 0 && password.length < 6 ? "密码至少 6 位" : null
  const strength = passwordStrength(password)
  const mismatch = confirm.length > 0 && confirm !== password
  const canSubmit =
    USERNAME_RE.test(username) &&
    !usernameError &&
    !nicknameError &&
    !passwordError &&
    nickname.trim().length > 0 &&
    (passwordRequired ? password.length >= 6 : true) &&
    !mismatch &&
    !submitting &&
    !uploading

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!canSubmit) return
    setError(null)
    setSubmitting(true)
    try {
      await accountApi.completeProfileSetup({
        username,
        nickname: nickname.trim(),
        // 已有密码的账号不在这里改密（后端会拒绝），改密走账号页的「修改密码」。
        password: passwordRequired ? password : "",
        avatar: avatar || undefined,
      })
      await refresh()
      toast.success("资料已完善，欢迎加入")
      navigate(redirectTo, { replace: true })
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : "保存失败，请稍后重试"
      setError(msg)
    } finally {
      setSubmitting(false)
    }
  }

  if (loading || !user) return null

  return (
    <PublicShell>
      <div className="flex h-full items-center justify-center overflow-y-auto p-4">
        <Card className="w-full max-w-md gap-5 p-6">
          <div>
            <h1 className="text-lg font-semibold tracking-tight">
              完善账号资料
            </h1>
            <p className="mt-1 text-sm text-pretty text-muted-foreground">
              手机号已验证。设置用户名、昵称和密码后即可进入商城；设置完成后也可以用用户名
              + 密码登录。
            </p>
          </div>

          <form className="flex flex-col gap-5" onSubmit={submit}>
            <div className="flex items-center gap-3">
              <AvatarEditButton busy={uploading} onFile={onPickAvatar}>
                <span className="flex size-16 items-center justify-center overflow-hidden rounded-full bg-muted">
                  {avatar ? (
                    <img
                      src={resolveFileUrl(avatar)}
                      alt=""
                      className="size-full object-cover"
                    />
                  ) : (
                    <UserRoundIcon className="size-7 text-muted-foreground" />
                  )}
                </span>
              </AvatarEditButton>
              <div className="text-sm text-muted-foreground">
                <p>头像（可选）</p>
                <p className="text-xs">
                  不上传就先用默认头像，之后可在账号页更换。
                </p>
              </div>
            </div>

            <FieldGroup>
              <Field data-invalid={usernameError ? true : undefined}>
                <FieldLabel htmlFor="sp-username">用户名</FieldLabel>
                <Input
                  id="sp-username"
                  value={username}
                  onChange={(e) => setUsername(e.target.value.trim())}
                  autoComplete="username"
                  placeholder="hana_01"
                  required
                />
                <FieldDescription
                  className={cn(usernameError && "text-destructive")}
                >
                  {usernameError ??
                    "只能用英文字母、数字和下划线，3-32 位，且全站唯一"}
                </FieldDescription>
              </Field>

              <Field data-invalid={nicknameError ? true : undefined}>
                <FieldLabel htmlFor="sp-nickname">昵称</FieldLabel>
                <Input
                  id="sp-nickname"
                  value={nickname}
                  onChange={(e) => setNickname(e.target.value)}
                  maxLength={64}
                  placeholder="别人看到的名字"
                  required
                />
                {nicknameError ? (
                  <FieldDescription className="text-destructive">
                    {nicknameError}
                  </FieldDescription>
                ) : null}
              </Field>

              {passwordRequired ? (
                <>
                  <Field data-invalid={passwordError ? true : undefined}>
                    <FieldLabel>密码</FieldLabel>
                    <PasswordInput
                      value={password}
                      onChange={setPassword}
                      visible={showPwd}
                      onToggleVisible={() => setShowPwd((v) => !v)}
                      autoComplete="new-password"
                      placeholder="至少 6 位"
                    />
                    <FieldDescription
                      className={cn(passwordError && "text-destructive")}
                    >
                      {passwordError ??
                        (password
                          ? `强度：${strength.label}`
                          : "至少 6 位，最多 64 位")}
                    </FieldDescription>
                  </Field>

                  <Field data-invalid={mismatch ? true : undefined}>
                    <FieldLabel>确认密码</FieldLabel>
                    <PasswordInput
                      value={confirm}
                      onChange={setConfirm}
                      visible={showPwd}
                      onToggleVisible={() => setShowPwd((v) => !v)}
                      autoComplete="new-password"
                      invalid={mismatch}
                      placeholder="再输一次"
                    />
                    {mismatch ? (
                      <FieldDescription className="text-destructive">
                        两次输入的密码不一致
                      </FieldDescription>
                    ) : null}
                  </Field>
                </>
              ) : null}

            </FieldGroup>

            {error ? (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            ) : null}

            <Button type="submit" disabled={!canSubmit}>
              {submitting ? "保存中…" : "完成并进入商城"}
            </Button>
          </form>
        </Card>
      </div>
    </PublicShell>
  )
}
