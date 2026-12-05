import { Link, useLocation, useMatches } from "react-router"

import { cn } from "~/lib/utils"

/** 公开联系渠道无需登录；各布局复用同一份协议及客服入口。 */
export function SiteFooter({ className }: { className?: string }) {
  return (
    <footer
      className={cn(
        "border-t border-border bg-background px-5 py-6 text-center text-xs text-muted-foreground",
        className
      )}
      aria-label="法律条款与客户服务"
    >
      <nav
        className="flex flex-wrap items-center justify-center gap-x-6 gap-y-2"
        aria-label="法律与客服入口"
      >
        <Link
          className="inline-flex min-h-11 items-center underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
          to="/legal/terms"
        >
          用户协议（服务条款）
        </Link>
        <Link
          className="inline-flex min-h-11 items-center underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
          to="/legal/privacy"
        >
          隐私政策
        </Link>
        <a
          className="inline-flex min-h-11 items-center underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
          href="https://qm.qq.com/q/EB6ukAUcV2"
          target="_blank"
          rel="noopener noreferrer"
        >
          联系客服 · QQ 群
        </a>
      </nav>
    </footer>
  )
}

/** 商城嵌套滚动区自行放置页脚，其余公开页面在根布局补齐。 */
export function PublicSiteFooter() {
  const matches = useMatches()
  const { pathname } = useLocation()
  if (
    pathname.startsWith("/owner") ||
    matches.some(
      ({ id }) =>
        id === "routes/store/_layout" ||
        id === "routes/mall/_layout" ||
        id === "home-shell"
    )
  )
    return null
  return <SiteFooter />
}
