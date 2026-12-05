import * as React from "react"
import { useLocation, useNavigate } from "react-router"

import { useAuth } from "~/lib/auth-context"

/** 不拦的页面：引导页本身，以及登录/注册这类本来就不该被顶走的公共页。 */
const ALLOW = new Set([
  "/setup-profile",
  "/login",
  "/signup",
  "/forgot-password",
  "/legal/terms",
  "/legal/privacy",
])

/**
 * ProfileSetupGate 资料未完善时，把用户顶回 /setup-profile。
 *
 * 挂在 AuthProvider 之内、路由之上，避免每个页面各写一遍守卫
 * （项目里本来就没有统一的路由守卫，owner/_layout 之外都是各写各的）。
 * 这只是 UI 层的引导，真正的强制在后端 middleware.RequireProfileComplete。
 */
export function ProfileSetupGate() {
  const { user, loading, needsProfileSetup } = useAuth()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()

  React.useEffect(() => {
    if (loading || !user || !needsProfileSetup) return
    if (ALLOW.has(pathname)) return
    // 带上来处，完善后回到用户本来要去的地方。
    const back = encodeURIComponent(pathname + search)
    navigate(`/setup-profile?redirect=${back}`, { replace: true })
  }, [loading, user, needsProfileSetup, pathname, search, navigate])

  return null
}
