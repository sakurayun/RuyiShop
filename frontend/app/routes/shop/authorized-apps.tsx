import * as React from "react"
import { useNavigate } from "react-router"
import { ArrowLeftIcon } from "lucide-react"

import { Skeleton } from "~/components/ui/skeleton"
import { AuthorizedAppsManager } from "~/components/oauth/authorized-apps-manager"
import { useAuth } from "~/lib/auth"

export function meta() {
  return [{ title: "我授权的应用" }]
}

/** /shop/authorized-apps — 移动端「我授权的应用」管理页。 */
export default function ShopAuthorizedAppsPage() {
  const { user, loading } = useAuth()
  const navigate = useNavigate()

  React.useEffect(() => {
    if (!loading && !user) {
      navigate("/login?redirect=/authorized-apps", { replace: true })
    }
  }, [loading, user, navigate])

  return (
    <div className="min-h-svh bg-[#fafafa] dark:bg-background">
      <header className="sticky top-0 z-40 border-b bg-white/90 backdrop-blur dark:bg-card/90">
        <div className="flex h-14 items-center gap-2 px-3">
          <button
            type="button"
            onClick={() => navigate(-1)}
            aria-label="返回"
            className="grid size-9 place-items-center rounded-full text-muted-foreground transition-colors hover:bg-muted hover:text-foreground active:scale-[0.92]"
          >
            <ArrowLeftIcon className="size-5" />
          </button>
          <h1 className="text-base font-semibold">我授权的应用</h1>
        </div>
      </header>

      <main className="flex flex-col gap-3 p-3">
        <p className="px-1 text-xs text-pretty text-muted-foreground">
          这些第三方应用可在你授权的范围内访问账号数据。可随时调整权限或撤销。
        </p>
        {loading || !user ? (
          <div className="flex flex-col gap-3">
            {Array.from({ length: 2 }).map((_, i) => (
              <Skeleton key={i} className="h-36 w-full rounded-2xl" />
            ))}
          </div>
        ) : (
          <AuthorizedAppsManager />
        )}
      </main>
    </div>
  )
}
