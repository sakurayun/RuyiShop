import * as React from "react"
import { Link, matchRoutes, UNSAFE_DataRouterContext, useLocation } from "react-router"

import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb"
import { Separator } from "~/components/ui/separator"
import { SidebarTrigger } from "~/components/ui/sidebar"
import { NotificationBell } from "~/components/notification-bell"
import { useOwnerNavItems } from "~/components/owner-sidebar"
import { ThemeToggle } from "~/components/theme-toggle"
import { ownerNavPages } from "~/lib/owner-nav"

const TITLE_MAP: Record<string, string> = {
  owner: "管理后台",
  users: "用户",
  roles: "角色",
  permissions: "权限",
  groups: "用户组",
  menus: "菜单",
  files: "文件",
  "file-scenes": "文件场景",
  login: "登录",
  signup: "注册",
  "forgot-password": "找回密码",
  // 商城
  mall: "商城",
  shop: "店铺设置",
  shops: "店铺管理",
  products: "商品",
  categories: "分类",
  currencies: "货币",
  orders: "订单",
  "gift-batches": "礼物派单",
  "listing-review": "上架审核",
  mcp: "AI 助手（MCP）",
  setup: "设置向导",
  projects: "工程",
  oauth: "OAuth",
  logistics: "物流",
  carts: "购物车",
  cart: "购物车",
  p: "商品",
  wallet: "钱包",
  account: "账户",
  // 通知/公告
  announcements: "公告",
  notifications: "通知",
  "notification-templates": "通知模板",
  // 系统
  system: "系统",
  bili: "B站",
  // B站回馈礼物
  benefit: "回馈礼物",
  guard: "航海回馈",
  "lucky-bag": "天选福袋",
  "lucky-journey": "天选之旅",
  live: "直播",
  watermark: "水印",
  // 直播子项
  streams: "直播流",
  performers: "主播",
  organizations: "机构",
  channels: "频道",
}

// 页面可以把面包屑的最后一级换成自己的名字（例如版本号）：useBreadcrumbLeaf(label)。
// 只对调用它的那个地址生效，离开页面时恢复默认（数字 ID 显示为「详情」）。
type BreadcrumbLeaf = { path: string; label: string }
let breadcrumbLeaf: BreadcrumbLeaf | null = null
const breadcrumbLeafListeners = new Set<() => void>()

function setBreadcrumbLeaf(next: BreadcrumbLeaf | null) {
  breadcrumbLeaf = next
  breadcrumbLeafListeners.forEach((fn) => fn())
}

function subscribeBreadcrumbLeaf(fn: () => void) {
  breadcrumbLeafListeners.add(fn)
  return () => {
    breadcrumbLeafListeners.delete(fn)
  }
}

export function useBreadcrumbLeaf(label: string | null | undefined) {
  const { pathname } = useLocation()
  React.useEffect(() => {
    if (!label) return
    const mine = { path: pathname, label }
    setBreadcrumbLeaf(mine)
    return () => {
      if (breadcrumbLeaf === mine) setBreadcrumbLeaf(null)
    }
  }, [pathname, label])
}

function humanize(seg: string, segments: string[], idx: number, navTitle?: string) {
  if (seg === "new" && segments[idx - 1] === "shops") return "创建店铺"
  if (seg === "new" && segments[idx - 1] === "products") return "新建商品"
  if (TITLE_MAP[seg]) return TITLE_MAP[seg]
  // 侧栏菜单里有这个地址：用菜单标题（不再显示英文路径）
  if (navTitle) return navTitle
  // 路径参数（数字 ID 或形如 ORDxxx 的订单号等）统一显示为"详情"
  const decoded = decodeURIComponent(seg)
  if (/^\d+$/.test(decoded) || /^[A-Z0-9_-]{4,}$/i.test(decoded)) return "详情"
  return decoded
}

type Crumb = { href: string; label: string; last: boolean; link: boolean }

export function SiteHeader() {
  const { pathname } = useLocation()
  const segments = pathname.split("/").filter(Boolean)
  const router = React.useContext(UNSAFE_DataRouterContext)?.router
  const { items } = useOwnerNavItems()
  const pages = React.useMemo(() => ownerNavPages(items), [items])
  const leaf = React.useSyncExternalStore(
    subscribeBreadcrumbLeaf,
    () => breadcrumbLeaf,
    () => null
  )

  // 上级能不能点：真实页面（路由命中且不是兜底路由），或者侧栏里有页面在它下面的分组地址
  // （「商城」/owner/mall 等，兜底路由会跳到组内第一个页面）。别的上级（如 /owner/users/5）只显示文字，不再点出 404。
  const navigable = (href: string) => {
    if (pages.some((p) => p.path.startsWith(href + "/"))) return true
    if (!router) return true
    const matches = matchRoutes(router.routes as Parameters<typeof matchRoutes>[0], href)
    const leaf = matches?.[matches.length - 1]?.route
    return !!leaf && leaf.path !== "*"
  }

  const crumbs: Crumb[] = segments.map((seg, idx) => {
    const href = "/" + segments.slice(0, idx + 1).join("/")
    const navTitle = pages.find((p) => p.path === href)?.title
    const last = idx === segments.length - 1
    const label =
      last && leaf && leaf.path === pathname
        ? leaf.label
        : humanize(seg, segments, idx, navTitle)
    return { href, label, last, link: !last && navigable(href) }
  })

  // For "/owner" alone, surface a "概览" leaf so users see where they are.
  if (segments[0] === "owner" && segments.length === 1) {
    crumbs.push({ href: "/owner", label: "概览", last: true, link: false })
    crumbs[0].last = false
    crumbs[0].link = true
  }

  return (
    <header className="flex h-(--header-height) shrink-0 items-center gap-2 border-b transition-[width,height] ease-linear group-has-data-[collapsible=icon]/sidebar-wrapper:h-(--header-height)">
      <div className="flex w-full items-center gap-1 px-4 lg:gap-2 lg:px-6">
        <SidebarTrigger className="-ml-1" />
        <Separator
          orientation="vertical"
          className="mx-2 data-[orientation=vertical]:h-4"
        />
        <div className="flex flex-1 items-center gap-1 lg:gap-2">
          {crumbs.length === 0 ? (
            <h1 className="text-base font-medium">首页</h1>
          ) : (
            <Breadcrumb>
              <BreadcrumbList className="text-base">
                {crumbs.map((c, i) => (
                  // 同一 href 可能出现两次（例如 "/owner" 后追加"概览"叶子），用 index 兜底唯一性
                  <React.Fragment key={`${c.href}#${i}`}>
                    <BreadcrumbItem>
                      {c.last ? (
                        <BreadcrumbPage className="font-medium">
                          {c.label}
                        </BreadcrumbPage>
                      ) : c.link ? (
                        <BreadcrumbLink asChild>
                          <Link to={c.href}>{c.label}</Link>
                        </BreadcrumbLink>
                      ) : (
                        <span className="text-muted-foreground">{c.label}</span>
                      )}
                    </BreadcrumbItem>
                    {i < crumbs.length - 1 && <BreadcrumbSeparator />}
                  </React.Fragment>
                ))}
              </BreadcrumbList>
            </Breadcrumb>
          )}
        </div>
        <div className="flex items-center gap-1">
          <ThemeToggle className="size-9 rounded-md text-foreground/70 hover:bg-muted/80 hover:text-foreground" />
          <NotificationBell />
        </div>
      </div>
    </header>
  )
}
