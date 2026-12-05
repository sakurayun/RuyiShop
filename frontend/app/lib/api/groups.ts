import { apiFetch } from "~/lib/api"
import type { Group, IdsPayload } from "./types"

export type GroupInput = {
  code: string
  name: string
  description?: string
}

export const groupsApi = {
  list() {
    return apiFetch<Group[]>("/api/v1/groups")
  },
  get(id: number) {
    return apiFetch<Group>(`/api/v1/groups/${id}`)
  },
  create(input: GroupInput) {
    return apiFetch<Group>("/api/v1/groups", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  update(id: number, input: Partial<GroupInput>) {
    return apiFetch<Group>(`/api/v1/groups/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  remove(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/groups/${id}`, { method: "DELETE" })
  },
  assignUsers(id: number, ids: number[]) {
    return apiFetch<Group>(`/api/v1/groups/${id}/users`, {
      method: "POST",
      body: JSON.stringify({ ids } satisfies IdsPayload),
    })
  },
  assignRoles(id: number, ids: number[]) {
    return apiFetch<Group>(`/api/v1/groups/${id}/roles`, {
      method: "POST",
      body: JSON.stringify({ ids } satisfies IdsPayload),
    })
  },
}
