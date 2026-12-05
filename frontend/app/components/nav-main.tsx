import * as React from "react"
import { Link, useLocation } from "react-router"
import { Collapsible as CollapsiblePrimitive } from "radix-ui"
import { ChevronRightIcon } from "lucide-react"

import {
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
} from "~/components/ui/sidebar"
import { MenuIcon } from "~/lib/menu-icons"
import { isNavLabel, type OwnerNavItem } from "~/lib/owner-nav"
import { cn } from "~/lib/utils"

function isPathActive(pathname: string, url?: string, end?: boolean): boolean {
  if (!url || url === "#") return false
  if (end) return pathname === url
  return pathname === url || pathname.startsWith(url + "/")
}

function isBranchActive(pathname: string, item: OwnerNavItem): boolean {
  if (isPathActive(pathname, item.path, item.end)) return true
  return (item.children ?? []).some((c) => isBranchActive(pathname, c))
}

export type NavMainItem = OwnerNavItem

type NavBlock =
  | { type: "items"; items: OwnerNavItem[] }
  | { type: "label"; item: OwnerNavItem }

/** 把 label 节点拆成独立分组块，其余入口合并为普通菜单块。 */
function toNavBlocks(items: OwnerNavItem[]): NavBlock[] {
  const blocks: NavBlock[] = []
  let buf: OwnerNavItem[] = []
  const flush = () => {
    if (buf.length) {
      blocks.push({ type: "items", items: buf })
      buf = []
    }
  }
  for (const it of items) {
    if (isNavLabel(it)) {
      flush()
      blocks.push({ type: "label", item: it })
    } else {
      buf.push(it)
    }
  }
  flush()
  return blocks
}

/**
 * 侧栏导航块。
 * - section 分区标题（如「管理」）与该分区的首个内容块合并，避免空 Group 造成大空白
 * - label 型（商城运营 / B站业务）= 同组内纯文本标题 + 可折叠子入口
 * - 相邻 Group 用更紧的垂直间距，避免 p-2 叠出「断层」感
 */
export function NavMain({
  items,
  label,
}: {
  items: NavMainItem[]
  label?: string
}) {
  const { pathname } = useLocation()
  const blocks = toNavBlocks(items)

  if (blocks.length === 0) return null

  return (
    <>
      {blocks.map((block, i) => {
        const sectionLabel = i === 0 ? label : undefined
        // 非首块去掉上边距，减轻 Group 之间的空洞
        const groupClass = cn(i > 0 && "pt-0")

        if (block.type === "label") {
          const children = block.item.children ?? []
          if (children.length === 0) return null
          return (
            <SidebarGroup key={block.item.code} className={groupClass}>
              {sectionLabel ? (
                <SidebarGroupLabel>{sectionLabel}</SidebarGroupLabel>
              ) : null}
              <SidebarGroupLabel
                className={cn(sectionLabel && "h-7 opacity-90")}
              >
                {block.item.title}
              </SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  {children.map((child) => (
                    <NavNode
                      key={child.code}
                      item={child}
                      pathname={pathname}
                    />
                  ))}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          )
        }

        return (
          <SidebarGroup
            key={`items-${i}-${block.items[0]?.code ?? i}`}
            className={groupClass}
          >
            {sectionLabel ? (
              <SidebarGroupLabel>{sectionLabel}</SidebarGroupLabel>
            ) : null}
            <SidebarGroupContent>
              <SidebarMenu>
                {block.items.map((item) => (
                  <NavNode key={item.code} item={item} pathname={pathname} />
                ))}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        )
      })}
    </>
  )
}

function NavNode({
  item,
  pathname,
}: {
  item: NavMainItem
  pathname: string
}) {
  if (isNavLabel(item)) {
    const children = item.children ?? []
    if (!children.length) return null
    return (
      <SidebarMenuItem className="flex flex-col items-stretch gap-0.5 p-0">
        <div className="text-sidebar-foreground/70 px-2 pt-1.5 pb-0.5 text-xs font-medium">
          {item.title}
        </div>
        {children.map((c) => (
          <NavNode key={c.code} item={c} pathname={pathname} />
        ))}
      </SidebarMenuItem>
    )
  }

  const children = item.children ?? []
  if (children.length > 0) {
    return <NavBranch item={item} pathname={pathname} />
  }
  return <NavLeaf item={item} pathname={pathname} />
}

function NavLeaf({
  item,
  pathname,
  sub = false,
}: {
  item: NavMainItem
  pathname: string
  sub?: boolean
}) {
  const url = item.path || "#"
  const active = isPathActive(pathname, item.path, item.end)
  const isExternal = !url.startsWith("/")
  const icon = <MenuIcon name={item.icon} />

  if (sub) {
    return (
      <SidebarMenuSubItem>
        <SidebarMenuSubButton asChild isActive={active}>
          {isExternal ? (
            <a href={url}>
              {icon}
              <span>{item.title}</span>
            </a>
          ) : (
            <Link to={url}>
              {icon}
              <span>{item.title}</span>
            </Link>
          )}
        </SidebarMenuSubButton>
      </SidebarMenuSubItem>
    )
  }

  return (
    <SidebarMenuItem>
      <SidebarMenuButton asChild tooltip={item.title} isActive={active}>
        {isExternal ? (
          <a href={url}>
            {icon}
            <span>{item.title}</span>
          </a>
        ) : (
          <Link to={url}>
            {icon}
            <span>{item.title}</span>
          </Link>
        )}
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}

function NavBranch({
  item,
  pathname,
}: {
  item: NavMainItem
  pathname: string
}) {
  const branchActive = isBranchActive(pathname, item)
  const [open, setOpen] = React.useState(branchActive)

  React.useEffect(() => {
    if (branchActive) setOpen(true)
  }, [branchActive])

  return (
    <SidebarMenuItem>
      <CollapsiblePrimitive.Root
        open={open}
        onOpenChange={setOpen}
        className="group/collapsible w-full"
      >
        <CollapsiblePrimitive.Trigger asChild>
          <SidebarMenuButton tooltip={item.title} isActive={branchActive}>
            <MenuIcon name={item.icon} />
            <span>{item.title}</span>
            <ChevronRightIcon
              className={cn(
                "ml-auto size-4 shrink-0 transition-transform duration-200",
                "group-data-[state=open]/collapsible:rotate-90",
              )}
            />
          </SidebarMenuButton>
        </CollapsiblePrimitive.Trigger>
        <CollapsiblePrimitive.Content>
          <SidebarMenuSub>
            {(item.children ?? []).map((child) => {
              if ((child.children ?? []).length > 0 && !isNavLabel(child)) {
                return (
                  <SidebarMenuSubItem key={child.code} className="flex flex-col">
                    <NavBranchNested item={child} pathname={pathname} />
                  </SidebarMenuSubItem>
                )
              }
              if (isNavLabel(child)) {
                return (
                  <React.Fragment key={child.code}>
                    <li className="text-sidebar-foreground/70 px-2 py-1 text-xs font-medium list-none">
                      {child.title}
                    </li>
                    {(child.children ?? []).map((leaf) => (
                      <NavLeaf
                        key={leaf.code}
                        item={leaf}
                        pathname={pathname}
                        sub
                      />
                    ))}
                  </React.Fragment>
                )
              }
              return (
                <NavLeaf
                  key={child.code}
                  item={child}
                  pathname={pathname}
                  sub
                />
              )
            })}
          </SidebarMenuSub>
        </CollapsiblePrimitive.Content>
      </CollapsiblePrimitive.Root>
    </SidebarMenuItem>
  )
}

/** 嵌套在 Sub 里的折叠项：用 SubButton 样式作触发器，避免再套一层 MenuItem 撑破布局 */
function NavBranchNested({
  item,
  pathname,
}: {
  item: NavMainItem
  pathname: string
}) {
  const branchActive = isBranchActive(pathname, item)
  const [open, setOpen] = React.useState(branchActive)

  React.useEffect(() => {
    if (branchActive) setOpen(true)
  }, [branchActive])

  return (
    <CollapsiblePrimitive.Root
      open={open}
      onOpenChange={setOpen}
      className="group/collapsible w-full"
    >
      <CollapsiblePrimitive.Trigger asChild>
        <SidebarMenuSubButton
          className="w-full cursor-pointer"
          isActive={branchActive}
        >
          <MenuIcon name={item.icon} />
          <span>{item.title}</span>
          <ChevronRightIcon
            className={cn(
              "ml-auto size-3.5 shrink-0 transition-transform duration-200",
              "group-data-[state=open]/collapsible:rotate-90",
            )}
          />
        </SidebarMenuSubButton>
      </CollapsiblePrimitive.Trigger>
      <CollapsiblePrimitive.Content>
        <SidebarMenuSub className="mr-0 border-l-0 pr-0">
          {(item.children ?? []).map((child) => (
            <NavLeaf
              key={child.code}
              item={child}
              pathname={pathname}
              sub
            />
          ))}
        </SidebarMenuSub>
      </CollapsiblePrimitive.Content>
    </CollapsiblePrimitive.Root>
  )
}
