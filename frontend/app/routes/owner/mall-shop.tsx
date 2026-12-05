import * as React from "react"
import { ShopOnlinePayment } from "~/components/online-payment"
import { useOnlinePaymentAccess } from "~/lib/online-payment-access"
import { Link, useSearchParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  PencilIcon,
  PlusIcon,
  StarIcon,
  StoreIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react"
import { toast } from "sonner"

import { WorkshopAccountPanel } from "~/components/bili-workshop/account"
import { WorkshopRedemptions } from "~/components/bili-workshop/redemptions"
import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Skeleton } from "~/components/ui/skeleton"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import {
  FileUploaderUrl,
  resolveFileUrl,
} from "~/components/upload/file-uploader-url"
import { RichTextEditor } from "~/components/rich-text-editor"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  merchantApi,
  type Merchant,
  type MerchantMember,
  type OfflineTradePhrase,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { useAuth } from "~/lib/auth"
import { useShop } from "~/lib/shop-context"
import { cn } from "~/lib/utils"

const TABS = [
  { value: "profile", label: "基本资料" },
  { value: "members", label: "团队成员" },
  { value: "offline", label: "线下交易" },
  { value: "online", label: "线上支付" },
  { value: "workshop", label: "B站工坊" },
] as const
type TabValue = (typeof TABS)[number]["value"]

/**
 * 店铺设置：/owner/mall/shop
 *
 * 顶部是店铺名片，下面按用途分成四个标签页，当前标签写在 URL（?tab=）里，
 * 刷新、分享链接都能回到同一处。「基本资料」的编辑状态跨标签保留，有未保存修改时
 * 底部常驻保存条，离开页面前提示。
 */
export default function MallShopPage() {
  const { isSuperAdmin } = useAuth()
  const paymentAccess = useOnlinePaymentAccess()
  const { currentMerchantId } = useShop()
  const [params, setParams] = useSearchParams()
  const raw = params.get("tab")
  const visibleTabs = TABS.filter((t) => t.value !== "online" || paymentAccess.allowed)
  const tab: TabValue = visibleTabs.some((t) => t.value === raw)
    ? (raw as TabValue)
    : "profile"

  const shopQuery = useQuery({
    queryKey: queryKeys.merchants.detail(currentMerchantId ?? 0),
    queryFn: () => merchantApi.adminGetShop(),
    enabled: !!currentMerchantId,
  })
  const members = useQuery({
    queryKey: queryKeys.merchants.members(currentMerchantId ?? 0),
    queryFn: () => merchantApi.listMembers(),
    enabled: !!currentMerchantId,
  })

  if (!currentMerchantId) {
    return (
      <PageFrame>
        <Card className="items-center gap-3 p-10 text-center">
          <StoreIcon className="size-8 text-muted-foreground" />
          <p className="text-sm text-muted-foreground">
            请先在左上角选择一个店铺。
          </p>
          {isSuperAdmin && (
            <Button asChild variant="outline" size="sm">
              <Link to="/owner/mall/shops">去店铺管理</Link>
            </Button>
          )}
        </Card>
      </PageFrame>
    )
  }
  if (shopQuery.isPending) {
    return (
      <PageFrame>
        <Skeleton className="h-24 w-full rounded-2xl" />
        <Skeleton className="h-9 w-80 rounded-full" />
        <Skeleton className="h-96 w-full rounded-2xl" />
      </PageFrame>
    )
  }
  if (shopQuery.isError || !shopQuery.data) {
    return (
      <PageFrame>
        <p role="alert" className="text-sm text-destructive">
          无法读取店铺信息：
          {shopQuery.error instanceof Error ? shopQuery.error.message : ""}
        </p>
      </PageFrame>
    )
  }
  const shop = shopQuery.data

  return (
    <PageFrame>
      <ShopHeader shop={shop} isSuperAdmin={isSuperAdmin} />
      <Tabs
        value={tab}
        onValueChange={(v) =>
          setParams(
            (prev) => {
              const next = new URLSearchParams(prev)
              if (v === "profile") next.delete("tab")
              else next.set("tab", v)
              return next
            },
            { replace: true }
          )
        }
        className="gap-5"
      >
        <TabsList
          variant="line"
          className="w-full justify-start overflow-x-auto"
        >
          {visibleTabs.map((t) => (
            <TabsTrigger key={t.value} value={t.value} className="flex-none">
              {t.label}
              {t.value === "members" && members.data ? (
                <span className="ml-1 text-xs text-muted-foreground tabular-nums">
                  {members.data.length}
                </span>
              ) : null}
            </TabsTrigger>
          ))}
        </TabsList>
        {/* 基本资料强制挂载：切到别的标签再回来，未保存的输入不会丢。 */}
        <TabsContent
          value="profile"
          forceMount
          className="data-[state=inactive]:hidden"
        >
          <ProfileForm key={shop.id} shop={shop} isSuperAdmin={isSuperAdmin} />
        </TabsContent>
        {paymentAccess.allowed && <TabsContent value="online">
          <ShopOnlinePayment key={shop.id} merchantId={shop.id} superAdmin={isSuperAdmin} />
        </TabsContent>}
        <TabsContent value="members">
          <MembersPanel
            merchantId={currentMerchantId}
            members={members.data}
            loading={members.isPending}
          />
        </TabsContent>
        <TabsContent value="offline">
          <OfflinePhrasesPanel merchantId={currentMerchantId} />
        </TabsContent>
        <TabsContent value="workshop" className="flex flex-col gap-6">
          <WorkshopAccountPanel key={shop.id} merchantID={shop.id} />
          <WorkshopRedemptions key={`r-${shop.id}`} merchantID={shop.id} />
        </TabsContent>
      </Tabs>
    </PageFrame>
  )
}

function PageFrame({ children }: { children: React.ReactNode }) {
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-6 p-4 md:p-6">
      {children}
    </div>
  )
}

// ============== 顶部店铺名片 ==============

function ShopHeader({
  shop,
  isSuperAdmin,
}: {
  shop: Merchant
  isSuperAdmin: boolean
}) {
  return (
    <header className="flex flex-wrap items-center gap-4">
      <ShopLogo url={shop.logo_url} name={shop.name} className="size-14" />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <h1 className="truncate text-2xl font-semibold tracking-tight">
            {shop.name}
          </h1>
          <Badge variant={shop.is_enabled ? "secondary" : "outline"}>
            {shop.is_enabled ? "营业中" : "已停用"}
          </Badge>
          {shop.is_hidden ? <Badge variant="outline">前台隐藏</Badge> : null}
        </div>
        <p className="mt-0.5 text-sm text-muted-foreground">
          店铺编码 <span className="font-mono">{shop.code}</span>
        </p>
      </div>
      {isSuperAdmin && (
        <Button asChild variant="outline">
          <Link to="/owner/mall/shops">管理全部店铺</Link>
        </Button>
      )}
    </header>
  )
}

function ShopLogo({
  url,
  name,
  className,
}: {
  url?: string
  name: string
  className?: string
}) {
  const src = resolveFileUrl(url || undefined)
  return (
    <div
      className={cn(
        "flex shrink-0 items-center justify-center overflow-hidden rounded-2xl bg-muted ring-1 ring-foreground/10",
        className
      )}
    >
      {src ? (
        <img src={src} alt="" className="size-full object-cover" />
      ) : (
        <span className="text-lg font-semibold text-muted-foreground">
          {name.trim().slice(0, 1) || "店"}
        </span>
      )}
    </div>
  )
}

// ============== 基本资料 ==============

const NAME_MAX = 120

type ProfileDraft = {
  name: string
  logo_url: string
  description: string
  is_enabled: boolean
}

const draftOf = (s: Merchant): ProfileDraft => ({
  name: s.name,
  logo_url: s.logo_url ?? "",
  description: s.description ?? "",
  is_enabled: s.is_enabled,
})

/** 富文本转纯文本，给右侧预览用。 */
function plainText(html: string): string {
  if (!html) return ""
  if (typeof DOMParser === "undefined") return html.replace(/<[^>]+>/g, " ")
  const doc = new DOMParser().parseFromString(html, "text/html")
  return (doc.body.textContent ?? "").replace(/\s+/g, " ").trim()
}

function ProfileForm({
  shop,
  isSuperAdmin,
}: {
  shop: Merchant
  isSuperAdmin: boolean
}) {
  const qc = useQueryClient()
  const [baseline, setBaseline] = React.useState(() => draftOf(shop))
  const [draft, setDraft] = React.useState(baseline)
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline)
  const nameTrim = draft.name.trim()
  const nameError = !nameTrim
    ? "店铺名不能为空"
    : nameTrim.length > NAME_MAX
      ? `店铺名最多 ${NAME_MAX} 字`
      : null

  // 有未保存修改时关闭/刷新页面先确认。
  React.useEffect(() => {
    if (!dirty) return
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
    }
    window.addEventListener("beforeunload", onBeforeUnload)
    return () => window.removeEventListener("beforeunload", onBeforeUnload)
  }, [dirty])

  const save = useMutation({
    mutationFn: () =>
      merchantApi.adminUpdateShop({
        name: nameTrim,
        logo_url: draft.logo_url,
        description: draft.description,
        // 后端 Update 会整体写 sort_order，不带上会被重置成 0。
        sort_order: shop.sort_order,
        ...(isSuperAdmin ? { is_enabled: draft.is_enabled } : {}),
      }),
    onSuccess: () => {
      const saved = { ...draft, name: nameTrim }
      setBaseline(saved)
      setDraft(saved)
      qc.invalidateQueries({ queryKey: queryKeys.merchants.all })
      toast.success("店铺资料已保存")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  const set = (patch: Partial<ProfileDraft>) =>
    setDraft((d) => ({ ...d, ...patch }))
  const intro = plainText(draft.description)

  return (
    <form
      className="flex flex-col gap-6"
      onSubmit={(e) => {
        e.preventDefault()
        if (!nameError && dirty) save.mutate()
      }}
    >
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_300px]">
        <Card className="p-6">
          <FieldGroup>
            <Field data-invalid={!!nameError || undefined}>
              <div className="flex items-baseline justify-between gap-2">
                <FieldLabel htmlFor="shop-name">店铺名</FieldLabel>
                <span
                  className={cn(
                    "text-xs text-muted-foreground tabular-nums",
                    nameTrim.length > NAME_MAX && "text-destructive"
                  )}
                >
                  {nameTrim.length}/{NAME_MAX}
                </span>
              </div>
              <Input
                id="shop-name"
                value={draft.name}
                aria-invalid={!!nameError || undefined}
                onChange={(e) => set({ name: e.target.value })}
                placeholder="买家在商城里看到的店铺名称"
              />
              {nameError && dirty ? (
                <FieldDescription className="text-destructive">
                  {nameError}
                </FieldDescription>
              ) : null}
            </Field>

            <Field>
              <FieldLabel>店铺 Logo</FieldLabel>
              <FileUploaderUrl
                scene="mall"
                mode="image"
                ownerType="mall.shop.logo"
                value={draft.logo_url}
                onChange={(v) => set({ logo_url: v })}
              />
              <FieldDescription>
                建议正方形图片，至少 256×256，会裁成圆角方形显示。
              </FieldDescription>
            </Field>

            <Field>
              <FieldLabel>店铺简介</FieldLabel>
              {/* 店铺简介属于店铺内容：插入的附件与商品内容一样存 mall-attachment，记到当前店铺。 */}
              <RichTextEditor
                value={draft.description}
                onChange={(v) => set({ description: v })}
                minRows={5}
                attachmentScene="mall-attachment"
                uploadMerchantId={shop.id}
              />
              <FieldDescription>
                显示在商城的店铺页顶部，可以写店铺介绍、发货说明等。
              </FieldDescription>
            </Field>

            <Field>
              <FieldLabel>营业状态</FieldLabel>
              {isSuperAdmin ? (
                <label className="flex items-start gap-3 rounded-xl border p-3">
                  <Checkbox
                    checked={draft.is_enabled}
                    onCheckedChange={(v) => set({ is_enabled: v === true })}
                    className="mt-0.5"
                  />
                  <span className="flex flex-col gap-0.5">
                    <span className="text-sm font-medium">启用店铺</span>
                    <span className="text-sm text-muted-foreground">
                      停用后店铺和商品在商城不可见，已有订单不受影响。
                    </span>
                  </span>
                </label>
              ) : (
                <p className="text-sm text-muted-foreground">
                  {draft.is_enabled ? "营业中" : "已停用"}
                  ，如需启停请联系超级管理员。
                </p>
              )}
              {shop.is_hidden ? (
                <FieldDescription>
                  店铺已在前台隐藏：照常营业，但店铺和商品不出现在店铺列表、商城大厅、搜索和分类里，有链接仍能打开。
                  {isSuperAdmin
                    ? "可在「管理全部店铺」里改回显示。"
                    : "如需改回请联系超级管理员。"}
                </FieldDescription>
              ) : null}
            </Field>
          </FieldGroup>
        </Card>

        {/* 买家视角预览：改哪儿立刻能看到效果 */}
        <aside className="flex flex-col gap-2 lg:sticky lg:top-6 lg:self-start">
          <p className="text-xs font-medium text-muted-foreground">
            买家看到的样子
          </p>
          <Card className="gap-3 p-4">
            <div className="flex items-center gap-3">
              <ShopLogo
                url={draft.logo_url}
                name={draft.name}
                className="size-12"
              />
              <div className="min-w-0">
                <p className="truncate font-semibold">
                  {nameTrim || "未命名店铺"}
                </p>
                <p className="text-xs text-muted-foreground">
                  {draft.is_enabled ? "营业中" : "已停用"}
                </p>
              </div>
            </div>
            <p
              className={cn(
                "line-clamp-4 text-sm text-pretty",
                intro ? "text-muted-foreground" : "text-muted-foreground/60"
              )}
            >
              {intro || "还没有店铺简介"}
            </p>
          </Card>
        </aside>
      </div>

      {/* 有修改时常驻底部的保存条 */}
      {dirty && (
        <div className="sticky bottom-4 z-10 flex flex-wrap items-center justify-between gap-3 rounded-2xl border bg-background/95 p-3 pl-4 shadow-lg backdrop-blur supports-[backdrop-filter]:bg-background/80">
          <span className="text-sm text-muted-foreground">有未保存的修改</span>
          <div className="flex gap-2">
            <Button
              type="button"
              variant="ghost"
              disabled={save.isPending}
              onClick={() => setDraft(baseline)}
            >
              放弃修改
            </Button>
            <Button type="submit" disabled={!!nameError || save.isPending}>
              {save.isPending ? "保存中…" : "保存"}
            </Button>
          </div>
        </div>
      )}
    </form>
  )
}

// ============== 团队成员 ==============

const ROLE_LABEL: Record<MerchantMember["role"], string> = {
  owner: "店主",
  admin: "管理员",
  staff: "店员",
}
const ROLE_HINT: Record<MerchantMember["role"], string> = {
  owner: "店铺唯一负责人，拥有全部权限",
  admin: "可管理商品与订单",
  staff: "只能查看",
}

function memberName(m: MerchantMember) {
  return m.nickname?.trim() || m.username || `用户 #${m.user_id}`
}

function MembersPanel({
  merchantId,
  members,
  loading,
}: {
  merchantId: number
  members?: MerchantMember[]
  loading: boolean
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const { user, isSuperAdmin } = useAuth()
  const [who, setWho] = React.useState("")
  const [role, setRole] = React.useState<"admin" | "staff">("staff")
  // 与服务端的成员等级规则一致：店主能管理管理员和店员，管理员只能管理店员，
  // 店主这一行只有系统管理员能动（店主变更走转让）。
  const myRole = members?.find((m) => m.user_id === user?.id)?.role
  const canAssignAdmin = isSuperAdmin || myRole === "owner"
  const canManageAny = canAssignAdmin || myRole === "admin"
  const canManage = (r: MerchantMember["role"]) =>
    r !== "owner" && (canAssignAdmin || (myRole === "admin" && r === "staff"))
  const invalidate = () =>
    qc.invalidateQueries({ queryKey: queryKeys.merchants.members(merchantId) })

  // 纯数字当用户ID，否则当用户名。
  const target = who.trim()
  const byId = /^\d+$/.test(target)

  const add = useMutation({
    mutationFn: () =>
      merchantApi.addMember(
        byId ? { user_id: Number(target), role } : { username: target, role }
      ),
    onSuccess: () => {
      setWho("")
      invalidate()
      toast.success("已添加成员")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "添加失败"),
  })
  // 成员已存在时 addMember 按新角色更新，即「改角色」。
  const changeRole = useMutation({
    mutationFn: (v: { user_id: number; role: "admin" | "staff" }) =>
      merchantApi.addMember(v),
    onSuccess: () => {
      invalidate()
      toast.success("已更新角色")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "更新失败"),
  })
  const remove = useMutation({
    mutationFn: (uid: number) => merchantApi.removeMember(uid),
    onSuccess: () => {
      invalidate()
      toast.success("已移除成员")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "移除失败"),
  })

  return (
    <Card className="gap-0 p-0">
      <div className="flex flex-wrap items-end justify-between gap-3 border-b p-5">
        <div>
          <h2 className="text-base font-semibold">团队成员</h2>
          <p className="mt-1 text-sm text-muted-foreground">
            店主 {ROLE_HINT.owner}；管理员{ROLE_HINT.admin}；店员
            {ROLE_HINT.staff}。
          </p>
        </div>
      </div>

      {loading ? (
        <div className="flex flex-col gap-3 p-5">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
      ) : !members || members.length === 0 ? (
        <p className="p-5 text-sm text-muted-foreground">还没有成员。</p>
      ) : (
        <ul className="divide-y">
          {members.map((m) => (
            <li key={m.id} className="flex items-center gap-3 px-5 py-3">
              <Avatar>
                {m.avatar ? (
                  <AvatarImage src={resolveFileUrl(m.avatar)} alt="" />
                ) : null}
                <AvatarFallback>{memberName(m).slice(0, 1)}</AvatarFallback>
              </Avatar>
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium">{memberName(m)}</p>
                <p className="truncate text-xs text-muted-foreground tabular-nums">
                  {m.username ? `@${m.username} · ` : ""}ID {m.user_id}
                </p>
              </div>
              {m.role === "owner" ? (
                <Badge>店主</Badge>
              ) : !canManage(m.role) ? (
                <Badge variant="secondary">{ROLE_LABEL[m.role]}</Badge>
              ) : (
                <>
                  {canAssignAdmin ? (
                    <Select
                      value={m.role}
                      disabled={changeRole.isPending}
                      onValueChange={(v) =>
                        changeRole.mutate({
                          user_id: m.user_id,
                          role: v as "admin" | "staff",
                        })
                      }
                    >
                      <SelectTrigger
                        aria-label={`${memberName(m)} 的角色`}
                        className="h-8 w-24"
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="admin">管理员</SelectItem>
                        <SelectItem value="staff">店员</SelectItem>
                      </SelectContent>
                    </Select>
                  ) : (
                    <Badge variant="secondary">{ROLE_LABEL[m.role]}</Badge>
                  )}
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    aria-label={`移除 ${memberName(m)}`}
                    onClick={async () => {
                      const ok = await ask({
                        title: `移除成员「${memberName(m)}」？`,
                        description: "移除后该用户不能再管理本店铺。",
                        tone: "destructive",
                        confirmText: "移除",
                      })
                      if (ok) remove.mutate(m.user_id)
                    }}
                  >
                    <Trash2Icon />
                  </Button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}

      {canManageAny ? (
        <form
          className="flex flex-col gap-2 border-t bg-muted/30 p-5"
          onSubmit={(e) => {
            e.preventDefault()
            if (target) add.mutate()
          }}
        >
          <label htmlFor="member-who" className="text-sm font-medium">
            添加成员
          </label>
          <div className="flex flex-wrap gap-2">
            <Input
              id="member-who"
              value={who}
              onChange={(e) => setWho(e.target.value)}
              placeholder="用户名或用户 ID"
              autoComplete="off"
              className="min-w-0 flex-1 sm:max-w-xs"
            />
            <Select value={role} onValueChange={(v) => setRole(v as typeof role)}>
              <SelectTrigger aria-label="角色" className="w-28">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="staff">店员</SelectItem>
                {canAssignAdmin ? (
                  <SelectItem value="admin">管理员</SelectItem>
                ) : null}
              </SelectContent>
            </Select>
            <Button type="submit" disabled={!target || add.isPending}>
              <PlusIcon />
              {add.isPending ? "添加中…" : "添加"}
            </Button>
          </div>
          <p className="text-xs text-muted-foreground">
            {ROLE_LABEL.owner}不能在这里添加；如需转让店主请联系系统管理员。
            {canAssignAdmin ? "" : "管理员只能添加和管理店员。"}
          </p>
        </form>
      ) : null}
    </Card>
  )
}

// ============== 线下交易提示 ==============

const PHRASE_MAX = 2000
const textareaClass =
  "min-h-[5.5rem] w-full resize-y rounded-xl border border-input bg-transparent px-3 py-2 text-sm transition-[color,box-shadow] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"

function OfflinePhrasesPanel({ merchantId }: { merchantId: number }) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const list = useQuery({
    queryKey: queryKeys.merchants.offlinePhrases(merchantId),
    queryFn: () => merchantApi.listOfflinePhrases(),
  })
  const [body, setBody] = React.useState("")
  const [asDefault, setAsDefault] = React.useState(false)
  const [editingId, setEditingId] = React.useState<number | null>(null)
  const [editBody, setEditBody] = React.useState("")

  const invalidate = () =>
    qc.invalidateQueries({
      queryKey: queryKeys.merchants.offlinePhrases(merchantId),
    })

  const create = useMutation({
    mutationFn: () =>
      merchantApi.createOfflinePhrase({
        body: body.trim(),
        // 第一条短语直接作为默认，否则线下通道无法开启。
        is_default: asDefault || (list.data ?? []).length === 0,
      }),
    onSuccess: () => {
      setBody("")
      setAsDefault(false)
      invalidate()
      toast.success("已添加提示短语")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "添加失败"),
  })
  const patch = useMutation({
    mutationFn: (input: { id: number; body?: string; is_default?: boolean }) =>
      merchantApi.updateOfflinePhrase(input.id, {
        body: input.body,
        is_default: input.is_default,
      }),
    onSuccess: () => {
      setEditingId(null)
      invalidate()
      toast.success("已更新")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "更新失败"),
  })
  const remove = useMutation({
    mutationFn: (id: number) => merchantApi.deleteOfflinePhrase(id),
    onSuccess: () => {
      invalidate()
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const phrases = list.data ?? []
  const hasDefault = phrases.some((p) => p.is_default)
  const trimmed = body.trim()
  const canCreate = trimmed.length > 0 && trimmed.length <= PHRASE_MAX
  // 还没有任何短语时，第一条自然就是默认。
  const willBeDefault = asDefault || phrases.length === 0

  return (
    <div className="flex flex-col gap-4">
      <div>
        <h2 className="text-base font-semibold">线下交易提示</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          买家选择线下交易下单后会看到这些说明，例如收款方式与备注要求。SKU
          可以指定用哪一条，没指定时用默认的那条。
        </p>
      </div>

      {!list.isPending && !hasDefault && (
        <div
          role="status"
          className="flex items-start gap-2 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-800 dark:text-amber-200"
        >
          <TriangleAlertIcon className="mt-0.5 size-4 shrink-0" />
          还没有默认短语，所有 SKU 都无法开启线下交易。添加一条并设为默认即可。
        </div>
      )}

      {list.isPending ? (
        <Skeleton className="h-28 w-full rounded-2xl" />
      ) : (
        phrases.map((p: OfflineTradePhrase) => (
          <Card key={p.id} className="gap-3 p-4">
            <div className="flex items-center justify-between gap-2">
              {p.is_default ? (
                <Badge>
                  <StarIcon className="fill-current" />
                  默认
                </Badge>
              ) : (
                <Badge variant="secondary">备用</Badge>
              )}
              {editingId !== p.id && (
                <div className="flex items-center gap-1">
                  {!p.is_default && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={patch.isPending}
                      onClick={() =>
                        patch.mutate({ id: p.id, is_default: true })
                      }
                    >
                      设为默认
                    </Button>
                  )}
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    aria-label="编辑"
                    onClick={() => {
                      setEditingId(p.id)
                      setEditBody(p.body)
                    }}
                  >
                    <PencilIcon />
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    aria-label="删除"
                    onClick={async () => {
                      const ok = await ask({
                        title: "删除这条提示？",
                        description:
                          "绑定该短语的 SKU 会回退到店铺默认；删空后前台不再展示线下选项。",
                        tone: "destructive",
                        confirmText: "删除",
                      })
                      if (ok) remove.mutate(p.id)
                    }}
                  >
                    <Trash2Icon />
                  </Button>
                </div>
              )}
            </div>
            {editingId === p.id ? (
              <div className="flex flex-col gap-2">
                <textarea
                  className={textareaClass}
                  value={editBody}
                  maxLength={PHRASE_MAX}
                  autoFocus
                  onChange={(e) => setEditBody(e.target.value)}
                />
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {editBody.trim().length}/{PHRASE_MAX}
                  </span>
                  <div className="flex gap-2">
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => setEditingId(null)}
                    >
                      取消
                    </Button>
                    <Button
                      size="sm"
                      disabled={
                        !editBody.trim() ||
                        editBody.trim() === p.body ||
                        patch.isPending
                      }
                      onClick={() =>
                        patch.mutate({ id: p.id, body: editBody.trim() })
                      }
                    >
                      保存
                    </Button>
                  </div>
                </div>
              </div>
            ) : (
              <p className="text-sm text-pretty whitespace-pre-wrap">
                {p.body}
              </p>
            )}
          </Card>
        ))
      )}

      <Card className="gap-3 p-4">
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault()
            if (canCreate) create.mutate()
          }}
        >
          <label htmlFor="phrase-new" className="text-sm font-medium">
            新增短语
          </label>
          <textarea
            id="phrase-new"
            className={textareaClass}
            value={body}
            maxLength={PHRASE_MAX}
            placeholder="例如：请转账到对公账户 xxx，并在备注里填写订单号。"
            onChange={(e) => setBody(e.target.value)}
          />
          <div className="flex flex-wrap items-center justify-between gap-3">
            <label className="flex items-center gap-2 text-sm">
              <Checkbox
                checked={willBeDefault}
                disabled={phrases.length === 0}
                onCheckedChange={(v) => setAsDefault(v === true)}
              />
              设为默认
              <span className="text-xs text-muted-foreground tabular-nums">
                · {trimmed.length}/{PHRASE_MAX}
              </span>
            </label>
            <Button type="submit" disabled={!canCreate || create.isPending}>
              <PlusIcon />
              {create.isPending ? "添加中…" : "添加"}
            </Button>
          </div>
        </form>
      </Card>
    </div>
  )
}
