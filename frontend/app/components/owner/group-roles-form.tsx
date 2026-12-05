import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { IdsPicker } from "~/components/owner/ids-picker"
import { groupsApi } from "~/lib/api/groups"
import { rolesApi } from "~/lib/api/roles"
import type { Group } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  group: Group
  onDone: () => void
}

export function GroupRolesForm({ group, onDone }: Props) {
  const qc = useQueryClient()
  const rolesQuery = useQuery({
    queryKey: queryKeys.roles.list(),
    queryFn: rolesApi.list,
  })

  const mutation = useMutation({
    mutationFn: (ids: number[]) => groupsApi.assignRoles(group.id, ids),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.groups.all })
      onDone()
    },
  })

  const initialIds = (group.roles ?? []).map((r) => r.id)

  return (
    <IdsPicker
      options={
        rolesQuery.data?.map((r) => ({
          id: r.id,
          primary: r.name,
          secondary: r.code,
        })) ?? []
      }
      initialIds={initialIds}
      loading={rolesQuery.isPending}
      saveLabel="分配角色"
      description={
        <>
          为用户组 <b>{group.name}</b> 选择角色。
        </>
      }
      onSave={async (ids) => {
        await mutation.mutateAsync(ids)
      }}
      onCancel={onDone}
    />
  )
}
