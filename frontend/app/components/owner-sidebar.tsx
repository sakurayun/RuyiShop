import * as React from "react"
import { Link } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { ArrowLeftIcon, ShieldCheckIcon, StoreIcon } from "lucide-react"

import { NavMain } from "~/components/nav-main"
import { NavUser } from "~/components/nav-user"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "~/components/ui/sidebar"
import { menusApi } from "~/lib/api/menus"
import type { MyMenu } from "~/lib/api/types"
import {
  FALLBACK_OWNER_NAV,
  groupOwnerNavBySection,
  pruneOnlySuperNav,
  type OwnerNavItem,
} from "~/lib/owner-nav"
import { useAuth } from "~/lib/auth"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"

type OwnerSidebarProps = React.ComponentProps<typeof Sidebar> & {
  user?: { name: string; email: string; avatar: string }
}

/** 将后端 MyMenu 树转为侧栏 Nav 结构；剪掉无 path 且无子节点的空文件夹。 */
function myMenusToNav(nodes: MyMenu[]): OwnerNavItem[] {
  const walk = (list: MyMenu[]): OwnerNavItem[] =>
    list
      .map((n) => {
        const children = walk(n.children ?? [])
        const path = n.path?.trim() || undefined
        if (!path && children.length === 0) return null
        const section = n.section?.trim() || undefined
        const navKindRaw = n.nav_kind?.trim() || ""
        const navKind =
          navKindRaw === "label" || navKindRaw === "folder"
            ? navKindRaw
            : undefined
        const item: OwnerNavItem = {
          code: n.code,
          title: n.title,
          path,
          icon: n.icon,
          end: path === "/owner",
          section,
          navKind,
          children: children.length ? children : undefined,
        }
        return item
      })
      .filter((x): x is OwnerNavItem => x != null)
  return walk(nodes)
}

/**
 * 当前用户的后台导航树：菜单接口（按角色过滤），加载中 / 失败时用静态降级树。
 * 侧栏、顶部面包屑、分组地址的跳转（routes/owner/section.tsx）共用。
 * ready = 菜单接口已有结果（成功或失败），之后 items 不会再因加载完成而变化。
 */
export function useOwnerNavItems(): { items: OwnerNavItem[]; ready: boolean } {
  const { isSuperAdmin } = useAuth()
  const menusQ = useQuery({
    queryKey: queryKeys.menus.mine(),
    queryFn: () => menusApi.myMenus(),
    staleTime: 60_000,
  })
  const items = React.useMemo(
    () =>
      menusQ.isSuccess
        ? myMenusToNav(menusQ.data ?? [])
        : pruneOnlySuperNav(FALLBACK_OWNER_NAV, isSuperAdmin),
    [menusQ.isSuccess, menusQ.data, isSuperAdmin],
  )
  return { items, ready: menusQ.isSuccess || menusQ.isError }
}

export function OwnerSidebar({ user, ...props }: OwnerSidebarProps) {
  const navUser = user ?? {
    name: "owner",
    email: "owner@pointshop.local",
    avatar: "",
  }

  const { items } = useOwnerNavItems()
  const navSections = React.useMemo(() => groupOwnerNavBySection(items), [items])

  return (
    <Sidebar collapsible="icon" {...props}>
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              asChild
              tooltip="管理后台"
              className="data-[slot=sidebar-menu-button]:p-1.5!"
            >
              <Link to="/owner">
                <ShieldCheckIcon className="size-5!" />
                <span className="text-base font-semibold">管理后台</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      {/* gap-0：分组间距由各 SidebarGroup 自身 padding 控制，避免 gap-2 + 空 Group 叠出大空洞 */}
      <SidebarContent className="gap-0">
        <SidebarGroup className="pb-1">
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild tooltip="返回商城">
                  <Link to="/">
                    <ArrowLeftIcon />
                    <span>返回商城</span>
                  </Link>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <ShopSwitcher />
        {navSections.map((sec) => (
          <NavMain
            key={sec.key || "__default__"}
            label={sec.label}
            items={sec.items}
          />
        ))}
      </SidebarContent>
      <SidebarFooter>
        <NavUser user={navUser} />
      </SidebarFooter>
    </Sidebar>
  )
}

function ShopSwitcher() {
  const { shops, currentMerchantId, setCurrentMerchantId } = useShop()
  if (shops.length === 0) return null
  const value = currentMerchantId ? String(currentMerchantId) : ""
  return (
    <SidebarGroup className="pt-0 pb-1">
      <SidebarGroupContent>
        <div className="px-2">
          <Select
            value={value}
            onValueChange={(v) => setCurrentMerchantId(Number(v))}
          >
            <SelectTrigger
              size="sm"
              className="h-8 w-full"
              aria-label="当前店铺"
            >
              <StoreIcon className="size-3.5 shrink-0 text-muted-foreground" />
              <SelectValue placeholder="选择店铺" />
            </SelectTrigger>
            <SelectContent>
              {shops.map((s) => (
                <SelectItem key={s.id} value={String(s.id)}>
                  {s.name}
                  {!s.is_enabled ? "（停用）" : ""}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </SidebarGroupContent>
    </SidebarGroup>
  )
}
