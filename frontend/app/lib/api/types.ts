// Shared types for owner admin API. Server's response envelope
// `{code,msg,data}` is unwrapped by `apiFetch`, so these describe `data`.

import type { AuthUser, Role, Permission } from "~/lib/api"

export type { AuthUser, Role, Permission }

// Admin user list / detail share the same shape as AuthUser.
export type User = AuthUser

export type Group = {
  id: number
  code: string
  name: string
  description?: string
  created_at?: string
  updated_at?: string
  users?: User[]
  roles?: Role[]
}

export type Menu = {
  id: number
  parent_id?: number | null
  code: string
  title: string
  path?: string
  icon?: string
  sort?: number
  /** 侧栏顶层分区（空=默认业务区），如「管理」 */
  section?: string
  /** label=纯文本分组；folder=可折叠；空=自动 */
  nav_kind?: string
  perm_code?: string
  hidden?: boolean
  created_at?: string
  updated_at?: string
  roles?: Role[]
}

// Tree node returned by GET /api/v1/menu (current user's visible menus).
export type MyMenu = {
  id: number
  parent_id?: number | null
  code: string
  title: string
  path?: string
  icon?: string
  sort?: number
  section?: string
  nav_kind?: string
  children?: MyMenu[]
}

export type Paginated<T> = {
  items: T[]
  total: number
  page: number
  size: number
}

export type IdsPayload = { ids: number[] }
