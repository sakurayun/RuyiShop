import * as React from "react"
import { Link } from "react-router"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts"
import {
  KeyRoundIcon,
  LayersIcon,
  ListTreeIcon,
  Users2Icon,
  UsersIcon,
} from "lucide-react"

import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Skeleton } from "~/components/ui/skeleton"
import {
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from "~/components/ui/chart"
import { AnimatedNumber } from "~/components/animated-number"
import { useAuth } from "~/lib/auth"
import { useShop } from "~/lib/shop-context"
import {
  dashboardApi,
  type DashboardDays,
  type DashboardView,
} from "~/lib/api/dashboard"
import { groupsApi } from "~/lib/api/groups"
import { menusApi } from "~/lib/api/menus"
import { permissionsApi } from "~/lib/api/permissions"
import { rolesApi } from "~/lib/api/roles"
import { usersApi } from "~/lib/api/users"
import { queryKeys } from "~/lib/query-keys"

const PERIODS: [DashboardDays, string][] = [
  [7, "7 天"],
  [30, "30 天"],
  [90, "90 天"],
  [0, "全部"],
]

const chartConfig = {
  redemptions: { label: "B站订单兑换", color: "#fb7299" },
  orders: { label: "已支付订单", color: "oklch(0.62 0.13 250)" },
} satisfies ChartConfig

/**
 * 后台概览：
 * - 超管默认看全局（平台数据、兑换、商品与店铺排行），也可以切到当前店铺；
 * - 店铺成员（店主 / 管理员 / 员工）看自己当前店铺的数据；
 * - 其余后台账号看身份与访问控制的快照。
 */
export default function OverviewPage() {
  const { isSuperAdmin, user } = useAuth()
  const { currentMerchantId, currentShop } = useShop()
  const isMember = (user?.merchant_memberships?.length ?? 0) > 0
  const [scope, setScope] = React.useState<"global" | "merchant">(
    isSuperAdmin ? "global" : "merchant"
  )
  const [days, setDays] = React.useState<DashboardDays>(30)
  React.useEffect(() => {
    if (!isSuperAdmin) setScope("merchant")
  }, [isSuperAdmin])
  const enabled =
    isSuperAdmin || (isMember && scope === "merchant" && !!currentMerchantId)
  const effectiveScope = isSuperAdmin ? scope : "merchant"
  const query = useQuery({
    queryKey: [
      "dashboard",
      effectiveScope,
      effectiveScope === "merchant" ? currentMerchantId : 0,
      days,
    ],
    queryFn: () => dashboardApi.get(effectiveScope, days),
    enabled: enabled && (effectiveScope === "global" || !!currentMerchantId),
    placeholderData: keepPreviousData,
  })

  if (!isSuperAdmin && !isMember) {
    return (
      <div className="flex flex-col gap-6 p-6">
        <header>
          <h1 className="text-2xl font-semibold">概览</h1>
          <p className="text-sm text-muted-foreground">
            身份与访问控制的整体快照。
          </p>
        </header>
        <SystemStats />
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">概览</h1>
          <p className="text-sm text-muted-foreground">
            {effectiveScope === "global"
              ? "全平台的兑换、订单与商品数据。"
              : `「${query.data?.merchant_name || currentShop?.name || "当前店铺"}」的兑换、订单与商品数据。`}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {isSuperAdmin && (
            <Segmented
              value={scope}
              onChange={(v) => setScope(v as "global" | "merchant")}
              options={[
                ["global", "全平台"],
                [
                  "merchant",
                  currentShop ? `当前店铺：${currentShop.name}` : "当前店铺",
                ],
              ]}
              disabled={(v) => v === "merchant" && !currentMerchantId}
            />
          )}
          <Segmented
            value={String(days)}
            onChange={(v) => setDays(Number(v) as DashboardDays)}
            options={PERIODS.map(([d, l]) => [String(d), l])}
          />
        </div>
      </header>

      {effectiveScope === "merchant" && !currentMerchantId ? (
        <Card className="p-8 text-center text-sm text-muted-foreground">
          请先在左上角选择一个店铺。
        </Card>
      ) : query.isPending ? (
        <DashboardSkeleton />
      ) : query.error ? (
        <Card className="p-6 text-sm text-destructive" role="alert">
          概览加载失败：{query.error.message}
        </Card>
      ) : (
        <Dashboard
          v={query.data}
          super={isSuperAdmin}
          fetching={query.isFetching}
        />
      )}

      {isSuperAdmin && (
        <section className="flex flex-col gap-3">
          <h2 className="text-base font-semibold">身份与访问控制</h2>
          <SystemStats />
        </section>
      )}
    </div>
  )
}

function Segmented({
  value,
  onChange,
  options,
  disabled,
}: {
  value: string
  onChange: (v: string) => void
  options: [string, string][]
  disabled?: (v: string) => boolean
}) {
  return (
    <div className="inline-flex rounded-lg bg-muted p-1" role="tablist">
      {options.map(([v, label]) => (
        <button
          key={v}
          type="button"
          role="tab"
          aria-selected={value === v}
          disabled={disabled?.(v)}
          onClick={() => onChange(v)}
          className={`max-w-[220px] truncate rounded-md px-3 py-1 text-sm transition-colors disabled:opacity-40 ${
            value === v
              ? "bg-background font-medium text-foreground shadow-sm"
              : "text-muted-foreground hover:text-foreground"
          }`}
        >
          {label}
        </button>
      ))}
    </div>
  )
}

function DashboardSkeleton() {
  return (
    <div className="flex flex-col gap-4">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {Array.from({ length: 4 }).map((_, i) => (
          <Skeleton key={i} className="h-32 rounded-xl" />
        ))}
      </div>
      <Skeleton className="h-72 rounded-xl" />
    </div>
  )
}

function Num({ value }: { value: number }) {
  return <AnimatedNumber value={value} />
}

function Kpi({
  title,
  value,
  unit,
  lines,
  tone,
}: {
  title: string
  value: number
  unit?: string
  lines: React.ReactNode[]
  tone?: "pink" | "green" | "amber"
}) {
  const color =
    tone === "pink"
      ? "text-[#fb7299]"
      : tone === "green"
        ? "text-emerald-600 dark:text-emerald-400"
        : tone === "amber"
          ? "text-amber-600 dark:text-amber-400"
          : ""
  return (
    <Card className="gap-2">
      <CardHeader>
        <CardDescription>{title}</CardDescription>
        <CardTitle className={`text-3xl tabular-nums ${color}`}>
          <Num value={value} />
          {unit && (
            <span className="ml-1 text-sm font-normal text-muted-foreground">
              {unit}
            </span>
          )}
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-0.5 text-xs text-muted-foreground tabular-nums">
        {lines.map((l, i) => (
          <span key={i}>{l}</span>
        ))}
      </CardContent>
    </Card>
  )
}

function Dashboard({
  v,
  super: isSuper,
  fetching,
}: {
  v: DashboardView
  super: boolean
  fetching: boolean
}) {
  const period = v.days ? `近 ${v.days} 天` : "全部"
  const global = v.scope === "global"
  return (
    <div
      className={`flex flex-col gap-4 transition-opacity ${fetching ? "opacity-70" : ""}`}
    >
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
        <Kpi
          title={`B站订单兑换 · ${period}`}
          value={v.redemptions.period}
          unit="单"
          tone="pink"
          lines={[
            `今日 ${v.redemptions.today} · 累计 ${v.redemptions.total} · ${v.redemptions.buyers} 位买家`,
            `小店 ${v.redemptions.shop} · 工坊 ${v.redemptions.workshop} · 共 ${v.redemptions.period_qty} 件`,
            v.redemptions.revoked > 0
              ? `已退款撤销 ${v.redemptions.revoked}`
              : "暂无退款撤销",
          ]}
        />
        <Kpi
          title={`已支付订单 · ${period}`}
          value={v.orders.period}
          unit="单"
          lines={[
            `今日 ${v.orders.paid_today} · 累计 ${v.orders.paid}`,
            `待处理 ${v.orders.pending}（待填表 ${v.orders.by_status.pending_form ?? 0} · 履约中 ${v.orders.by_status.in_progress ?? 0}）`,
          ]}
        />
        <Kpi
          title="商品"
          value={v.products.listed}
          unit="件上架"
          lines={[
            `共 ${v.products.total} · 草稿 ${v.products.draft} · 已下架 ${v.products.delisted}`,
            `审核中 ${v.products.pending_review}`,
          ]}
        />
      </div>

      {global && v.platform && (
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          <MiniStat
            label="用户"
            value={v.platform.users}
            hint={`${period}新增 ${v.platform.users_new}`}
          />
          <MiniStat
            label="店铺"
            value={v.platform.merchants_enabled}
            hint={`共 ${v.platform.merchants} 家`}
          />
          <MiniStat
            label="B站店铺账号在线"
            value={v.platform.accounts_connected}
            hint={`共 ${v.platform.accounts} 个`}
          />
          <MiniStat
            label="今日兑换尝试"
            value={v.attempts.today}
            hint={`成功 ${v.attempts.today_success} · 失败 ${v.attempts.today_failed} · 被禁用 ${v.attempts.blocked} 人`}
          />
        </div>
      )}
      {!global && (
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          <MiniStat
            label="今日兑换尝试"
            value={v.attempts.today}
            hint={`成功 ${v.attempts.today_success} · 失败 ${v.attempts.today_failed}`}
          />
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">
            每日趋势 · {v.days && v.days <= 90 ? `近 ${v.days} 天` : "近 90 天"}
          </CardTitle>
        </CardHeader>
        <CardContent className="px-2 sm:px-6">
          <ChartContainer
            config={chartConfig}
            className="aspect-auto h-[260px] w-full"
          >
            <BarChart data={v.trend}>
              <CartesianGrid vertical={false} />
              <XAxis
                dataKey="date"
                tickLine={false}
                axisLine={false}
                tickMargin={8}
                minTickGap={28}
                tickFormatter={(d: string) => d.slice(5)}
              />
              <YAxis
                allowDecimals={false}
                tickLine={false}
                axisLine={false}
                width={32}
              />
              <ChartTooltip content={<ChartTooltipContent indicator="dot" />} />
              <ChartLegend content={<ChartLegendContent />} />
              <Bar
                dataKey="redemptions"
                fill="var(--color-redemptions)"
                radius={[3, 3, 0, 0]}
              />
              <Bar
                dataKey="orders"
                fill="var(--color-orders)"
                radius={[3, 3, 0, 0]}
              />
            </BarChart>
          </ChartContainer>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="text-base">商品兑换排行 · {period}</CardTitle>
            <CardDescription>
              按B站订单兑换次数（不含已退款撤销）
            </CardDescription>
          </CardHeader>
          <CardContent>
            {v.top_products.length === 0 ? (
              <Empty />
            ) : (
              <ol className="flex flex-col gap-2">
                {v.top_products.map((p, i) => (
                  <RankRow
                    key={p.product_id}
                    rank={i + 1}
                    max={v.top_products[0].redemptions}
                    value={p.redemptions}
                    cover={p.cover_url}
                    title={
                      <Link
                        to={`/owner/mall/products/${p.product_id}`}
                        className="hover:underline"
                      >
                        {p.name}
                      </Link>
                    }
                    sub={`${global ? `${p.merchant_name} · ` : ""}${p.qty} 件`}
                  />
                ))}
              </ol>
            )}
          </CardContent>
        </Card>

        {global ? (
          <Card>
            <CardHeader>
              <CardTitle className="text-base">店铺排行 · {period}</CardTitle>
              <CardDescription>
                兑换数与已支付订单
              </CardDescription>
            </CardHeader>
            <CardContent>
              {(v.top_merchants ?? []).length === 0 ? (
                <Empty />
              ) : (
                <ol className="flex flex-col gap-2">
                  {(v.top_merchants ?? []).map((m, i) => (
                    <RankRow
                      key={m.merchant_id}
                      rank={i + 1}
                      max={Math.max(1, v.top_merchants![0].redemptions)}
                      value={m.redemptions}
                      title={m.name}
                      sub={`订单 ${m.orders}`}
                    />
                  ))}
                </ol>
              )}
            </CardContent>
          </Card>
        ) : (
          <ShopRank v={v} period={period} />
        )}
      </div>

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        {global && <ShopRank v={v} period={period} />}
        <Card className={global ? "" : "xl:col-span-2"}>
          <CardHeader className="flex-row items-center justify-between">
            <div>
              <CardTitle className="text-base">最近兑换</CardTitle>
              <CardDescription>最新的 10 条B站订单兑换</CardDescription>
            </div>
            {isSuper && (
              <Button asChild variant="outline" size="sm">
                <Link to="/owner/system/workshop-redemptions">
                  全部兑换记录
                </Link>
              </Button>
            )}
          </CardHeader>
          <CardContent>
            {v.recent.length === 0 ? (
              <Empty />
            ) : (
              <ul className="flex flex-col divide-y text-sm">
                {v.recent.map((r) => (
                  <li
                    key={r.id}
                    className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2"
                  >
                    <span className="w-[120px] shrink-0 text-xs text-muted-foreground tabular-nums">
                      {new Date(r.created_at).toLocaleString("zh-CN", {
                        hour12: false,
                        month: "2-digit",
                        day: "2-digit",
                        hour: "2-digit",
                        minute: "2-digit",
                      })}
                    </span>
                    <span className="min-w-0 flex-1 truncate">
                      {r.product_name} × {r.qty}
                      <span className="text-muted-foreground">
                        {" · "}
                        {r.bili_name || r.buyer}
                        {global && r.merchant_name
                          ? ` · ${r.merchant_name}`
                          : ""}
                      </span>
                    </span>
                    <Badge variant="outline">
                      {r.source === "shop" ? "小店" : "工坊"}
                    </Badge>
                    {r.revoked && <Badge variant="destructive">已退款</Badge>}
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
      <p className="text-xs text-muted-foreground">
        统计时间{" "}
        {new Date(v.generated_at).toLocaleString("zh-CN", { hour12: false })}
        （按北京时间切日）。
      </p>
    </div>
  )
}

function ShopRank({ v, period }: { v: DashboardView; period: string }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">B站店铺兑换排行 · {period}</CardTitle>
        <CardDescription>按命中的B站店铺账号统计</CardDescription>
      </CardHeader>
      <CardContent>
        {v.top_shops.length === 0 ? (
          <Empty />
        ) : (
          <ol className="flex flex-col gap-2">
            {v.top_shops.map((s, i) => (
              <RankRow
                key={s.account_id}
                rank={i + 1}
                max={v.top_shops[0].redemptions}
                value={s.redemptions}
                title={s.label}
                sub={`${v.scope === "global" ? `${s.merchant_name} · ` : ""}${s.qty} 件`}
              />
            ))}
          </ol>
        )}
      </CardContent>
    </Card>
  )
}

function RankRow({
  rank,
  max,
  value,
  cover,
  title,
  sub,
}: {
  rank: number
  max: number
  value: number
  cover?: string
  title: React.ReactNode
  sub: string
}) {
  const pct = max > 0 ? Math.max(4, Math.round((value / max) * 100)) : 0
  return (
    <li className="flex items-center gap-3">
      <span
        className={`flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold tabular-nums ${
          rank <= 3
            ? "bg-[#fb7299]/15 text-[#d4507a] dark:text-[#ff8fb3]"
            : "bg-muted text-muted-foreground"
        }`}
      >
        {rank}
      </span>
      {cover !== undefined &&
        (cover ? (
          <img
            src={cover}
            alt=""
            width={32}
            height={32}
            loading="lazy"
            className="size-8 shrink-0 rounded object-cover"
          />
        ) : (
          <div className="size-8 shrink-0 rounded bg-muted" />
        ))}
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline justify-between gap-2">
          <span className="truncate text-sm">{title}</span>
          <span className="shrink-0 text-sm font-semibold tabular-nums">
            {value}
          </span>
        </div>
        <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-muted">
          <div
            className="h-full rounded-full bg-[#fb7299]/70"
            style={{ width: `${pct}%` }}
          />
        </div>
        <p className="mt-0.5 truncate text-xs text-muted-foreground">{sub}</p>
      </div>
    </li>
  )
}

function MiniStat({
  label,
  value,
  hint,
}: {
  label: string
  value: number
  hint: string
}) {
  return (
    <Card className="gap-1 p-4">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="text-2xl font-semibold tabular-nums">
        <Num value={value} />
      </p>
      <p className="truncate text-xs text-muted-foreground" title={hint}>
        {hint}
      </p>
    </Card>
  )
}

function Empty() {
  return (
    <p className="py-6 text-center text-sm text-muted-foreground">暂无数据</p>
  )
}

/** 身份与访问控制的快照（超管与没有店铺的后台账号）。 */
function SystemStats() {
  const usersQ = useQuery({
    queryKey: queryKeys.users.list({ size: 1 }),
    queryFn: () => usersApi.list({ size: 1 }),
  })
  const rolesQ = useQuery({
    queryKey: queryKeys.roles.list(),
    queryFn: rolesApi.list,
  })
  const permsQ = useQuery({
    queryKey: queryKeys.permissions.list(),
    queryFn: permissionsApi.list,
  })
  const groupsQ = useQuery({
    queryKey: queryKeys.groups.list(),
    queryFn: groupsApi.list,
  })
  const menusQ = useQuery({
    queryKey: queryKeys.menus.list(),
    queryFn: menusApi.list,
  })

  const stats = [
    {
      key: "users",
      label: "用户",
      icon: <UsersIcon />,
      value: usersQ.data?.total,
    },
    {
      key: "roles",
      label: "角色",
      icon: <KeyRoundIcon />,
      value: rolesQ.data?.length,
    },
    {
      key: "permissions",
      label: "权限",
      icon: <LayersIcon />,
      value: permsQ.data?.length,
    },
    {
      key: "groups",
      label: "用户组",
      icon: <Users2Icon />,
      value: groupsQ.data?.length,
    },
    {
      key: "menus",
      label: "菜单",
      icon: <ListTreeIcon />,
      value: menusQ.data?.length,
    },
  ]
  return (
    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-5">
      {stats.map((s) => (
        <Card key={s.key}>
          <CardHeader>
            <div className="flex items-center justify-between">
              <CardDescription>{s.label}</CardDescription>
              <span className="text-muted-foreground [&>svg]:size-4">
                {s.icon}
              </span>
            </div>
            <CardTitle className="text-3xl tabular-nums">
              {s.value === undefined ? (
                <Skeleton className="h-8 w-16" />
              ) : (
                <AnimatedNumber value={s.value} />
              )}
            </CardTitle>
          </CardHeader>
          <CardContent />
        </Card>
      ))}
    </div>
  )
}
