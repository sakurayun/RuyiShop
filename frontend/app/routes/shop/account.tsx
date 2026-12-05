import * as React from "react"
import { Link, useNavigate } from "react-router"
import { useQuery } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  CalendarDaysIcon,
  ChevronRightIcon,
  HomeIcon,
  IdCardIcon,
  KeyRoundIcon,
  LogOutIcon,
  MapPinIcon,
  PlugIcon,
  ScrollTextIcon,
  ShieldCheckIcon,
  ShoppingCartIcon,
  StoreIcon,
  TagIcon,
  WalletIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Skeleton } from "~/components/ui/skeleton"
import { useConfirm } from "~/components/confirm-dialog"
import { useCart } from "~/components/cart-context"
import { MotionNumber } from "~/components/motion-number"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AvatarEditButton, uploadAccountAvatar } from "~/components/account/avatar-edit-button"
import { NicknameEditor } from "~/components/account/nickname-editor"
import { PhoneBindCard } from "~/components/account/phone-bind-card"
import { useAuth } from "~/lib/auth"
import { ApiError } from "~/lib/api"
import { accountApi } from "~/lib/api/users"
import {
  currencyApi,
  type BalanceView,
} from "~/lib/api/mall"
import { formatAmount, currencyLabel } from "~/lib/currency"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

/**
 * /shop/account — 移动端「我的」聚合主页
 *
 * 复用 PC /mall/account 的全部业务能力（积分余额、密码管理、退出登录），
 * 但导航中枢化：地址/订单/钱包等子页直接跳已有的 /shop/* 路由，避免重复实现。
 */
export default function ShopAccountPage() {
  const { user, loading, logout } = useAuth()
  const navigate = useNavigate()
  const ask = useConfirm()
  const cart = useCart()
  const cartCount = cart.items.reduce((s, it) => s + it.qty, 0)

  // 未登录直接跳登录页
  React.useEffect(() => {
    if (!loading && !user) navigate("/login", { replace: true })
  }, [loading, user, navigate])

  const balancesQuery = useQuery({
    queryKey: queryKeys.balances.me(),
    queryFn: () => currencyApi.myBalances(),
    enabled: !!user,
    staleTime: 30_000,
  })

  const pointsBalance = React.useMemo<BalanceView | null>(() => {
    const list = balancesQuery.data ?? []
    return list.find((b) => b.currency_code === "points") ?? list[0] ?? null
  }, [balancesQuery.data])

  const handleLogout = async () => {
    const ok = await ask({
      title: "退出登录",
      description: "退出后需要重新登录才能继续浏览订单和地址。",
      confirmText: "退出",
      tone: "destructive",
    })
    if (!ok) return
    try {
      await logout()
      toast.success("已退出登录")
      navigate("/login", { replace: true })
    } catch {
      toast.error("退出失败，请稍后再试")
    }
  }

  if (loading || !user) {
    return (
      <div className="min-h-svh bg-[#fafafa]">
        <style>{accountCss}</style>
        <TopBar />
        <div className="flex flex-col gap-3 px-3 pt-3">
          <Skeleton className="h-44 rounded-2xl" />
          <Skeleton className="h-28 rounded-2xl" />
          <Skeleton className="h-32 rounded-2xl" />
        </div>
      </div>
    )
  }

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{accountCss}</style>

      <TopBar />

      <main
        className={cn(
          "flex flex-col gap-3 px-3 pt-3",
          "pb-[max(28px,env(safe-area-inset-bottom))]",
        )}
      >
        <IdentityHero
          name={user.nickname || user.username}
          username={user.username}
          nickname={user.nickname ?? ""}
          biliUid={user.bili_uid}
          avatar={user.avatar}
          guardFrame={user.guard?.frame_url}
          guardLabel={user.guard?.level_name}
        />

        <WalletPreviewCard
          balance={pointsBalance}
          loading={balancesQuery.isPending}
        />

        <FunctionGrid cartCount={cartCount} />

        <PhoneBindCard variant="shop" />

        <SecurityCard
          passwordSet={user.password_set !== false}
          biliBound={!!user.bili_uid}
        />

        <button
          type="button"
          onClick={handleLogout}
          className={cn(
            "shop-acc-enter group flex h-12 w-full items-center justify-center gap-2 rounded-2xl",
            "border border-rose-200/80 bg-white text-rose-600",
            "shadow-[0_1px_2px_rgba(0,0,0,0.04)]",
            "transition-[transform,background-color,border-color,color] duration-200",
            "active:scale-[0.985] active:bg-rose-50 hover:border-rose-300",
            "dark:border-rose-500/30 dark:bg-rose-500/5 dark:hover:border-rose-500/50",
          )}
          style={{ animationDelay: "360ms" }}
        >
          <LogOutIcon className="size-4" />
          <span className="text-[15px] font-medium">退出登录</span>
        </button>
      </main>
    </div>
  )
}

/* ───────────────────────── 顶栏 ───────────────────────── */

function TopBar() {
  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-2 bg-white px-2">
      <Link
        to="/"
        aria-label="返回商城"
        className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
      >
        <ArrowLeftIcon className="size-5" />
      </Link>
      <h1 className="flex-1 text-center text-[15px] font-semibold leading-none">
        我的
      </h1>
      <span aria-hidden className="size-10" />
    </header>
  )
}

/* ───────────────────────── 身份卡 ───────────────────────── */

function IdentityHero({
  name,
  username,
  nickname,
  biliUid,
  avatar,
  guardFrame,
  guardLabel,
}: {
  name: string
  username: string
  nickname: string
  biliUid?: string
  avatar?: string
  guardFrame?: string
  guardLabel?: string
}) {
  const { refresh } = useAuth()
  const [uploading, setUploading] = React.useState(false)
  const [savingName, setSavingName] = React.useState(false)
  const initial = (name || "?").slice(0, 1).toUpperCase()
  const avatarSrc = avatar ? resolveFileUrl(avatar) ?? avatar : undefined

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

  const saveNickname = async (next: string) => {
    setSavingName(true)
    try {
      await accountApi.updateProfile({ nickname: next })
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
    <section
      className={cn(
        "shop-acc-enter relative flex flex-col overflow-hidden rounded-2xl bg-card",
        "shadow-[0_1px_2px_rgba(0,0,0,0.04)]",
      )}
      style={{ animationDelay: "0ms" }}
    >
      {/* 渐变底 */}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 bg-gradient-to-br from-rose-500/25 via-pink-500/15 to-orange-400/25"
      />
      {/* blob 光晕 */}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 overflow-hidden"
      >
        <div className="absolute -right-8 -top-10 size-40 rounded-full bg-rose-400/30 blur-3xl" />
        <div className="absolute -left-10 top-16 size-44 rounded-full bg-pink-300/25 blur-3xl" />
        <div className="absolute -right-12 bottom-0 size-44 rounded-full bg-orange-300/25 blur-3xl" />
        <div className="absolute -left-6 -bottom-12 size-36 rounded-full bg-amber-300/25 blur-3xl" />
      </div>
      {/* 92% 白色叠层 */}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 bg-white/92 dark:bg-white/10"
      />

      <div className="relative flex flex-col gap-4 px-4 py-5">
        <div className="flex items-center gap-3">
          <span className="relative grid size-12 place-items-center shrink-0">
            <AvatarEditButton busy={uploading} onFile={(f) => void saveAvatar(f)}>
              <Avatar className="size-12 ring-2 ring-white/90 shadow-[0_2px_8px_-2px_rgba(0,0,0,0.12)]">
                {avatarSrc && <AvatarImage src={avatarSrc} alt={name} />}
                <AvatarFallback className="bg-white text-lg font-semibold text-foreground">
                  {initial}
                </AvatarFallback>
              </Avatar>
            </AvatarEditButton>
            {guardFrame ? (
              <img
                src={guardFrame}
                alt=""
                aria-hidden
                className="pointer-events-none absolute -inset-[14%] h-[128%] w-[128%] max-w-none select-none"
                loading="lazy"
              />
            ) : null}
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-1 leading-tight">
            <NicknameEditor
              nickname={nickname}
              username={username}
              busy={savingName}
              onSave={saveNickname}
              className="text-[17px] font-semibold"
            />
            <span className="truncate text-[12px] text-muted-foreground">
              账号 {username} · 不可修改
            </span>
            {biliUid ? (
              <span className="truncate text-[12px] text-muted-foreground">
                B 站 UID {biliUid}
              </span>
            ) : null}
            {guardLabel ? (
              <span className="mt-0.5 inline-flex w-fit items-center gap-1 rounded-full bg-rose-500/12 px-2 py-0.5 text-[11px] font-medium leading-none text-rose-700 dark:bg-rose-400/15 dark:text-rose-200">
                <ShieldCheckIcon className="size-3" />
                {guardLabel}
              </span>
            ) : null}
          </div>
        </div>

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
  amber:
    "bg-amber-100 text-amber-600 dark:bg-amber-500/15 dark:text-amber-300",
} as const

/* ───────────────────────── 钱包预览卡 ───────────────────────── */

function WalletPreviewCard({
  balance,
  loading,
}: {
  balance: BalanceView | null
  loading: boolean
}) {
  const amount = balance ? formatAmount(balance.balance) : "0"
  const unit = currencyLabel(balance?.currency_code ?? "points")
  const frozen = balance ? Number(balance.frozen) : 0
  const expiring = balance?.expiring_soon?.amount
    ? Number(balance.expiring_soon.amount)
    : 0

  return (
    <Link
      to="/wallet"
      className={cn(
        "shop-acc-enter group/wallet relative flex items-center gap-3 overflow-hidden rounded-2xl bg-card p-4",
        "shadow-[0_1px_2px_rgba(0,0,0,0.04)] border border-black/[0.03]",
        "transition-[transform,box-shadow] duration-200 active:scale-[0.985]",
      )}
      style={{ animationDelay: "40ms" }}
      aria-label="进入我的钱包"
    >
      <span className="grid size-12 shrink-0 place-items-center rounded-2xl bg-[var(--brand-primary)]/10 text-[var(--brand-primary)]">
        <WalletIcon className="size-6" strokeWidth={1.75} />
      </span>

      <div className="flex min-w-0 flex-1 flex-col gap-0.5 leading-tight">
        <span className="text-[11px] uppercase tracking-wider text-muted-foreground">
          {unit}余额
        </span>
        {loading ? (
          <Skeleton className="h-7 w-24" />
        ) : (
          <span className="flex items-baseline gap-1">
            <MotionNumber
              value={amount}
              className="text-[26px] font-semibold leading-none tabular-nums text-foreground [font-feature-settings:'tnum','ss01']"
            />
            <span className="text-[12px] font-medium leading-none text-muted-foreground">
              {unit}
            </span>
          </span>
        )}
        {(frozen > 0 || expiring > 0) && !loading && (
          <span className="mt-1 flex items-center gap-2 text-[11px] leading-none text-muted-foreground">
            {frozen > 0 && (
              <span className="tabular-nums">冻结 {formatAmount(frozen)}</span>
            )}
            {frozen > 0 && expiring > 0 && (
              <span className="text-foreground/30">·</span>
            )}
            {expiring > 0 && (
              <span className="tabular-nums text-rose-600 dark:text-rose-300">
                即将过期 {formatAmount(expiring)}
              </span>
            )}
          </span>
        )}
      </div>

      <ChevronRightIcon className="size-5 shrink-0 text-muted-foreground transition-transform duration-200 group-active/wallet:translate-x-0.5" />
    </Link>
  )
}

/* ───────────────────────── 功能宫格 ───────────────────────── */

type GridItem = {
  key: string
  label: string
  to: string
  icon: React.ComponentType<{ className?: string; strokeWidth?: number | string }>
  tone: keyof typeof TONE_MAP
  badge?: number
}

function FunctionGrid({ cartCount }: { cartCount: number }) {
  const items: ReadonlyArray<GridItem> = [
    { key: "orders", label: "我的订单", to: "/orders", icon: ScrollTextIcon, tone: "rose" },
    { key: "wallet", label: "我的钱包", to: "/wallet", icon: WalletIcon, tone: "amber" },
    { key: "address", label: "收货地址", to: "/address", icon: MapPinIcon, tone: "emerald" },
    { key: "labels", label: "地址标签", to: "/address/labels", icon: TagIcon, tone: "violet" },
    {
      key: "cart",
      label: "购物车",
      to: "/cart",
      icon: ShoppingCartIcon,
      tone: "sky",
      badge: cartCount > 0 ? cartCount : undefined,
    },
    { key: "live", label: "直播日历", to: "/live", icon: CalendarDaysIcon, tone: "rose" },
    { key: "shop", label: "逛商城", to: "/", icon: StoreIcon, tone: "amber" },
    { key: "home", label: "回到首页", to: "/", icon: HomeIcon, tone: "violet" },
  ]

  return (
    <section
      className={cn(
        "shop-acc-enter rounded-2xl bg-card p-3",
        "shadow-[0_1px_2px_rgba(0,0,0,0.04)] border border-black/[0.03]",
      )}
      style={{ animationDelay: "80ms" }}
      aria-label="功能入口"
    >
      <div className="grid grid-cols-4 gap-x-1 gap-y-3">
        {items.map((it, i) => (
          <Link
            key={it.key}
            to={it.to}
            className="group/grid flex flex-col items-center gap-1.5 rounded-xl px-1 py-2 transition-colors active:bg-foreground/[0.04]"
            style={{
              opacity: 0,
              animation: `shop-acc-pop 320ms cubic-bezier(0.22,1,0.36,1) forwards ${100 + i * 30}ms`,
            }}
          >
            <span
              className={cn(
                "relative grid size-11 place-items-center rounded-2xl",
                "transition-transform duration-200 group-active/grid:scale-95",
                TONE_MAP[it.tone],
              )}
            >
              <it.icon className="size-5" strokeWidth={1.85} />
              {typeof it.badge === "number" && (
                <span className="absolute -right-0.5 -top-0.5 grid h-4 min-w-[16px] place-items-center rounded-full bg-[var(--brand-primary)] px-1 text-[10px] font-semibold leading-none text-white tabular-nums">
                  {it.badge > 99 ? "99+" : it.badge}
                </span>
              )}
            </span>
            <span className="text-[12px] leading-none text-foreground/85">
              {it.label}
            </span>
          </Link>
        ))}
      </div>
    </section>
  )
}

/* ───────────────────────── 账号安全卡 ───────────────────────── */

function SecurityCard({
  passwordSet,
  biliBound,
}: {
  passwordSet: boolean
  biliBound: boolean
}) {
  return (
    <section
      className={cn(
        "shop-acc-enter overflow-hidden rounded-2xl bg-card",
        "shadow-[0_1px_2px_rgba(0,0,0,0.04)] border border-black/[0.03]",
      )}
      style={{ animationDelay: "320ms" }}
      aria-label="账号安全"
    >
      <div className="flex items-center gap-2 px-4 py-3 border-b border-black/[0.04]">
        <span className="grid size-7 place-items-center rounded-full bg-primary/10 text-primary">
          <ShieldCheckIcon className="size-4" />
        </span>
        <h2 className="text-[13px] font-semibold">账号安全</h2>
      </div>

      <ul className="flex flex-col">
        <SecurityRow
          to="/account/password"
          icon={<KeyRoundIcon className="size-4" />}
          tone="amber"
          title={passwordSet ? "修改密码" : "设置登录密码"}
          subtitle={
            passwordSet
              ? "建议每 3 个月更新一次"
              : "B 站登录尚未设置密码，设置后可使用账号密码登录"
          }
        />
        <SecurityRow
          to="/authorized-apps"
          icon={<PlugIcon className="size-4" />}
          tone="sky"
          title="我授权的应用"
          subtitle="管理第三方应用的权限范围与登录令牌"
        />
        {biliBound && (
          <SecurityRow
            icon={<IdCardIcon className="size-4" />}
            tone="violet"
            title="B 站身份"
            subtitle="已绑定，无需重复操作"
            readonly
          />
        )}
      </ul>
    </section>
  )
}

function SecurityRow({
  icon,
  title,
  subtitle,
  tone,
  to,
  readonly,
}: {
  icon: React.ReactNode
  title: string
  subtitle: string
  tone: keyof typeof TONE_MAP
  to?: string
  readonly?: boolean
}) {
  const inner = (
    <>
      <span
        className={cn(
          "grid size-9 shrink-0 place-items-center rounded-lg",
          TONE_MAP[tone],
        )}
      >
        {icon}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5 leading-tight">
        <span className="text-[14px] font-medium">{title}</span>
        <span className="truncate text-[11px] text-muted-foreground">
          {subtitle}
        </span>
      </div>
      {!readonly && (
        <ChevronRightIcon className="size-4 shrink-0 text-muted-foreground" />
      )}
    </>
  )

  if (readonly || !to) {
    return (
      <li className="flex items-center gap-3 px-4 py-3 [&:not(:last-child)]:border-b [&:not(:last-child)]:border-black/[0.04]">
        {inner}
      </li>
    )
  }

  return (
    <li className="[&:not(:last-child)]:border-b [&:not(:last-child)]:border-black/[0.04]">
      <Link
        to={to}
        className="flex items-center gap-3 px-4 py-3 transition-colors active:bg-foreground/[0.04]"
      >
        {inner}
      </Link>
    </li>
  )
}

/* ───────────────────────── CSS ───────────────────────── */

const accountCss = `
@keyframes shop-acc-enter {
  from { opacity: 0; transform: translateY(8px); }
  to { opacity: 1; transform: translateY(0); }
}
@keyframes shop-acc-pop {
  from { opacity: 0; transform: translateY(6px) scale(0.96); }
  to { opacity: 1; transform: translateY(0) scale(1); }
}
.shop-acc-enter {
  opacity: 0;
  animation: shop-acc-enter 360ms cubic-bezier(0.22,1,0.36,1) forwards;
}
@media (prefers-reduced-motion: reduce) {
  .shop-acc-enter,
  .shop-acc-enter [style*="shop-acc-pop"] {
    animation: none !important;
    opacity: 1 !important;
    transform: none !important;
  }
}
`
