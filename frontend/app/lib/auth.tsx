import * as React from "react"
import {
  ApiError,
  authApi,
  setOnUnauthorized,
  tokenStore,
  type AuthUser,
  type TokenPair,
  userCanEnterOwner,
  userIsAdmin,
  userIsSuperAdmin,
} from "./api"
import { AuthContext, useAuth, type AuthContextValue } from "./auth-context"

// 兼容旧 import 路径：重新导出 useAuth，保持外部 `from "~/lib/auth"` 写法不变。
export { useAuth }
export type { AuthContextValue }

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = React.useState<AuthUser | null>(null)
  const [loading, setLoading] = React.useState(true)

  const refresh = React.useCallback(async () => {
    const token = tokenStore.getAccess()
    if (!token) {
      setUser(null)
      setLoading(false)
      return null
    }
    try {
      // 网络抖动 / 服务暂时不可用（含发版重启的那几秒）不算登录失效：先重试两次，
      // 仍然不行就暂时当成未登录，但保留令牌，刷新页面即可恢复，不会把用户登出。
      for (let attempt = 0; ; attempt++) {
        try {
          const me = await authApi.me()
          setUser(me)
          return me
        } catch (err) {
          const transient =
            !(err instanceof ApiError) || err.status === 0 || err.status === 429 || err.status >= 500
          if (!transient) {
            tokenStore.clear()
            setUser(null)
            return null
          }
          if (attempt >= 2) {
            setUser(null)
            return null
          }
          await new Promise((r) => setTimeout(r, attempt === 0 ? 2_000 : 5_000))
        }
      }
    } finally {
      setLoading(false)
    }
  }, [])

  React.useEffect(() => {
    void refresh()
  }, [refresh])

  // When apiFetch detects an unrecoverable 401 (refresh token also expired),
  // it clears storage and pings here so we can drop the cached user and let
  // route guards bounce to /login.
  React.useEffect(() => {
    setOnUnauthorized(() => {
      setUser(null)
    })
    return () => setOnUnauthorized(null)
  }, [])

  const login = React.useCallback(
    async (username: string, password: string, agreeTerms = false) => {
      const { user: u, token } = await authApi.login(
        username,
        password,
        agreeTerms
      )
      tokenStore.set(token.access_token, token.refresh_token)
      // re-fetch /me to ensure roles + permissions are loaded
      const fresh = await authApi.me().catch(() => u)
      setUser(fresh)
      return fresh
    },
    []
  )

  const loginWithSession = React.useCallback(
    async (u: AuthUser, token: TokenPair) => {
      tokenStore.set(token.access_token, token.refresh_token)
      const fresh = await authApi.me().catch(() => u)
      setUser(fresh)
      return fresh
    },
    []
  )

  const logout = React.useCallback(async () => {
    try {
      await authApi.logout()
    } catch {
      // ignore
    }
    tokenStore.clear()
    setUser(null)
  }, [])

  const value = React.useMemo<AuthContextValue>(
    () => ({
      user,
      loading,
      login,
      loginWithSession,
      logout,
      refresh,
      needsProfileSetup: !!user?.needs_profile_setup,
      isAdmin: userIsAdmin(user),
      isSuperAdmin: userIsSuperAdmin(user),
      canEnterOwner: userCanEnterOwner(user),
    }),
    [user, loading, login, loginWithSession, logout, refresh]
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}
