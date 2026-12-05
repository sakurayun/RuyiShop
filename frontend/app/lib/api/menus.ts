import { apiFetch } from "~/lib/api"
import type { IdsPayload, Menu, MyMenu } from "./types"

export type MenuInput = {
  code: string
  title: string
  parent_id?: number | null
  path?: string
  icon?: string
  sort?: number
  /** 侧栏顶层分区标签，空=默认业务区 */
  section?: string
  /** label | folder | "" */
  nav_kind?: string
  perm_code?: string
  hidden?: boolean
}

export const menusApi = {
  list() {
    return apiFetch<Menu[]>("/api/v1/menus")
  },
  get(id: number) {
    return apiFetch<Menu>(`/api/v1/menus/${id}`)
  },
  create(input: MenuInput) {
    return apiFetch<Menu>("/api/v1/menus", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  update(id: number, input: Partial<MenuInput>) {
    return apiFetch<Menu>(`/api/v1/menus/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  remove(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/menus/${id}`, { method: "DELETE" })
  },
  assignRoles(id: number, ids: number[]) {
    return apiFetch<Menu>(`/api/v1/menus/${id}/roles`, {
      method: "POST",
      body: JSON.stringify({ ids } satisfies IdsPayload),
    })
  },
  myMenus() {
    return apiFetch<MyMenu[]>("/api/v1/menu")
  },
}
