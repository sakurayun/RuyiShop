import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "react-router"
import { GiftIcon, InfinityIcon, Loader2Icon, SearchIcon, Undo2Icon, XIcon } from "lucide-react"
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
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import {
  GIFT_STATUS_LABEL,
  productGiftApi,
  skuApi,
  type GiftUser,
  type ProductGift,
} from "~/lib/api/mall"
import dayjs from "~/lib/dayjs"
import { cn } from "~/lib/utils"

/**
 * 商品赠送：店铺所有者 / 管理员（本店商品）与超管把这个商品直接送给某个用户——永久或按时长；
 * 每次赠送生成一笔标注为「赠送」的零元订单。撤销后订单关闭、不再算已购买（应用授权收回）；
 * 按时长赠送到期后自动收回。实体商品只能永久赠送，发往收件人的默认收货地址。
 */

const PRESETS: { label: string; days: number; hours: number; permanent?: boolean }[] = [
  { label: "1 天", days: 1, hours: 0 },
  { label: "7 天", days: 7, hours: 0 },
  { label: "30 天", days: 30, hours: 0 },
  { label: "365 天", days: 365, hours: 0 },
  { label: "永久", days: 0, hours: 0, permanent: true },
]

const giftKeys = {
  list: (productID: number) => ["product-gifts", productID] as const,
  users: (productID: number, q: string) => ["product-gift-users", productID, q] as const,
}

function userName(u: GiftUser) {
  return u.nickname || u.username || `#${u.id}`
}

function formatTime(t?: string | null) {
  return t ? dayjs(t).format("YYYY-MM-DD HH:mm") : "—"
}

function formatDuration(seconds: number) {
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  if (days && hours) return `${days} 天 ${hours} 小时`
  if (days) return `${days} 天`
  return `${hours} 小时`
}

function UserAvatar({ user, className }: { user: GiftUser; className?: string }) {
  const src = resolveFileUrl(user.avatar)
  const name = userName(user)
  return (
    <Avatar className={cn("size-8 shrink-0", className)}>
      {src ? <AvatarImage src={src} alt={name} /> : null}
      <AvatarFallback className="text-xs">{name.slice(0, 1).toUpperCase()}</AvatarFallback>
    </Avatar>
  )
}

function StatusBadge({ gift }: { gift: ProductGift }) {
  if (gift.status === "revoked") return <Badge variant="destructive">已撤销</Badge>
  if (gift.status === "expired") return <Badge variant="outline">已到期</Badge>
  if (gift.permanent)
    return (
      <Badge>
        <InfinityIcon data-icon="inline-start" />
        永久
      </Badge>
    )
  return <Badge variant="secondary">到期 {formatTime(gift.expires_at)}</Badge>
}

export function MallProductGiftPanel({
  productID,
  physical,
}: {
  productID: number
  physical: boolean
}) {
  const [giving, setGiving] = React.useState(false)
  const [revoking, setRevoking] = React.useState<ProductGift | null>(null)
  const list = useQuery({
    queryKey: giftKeys.list(productID),
    queryFn: () => productGiftApi.list(productID),
  })
  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <h3 className="font-medium">赠送</h3>
          <p className="mt-1 max-w-2xl text-sm text-pretty text-muted-foreground">
            把这个商品直接送给某个用户：每次赠送都会生成一笔标注为「赠送」的零元订单，收件人在「我的订单」里看到它并正常使用。
            可以永久赠送或按时长赠送（到期自动收回）；撤销后订单关闭，不再算作已购买。
            {physical ? "实体商品只能永久赠送，会发往收件人的默认收货地址。" : ""}
          </p>
        </div>
        <Button onClick={() => setGiving(true)} className="shrink-0">
          <GiftIcon /> 赠送给用户
        </Button>
      </div>
      {list.isPending ? (
        <Skeleton className="h-24 w-full" />
      ) : list.error ? (
        <p className="text-sm text-destructive">加载失败：{list.error.message}</p>
      ) : list.data.length === 0 ? (
        <p className="rounded-xl border border-dashed px-4 py-8 text-center text-sm text-muted-foreground">
          还没有赠送记录。
        </p>
      ) : (
        <ul className="divide-y rounded-xl border">
          {list.data.map((g) => (
            <li key={g.id} className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center">
              <div className="flex min-w-0 flex-1 items-center gap-3">
                <UserAvatar user={g.recipient} />
                <div className="min-w-0 leading-tight">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="truncate text-sm font-medium">{userName(g.recipient)}</span>
                    <StatusBadge gift={g} />
                  </div>
                  <div className="mt-1 text-xs text-muted-foreground tabular-nums">
                    {g.permanent ? "永久" : formatDuration(g.duration_seconds)}
                    {g.sku_spec_text ? ` · ${g.sku_spec_text}` : ""} · {formatTime(g.created_at)} 由{" "}
                    {g.granter ? userName(g.granter) : `#${g.granted_by}`} 赠送 · 订单{" "}
                    <Link to={`/owner/mall/orders/${g.order_code}`} className="underline-offset-4 hover:underline">
                      {g.order_code}
                    </Link>
                  </div>
                  {g.note ? <div className="mt-1 text-xs text-muted-foreground">备注：{g.note}</div> : null}
                  {g.status !== "active" ? (
                    <div className="mt-1 text-xs text-muted-foreground">
                      {GIFT_STATUS_LABEL[g.status]}于 {formatTime(g.revoked_at)}
                      {g.status === "revoked" && g.revoker ? `（${userName(g.revoker)}）` : ""}
                      {g.revoke_reason && g.status === "revoked" ? `：${g.revoke_reason}` : ""}
                    </div>
                  ) : null}
                </div>
              </div>
              {g.status === "active" ? (
                <Button variant="outline" size="sm" className="shrink-0 text-destructive" onClick={() => setRevoking(g)}>
                  <Undo2Icon /> 撤销赠送
                </Button>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      <GiftDialog productID={productID} physical={physical} open={giving} onClose={() => setGiving(false)} />
      <RevokeDialog productID={productID} gift={revoking} onClose={() => setRevoking(null)} />
    </Card>
  )
}

function GiftDialog({
  productID,
  physical,
  open,
  onClose,
}: {
  productID: number
  physical: boolean
  open: boolean
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [user, setUser] = React.useState<GiftUser | null>(null)
  const [search, setSearch] = React.useState("")
  const deferredSearch = React.useDeferredValue(search.trim())
  const [skuID, setSkuID] = React.useState<number | null>(null)
  const [permanent, setPermanent] = React.useState(physical)
  const [days, setDays] = React.useState("30")
  const [hours, setHours] = React.useState("0")
  const [note, setNote] = React.useState("")

  React.useEffect(() => {
    if (!open) return
    setUser(null)
    setSearch("")
    setSkuID(null)
    setPermanent(physical)
    setDays("30")
    setHours("0")
    setNote("")
  }, [open, physical])

  const skus = useQuery({
    queryKey: ["product-gift-skus", productID],
    queryFn: () => skuApi.list(productID),
    enabled: open,
  })
  React.useEffect(() => {
    if (skuID == null && skus.data?.length) setSkuID(skus.data[0].id)
  }, [skus.data, skuID])

  const users = useQuery({
    queryKey: giftKeys.users(productID, deferredSearch),
    queryFn: () => productGiftApi.searchUsers(productID, deferredSearch),
    enabled: open && !user && deferredSearch.length >= 1,
    placeholderData: (prev) => prev,
  })

  const d = Number.parseInt(days || "0", 10)
  const h = Number.parseInt(hours || "0", 10)
  const validDuration = permanent || (Number.isFinite(d) && Number.isFinite(h) && d >= 0 && h >= 0 && d * 24 + h > 0)
  const durationLabel = permanent ? "永久" : validDuration ? formatDuration(d * 86400 + h * 3600) : "—"

  const give = useMutation({
    mutationFn: () =>
      productGiftApi.create(productID, {
        user_id: user!.id,
        sku_id: skuID ?? undefined,
        permanent,
        days: permanent ? 0 : d,
        hours: permanent ? 0 : h,
        note: note.trim() || undefined,
      }),
    onSuccess: (g) => {
      toast.success(`已赠送给 ${userName(g.recipient)}（${durationLabel}），订单号 ${g.order_code}`)
      qc.invalidateQueries({ queryKey: giftKeys.list(productID) })
      onClose()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "赠送失败"),
  })

  return (
    <Dialog open={open} onOpenChange={(v) => (!v ? onClose() : undefined)}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>赠送给用户</DialogTitle>
          <DialogDescription>会生成一笔标注为「赠送」的零元订单，收件人会收到通知。</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-5">
          <Field>
            <FieldLabel>收件人</FieldLabel>
            {user ? (
              <div className="flex items-center gap-3 rounded-xl border px-3 py-2">
                <UserAvatar user={user} />
                <div className="min-w-0 flex-1 leading-tight">
                  <div className="truncate text-sm font-medium">{userName(user)}</div>
                  <div className="truncate text-xs text-muted-foreground tabular-nums">
                    @{user.username} · ID {user.id}
                  </div>
                </div>
                <Button variant="ghost" size="icon" onClick={() => setUser(null)} aria-label="重新选择用户" className="shrink-0">
                  <XIcon />
                </Button>
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                <div className="relative">
                  <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    autoFocus
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder="搜索用户：ID / 用户名 / 昵称 / 手机号"
                    className="pl-9"
                    aria-label="搜索用户"
                  />
                </div>
                {deferredSearch.length >= 1 ? (
                  <ul className="max-h-56 overflow-y-auto rounded-xl border">
                    {users.isPending ? (
                      <li className="flex items-center gap-2 px-3 py-3 text-sm text-muted-foreground">
                        <Loader2Icon className="size-4 animate-spin" />
                        搜索中…
                      </li>
                    ) : (users.data?.length ?? 0) === 0 ? (
                      <li className="px-3 py-3 text-sm text-muted-foreground">没有找到用户</li>
                    ) : (
                      users.data!.map((u) => (
                        <li key={u.id}>
                          <button
                            type="button"
                            onClick={() => setUser(u)}
                            className="flex w-full items-center gap-3 px-3 py-2 text-left transition-colors hover:bg-accent/50"
                          >
                            <UserAvatar user={u} className="size-7" />
                            <div className="min-w-0 flex-1 leading-tight">
                              <div className="truncate text-sm font-medium">{userName(u)}</div>
                              <div className="truncate text-xs text-muted-foreground tabular-nums">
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

          {(skus.data?.length ?? 0) > 1 ? (
            <Field>
              <FieldLabel>规格</FieldLabel>
              <div className="flex flex-wrap gap-2">
                {skus.data!.map((s) => (
                  <Button
                    key={s.id}
                    type="button"
                    size="sm"
                    variant={skuID === s.id ? "default" : "outline"}
                    onClick={() => setSkuID(s.id)}
                  >
                    {s.spec_label || s.code}
                  </Button>
                ))}
              </div>
            </Field>
          ) : null}

          <Field>
            <FieldLabel>赠送时长</FieldLabel>
            <div className="flex flex-wrap gap-2">
              {PRESETS.map((p) => {
                const active = p.permanent ? permanent : !permanent && d === p.days && h === p.hours
                const disabled = physical && !p.permanent
                return (
                  <Button
                    key={p.label}
                    type="button"
                    size="sm"
                    variant={active ? "default" : "outline"}
                    disabled={disabled}
                    onClick={() => {
                      setPermanent(!!p.permanent)
                      if (!p.permanent) {
                        setDays(String(p.days))
                        setHours(String(p.hours))
                      }
                    }}
                  >
                    {p.label}
                  </Button>
                )
              })}
            </div>
            {!permanent ? (
              <div className="mt-2 flex items-center gap-2 text-sm">
                <Input
                  type="number"
                  min={0}
                  value={days}
                  onChange={(e) => setDays(e.target.value)}
                  className="w-24"
                  aria-label="天"
                />
                天
                <Input
                  type="number"
                  min={0}
                  max={23}
                  value={hours}
                  onChange={(e) => setHours(e.target.value)}
                  className="w-20"
                  aria-label="小时"
                />
                小时
              </div>
            ) : null}
            <FieldDescription>
              {physical
                ? "实体商品只能永久赠送。"
                : permanent
                  ? "永久有效，直到撤销。"
                  : `从现在开始 ${durationLabel}，到期后自动收回。`}
            </FieldDescription>
          </Field>

          <Field>
            <FieldLabel>备注（可选，会写在订单里）</FieldLabel>
            <Input value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} placeholder="例如：直播活动奖励" />
          </Field>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={give.isPending}>
            取消
          </Button>
          <Button disabled={!user || !validDuration || give.isPending || skus.isPending} onClick={() => give.mutate()}>
            <GiftIcon /> 赠送（{durationLabel}）
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function RevokeDialog({
  productID,
  gift,
  onClose,
}: {
  productID: number
  gift: ProductGift | null
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [reason, setReason] = React.useState("")
  React.useEffect(() => {
    if (gift) setReason("")
  }, [gift])
  const revoke = useMutation({
    mutationFn: () => productGiftApi.revoke(productID, gift!.id, reason.trim()),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: giftKeys.list(productID) })
      toast.success("已撤销赠送")
      onClose()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "撤销失败"),
  })
  return (
    <Dialog open={!!gift} onOpenChange={(v) => (!v ? onClose() : undefined)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>撤销赠送</DialogTitle>
          <DialogDescription>
            撤销后订单 {gift?.order_code} 关闭，{gift ? userName(gift.recipient) : ""}{" "}
            不再拥有这个商品（应用授权收回），并会收到通知。实体商品已发出的货不会自动召回。
          </DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel>原因（可选，收件人会看到）</FieldLabel>
          <Input value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={revoke.isPending}>
            取消
          </Button>
          <Button variant="destructive" disabled={revoke.isPending} onClick={() => revoke.mutate()}>
            撤销赠送
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
