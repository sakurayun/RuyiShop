import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "react-router"
import { Dialog as DialogPrimitive } from "radix-ui"
import {
  AtSignIcon,
  CheckIcon,
  ChevronRightIcon,
  IdCardIcon,
  KeyRoundIcon,
  Loader2Icon,
  MailIcon,
  MapPinIcon,
  PencilIcon,
  PlugIcon,
  PlusIcon,
  ShieldCheckIcon,
  StarIcon,
  Trash2Icon,
  UserCogIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Label } from "~/components/ui/label"
import { Skeleton } from "~/components/ui/skeleton"
import { useConfirm } from "~/components/confirm-dialog"
import { AddressForm } from "~/components/address/address-form"
import { AvatarEditButton, uploadAccountAvatar } from "~/components/account/avatar-edit-button"
import { NicknameEditor } from "~/components/account/nickname-editor"
import { PhoneBindCard } from "~/components/account/phone-bind-card"
import { useAuth } from "~/lib/auth"
import { ApiError } from "~/lib/api"
import {
  addressApi,
  addressLabelApi,
  type UserAddress,
  type UserAddressLabel,
} from "~/lib/api/address"
import { accountApi } from "~/lib/api/users"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import { passwordStrength } from "~/lib/password"
import { PasswordInput } from "~/components/password-input"

export default function MyAccountPage() {
  const { loading, user } = useAuth()
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-6 px-4 py-8 md:py-10">
      <header className="flex items-center gap-3">
        <span className="grid size-10 place-items-center rounded-2xl bg-primary/10 text-primary">
          <UserCogIcon className="size-5" />
        </span>
        <div className="flex flex-col leading-tight">
          <h1 className="text-xl font-semibold">账号信息</h1>
          <span className="text-xs text-muted-foreground">
            管理头像、手机号、密码与收货地址
          </span>
        </div>
      </header>

      {loading || !user ? (
        <AccountSkeleton />
      ) : (
        <>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <ProfileCard />
            <PasswordCard />
          </div>
          <PhoneBindCard />
          <Link
            to="/authorized-apps"
            className="flex items-center gap-3 rounded-2xl border bg-card p-4 transition-colors hover:bg-muted/40 active:scale-[0.99]"
          >
            <span className="grid size-10 shrink-0 place-items-center rounded-xl bg-primary/10 text-primary">
              <PlugIcon className="size-5" />
            </span>
            <span className="flex min-w-0 flex-1 flex-col leading-tight">
              <span className="text-sm font-medium">我授权的应用</span>
              <span className="text-xs text-muted-foreground">
                管理第三方应用的权限范围与登录令牌
              </span>
            </span>
            <ChevronRightIcon className="size-4 shrink-0 text-muted-foreground" />
          </Link>
          <AddressManager />
        </>
      )}
    </div>
  )
}

// ============== 加载占位骨架 ==============

function AccountSkeleton() {
  return (
    <>
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        <ProfileCardSkeleton />
        <PasswordCardSkeleton />
      </div>
      <AddressManagerSkeleton />
    </>
  )
}

function ProfileCardSkeleton() {
  return (
    <section className="relative flex flex-col overflow-hidden rounded-2xl border bg-card">
      <Skeleton className="h-20 rounded-none" />
      <div className="flex flex-col gap-4 px-5 pb-5">
        <div className="-mt-10 flex items-end gap-3">
          <Skeleton className="size-16 rounded-full" />
          <div className="flex flex-col gap-1.5 pb-1">
            <Skeleton className="h-4 w-28" />
            <Skeleton className="h-3 w-20" />
          </div>
        </div>
        <div className="grid grid-cols-1 gap-1.5">
          {Array.from({ length: 3 }).map((_, i) => (
            <div key={i} className="flex items-center gap-3 px-2 py-2">
              <Skeleton className="size-9 rounded-lg" />
              <div className="flex flex-1 flex-col gap-1.5">
                <Skeleton className="h-2.5 w-12" />
                <Skeleton className="h-3.5 w-2/3" />
              </div>
            </div>
          ))}
        </div>
      </div>
    </section>
  )
}

function PasswordCardSkeleton() {
  return (
    <section className="flex flex-col gap-3 rounded-2xl border bg-card p-5">
      <div className="flex items-center gap-2">
        <Skeleton className="size-8 rounded-full" />
        <div className="flex flex-col gap-1.5">
          <Skeleton className="h-3.5 w-20" />
          <Skeleton className="h-2.5 w-32" />
        </div>
      </div>
      {Array.from({ length: 3 }).map((_, i) => (
        <div key={i} className="flex flex-col gap-1.5">
          <Skeleton className="h-3 w-14" />
          <Skeleton className="h-10 w-full rounded-md" />
        </div>
      ))}
      <Skeleton className="mt-1 h-10 w-28 rounded-md" />
    </section>
  )
}

function AddressManagerSkeleton() {
  return (
    <section className="rounded-2xl border bg-card">
      <div className="flex items-center justify-between gap-2 border-b px-5 py-3.5">
        <div className="flex items-center gap-2">
          <Skeleton className="size-8 rounded-full" />
          <div className="flex flex-col gap-1.5">
            <Skeleton className="h-3.5 w-20" />
            <Skeleton className="h-2.5 w-12" />
          </div>
        </div>
        <Skeleton className="h-10 w-28 rounded-md" />
      </div>
      <div className="grid gap-3 p-4 md:grid-cols-2">
        <Skeleton className="h-32 rounded-2xl" />
        <Skeleton className="h-32 rounded-2xl" />
      </div>
    </section>
  )
}

// ============== 个人资料卡 ==============

function ProfileCard() {
  const { user, refresh } = useAuth()
  const [uploading, setUploading] = React.useState(false)
  const [savingName, setSavingName] = React.useState(false)
  if (!user) return null
  const name = user.nickname || user.username
  const initial = (name || "?").slice(0, 1).toUpperCase()

  const saveAvatar = async (file: File) => {
    setUploading(true)
    try {
      const url = await uploadAccountAvatar(file)
      await accountApi.updateProfile({ avatar: url })
      await refresh()
      toast.success("头像已更新")
    } catch (err) {
      toast.error(
        err instanceof ApiError
          ? err.message
          : err instanceof Error
            ? err.message
            : "头像更新失败",
      )
    } finally {
      setUploading(false)
    }
  }

  const saveNickname = async (nickname: string) => {
    setSavingName(true)
    try {
      await accountApi.updateProfile({ nickname })
      await refresh()
      toast.success("用户名已更新")
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "用户名更新失败")
      throw err
    } finally {
      setSavingName(false)
    }
  }

  return (
    <section className="relative flex flex-col overflow-hidden rounded-2xl bg-card">
      {/* 渐变底（与下方 blob、白色叠层同为 absolute inset-0，统一被 section clip）*/}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 bg-gradient-to-br from-rose-500/25 via-pink-500/15 to-orange-400/25"
      />

      {/* 光晕 blob */}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 overflow-hidden"
      >
        <div className="absolute -right-8 -top-10 size-40 rounded-full bg-rose-400/30 blur-3xl" />
        <div className="absolute -left-10 top-16 size-44 rounded-full bg-pink-300/25 blur-3xl" />
        <div className="absolute -right-12 bottom-0 size-44 rounded-full bg-orange-300/25 blur-3xl" />
        <div className="absolute -left-6 -bottom-12 size-36 rounded-full bg-amber-300/25 blur-3xl" />
      </div>

      {/* 高不透明白色叠层 */}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 bg-white/92 dark:bg-white/10"
      />

      {/* banner 留白（仅占位，让头像下压在该区域上） */}
      <div aria-hidden className="h-20" />

      {/* 头像 + 名字（压在 banner 下沿） */}
      <div className="relative flex flex-col gap-4 px-5 pb-5">
        <div className="-mt-10 flex items-end gap-3">
          <AvatarEditButton busy={uploading} onFile={(f) => void saveAvatar(f)}>
            <Avatar className="size-16">
              {user.avatar && (
                <AvatarImage
                  src={resolveFileUrl(user.avatar) ?? user.avatar}
                  alt={name}
                />
              )}
              <AvatarFallback className="bg-transparent text-lg text-foreground">
                {initial}
              </AvatarFallback>
            </Avatar>
          </AvatarEditButton>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5 pb-1 leading-tight">
            <NicknameEditor
              nickname={user.nickname ?? ""}
              username={user.username}
              busy={savingName}
              onSave={saveNickname}
              className="text-base font-semibold"
            />
            <span className="truncate text-xs text-muted-foreground">
              @{user.username}
            </span>
          </div>
        </div>

        {/* 信息列表 */}
        <dl className="grid grid-cols-1 gap-1.5">
          <InfoRow
            icon={<MailIcon className="size-4" />}
            tone="rose"
            label="邮箱"
            value={user.email || "—"}
          />
          {user.bili_uid && (
            <InfoRow
              icon={<IdCardIcon className="size-4" />}
              tone="violet"
              label="B站 UID"
              value={user.bili_uid}
            />
          )}
          <InfoRow
            icon={<AtSignIcon className="size-4" />}
            tone="sky"
            label="账号"
            value={user.username}
            hint="不可修改"
          />
        </dl>
      </div>
    </section>
  )
}

const TONE_MAP = {
  rose: "bg-rose-100 text-rose-600 dark:bg-rose-500/15 dark:text-rose-300",
  violet:
    "bg-violet-100 text-violet-600 dark:bg-violet-500/15 dark:text-violet-300",
  sky: "bg-sky-100 text-sky-600 dark:bg-sky-500/15 dark:text-sky-300",
  emerald:
    "bg-emerald-100 text-emerald-600 dark:bg-emerald-500/15 dark:text-emerald-300",
} as const

function InfoRow({
  icon,
  label,
  value,
  tone,
  hint,
}: {
  icon: React.ReactNode
  label: string
  value: React.ReactNode
  tone: keyof typeof TONE_MAP
  hint?: string
}) {
  return (
    <div className="flex items-center gap-3 rounded-xl px-2 py-2 transition-colors hover:bg-muted/40">
      <span
        className={cn(
          "grid size-9 shrink-0 place-items-center rounded-lg",
          TONE_MAP[tone],
        )}
      >
        {icon}
      </span>
      <div className="flex min-w-0 flex-1 flex-col leading-tight">
        <dt className="text-[11px] uppercase tracking-wider text-muted-foreground">
          {label}
        </dt>
        <dd className="truncate text-sm tabular-nums">{value}</dd>
      </div>
      {hint ? (
        <span className="shrink-0 text-[11px] text-muted-foreground">{hint}</span>
      ) : null}
    </div>
  )
}

// ============== 修改密码 ==============

function PasswordCard() {
  const { user, refresh } = useAuth()
  // 后端 user.password_set === false 表示从未设过密码（如 B 站自动注册）；
  // 此时无需校验旧密码。新用户尚未加载完时默认按"已设过密码"处理。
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
        // 首次设置时 old_password 留空，后端会跳过校验
        old_password: isFirstTime ? "" : oldPwd,
        new_password: newPwd,
      }),
    onSuccess: () => {
      toast.success(
        isFirstTime ? "密码已设置，下次登录可使用新密码" : "密码已更新，下次登录请使用新密码",
      )
      setOldPwd("")
      setNewPwd("")
      setConfirmPwd("")
      // 刷新 useAuth 中的本地 user，确保 password_set 立即更新
      void refresh()
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "修改失败")
    },
  })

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

  const title = isFirstTime ? "设置登录密码" : "修改密码"
  const subtitle = isFirstTime
    ? "B 站登录账号尚未设置密码，设置后可使用账号密码登录"
    : "旧密码 + 新密码两次确认"
  const submitLabel = mu.isPending
    ? "提交中"
    : isFirstTime
      ? "设置密码"
      : "更新密码"

  return (
    <section className="flex flex-col gap-3 rounded-2xl border bg-card p-5">
      <div className="flex items-center gap-2">
        <span className="grid size-8 place-items-center rounded-full bg-primary/10 text-primary">
          <KeyRoundIcon className="size-4" />
        </span>
        <div className="flex flex-col leading-tight">
          <h2 className="text-sm font-semibold">{title}</h2>
          <span className="text-[11px] text-muted-foreground">{subtitle}</span>
        </div>
      </div>

      <form onSubmit={submit} className="flex flex-col gap-3">
        {!isFirstTime && (
          <Field label="原密码">
            <PasswordInput
              value={oldPwd}
              onChange={setOldPwd}
              visible={showOld}
              onToggleVisible={() => setShowOld((v) => !v)}
              autoComplete="current-password"
              placeholder="请输入原密码"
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
          />
          <div
            className={cn(
              "grid overflow-hidden transition-[grid-template-rows,opacity] duration-200",
              newPwd ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
            )}
          >
            <div className="min-h-0">
              <div className="mt-1.5 flex items-center gap-2">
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
          />
          <span
            role={mismatch ? "alert" : undefined}
            aria-live="polite"
            className={cn(
              "text-[11px] text-rose-600 transition-opacity duration-150 dark:text-rose-400",
              mismatch ? "opacity-100" : "pointer-events-none h-0 opacity-0",
            )}
          >
            {mismatch ? "两次输入不一致" : ""}
          </span>
        </Field>

        <Button
          type="submit"
          disabled={mu.isPending}
          className="mt-1 h-10 self-start px-5"
        >
          {mu.isPending ? (
            <Loader2Icon className="animate-spin" />
          ) : (
            <ShieldCheckIcon />
          )}
          {submitLabel}
        </Button>
      </form>
    </section>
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
      <Label className="text-xs font-medium text-muted-foreground">
        {label}
      </Label>
      {children}
    </div>
  )
}

// ============== 收货地址管理 ==============

function AddressManager() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const [editing, setEditing] = React.useState<UserAddress | null>(null)
  const [formOpen, setFormOpen] = React.useState(false)

  const listQuery = useQuery({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
  })
  const labelsQuery = useQuery({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
  })
  const labelById = React.useMemo(() => {
    const m = new Map<number, UserAddressLabel>()
    for (const l of labelsQuery.data ?? []) m.set(l.id, l)
    return m
  }, [labelsQuery.data])

  const setDefaultMu = useMutation({
    mutationFn: (id: number) => addressApi.setDefault(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已设为默认地址")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })
  const removeMu = useMutation({
    mutationFn: (id: number) => addressApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })

  const list = listQuery.data ?? []

  const openCreate = () => {
    setEditing(null)
    setFormOpen(true)
  }
  const openEdit = (a: UserAddress) => {
    setEditing(a)
    setFormOpen(true)
  }
  const closeForm = () => {
    setFormOpen(false)
    setEditing(null)
  }

  const handleRemove = async (a: UserAddress) => {
    const ok = await ask({
      title: "删除地址",
      description: `确认删除「${a.recipient_name} · ${a.detail || a.raw_address}」？`,
      confirmText: "删除",
      tone: "destructive",
    })
    if (ok) removeMu.mutate(a.id)
  }

  return (
    <section className="rounded-2xl border bg-card">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b px-4 md:px-5 py-3.5">
        <div className="flex items-center gap-2">
          <span className="grid size-8 place-items-center rounded-full bg-primary/10 text-primary">
            <MapPinIcon className="size-4" />
          </span>
          <div className="flex flex-col leading-tight">
            <h2 className="text-sm font-semibold">收货地址</h2>
            <span className="text-[11px] text-muted-foreground">
              共 {list.length} 个
            </span>
          </div>
        </div>
        <Button onClick={openCreate} className="h-10 px-4">
          <PlusIcon /> 新增地址
        </Button>
      </div>

      <div className="grid gap-3 p-4 md:grid-cols-2">
        {listQuery.isLoading ? (
          <>
            <Skeleton className="h-32 rounded-2xl" />
            <Skeleton className="h-32 rounded-2xl" />
          </>
        ) : list.length === 0 ? (
          <button
            type="button"
            onClick={openCreate}
            className="col-span-full flex flex-col items-center gap-2 rounded-2xl border-2 border-dashed bg-muted/20 px-6 py-12 text-sm text-muted-foreground transition-colors hover:bg-muted/40 hover:text-foreground"
          >
            <PlusIcon className="size-5" />
            还没有收货地址，点击添加一个
          </button>
        ) : (
          list.map((a, i) => {
            const lbl = a.label_id ? labelById.get(a.label_id) : null
            return (
              <article
                key={a.id}
                style={{ animationDelay: `${Math.min(i, 8) * 40}ms` }}
                className={cn(
                  "group relative flex flex-col gap-2 rounded-2xl p-4",
                  "motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-1 motion-safe:duration-300",
                  a.is_default
                    ? "bg-[#fafafa] dark:bg-white/5"
                    : "border bg-background",
                )}
              >
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-semibold">
                    {a.recipient_name}
                  </span>
                  <span className="text-xs tabular-nums text-muted-foreground">
                    {a.phone}
                  </span>
                  {a.is_default && (
                    <Badge className="border-transparent bg-primary/10 text-primary hover:bg-primary/15">
                      <StarIcon className="size-3 fill-current" />
                      默认
                    </Badge>
                  )}
                  {lbl && (
                    <span
                      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium"
                      style={{
                        backgroundColor: `${lbl.color}1f`,
                        color: lbl.color,
                      }}
                    >
                      <span
                        className="size-1.5 rounded-full ring-1 ring-inset ring-black/10"
                        style={{ backgroundColor: lbl.color }}
                      />
                      {lbl.name}
                    </span>
                  )}
                </div>
                <p className="text-sm text-muted-foreground">
                  {[a.province, a.city, a.district, a.street, a.detail]
                    .filter(Boolean)
                    .join(" ")}
                </p>
                <div className="mt-1 flex flex-wrap gap-1 border-t pt-2.5">
                  {!a.is_default && (
                    <Button
                      variant="ghost"
                      className="h-9 px-3 text-xs"
                      onClick={() => setDefaultMu.mutate(a.id)}
                      disabled={setDefaultMu.isPending}
                    >
                      <CheckIcon /> 设为默认
                    </Button>
                  )}
                  <Button
                    variant="ghost"
                    className="h-9 px-3 text-xs"
                    onClick={() => openEdit(a)}
                  >
                    <PencilIcon /> 编辑
                  </Button>
                  <Button
                    variant="ghost"
                    className="h-9 px-3 text-xs text-rose-600 hover:bg-rose-50 hover:text-rose-700 dark:hover:bg-rose-500/10"
                    onClick={() => void handleRemove(a)}
                  >
                    <Trash2Icon /> 删除
                  </Button>
                </div>
              </article>
            )
          })
        )}
      </div>

      <AddressFormDialog
        open={formOpen}
        editing={editing}
        onOpenChange={(o) => {
          if (!o) closeForm()
        }}
      />
    </section>
  )
}

// ============== 地址表单 Dialog ==============

function AddressFormDialog({
  open,
  editing,
  onOpenChange,
}: {
  open: boolean
  editing: UserAddress | null
  onOpenChange: (o: boolean) => void
}) {
  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0" />
        <DialogPrimitive.Content
          className={cn(
            "fixed top-1/2 left-1/2 z-50 flex w-[min(calc(100%-2rem),560px)] max-h-[88dvh] -translate-x-1/2 -translate-y-1/2 flex-col",
            "rounded-2xl border bg-background shadow-[0_8px_32px_-12px_rgba(0,0,0,0.3),0_2px_8px_-3px_rgba(0,0,0,0.05)]",
            // 进 250ms / 出 150ms，符合 transitions-dev modal 规则（exit-faster-than-enter）
            "data-[state=open]:animate-in data-[state=open]:duration-[250ms] data-[state=open]:fade-in-0 data-[state=open]:zoom-in-95",
            "data-[state=closed]:animate-out data-[state=closed]:duration-150 data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-95",
          )}
        >
          <div className="flex items-center justify-between border-b px-5 py-3">
            <DialogPrimitive.Title className="text-base font-medium">
              {editing ? "编辑地址" : "新增地址"}
            </DialogPrimitive.Title>
            <DialogPrimitive.Close asChild>
              <Button variant="ghost" size="icon" className="size-8">
                <XIcon />
              </Button>
            </DialogPrimitive.Close>
          </div>
          <div className="flex-1 overflow-y-auto px-5 py-4">
            {open && (
              <AddressForm
                initial={editing}
                onSaved={() => onOpenChange(false)}
                onCancel={() => onOpenChange(false)}
              />
            )}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
