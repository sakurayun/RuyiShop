import { Link, Navigate, useLocation } from "react-router"
import { CompassIcon } from "lucide-react"

import { useOwnerNavItems } from "~/components/owner-sidebar"
import { Button } from "~/components/ui/button"
import { Skeleton } from "~/components/ui/skeleton"
import { firstOwnerPageUnder } from "~/lib/owner-nav"

/**
 * 管理后台里没有页面的地址（owner 布局下的兜底路由）：
 *   - 分组地址：顶部面包屑里的「商城」/owner/mall、「系统」/owner/system 等只是分组，本身没有页面，
 *     这里跳到侧栏里这个分组下排在最前面、当前用户能看到的页面；
 *   - 其它地址：在后台里显示「页面不存在」，而不是整页 404。
 */
export default function OwnerSectionRoute() {
  const { pathname } = useLocation()
  const { items, ready } = useOwnerNavItems()

  if (!ready) {
    return (
      <div className="flex flex-col gap-3 p-6">
        <Skeleton className="h-8 w-40" />
        <Skeleton className="h-4 w-64" />
      </div>
    )
  }

  const target = firstOwnerPageUnder(items, pathname)
  if (target) return <Navigate to={target} replace />

  return (
    <div className="flex flex-col items-center gap-3 px-4 py-20 text-center">
      <CompassIcon className="size-8 text-muted-foreground/60" aria-hidden />
      <h1 className="text-lg font-semibold">页面不存在</h1>
      <p className="max-w-sm text-sm text-pretty text-muted-foreground">
        这个地址没有对应的页面，可能是链接有误，或者你没有访问这个页面的权限。
      </p>
      <Button asChild variant="outline" size="sm">
        <Link to="/owner">回到概览</Link>
      </Button>
    </div>
  )
}
