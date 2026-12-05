import * as React from "react"
import { useNavigate } from "react-router"
import { KeyRoundIcon } from "lucide-react"

import { Skeleton } from "~/components/ui/skeleton"
import { AuthorizedAppsManager } from "~/components/oauth/authorized-apps-manager"
import { useAuth } from "~/lib/auth"

export function meta() {
  return [{ title: "我授权的应用 · PointShop" }]
}

/** /mall/authorized-apps — PC 端「我授权的应用」管理页。 */
export default function MallAuthorizedAppsPage() {
  const { user, loading } = useAuth()
  const navigate = useNavigate()

  React.useEffect(() => {
    if (!loading && !user) {
      navigate("/login?redirect=/authorized-apps", { replace: true })
    }
  }, [loading, user, navigate])

  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-4 py-8 md:py-10">
      <header className="flex items-center gap-3">
        <span className="grid size-10 place-items-center rounded-2xl bg-primary/10 text-primary">
          <KeyRoundIcon className="size-5" />
        </span>
        <div className="flex flex-col leading-tight">
          <h1 className="text-xl font-semibold">我授权的应用</h1>
          <span className="text-xs text-muted-foreground">
            管理已授权第三方应用的权限范围与登录令牌
          </span>
        </div>
      </header>

      {loading || !user ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 2 }).map((_, i) => (
            <Skeleton key={i} className="h-36 w-full rounded-2xl" />
          ))}
        </div>
      ) : (
        <AuthorizedAppsManager />
      )}
    </div>
  )
}
