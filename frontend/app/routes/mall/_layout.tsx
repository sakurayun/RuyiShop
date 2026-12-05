import * as React from "react"
import { Link, Outlet, useLocation, useNavigate, useParams } from "react-router"
import { SiteFooter } from "~/components/site-footer"
import {
  ArrowLeftIcon,
  BellIcon,
  ChevronRightIcon,
  HomeIcon,
  LayoutGridIcon,
  LogOutIcon,
  MapPinIcon,
  MenuIcon,
  ScrollTextIcon,
  SearchIcon,
  UserCogIcon,
  WalletIcon,
  ShoppingBagIcon,
  ShoppingCartIcon,
  StarIcon,
  StoreIcon,
  TagIcon,
  TicketCheckIcon,
} from "lucide-react"
import { toast } from "sonner"
import { useQuery } from "@tanstack/react-query"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Skeleton } from "~/components/ui/skeleton"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { useAuth } from "~/lib/auth"
import { cn } from "~/lib/utils"
import { ThemeToggle } from "~/components/theme-toggle"
import { AddressPickerDialog } from "~/components/address/address-picker-dialog"
import { categoryApi, merchantApi } from "~/lib/api/mall"
import { systemSettingApi } from "~/lib/api/system-setting"
import { isProductPath, storefrontCodeOf, storefrontPath } from "~/lib/shop-paths"
import { buildTree, findPath, type CategoryNode } from "~/lib/category-tree"
import { queryKeys } from "~/lib/query-keys"
import { PageTransition } from "~/components/page-transition"
import {
  Sheet,
  SheetContent,
  SheetTitle,
} from "~/components/ui/sheet"
import { useCart } from "~/components/cart-context"
import { CartView } from "~/components/cart-view"
import { OrdersView } from "~/components/orders-view"
import {
  RightPanelProvider,
  useRightPanel,
} from "~/components/right-panel/right-panel-provider"
import { RightPanelHost } from "~/components/right-panel/right-panel-host"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { MallNotificationModal } from "~/components/mall-notification-modal"
import { TopAnnouncementBar } from "~/components/top-announcement-bar"
import { announcementsApi } from "~/lib/api/announcements"
import { notificationsApi } from "~/lib/api/notifications"
import { MallSearchProvider, useMallSearch } from "~/lib/mall-search"

// 旧的相对路径 `import { useMallSearch } from "./_layout"` 仍然可用：通过此处再导出。
export { useMallSearch }

export default function MallLayout() {
  return (
    <MallSearchProvider>
      {/* 在 mall 内部嵌套一层独立的右侧面板上下文：
          挤压范围被限制在上半 flex row（侧栏 + 主面板），
          下方公告条保持原宽度不变。 */}
      <RightPanelProvider closeOnRouteChange={false}>
        <Inner />
      </RightPanelProvider>
    </MallSearchProvider>
  )
}

function Inner() {
  const { user } = useAuth()
  const { shopCode } = useParams()
  const appearanceQuery = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })
  const storefrontQuery = useQuery({
    queryKey: queryKeys.merchants.publicDetail(shopCode ?? ""),
    queryFn: () => merchantApi.publicGet(shopCode!),
    enabled: !!shopCode,
    staleTime: 60_000,
  })
  const { setCategoryId } = useMallSearch()
  const prevShopCode = React.useRef(shopCode)
  React.useEffect(() => {
    if (prevShopCode.current !== shopCode) {
      prevShopCode.current = shopCode
      setCategoryId(null)
    }
  }, [shopCode, setCategoryId])
  const [notifyOpen, setNotifyOpen] = React.useState(false)
  const [addressOpen, setAddressOpen] = React.useState(false)
  const [mobileNavOpen, setMobileNavOpen] = React.useState(false)
  // 路由变化时自动收起移动端侧栏抽屉
  const { pathname } = useLocation()
  React.useEffect(() => {
    setMobileNavOpen(false)
  }, [pathname])

  // 顶部铃铛上的未读小红点（通知 + 公告）
  const ntfUnread = useQuery({
    queryKey: queryKeys.notifications.unread(),
    queryFn: () => notificationsApi.unreadCount(),
    enabled: !!user,
    refetchInterval: 60_000,
  })
  const annUnread = useQuery({
    queryKey: queryKeys.announcements.unread(),
    queryFn: () => announcementsApi.unreadCount(),
    enabled: !!user,
    refetchInterval: 60_000,
  })
  const unreadTotal =
    (ntfUnread.data?.unread ?? 0) + (annUnread.data?.unread ?? 0)

  const brandName = shopCode
    ? (storefrontQuery.data?.name ?? shopCode)
    : (appearanceQuery.data?.profile?.anchor_name?.trim() || "PointShop")
  const logo = shopCode
    ? resolveFileUrl(storefrontQuery.data?.logo_url)
    : null

  return (
    // 商城铺满整个窗口：不用 PublicShell（后台可配的背景色 / 背景图 / 毛玻璃都不在 /mall 显示），
    // 外层面板贴边铺满；内部页面面板是圆角白卡，右侧和底部留出外边距。
    <div className="relative isolate h-svh overflow-clip bg-sidebar">
      <div className="flex h-svh flex-col">
        {/* 上半部分：侧栏 + 主面板 + 右侧抽屉 共同放在一个 flex row 内，
            抽屉打开时只挤压本 row 的宽度，不影响下方公告条。 */}
        <div className="flex min-h-0 flex-1">
          {/* 外层面板：包住"侧栏 + 内部页面面板" */}
          <div className="flex min-w-0 flex-1 overflow-hidden bg-sidebar text-sidebar-foreground">
          {/* 左侧导航区域（桌面）：直接位于外层面板内部，无独立圆角；移动端隐藏，由顶栏汉堡按钮唤起 Sheet。 */}
          <aside className="hidden md:flex w-56 shrink-0 flex-col">
            <MallSideNavContent
              logo={logo}
              shopName={brandName}
              shopCode={shopCode}
            />
          </aside>
          {/* 右侧列：顶部工具条（在白色面板外、坐落于浅色外层面板上），下方为白色页面面板 */}
          <div className="flex min-w-0 flex-1 flex-col md:mr-[0.6vw] md:mb-[0.6vw]">
            {/* 顶部工具条：左侧搜索框，右侧购物车 / 通知 / 头像 */}
            <header className="flex h-[3svh] min-h-14 shrink-0 items-center gap-1.5 md:gap-3 px-1">
              {/* 移动端：汉堡按钮唤起侧栏 Sheet */}
              <button
                type="button"
                onClick={() => setMobileNavOpen(true)}
                aria-label="打开侧栏导航"
                className={cn(
                  "md:hidden inline-flex size-9 shrink-0 items-center justify-center rounded-full text-foreground transition-[background-color,scale] duration-150 hover:bg-muted/80 active:scale-[0.96]",
                  "bg-background",
                )}
              >
                <MenuIcon className="size-4" />
              </button>
              <BackToMallButton />
              <SearchBar />
              {/* 移动端：搜索框 / 返回按钮均隐藏后，需要一个 flex-1 占位把右侧操作推到行尾。
                  桌面端 (md+) 搜索框自身就是 flex-1，本占位会被 hidden 撤掉。 */}
              <div className="flex-1 md:hidden" aria-hidden />
              <span className="hidden md:contents">
                <TopbarIconButton
                  label="收货地址"
                  onClick={() => setAddressOpen(true)}
                >
                  <MapPinIcon className="size-4" />
                </TopbarIconButton>
              </span>
              <TopbarIconButton
                label="通知"
                onClick={() => setNotifyOpen(true)}
                badge={unreadTotal > 0 ? (unreadTotal > 99 ? "99+" : String(unreadTotal)) : undefined}
              >
                <BellIcon
                  className={cn(
                    "size-4",
                    unreadTotal > 0 &&
                      "origin-top motion-safe:animate-bell-shake",
                  )}
                />
              </TopbarIconButton>
              <ThemeToggle className="hidden md:inline-flex size-9 rounded-full text-foreground hover:bg-muted/80 hover:text-foreground active:scale-[0.96] bg-background" />
              <TopbarAvatar />
              <OrdersTopbarCard />
              <CartTopbarCard />
            </header>
            {/* 白色页面面板：圆角卡片、无描边，右侧 / 底部的外边距由右侧列的 margin 留出 */}
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-none bg-background text-foreground md:rounded-2xl">
              <main className="min-h-0 flex-1 overflow-x-clip overflow-y-auto">
                {/* 长商品列表需撑开容器，避免溢出内容与后续页脚重叠。 */}
                <PageTransition className="h-auto min-h-full">
                  <Outlet />
                </PageTransition>
                <SiteFooter className="md:border-t-0" />
              </main>
            </div>
          </div>
        </div>
          {/* 右侧抽屉：与外层面板同处一行，打开时只挤压本行宽度。 */}
          <RightPanelHost variant="floating" />
        </div>
        {/* 底部公告条：只在有公告时出现（用户信息与积分在顶栏头像菜单 / 我的钱包里）。移动端隐藏。 */}
        <TopAnnouncementBar />
      </div>
      {/* 移动端侧栏抽屉：与桌面 aside 内容一致 */}
      <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
        <SheetContent
          side="left"
          className="w-72 max-w-[85vw] bg-sidebar p-0 text-sidebar-foreground"
        >
          <SheetTitle className="sr-only">商城导航</SheetTitle>
          <MallSideNavContent
            logo={logo}
            shopName={brandName}
            shopCode={shopCode}
          />
        </SheetContent>
      </Sheet>
      <MallNotificationModal open={notifyOpen} onOpenChange={setNotifyOpen} />
      <AddressPickerDialog
        open={addressOpen}
        onOpenChange={setAddressOpen}
        title="收货地址管理"
        subtitle="管理你保存的收货地址，下单时可直接选用。"
        confirmText="完成"
        onConfirm={() => setAddressOpen(false)}
      />
    </div>
  )
}

function MallSideNavContent({
  logo,
  shopName,
  shopCode,
}: {
  logo: string | null | undefined
  shopName: string
  shopCode?: string
}) {
  return (
    <div className="flex h-full flex-col">
      <Link
        to={storefrontPath(shopCode)}
        className="flex h-14 items-center gap-2 px-4 font-semibold tracking-tight"
      >
        {logo ? (
          <AuthImage
            src={logo}
            alt={shopName}
            className="size-6 rounded-md object-cover outline outline-[1px] -outline-offset-1 outline-black/5"
            wrapperClassName="size-6 rounded-md"
            fallback={<ShoppingBagIcon className="size-5" />}
          />
        ) : (
          <ShoppingBagIcon className="size-5" />
        )}
        <span className="truncate">{shopName}</span>
      </Link>
      <nav className="mall-side-nav flex flex-1 flex-col gap-1 overflow-y-auto p-3 text-sm">
        <ExternalNavItem to="/home" icon={<HomeIcon className="size-4" />} label="首页" />
        <div className="my-1 h-px shrink-0 bg-border/60" />
        <MallHomeNavItem />
        <CategoryTreeNav />
      </nav>
    </div>
  )
}

const navItemBase =
  "group/nav relative flex h-10 shrink-0 items-center gap-2 rounded-xl px-3 text-sm font-medium transition-[background-color,box-shadow,scale,color] duration-150 active:scale-[0.98]"

// nav-row-inactive 是给 CSS 的 hook：在玻璃模式 + 浅色蒙版底下，
// 仅覆盖"非激活项"的颜色到接近 foreground，保证图标 / 文字在亮色背景图上仍清晰；
// 关闭玻璃时保持原 muted-foreground，避免回归。
const navItemInactive =
  "nav-row-inactive text-muted-foreground hover:bg-muted hover:text-foreground"

// 活动态：使用后台配置的品牌主色 + 柔和投影（无渐变）
const navItemActive =
  "text-white bg-[var(--brand-primary)] shadow-[0_2px_6px_-2px_rgba(0,0,0,0.18)]"

function ActiveStar() {
  return (
    <StarIcon
      className="ml-auto size-4 fill-yellow-300 text-yellow-300 drop-shadow-[0_1px_1px_rgba(0,0,0,0.25)]"
      aria-hidden
    />
  )
}

function ExternalNavItem({
  to,
  icon,
  label,
  exact,
}: {
  to: string
  icon: React.ReactNode
  label: string
  exact?: boolean
}) {
  const { pathname } = useLocation()
  const isActive = exact ? pathname === to : pathname === to || pathname.startsWith(`${to}/`)
  return (
    <Link
      to={to}
      className={cn(
        navItemBase,
        isActive ? navItemActive : navItemInactive,
      )}
    >
      {icon}
      <span>{label}</span>
      {isActive && <ActiveStar />}
    </Link>
  )
}

function MallHomeNavItem() {
  const { pathname } = useLocation()
  const { shopCode } = useParams()
  const { categoryId, setCategoryId } = useMallSearch()
  const navigate = useNavigate()
  const home = storefrontPath(shopCode)
  // 只有逛商品的页面（商城首页、店铺、商品详情）算"浏览全部商品"；购物车、订单、钱包等子页各有
  // 自己的导航高亮，进入时不应再点亮"全部商品"（否则形成双高亮）。
  const inMallScope =
    pathname === home ||
    pathname === `${home}/` ||
    pathname === "/" ||
    storefrontCodeOf(pathname) != null ||
    isProductPath(pathname)
  const isActive = inMallScope && categoryId === null
  return (
    <button
      type="button"
      onClick={() => {
        setCategoryId(null)
        if (pathname !== home) navigate(home)
      }}
      className={cn(
        navItemBase,
        "w-full text-left",
        isActive ? navItemActive : navItemInactive,
      )}
    >
      <LayoutGridIcon className="size-4 shrink-0" aria-hidden />
      <span>全部商品</span>
      {isActive && <ActiveStar />}
    </button>
  )
}

function CategoryTreeNav() {
  const { categoryId, setCategoryId } = useMallSearch()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const { shopCode } = useParams()
  const hallPath = storefrontPath(shopCode)
  const onHall =
    pathname === "/" ||
    pathname === hallPath ||
    pathname === `${hallPath}/`
  const shopQuery = useQuery({
    queryKey: queryKeys.merchants.publicDetail(shopCode ?? ""),
    queryFn: () => merchantApi.publicGet(shopCode!),
    enabled: onHall && !!shopCode,
    staleTime: 60_000,
  })
  const catQuery = useQuery({
    queryKey: queryKeys.categories.publicList({
      merchant_id: shopQuery.data?.id,
    }),
    queryFn: () =>
      categoryApi.publicList({
        merchant_id: shopCode ? shopQuery.data?.id : undefined,
      }),
    enabled: onHall && (!shopCode || !!shopQuery.data?.id),
  })
  const tree = React.useMemo(
    () => (catQuery.data ? buildTree(catQuery.data) : []),
    [catQuery.data],
  )
  // 根据当前选中分类，展开其祖先链
  const [expanded, setExpanded] = React.useState<Set<number>>(new Set())
  React.useEffect(() => {
    if (categoryId == null) return
    const path = findPath(tree, categoryId)
    if (path.length === 0) return
    setExpanded((prev) => {
      const next = new Set(prev)
      for (const n of path) next.add(n.id)
      return next
    })
  }, [categoryId, tree])

  const toggle = (id: number) =>
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  const select = (id: number) => {
    setCategoryId(id)
    if (pathname !== hallPath) navigate(hallPath)
  }

  // 不在大厅时一律不渲染分类区，避免"全部商品"按钮下方挂着无关树
  if (!onHall) return null
  if ((shopCode && shopQuery.isPending) || catQuery.isPending) {
    return (
      <div className="mt-1 flex shrink-0 flex-col gap-1.5 pl-4 pr-1">
        {Array.from({ length: 3 }).map((_, i) => (
          <Skeleton key={i} className="h-8 w-full rounded-2xl" />
        ))}
      </div>
    )
  }
  if (tree.length === 0) {
    return (
      <div className="mt-1 shrink-0 pl-6 pr-3 py-2 text-xs text-muted-foreground/70">
        暂无分类
      </div>
    )
  }
  return (
    <>
      <style>{`
        @keyframes mall-cat-row-in {
          from { opacity: 0; transform: translateY(-2px); }
          to   { opacity: 1; transform: translateY(0); }
        }
        .mall-cat-row-in { animation: mall-cat-row-in 220ms cubic-bezier(0.22,1,0.36,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .mall-cat-row-in { animation: none !important; }
        }
      `}</style>
      <div className="mt-1 flex shrink-0 flex-col gap-0.5" role="tree">
        {tree.map((n, i) => (
          <CategoryNavBranch
            key={n.id}
            node={n}
            depth={0}
            index={i}
            activeId={categoryId}
            expanded={expanded}
            onToggle={toggle}
            onSelect={select}
          />
        ))}
      </div>
    </>
  )
}

function CategoryNavBranch({
  node,
  depth,
  index,
  activeId,
  expanded,
  onToggle,
  onSelect,
}: {
  node: CategoryNode
  depth: number
  index: number
  activeId: number | null
  expanded: Set<number>
  onToggle: (id: number) => void
  onSelect: (id: number) => void
}) {
  const hasChildren = node.children.length > 0
  const isOpen = expanded.has(node.id)
  const isActive = activeId === node.id
  return (
    <>
      <div
        role="treeitem"
        aria-expanded={hasChildren ? isOpen : undefined}
        aria-selected={isActive}
        className={cn(
          navItemBase,
          "mall-cat-row-in w-full transition-transform",
          isActive
            ? cn(navItemActive, "scale-[0.92] translate-x-2")
            : navItemInactive,
        )}
        style={{
          paddingLeft: 24 + depth * 16,
          animationDelay: `${Math.min(index, 8) * 30}ms`,
          transformOrigin: "left center",
        }}
      >
        {hasChildren ? (
          <button
            type="button"
            aria-label={isOpen ? "收起子分类" : "展开子分类"}
            onClick={(e) => {
              e.stopPropagation()
              onToggle(node.id)
            }}
            className="-ml-1 grid size-6 place-items-center rounded-md hover:bg-foreground/5 active:scale-95 transition-transform motion-reduce:transition-none"
          >
            <ChevronRightIcon
              className={cn(
                "size-3.5 transition-transform duration-200 ease-out motion-reduce:transition-none",
                isOpen && "rotate-90",
              )}
            />
          </button>
        ) : (
          <TagIcon className="size-3.5 shrink-0 opacity-50" />
        )}
        <button
          type="button"
          onClick={() => onSelect(node.id)}
          className="flex flex-1 items-center gap-2 truncate rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-foreground/30"
          title={node.name}
        >
          <span className="truncate">{node.name}</span>
          {isActive && <ActiveStar />}
        </button>
      </div>
      {hasChildren && isOpen && (
        <div role="group" className="flex flex-col gap-0.5">
          {node.children.map((c, i) => (
            <CategoryNavBranch
              key={c.id}
              node={c}
              depth={depth + 1}
              index={i}
              activeId={activeId}
              expanded={expanded}
              onToggle={onToggle}
              onSelect={onSelect}
            />
          ))}
        </div>
      )}
    </>
  )
}

export function useOpenCartPanel() {
  const { open, close } = useRightPanel()
  return React.useCallback(() => {
    open({
      kind: "cart",
      title: "购物车",
      content: <CartView onAfterNavigate={close} />,
    })
  }, [open, close])
}

function useOpenOrdersPanel() {
  const { open, close } = useRightPanel()
  return React.useCallback(() => {
    open({
      kind: "orders",
      title: "我的订单",
      content: <OrdersView onBeforeNavigate={close} />,
    })
  }, [open, close])
}

function OrdersTopbarCard() {
  const openOrders = useOpenOrdersPanel()
  const { isOpen, kind } = useRightPanel()
  const isActive = isOpen && kind === "orders"
  return (
    <button
      type="button"
      onClick={openOrders}
      aria-label="我的订单"
      className={cn(
        "group/orders relative inline-flex h-9 w-9 md:w-auto shrink-0 items-center justify-center gap-2 rounded-full px-0 md:px-3 text-sm font-medium",
        "transition-[background-color,color,scale,box-shadow] duration-150 active:scale-[0.96]",
        isActive
          ? "bg-[var(--brand-primary)] text-white shadow-[0_2px_6px_-2px_rgba(0,0,0,0.18)]"
          : "bg-background text-foreground hover:bg-muted/80",
      )}
    >
      <ScrollTextIcon className="size-4" />
      <span className="hidden md:inline leading-none">订单</span>
    </button>
  )
}


// 顶部工具条共用：白色底，无阴影
const softControl = "bg-background"

// 当前不在商城首页时，搜索框左侧显示"返回商城"按钮
function BackToMallButton() {
  const { pathname } = useLocation()
  const navigate = useNavigate()
  if (pathname === "/") return null
  return (
    <button
      type="button"
      onClick={() => navigate("/")}
      aria-label="返回商城"
      className={cn(
        "hidden md:inline-flex h-9 shrink-0 items-center gap-1.5 rounded-full px-2.5 md:px-3 text-sm font-medium transition-[background-color,scale] duration-150 active:scale-[0.96] hover:bg-muted/80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
        softControl,
      )}
    >
      <ArrowLeftIcon className="size-4" />
      <span className="hidden md:inline">返回商城</span>
    </button>
  )
}

// 高亮 query 命中部分（大小写不敏感）
function SearchBar() {
  const { query, setQuery } = useMallSearch()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  return (
    <div
      className={cn(
        "hidden h-9 min-w-0 flex-1 items-center gap-2 rounded-full px-4 md:flex",
        softControl,
      )}
    >
      <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
      <input
        type="text"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value)
          // 在非 hall 页面键入时，自动跳回商城首页查看搜索结果
          if (e.target.value && pathname !== "/") {
            navigate("/")
          }
        }}
        placeholder="搜索商品..."
        className="min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground"
      />
    </div>
  )
}

function TopbarIconButton({
  children,
  to,
  label,
  onClick,
  badge,
}: {
  children: React.ReactNode
  to?: string
  label: string
  onClick?: () => void
  badge?: string
}) {
  const className = cn(
    "relative inline-flex size-9 shrink-0 items-center justify-center rounded-full text-foreground transition-[background-color,scale] duration-150 hover:bg-muted/80 active:scale-[0.96]",
    softControl,
  )
  const inner = (
    <>
      {children}
      {badge && (
        <span className="absolute -right-0.5 -top-0.5 inline-flex h-4 min-w-[16px] items-center justify-center rounded-full bg-[var(--brand-primary)] px-1 text-[10px] font-medium text-white">
          {badge}
        </span>
      )}
    </>
  )
  if (to) {
    return (
      <Link to={to} aria-label={label} className={className}>
        {inner}
      </Link>
    )
  }
  return (
    <button type="button" aria-label={label} onClick={onClick} className={className}>
      {inner}
    </button>
  )
}

function CartTopbarCard() {
  const cart = useCart()
  const count = cart.items.reduce((s, it) => s + it.qty, 0)
  const openCart = useOpenCartPanel()
  const { isOpen, kind } = useRightPanel()
  // 仅当当前展示的是购物车面板时才高亮，订单面板打开时不应误触发。
  const isActive = isOpen && kind === "cart"
  return (
    <button
      type="button"
      onClick={openCart}
      aria-label={`购物车${count > 0 ? `（${count} 件）` : ""}`}
      className={cn(
        "group/cart relative inline-flex h-9 w-9 md:w-auto shrink-0 items-center justify-center gap-2 rounded-full px-0 md:pl-3 text-sm font-medium",
        count > 0 ? "md:pr-1.5" : "md:pr-4",
        "transition-[background-color,color,scale,box-shadow] duration-150 active:scale-[0.96]",
        isActive
          ? "bg-[var(--brand-primary)] text-white shadow-[0_2px_6px_-2px_rgba(0,0,0,0.18)]"
          : "bg-background text-foreground hover:bg-muted/80",
      )}
    >
      <ShoppingCartIcon className="size-4" />
      <span className="hidden md:inline leading-none">购物车</span>
      {count > 0 && (
        <span
          className={cn(
            /* 桌面：内嵌 size-6 圆徽标；移动端：右上角悬浮小圆点。 */
            "items-center justify-center rounded-full font-semibold tabular-nums leading-none",
            "absolute -right-0.5 -top-0.5 inline-flex h-4 min-w-[16px] px-1 text-[10px] md:static md:size-6 md:px-0 md:text-xs",
            isActive
              ? "bg-white text-[var(--brand-primary)]"
              : "bg-[var(--brand-primary)] text-white",
          )}
        >
          {count > 99 ? "99+" : count}
        </span>
      )}
    </button>
  )
}

function TopbarAvatar() {
  const { user, logout, canEnterOwner } = useAuth()
  const navigate = useNavigate()
  const openOrders = useOpenOrdersPanel()
  const name = user?.nickname || user?.username || ""
  const initial = (name || "?").slice(0, 1).toUpperCase()
  const avatar = user?.avatar
  if (!user) {
    return (
      <Link
        to="/login"
        className={cn(
          "inline-flex h-9 shrink-0 items-center rounded-full px-4 text-sm font-medium text-foreground transition-colors hover:bg-muted/80",
          softControl,
        )}
      >
        登录
      </Link>
    )
  }
  const handleLogout = async () => {
    try {
      await logout()
      toast.success("已退出登录")
      navigate("/login")
    } catch {
      toast.error("退出登录失败")
    }
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`${name} · 账户菜单`}
          className={cn(
            "inline-flex shrink-0 items-center rounded-full transition-[scale] duration-150 active:scale-[0.96] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
          )}
        >
          <Avatar className="size-8">
            {avatar && (
              <AvatarImage src={resolveFileUrl(avatar) ?? avatar} alt={name} />
            )}
            <AvatarFallback>{initial}</AvatarFallback>
          </Avatar>
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" sideOffset={8} className="min-w-52">
        <DropdownMenuLabel className="flex items-center gap-2">
          <Avatar className="size-8">
            {avatar && (
              <AvatarImage src={resolveFileUrl(avatar) ?? avatar} alt={name} />
            )}
            <AvatarFallback>{initial}</AvatarFallback>
          </Avatar>
          <div className="flex min-w-0 flex-col leading-tight">
            <span className="truncate text-sm font-medium">{name}</span>
            {user.bili_uid && (
              <span className="truncate text-[11px] tabular-nums text-muted-foreground">
                UID {user.bili_uid}
              </span>
            )}
          </div>
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={(e) => {
            e.preventDefault()
            navigate("/wallet")
          }}
        >
          <WalletIcon className="size-4" />
          我的钱包
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={(e) => {
            e.preventDefault()
            navigate("/account")
          }}
        >
          <UserCogIcon className="size-4" />
          账号信息
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={(e) => {
            e.preventDefault()
            openOrders()
          }}
        >
          <ScrollTextIcon className="size-4" />
          我的订单
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={(e) => {
            e.preventDefault()
            navigate("/workshop-redemptions")
          }}
        >
          <TicketCheckIcon className="size-4" />
          订单兑换
        </DropdownMenuItem>
        {canEnterOwner ? (
          <DropdownMenuItem
            onSelect={(e) => {
              e.preventDefault()
              navigate("/owner/mall/shop")
            }}
          >
            <StoreIcon className="size-4" />
            管理店铺
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuSeparator />
        <DropdownMenuItem
          variant="destructive"
          onSelect={(e) => {
            e.preventDefault()
            void handleLogout()
          }}
        >
          <LogOutIcon className="size-4" />
          退出登录
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
