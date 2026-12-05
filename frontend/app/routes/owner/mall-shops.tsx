import * as React from "react"
import { Link, useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { gsap } from "gsap"
import { useGSAP } from "@gsap/react"
import {
  Building2Icon,
  EyeIcon,
  EyeOffIcon,
  MoreHorizontalIcon,
  PlusIcon,
  PowerIcon,
  PowerOffIcon,
  Settings2Icon,
  StoreIcon,
} from "lucide-react"
import { toast } from "sonner"

import { AuthImage } from "~/components/auth-image"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import { useConfirm } from "~/components/confirm-dialog"
import { CopyButton } from "~/components/copy-button"
import { ApiError } from "~/lib/api"
import { merchantApi, type Merchant } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { cn } from "~/lib/utils"

gsap.registerPlugin(useGSAP)

const LIST_SIZE = 200

export default function MallShopsPage() {
  return (
    <SuperAdminGate>
      <MallShopsBody />
    </SuperAdminGate>
  )
}

function MallShopsBody() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const navigate = useNavigate()
  const { currentMerchantId, setCurrentMerchantId } = useShop()
  const [query, setQuery] = React.useState("")
  const [debouncedQuery, setDebouncedQuery] = React.useState("")
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(
    null
  )
  const kpiRef = React.useRef<HTMLDivElement>(null)

  React.useEffect(() => {
    const id = window.setTimeout(() => setDebouncedQuery(query.trim()), 300)
    return () => window.clearTimeout(id)
  }, [query])

  const listQuery = useQuery({
    queryKey: queryKeys.merchants.adminList({
      page: 1,
      size: LIST_SIZE,
      q: debouncedQuery || undefined,
    }),
    queryFn: () =>
      merchantApi.adminList({
        page: 1,
        size: LIST_SIZE,
        q: debouncedQuery || undefined,
      }),
    placeholderData: (prev) => prev,
  })

  const items = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? items.length
  const enabledCount = items.filter((m) => m.is_enabled).length
  const disabledCount = items.filter((m) => !m.is_enabled).length
  const hiddenCount = items.filter((m) => m.is_hidden).length

  useGSAP(
    () => {
      const mm = gsap.matchMedia()
      mm.add("(prefers-reduced-motion: no-preference)", () => {
        gsap.from("[data-kpi]", {
          opacity: 0,
          y: 10,
          duration: 0.32,
          stagger: 0.04,
          ease: "power2.out",
        })
      })
    },
    { scope: kpiRef }
  )

  const enableMut = useMutation({
    mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) =>
      merchantApi.adminSetEnabled(id, enabled),
    onSuccess: (_data, vars) => {
      qc.invalidateQueries({ queryKey: queryKeys.merchants.all })
      toast.success(vars.enabled ? "店铺已启用" : "店铺已停用")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "更新失败"),
  })

  const handleToggle = async (m: Merchant) => {
    if (m.is_enabled) {
      const ok = await ask({
        title: `停用「${m.name}」？`,
        description:
          "店铺暂停营业：前台不再展示，商品不能购买，店主和成员也不再是合作创作者；后台仍可进入设置。只想不在前台展示，请用「在前台隐藏」。",
        confirmText: "停用",
        tone: "destructive",
      })
      if (!ok) return
    }
    enableMut.mutate({ id: m.id, enabled: !m.is_enabled })
  }

  const hideMut = useMutation({
    mutationFn: ({ id, hidden }: { id: number; hidden: boolean }) =>
      merchantApi.adminSetHidden(id, hidden),
    onSuccess: (_data, vars) => {
      qc.invalidateQueries({ queryKey: queryKeys.merchants.all })
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      qc.invalidateQueries({ queryKey: queryKeys.categories.all })
      toast.success(vars.hidden ? "店铺已在前台隐藏" : "店铺已在前台显示")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "更新失败"),
  })

  const handleHide = async (m: Merchant) => {
    if (!m.is_hidden) {
      const ok = await ask({
        title: `在前台隐藏「${m.name}」？`,
        description:
          "店铺照常营业，店主和成员仍是合作创作者，已有订单、兑换和授权都不受影响。店铺和它的商品不再出现在店铺列表、商城大厅、搜索和分类里；店铺页和商品页有链接仍能打开。",
        confirmText: "隐藏",
      })
      if (!ok) return
    }
    hideMut.mutate({ id: m.id, hidden: !m.is_hidden })
  }

  const handleUseShop = (m: Merchant) => {
    setCurrentMerchantId(m.id)
    toast.success(`已切换到「${m.name}」`)
  }

  const handleOpenSettings = (m: Merchant) => {
    setCurrentMerchantId(m.id)
    navigate("/owner/mall/shop")
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            店铺管理
          </h1>
          <p className="text-sm text-pretty text-muted-foreground">
            创建店铺、指定店主、启停或在前台隐藏。资料与团队请进入对应店铺设置。
            {listQuery.isPending ? " 加载中..." : ` 共 ${total} 家`}
            {total > LIST_SIZE ? `（已加载前 ${LIST_SIZE} 家）` : ""}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>

      <div ref={kpiRef} className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <KpiCard
          label="全部店铺"
          value={total}
          icon={<Building2Icon className="size-4" />}
        />
        <KpiCard
          label="已启用"
          value={enabledCount}
          icon={<PowerIcon className="size-4" />}
        />
        <KpiCard
          label="已停用"
          value={disabledCount}
          icon={<PowerOffIcon className="size-4" />}
        />
        <KpiCard
          label="前台隐藏"
          value={hiddenCount}
          icon={<EyeOffIcon className="size-4" />}
        />
      </div>

      <OwnerDataGrid<Merchant>
        headerSlot={headerSlot}
        data={items}
        loading={listQuery.isPending}
        errorText={
          listQuery.isError
            ? listQuery.error instanceof ApiError
              ? listQuery.error.message
              : "加载失败"
            : null
        }
        rowId={(m) => m.id}
        rowHeight={52}
        emptyText={
          debouncedQuery ? (
            "没有匹配的店铺"
          ) : items.length === 0 ? (
            <div className="flex flex-col items-center gap-3 py-2">
              <p className="text-sm text-muted-foreground">还没有店铺</p>
              <Button asChild className="active:scale-[0.96]">
                <Link to="/owner/mall/shops/new">
                  <PlusIcon data-icon="inline-start" />
                  创建第一家店铺
                </Link>
              </Button>
            </div>
          ) : (
            "这一栏没有店铺"
          )
        }
        tabs={[
          { value: "all", label: "全部" },
          {
            value: "enabled",
            label: "启用",
            filter: (m) => m.is_enabled,
          },
          {
            value: "disabled",
            label: "停用",
            filter: (m) => !m.is_enabled,
          },
          {
            value: "hidden",
            label: "前台隐藏",
            filter: (m) => !!m.is_hidden,
          },
        ]}
        toolbar={
          <>
            <Input
              placeholder="搜索店名或 code..."
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="max-w-xs"
            />
            <Button asChild className="active:scale-[0.96]">
              <Link to="/owner/mall/shops/new">
                <PlusIcon data-icon="inline-start" />
                创建店铺
              </Link>
            </Button>
          </>
        }
        columns={[
          {
            id: "shop",
            header: "店铺",
            width: 280,
            cell: (m) => {
              const logo = resolveFileUrl(m.logo_url)
              const current = m.id === currentMerchantId
              return (
                <div className="flex min-w-0 items-center gap-2.5">
                  <div
                    className={cn(
                      "size-8 shrink-0 overflow-hidden rounded-lg bg-muted",
                      "outline outline-1 outline-black/10 dark:outline-white/10"
                    )}
                  >
                    {logo ? (
                      <AuthImage
                        src={logo}
                        alt=""
                        className="size-full object-cover"
                      />
                    ) : (
                      <div className="flex size-full items-center justify-center text-muted-foreground">
                        <StoreIcon className="size-3.5" />
                      </div>
                    )}
                  </div>
                  <div className="min-w-0 leading-tight">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-sm font-medium">
                        {m.name}
                      </span>
                      {current ? (
                        <Badge variant="secondary" className="shrink-0">
                          当前
                        </Badge>
                      ) : null}
                    </div>
                    <div className="flex items-center gap-1 font-mono text-[11px] text-muted-foreground">
                      <span className="truncate">{m.code}</span>
                      <CopyButton value={m.code} successMessage="已复制 code" />
                    </div>
                  </div>
                </div>
              )
            },
          },
          {
            id: "status",
            header: "状态",
            width: 140,
            cell: (m) => (
              <div className="flex items-center gap-1">
                {m.is_enabled ? (
                  <Badge variant="secondary">启用</Badge>
                ) : (
                  <Badge variant="outline">停用</Badge>
                )}
                {m.is_hidden ? (
                  <Badge
                    variant="outline"
                    title="前台隐藏：不出现在店铺列表、大厅、搜索和分类里"
                  >
                    <EyeOffIcon data-icon="inline-start" />
                    隐藏
                  </Badge>
                ) : null}
              </div>
            ),
          },
          {
            id: "actions",
            header: "",
            width: 60,
            pin: "end",
            cell: (m) => (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`店铺操作 ${m.name}`}
                    className="active:scale-[0.96]"
                  >
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    <DropdownMenuItem
                      disabled={m.id === currentMerchantId}
                      onClick={() => handleUseShop(m)}
                    >
                      <StoreIcon /> 设为当前店铺
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => handleOpenSettings(m)}>
                      <Settings2Icon /> 进入店铺设置
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      disabled={hideMut.isPending}
                      onClick={() => void handleHide(m)}
                    >
                      {m.is_hidden ? (
                        <>
                          <EyeIcon /> 在前台显示
                        </>
                      ) : (
                        <>
                          <EyeOffIcon /> 在前台隐藏
                        </>
                      )}
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant={m.is_enabled ? "destructive" : "default"}
                    disabled={enableMut.isPending}
                    onClick={() => void handleToggle(m)}
                  >
                    {m.is_enabled ? (
                      <>
                        <PowerOffIcon /> 停用
                      </>
                    ) : (
                      <>
                        <PowerIcon /> 启用
                      </>
                    )}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ),
          },
        ]}
      />
    </div>
  )
}

function KpiCard({
  label,
  value,
  icon,
}: {
  label: string
  value: number
  icon: React.ReactNode
}) {
  return (
    <Card
      data-kpi
      size="sm"
      className="gap-2 px-4 py-3 shadow-[0_1px_2px_rgba(0,0,0,0.04),0_4px_12px_rgba(0,0,0,0.04)]"
    >
      <div className="flex items-center justify-between text-muted-foreground">
        <span className="text-xs font-medium">{label}</span>
        <span className="opacity-70">{icon}</span>
      </div>
      <p className="text-2xl font-semibold tracking-tight tabular-nums">
        {value}
      </p>
    </Card>
  )
}
