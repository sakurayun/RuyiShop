import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronDownIcon,
  GiftIcon,
  BanIcon,
  InfinityIcon,
  Loader2Icon,
  RotateCcwIcon,
  SearchIcon,
  Undo2Icon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog"
import { Field, FieldDescription, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { useConfirm } from "~/components/confirm-dialog"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import {
  appEntitlementApi,
  type AppEntitlementRow,
  type AppGrantRefType,
  type AppGrantRow,
  type AppGrantUser,
} from "~/lib/api/mall"
import dayjs from "~/lib/dayjs"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

const PAGE_SIZE = 20

/** 常用时长；和商品规格的月卡 / 年卡保持一致。 */
const PRESETS: { label: string; days: number; hours: number; permanent?: boolean }[] = [
  { label: "1 天", days: 1, hours: 0 },
  { label: "7 天", days: 7, hours: 0 },
  { label: "月卡 30 天", days: 30, hours: 0 },
  { label: "年卡 365 天", days: 365, hours: 0 },
  { label: "永久", days: 0, hours: 0, permanent: true },
]

const REF_LABEL: Record<AppGrantRefType, string> = {
  order: "订单",
  grant_all: "默认发放",
  manual: "手动发放",
  legacy: "历史订单",
  invite: "邀请奖励",
  invitee: "受邀奖励",
  redeem_code: "兑换码",
}

function userName(u: AppGrantUser) {
  return u.nickname || u.username || `#${u.id}`
}

function formatTime(t?: string | null) {
  return t ? dayjs(t).format("YYYY-MM-DD HH:mm") : "—"
}

/** 秒数 → 「30 天」「1 天 12 小时」「5 小时」 */
function formatDuration(seconds: number) {
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  if (days && hours) return `${days} 天 ${hours} 小时`
  if (days) return `${days} 天`
  if (hours) return `${hours} 小时`
  return `${Math.max(1, Math.round(seconds / 60))} 分钟`
}

function remainingText(expiresAt: string) {
  const ms = dayjs(expiresAt).diff(dayjs())
  if (ms <= 0) return null
  return `剩余 ${formatDuration(Math.floor(ms / 1000))}`
}

function UserAvatar({ user, className }: { user: AppGrantUser; className?: string }) {
  const src = resolveFileUrl(user.avatar)
  const name = userName(user)
  return (
    <Avatar className={cn("size-8 shrink-0", className)}>
      {src ? <AvatarImage src={src} alt={name} /> : null}
      <AvatarFallback className="text-xs">{name.slice(0, 1).toUpperCase()}</AvatarFallback>
    </Avatar>
  )
}

function StatusBadge({
  row,
}: {
  row: Pick<AppEntitlementRow, "permanent" | "active" | "expires_at" | "grant_count" | "suspended_count">
}) {
  if (row.grant_count === 0) {
    return row.suspended_count > 0 ? (
      <Badge variant="destructive">已撤销</Badge>
    ) : (
      <Badge variant="outline">未授权</Badge>
    )
  }
  if (row.permanent && row.active) {
    return (
      <Badge>
        <InfinityIcon data-icon="inline-start" />
        永久
      </Badge>
    )
  }
  if (row.active && row.expires_at) {
    return <Badge variant="secondary">{remainingText(row.expires_at) ?? "有效"}</Badge>
  }
  return <Badge variant="destructive">已过期</Badge>
}

export function MallProductAppGrantsPanel({ productID }: { productID: number }) {
  const [keyword, setKeyword] = React.useState("")
  const deferredKeyword = React.useDeferredValue(keyword.trim())
  const [page, setPage] = React.useState(1)
  const [openUserID, setOpenUserID] = React.useState<number | null>(null)
  const [dialogUser, setDialogUser] = React.useState<AppGrantUser | null | undefined>(undefined)

  React.useEffect(() => setPage(1), [deferredKeyword])

  const query = useQuery({
    queryKey: queryKeys.content.appEntitlements(productID, { q: deferredKeyword, page }),
    queryFn: () =>
      appEntitlementApi.list(productID, { q: deferredKeyword || undefined, page, size: PAGE_SIZE }),
    placeholderData: (prev) => prev,
  })

  const total = query.data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-lg font-semibold tracking-tight text-balance">授权发放</h2>
          <p className="text-muted-foreground mt-1 text-sm text-pretty">
            给指定用户手动发放本应用的授权时长，不创建订单、不扣库存。发放的时长会接在该用户现有授权之后累加；客户端下次同步授权时生效。
            在「流水」里可以撤销用户通过下单获得的授权（订单本身不变），撤销后随时可以恢复。
          </p>
        </div>
        <Button
          type="button"
          className="min-h-10 shrink-0 active:scale-[0.96]"
          onClick={() => setDialogUser(null)}
        >
          <GiftIcon />
          发放授权
        </Button>
      </div>

      <div className="relative mb-3">
        <SearchIcon className="text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2" />
        <Input
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder="搜索任意用户：ID / 用户名 / 昵称 / 手机号"
          className="pl-9"
          aria-label="搜索用户"
        />
      </div>
      {deferredKeyword ? (
        <p className="text-muted-foreground -mt-1 mb-3 text-xs text-pretty">
          正在全部用户中搜索，还没有授权的用户也会列出，可直接发放。
        </p>
      ) : null}

      {query.isPending ? (
        <div className="flex flex-col gap-2">
          <Skeleton className="h-14 w-full rounded-xl" />
          <Skeleton className="h-14 w-full rounded-xl" />
        </div>
      ) : query.isError ? (
        <p className="text-destructive py-6 text-center text-sm">
          {query.error instanceof ApiError ? query.error.message : "无法加载授权用户"}
        </p>
      ) : (query.data?.items.length ?? 0) === 0 ? (
        <p className="text-muted-foreground rounded-xl bg-muted/60 py-8 text-center text-sm">
          {deferredKeyword ? "没有找到匹配的用户" : "还没有用户获得本应用的授权"}
        </p>
      ) : (
        <ul className="flex flex-col divide-y rounded-xl border">
          {query.data!.items.map((row) => (
            <EntitlementItem
              key={row.user.id}
              productID={productID}
              row={row}
              open={openUserID === row.user.id}
              onToggle={() => setOpenUserID((v) => (v === row.user.id ? null : row.user.id))}
              onExtend={() => setDialogUser(row.user)}
            />
          ))}
        </ul>
      )}

      {total > PAGE_SIZE ? (
        <div className="text-muted-foreground mt-3 flex items-center justify-between text-sm">
          <span className="tabular-nums">
            共 {total} 人 · 第 {page} / {pages} 页
          </span>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
              上一页
            </Button>
            <Button variant="outline" size="sm" disabled={page >= pages} onClick={() => setPage((p) => p + 1)}>
              下一页
            </Button>
          </div>
        </div>
      ) : null}

      <GrantDialog
        productID={productID}
        open={dialogUser !== undefined}
        initialUser={dialogUser ?? null}
        onClose={() => setDialogUser(undefined)}
        onGranted={(row) => setOpenUserID(row.user.id)}
      />
    </Card>
  )
}

function EntitlementItem({
  productID,
  row,
  open,
  onToggle,
  onExtend,
}: {
  productID: number
  row: AppEntitlementRow
  open: boolean
  onToggle: () => void
  onExtend: () => void
}) {
  const hasGrants = row.grant_count > 0 || row.suspended_count > 0
  return (
    <li className="flex flex-col">
      <div className="flex flex-wrap items-center gap-3 px-3 py-3 sm:flex-nowrap">
        <UserAvatar user={row.user} />
        <div className="min-w-0 flex-1 leading-tight">
          <div className="truncate text-sm font-medium">{userName(row.user)}</div>
          <div className="text-muted-foreground truncate text-xs tabular-nums">
            @{row.user.username} · ID {row.user.id}
          </div>
        </div>
        <div className="flex flex-col items-end gap-1 text-right">
          <StatusBadge row={row} />
          <span className="text-muted-foreground text-xs tabular-nums">
            {row.grant_count === 0
              ? row.suspended_count > 0
                ? `订单授权已撤销 ${row.suspended_count} 笔，可在流水中恢复`
                : "尚未获得本应用授权"
              : row.permanent
                ? "永久有效"
                : `到期 ${formatTime(row.expires_at)}`}
          </span>
          {row.grant_count > 0 && row.suspended_count > 0 ? (
            <span className="text-destructive text-xs tabular-nums">已撤销 {row.suspended_count} 笔订单授权</span>
          ) : null}
        </div>
        <div className="flex shrink-0 gap-2">
          <Button
            variant={row.grant_count === 0 ? "default" : "outline"}
            size="sm"
            onClick={onExtend}
            className="active:scale-[0.96]"
          >
            <GiftIcon data-icon="inline-start" />
            {row.grant_count === 0 ? "发放" : "续期"}
          </Button>
          {hasGrants ? (
            <Button
              variant="ghost"
              size="sm"
              onClick={onToggle}
              aria-expanded={open}
              className="active:scale-[0.96]"
            >
              流水
              <ChevronDownIcon
                data-icon="inline-end"
                className={cn("transition-transform", open && "rotate-180")}
              />
            </Button>
          ) : null}
        </div>
      </div>
      {open && hasGrants ? <GrantHistory productID={productID} userID={row.user.id} /> : null}
    </li>
  )
}

function GrantHistory({ productID, userID }: { productID: number; userID: number }) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const query = useQuery({
    queryKey: queryKeys.content.appGrants(productID, userID),
    queryFn: () => appEntitlementApi.grants(productID, userID),
  })

  const [suspending, setSuspending] = React.useState<AppGrantRow | null>(null)
  const refresh = () => {
    qc.invalidateQueries({ queryKey: queryKeys.content.appEntitlementsAll(productID) })
    qc.invalidateQueries({ queryKey: queryKeys.content.appGrants(productID, userID) })
  }
  const revoke = useMutation({
    mutationFn: (grantID: number) => appEntitlementApi.revoke(productID, grantID),
    onSuccess: () => {
      toast.success("已收回")
      refresh()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "收回失败"),
  })
  const restore = useMutation({
    mutationFn: (grantID: number) => appEntitlementApi.restore(productID, grantID),
    onSuccess: () => {
      toast.success("已恢复")
      refresh()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "恢复失败"),
  })

  const onRestore = async (g: AppGrantRow) => {
    const ok = await ask({
      title: `恢复这笔订单授权（${g.permanent ? "永久" : formatDuration(g.seconds)}）？`,
      description: g.revoked_at
        ? "这笔订单已经关闭：恢复后要等订单重新打开才会生效。"
        : "恢复后按原来的生效时间重新计入有效期，客户端下次同步授权时生效。",
      confirmText: "恢复",
    })
    if (ok) restore.mutate(g.id)
  }

  const onRevoke = async (g: AppGrantRow) => {
    const ok = await ask({
      title: `收回这笔授权（${g.permanent ? "永久" : formatDuration(g.seconds)}）？`,
      description: "收回后按剩余入账重新计算有效期，客户端下次同步授权时生效。收回记录会保留在流水里。",
      tone: "destructive",
      confirmText: "收回",
    })
    if (ok) revoke.mutate(g.id)
  }

  if (query.isPending) {
    return <Skeleton className="mx-3 mb-3 h-16 rounded-xl" />
  }
  if (query.isError) {
    return <p className="text-destructive px-3 pb-3 text-sm">无法加载流水</p>
  }
  return (
    <ul className="mx-3 mb-3 flex flex-col gap-1.5 rounded-xl bg-muted/50 p-2">
      {query.data!.map((g) => {
        const suspended = !!g.suspended_at
        const revoked = !!g.revoked_at || suspended
        const fromOrder = g.ref_type === "order" || g.ref_type === "legacy"
        return (
          <li
            key={g.id}
            className={cn(
              "flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg bg-background px-3 py-2 text-sm",
              revoked && "opacity-60"
            )}
          >
            <Badge variant={g.ref_type === "manual" ? "default" : "outline"}>{REF_LABEL[g.ref_type] ?? g.ref_type}</Badge>
            <span className={cn("font-medium tabular-nums", revoked && "line-through")}>
              {g.permanent ? "永久" : `+${formatDuration(g.seconds)}`}
            </span>
            <span className="text-muted-foreground text-xs tabular-nums">生效 {formatTime(g.effective_at)}</span>
            {g.order_code ? (
              <span className="text-muted-foreground font-mono text-xs">{g.order_code}</span>
            ) : null}
            {g.operator ? (
              <span className="text-muted-foreground text-xs">操作人 {userName(g.operator)}</span>
            ) : null}
            {g.note ? <span className="text-muted-foreground min-w-0 truncate text-xs">「{g.note}」</span> : null}
            <span className="ml-auto flex items-center gap-2">
              {suspended ? (
                <>
                  <span className="text-destructive text-xs tabular-nums">
                    已于 {formatTime(g.suspended_at)} 撤销
                    {g.suspended_by ? ` · ${userName(g.suspended_by)}` : ""}
                    {g.suspend_note ? ` ·「${g.suspend_note}」` : ""}
                    {g.revoked_at ? " · 订单已关闭" : ""}
                  </span>
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={restore.isPending}
                    onClick={() => onRestore(g)}
                    className="h-7 active:scale-[0.96]"
                  >
                    <RotateCcwIcon data-icon="inline-start" />
                    恢复
                  </Button>
                </>
              ) : revoked ? (
                <span className="text-muted-foreground text-xs tabular-nums">
                  {fromOrder ? "订单已关闭，" : ""}已于 {formatTime(g.revoked_at)} 收回
                </span>
              ) : fromOrder ? (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => setSuspending(g)}
                  className="text-destructive h-7 active:scale-[0.96]"
                >
                  <BanIcon data-icon="inline-start" />
                  撤销
                </Button>
              ) : g.ref_type === "manual" ? (
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={revoke.isPending}
                  onClick={() => onRevoke(g)}
                  className="text-destructive h-7 active:scale-[0.96]"
                >
                  <Undo2Icon data-icon="inline-start" />
                  收回
                </Button>
              ) : null}
            </span>
          </li>
        )
      })}
      <SuspendDialog
        productID={productID}
        grant={suspending}
        onClose={() => setSuspending(null)}
        onDone={refresh}
      />
    </ul>
  )
}

/** 撤销一笔订单授权：可填写原因（只在后台流水里显示），撤销后随时可以恢复。 */
function SuspendDialog({
  productID,
  grant,
  onClose,
  onDone,
}: {
  productID: number
  grant: AppGrantRow | null
  onClose: () => void
  onDone: () => void
}) {
  const [note, setNote] = React.useState("")
  React.useEffect(() => {
    if (grant) setNote("")
  }, [grant])
  const suspend = useMutation({
    mutationFn: () => appEntitlementApi.suspend(productID, grant!.id, note.trim()),
    onSuccess: () => {
      toast.success("已撤销，可随时恢复")
      onDone()
      onClose()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "撤销失败"),
  })
  return (
    <Dialog open={grant !== null} onOpenChange={(v) => (!v && !suspend.isPending ? onClose() : undefined)}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            撤销这笔订单授权（{grant ? (grant.permanent ? "永久" : formatDuration(grant.seconds)) : ""}）？
          </DialogTitle>
          <DialogDescription className="text-pretty">
            {grant?.order_code ? `订单 ${grant.order_code}。` : ""}
            撤销后这笔时长不再计入用户的有效期，客户端下次同步授权时生效；订单本身不会关闭或退款。之后可以在流水里随时恢复。
          </DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor="suspend-note">撤销原因（可选）</FieldLabel>
          <Input
            id="suspend-note"
            value={note}
            maxLength={200}
            onChange={(e) => setNote(e.target.value)}
            placeholder="例如：B 站已退款、违规转卖账号"
          />
          <FieldDescription>只在后台流水里显示，用户看不到。</FieldDescription>
        </Field>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={suspend.isPending}>
            取消
          </Button>
          <Button variant="destructive" onClick={() => suspend.mutate()} disabled={suspend.isPending}>
            {suspend.isPending ? <Loader2Icon className="animate-spin" data-icon="inline-start" /> : null}
            撤销授权
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function GrantDialog({
  productID,
  open,
  initialUser,
  onClose,
  onGranted,
}: {
  productID: number
  open: boolean
  initialUser: AppGrantUser | null
  onClose: () => void
  onGranted: (row: AppEntitlementRow) => void
}) {
  const qc = useQueryClient()
  const [user, setUser] = React.useState<AppGrantUser | null>(null)
  const [search, setSearch] = React.useState("")
  const deferredSearch = React.useDeferredValue(search.trim())
  const [permanent, setPermanent] = React.useState(false)
  const [days, setDays] = React.useState("30")
  const [hours, setHours] = React.useState("0")
  const [note, setNote] = React.useState("")

  React.useEffect(() => {
    if (!open) return
    setUser(initialUser)
    setSearch("")
    setPermanent(false)
    setDays("30")
    setHours("0")
    setNote("")
  }, [open, initialUser])

  const canSearch = deferredSearch.length >= 1
  const users = useQuery({
    queryKey: queryKeys.content.appGrantUsers(productID, deferredSearch),
    queryFn: () => appEntitlementApi.searchUsers(productID, deferredSearch),
    enabled: open && !user && canSearch,
    placeholderData: (prev) => prev,
  })

  const d = Number.parseInt(days || "0", 10)
  const h = Number.parseInt(hours || "0", 10)
  const validDuration = permanent || (Number.isFinite(d) && Number.isFinite(h) && d >= 0 && h >= 0 && d * 24 + h > 0)
  const durationLabel = permanent ? "永久" : validDuration ? formatDuration(d * 86400 + h * 3600) : "—"

  const grant = useMutation({
    mutationFn: () =>
      appEntitlementApi.grant(productID, {
        user_id: user!.id,
        permanent,
        days: permanent ? 0 : d,
        hours: permanent ? 0 : h,
        note: note.trim() || undefined,
      }),
    onSuccess: (row) => {
      toast.success(
        `已为 ${userName(row.user)} 发放 ${durationLabel}` +
          (row.permanent ? "，当前为永久授权" : row.expires_at ? `，有效期至 ${formatTime(row.expires_at)}` : "")
      )
      qc.invalidateQueries({ queryKey: queryKeys.content.appEntitlementsAll(productID) })
      qc.invalidateQueries({ queryKey: queryKeys.content.appGrants(productID, row.user.id) })
      onGranted(row)
      onClose()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "发放失败"),
  })

  const applyPreset = (p: (typeof PRESETS)[number]) => {
    setPermanent(!!p.permanent)
    if (!p.permanent) {
      setDays(String(p.days))
      setHours(String(p.hours))
    }
  }
  const presetActive = (p: (typeof PRESETS)[number]) =>
    p.permanent ? permanent : !permanent && d === p.days && h === p.hours

  return (
    <Dialog open={open} onOpenChange={(v) => (!v ? onClose() : undefined)}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>发放授权</DialogTitle>
          <DialogDescription>
            手动给用户增加本应用的授权时长。时长接在该用户现有授权之后累加；已过期的从现在开始计算。
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-5">
          <Field>
            <FieldLabel>发放对象</FieldLabel>
            {user ? (
              <div className="flex items-center gap-3 rounded-xl border px-3 py-2">
                <UserAvatar user={user} />
                <div className="min-w-0 flex-1 leading-tight">
                  <div className="truncate text-sm font-medium">{userName(user)}</div>
                  <div className="text-muted-foreground truncate text-xs tabular-nums">
                    @{user.username} · ID {user.id}
                  </div>
                </div>
                <Button
                  variant="ghost"
                  size="icon"
                  onClick={() => setUser(null)}
                  aria-label="重新选择用户"
                  className="shrink-0"
                >
                  <XIcon />
                </Button>
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                <div className="relative">
                  <SearchIcon className="text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2" />
                  <Input
                    autoFocus
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder="搜索任意用户：ID / 用户名 / 昵称 / 手机号"
                    className="pl-9"
                    aria-label="搜索用户"
                  />
                </div>
                {canSearch ? (
                  <ul className="max-h-56 overflow-y-auto rounded-xl border">
                    {users.isPending ? (
                      <li className="text-muted-foreground flex items-center gap-2 px-3 py-3 text-sm">
                        <Loader2Icon className="size-4 animate-spin" />
                        搜索中…
                      </li>
                    ) : (users.data?.length ?? 0) === 0 ? (
                      <li className="text-muted-foreground px-3 py-3 text-sm">没有找到用户</li>
                    ) : (
                      users.data!.map((u) => (
                        <li key={u.id}>
                          <button
                            type="button"
                            onClick={() => setUser(u)}
                            className="hover:bg-accent/50 flex w-full items-center gap-3 px-3 py-2 text-left transition-colors"
                          >
                            <UserAvatar user={u} className="size-7" />
                            <div className="min-w-0 flex-1 leading-tight">
                              <div className="truncate text-sm font-medium">{userName(u)}</div>
                              <div className="text-muted-foreground truncate text-xs tabular-nums">
                                @{u.username} · ID {u.id}
                              </div>
                            </div>
                          </button>
                        </li>
                      ))
                    )}
                  </ul>
                ) : null}
              </div>
            )}
          </Field>

          <Field>
            <FieldLabel>时长</FieldLabel>
            <div className="flex flex-wrap gap-2">
              {PRESETS.map((p) => (
                <Button
                  key={p.label}
                  type="button"
                  size="sm"
                  variant={presetActive(p) ? "default" : "outline"}
                  onClick={() => applyPreset(p)}
                  className="active:scale-[0.96]"
                >
                  {p.label}
                </Button>
              ))}
            </div>
            {permanent ? null : (
              <div className="mt-2 flex items-center gap-2">
                <Input
                  type="number"
                  min={0}
                  inputMode="numeric"
                  value={days}
                  onChange={(e) => setDays(e.target.value)}
                  className="w-24"
                  aria-label="天数"
                />
                <span className="text-muted-foreground text-sm">天</span>
                <Input
                  type="number"
                  min={0}
                  inputMode="numeric"
                  value={hours}
                  onChange={(e) => setHours(e.target.value)}
                  className="w-24"
                  aria-label="小时数"
                />
                <span className="text-muted-foreground text-sm">小时</span>
              </div>
            )}
            <FieldDescription>
              {permanent ? "永久授权会让该用户的授权一直有效，收回这笔后恢复按其余入账计算。" : "单次最长 100 年。"}
            </FieldDescription>
          </Field>

          <Field>
            <FieldLabel htmlFor={`grant-note-${productID}`}>备注（可选）</FieldLabel>
            <Input
              id={`grant-note-${productID}`}
              value={note}
              maxLength={200}
              onChange={(e) => setNote(e.target.value)}
              placeholder="例如：测试账号、活动赠送、售后补偿"
            />
          </Field>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            取消
          </Button>
          <Button
            disabled={!user || !validDuration || grant.isPending}
            onClick={() => grant.mutate()}
            className="active:scale-[0.96]"
          >
            {grant.isPending ? <Loader2Icon data-icon="inline-start" className="animate-spin" /> : <GiftIcon data-icon="inline-start" />}
            {user ? `发放 ${durationLabel}` : "发放"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
