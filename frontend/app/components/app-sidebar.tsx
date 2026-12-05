import * as React from "react"

import { NavDocuments } from "~/components/nav-documents"
import { NavMain } from "~/components/nav-main"
import { NavSecondary } from "~/components/nav-secondary"
import { NavUser } from "~/components/nav-user"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "~/components/ui/sidebar"
import {
  CameraIcon,
  CircleHelpIcon,
  CommandIcon,
  DatabaseIcon,
  FileChartColumnIcon,
  FileIcon,
  FileTextIcon,
  SearchIcon,
  Settings2Icon,
} from "lucide-react"

const data = {
  user: {
    name: "shadcn",
    email: "m@example.com",
    avatar: "/avatars/shadcn.jpg",
  },
  navMain: [
    { code: "dashboard", title: "仪表盘", path: "#", icon: "Gauge" },
    { code: "lifecycle", title: "生命周期", path: "#", icon: "ListMusic" },
    { code: "analytics", title: "数据分析", path: "#", icon: "ScrollText" },
    { code: "projects", title: "项目", path: "#", icon: "File" },
    { code: "team", title: "团队", path: "#", icon: "Users" },
  ],
  navClouds: [
    {
      title: "采集",
      icon: (
        <CameraIcon
        />
      ),
      isActive: true,
      url: "#",
      items: [
        {
          title: "进行中的提案",
          url: "#",
        },
        {
          title: "已归档",
          url: "#",
        },
      ],
    },
    {
      title: "提案",
      icon: (
        <FileTextIcon
        />
      ),
      url: "#",
      items: [
        {
          title: "进行中的提案",
          url: "#",
        },
        {
          title: "已归档",
          url: "#",
        },
      ],
    },
    {
      title: "提示词",
      icon: (
        <FileTextIcon
        />
      ),
      url: "#",
      items: [
        {
          title: "进行中的提案",
          url: "#",
        },
        {
          title: "已归档",
          url: "#",
        },
      ],
    },
  ],
  navSecondary: [
    {
      title: "设置",
      url: "#",
      icon: (
        <Settings2Icon
        />
      ),
    },
    {
      title: "帮助",
      url: "#",
      icon: (
        <CircleHelpIcon
        />
      ),
    },
    {
      title: "搜索",
      url: "#",
      icon: (
        <SearchIcon
        />
      ),
    },
  ],
  documents: [
    {
      name: "数据库",
      url: "#",
      icon: (
        <DatabaseIcon
        />
      ),
    },
    {
      name: "报表",
      url: "#",
      icon: (
        <FileChartColumnIcon
        />
      ),
    },
    {
      name: "文档助手",
      url: "#",
      icon: (
        <FileIcon
        />
      ),
    },
  ],
}

type AppSidebarProps = React.ComponentProps<typeof Sidebar> & {
  user?: { name: string; email: string; avatar: string }
  brand?: string
}

export function AppSidebar({ user, brand, ...props }: AppSidebarProps) {
  const navUser = user ?? data.user
  return (
    <Sidebar collapsible="icon" {...props}>
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              asChild
              tooltip={brand ?? "Acme Inc."}
              className="data-[slot=sidebar-menu-button]:p-1.5!"
            >
              <a href="#">
                <CommandIcon className="size-5!" />
                <span className="text-base font-semibold">
                  {brand ?? "Acme Inc."}
                </span>
              </a>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <NavMain items={data.navMain} />
        <NavDocuments items={data.documents} />
        <NavSecondary items={data.navSecondary} className="mt-auto" />
      </SidebarContent>
      <SidebarFooter>
        <NavUser user={navUser} />
      </SidebarFooter>
    </Sidebar>
  )
}
