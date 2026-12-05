import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { IdsPicker } from "~/components/owner/ids-picker"
import { permissionsApi } from "~/lib/api/permissions"
import { rolesApi } from "~/lib/api/roles"
import type { Role } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  role: Role
  onDone: () => void
}

export function RolePermissionsForm({ role, onDone }: Props) {
  const qc = useQueryClient()
  const permsQuery = useQuery({
    queryKey: queryKeys.permissions.list(),
    queryFn: permissionsApi.list,
  })

  const mutation = useMutation({
    mutationFn: (ids: number[]) => rolesApi.assignPermissions(role.id, ids),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.roles.all })
      onDone()
    },
  })

  const initialIds = (role.permissions ?? []).map((p) => p.id)

  return (
    <IdsPicker
      options={
        permsQuery.data?.map((p) => ({
          id: p.id,
          primary: p.name || p.code,
          secondary: [p.group, p.code].filter(Boolean).join(" · "),
        })) ?? []
      }
      initialIds={initialIds}
      loading={permsQuery.isPending}
      saveLabel="分配权限"
      description={
        <>
          为 <b>{role.name}</b> 选择要授予的权限。
        </>
      }
      onSave={async (ids) => {
        await mutation.mutateAsync(ids)
      }}
      onCancel={onDone}
    />
  )
}
