import { apiFetch } from "~/lib/api"
import type { Permission } from "./types"

export type AdminPermission = Permission & { group?: string; description?: string }

export const permissionsApi = {
  list() {
    return apiFetch<AdminPermission[]>("/api/v1/permissions")
  },
}
