import * as React from "react"
import { Outlet, useLocation, useNavigate } from "react-router"
import { toast } from "sonner"

import { OwnerSidebar } from "~/components/owner-sidebar"
import { SiteHeader } from "~/components/site-header"
import { SidebarInset, SidebarProvider } from "~/components/ui/sidebar"
import { useAuth } from "~/lib/auth"
import CircularText from "~/components/circular-text"
import { PageTransition } from "~/components/page-transition"

export default function OwnerLayout() {
  const { user, loading, canEnterOwner } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()

  // 未登录或登录态被踢出时，自动跳转到登录页并带上回跳地址。
  // 已登录但无后台权限（无店铺成员且非平台管理员）则回商城：若也送回登录页，
  // 登录页见已登录又按 redirect 跳回后台，两边会无限互跳。
  React.useEffect(() => {
    if (loading) return
    if (!user) {
      const redirect = `${location.pathname}${location.search}${location.hash}`
      navigate(`/login?redirect=${encodeURIComponent(redirect)}`, { replace: true })
    } else if (!canEnterOwner) {
      toast.error("当前账号没有后台权限")
      navigate("/", { replace: true })
    }
  }, [loading, user, canEnterOwner, navigate, location.pathname, location.search, location.hash])

  if (loading || !user || !canEnterOwner) {
    return (
      <div className="flex min-h-svh items-center justify-center">
        <CircularText
          text="LOADING*POINTSHOP*"
          onHover="speedUp"
          spinDuration={20}
        />
      </div>
    )
  }

  const sidebarUser = {
    name: user.nickname || user.username,
    email: user.email,
    avatar: "",
  }

  return (
    <SidebarProvider
      // 把整个 owner shell 的高度铁封顶视口（默认 SidebarProvider 用 min-h-svh，
      // 内容多了会把整个网页撑高、body 滚动）。改成 h-svh + overflow-hidden 后：
      //   - 整体永远 = 一屏视口高度
      //   - SidebarInset 也限定高度，flex-1 的 SiteHeader 下层就能 overflow-y-auto 内滚
      //   - 任何 owner 子页面都不需要再写 h-full / max-h 兜底
      className="h-svh overflow-hidden"
      style={
        {
          "--sidebar-width": "calc(var(--spacing) * 72)",
          "--header-height": "calc(var(--spacing) * 12)",
        } as React.CSSProperties
      }
    >
      <OwnerSidebar variant="inset" user={sidebarUser} />
      <SidebarInset className="md:peer-data-[variant=inset]:shadow-none min-h-0">
        <SiteHeader />
        {/* SiteHeader 下方的所有页面内容统一由这一层 overflow-y-auto 管理滚动 */}
        <div className="min-h-0 flex-1 overflow-x-clip overflow-y-auto">
          <PageTransition>
            <Outlet />
          </PageTransition>
        </div>
      </SidebarInset>
    </SidebarProvider>
  )
}
