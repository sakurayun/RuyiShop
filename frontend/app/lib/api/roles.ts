import { apiFetch } from "~/lib/api"
import type { IdsPayload, Role } from "./types"

export type RoleInput = {
  code: string
  name: string
  description?: string
  sensitive?: boolean
}

export const rolesApi = {
  list() {
    return apiFetch<Role[]>("/api/v1/roles")
  },
  get(id: number) {
    return apiFetch<Role>(`/api/v1/roles/${id}`)
  },
  create(input: RoleInput) {
    return apiFetch<Role>("/api/v1/roles", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  update(id: number, input: Partial<RoleInput>) {
    return apiFetch<Role>(`/api/v1/roles/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  remove(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/roles/${id}`, { method: "DELETE" })
  },
  assignPermissions(id: number, ids: number[]) {
    return apiFetch<Role>(`/api/v1/roles/${id}/permissions`, {
      method: "POST",
      body: JSON.stringify({ ids } satisfies IdsPayload),
    })
  },
}
