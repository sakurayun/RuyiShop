import * as React from "react"

import type { AuthUser, TokenPair } from "./api"

// AuthContext 与 useAuth 在独立纯模块里：
//
// 之所以从 auth.tsx 拆出来，是为了让 React Fast Refresh 把 auth.tsx 当作纯组件文件，
// 否则只要任何被 auth.tsx 间接 import 的模块（典型是 lib/api.ts）变更，HMR 就会重新执行
// auth.tsx 顶层 → React.createContext 拿到一个 "新身份" 的 context →
// 已挂载的 RealtimeProvider / 子组件继续读旧 context → useAuth 抛
// "must be used within AuthProvider"。
//
// 把 createContext 和 useAuth 放到这里，纯导出常量与 hook，HMR 就不会重建实例了。

export type AuthState = {
  user: AuthUser | null
  loading: boolean
}

export type AuthContextValue = AuthState & {
  login: (
    username: string,
    password: string,
    agreeTerms?: boolean
  ) => Promise<AuthUser>
  loginWithSession: (user: AuthUser, token: TokenPair) => Promise<AuthUser>
  logout: () => Promise<void>
  refresh: () => Promise<AuthUser | null>
  /** 资料未完善：进商城前必须先走完 /setup-profile。由后端 /me 判定。 */
  needsProfileSetup: boolean
  isAdmin: boolean
  isSuperAdmin: boolean
  canEnterOwner: boolean
}

export const AuthContext = React.createContext<AuthContextValue | null>(null)

export function useAuth(): AuthContextValue {
  const ctx = React.useContext(AuthContext)
  if (!ctx) throw new Error("useAuth must be used within AuthProvider")
  return ctx
}
