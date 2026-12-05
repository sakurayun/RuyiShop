import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { IdsPicker } from "~/components/owner/ids-picker"
import { rolesApi } from "~/lib/api/roles"
import { usersApi } from "~/lib/api/users"
import type { User } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  user: User
  onDone: () => void
}

export function UserRolesForm({ user, onDone }: Props) {
  const qc = useQueryClient()
  const rolesQuery = useQuery({
    queryKey: queryKeys.roles.list(),
    queryFn: rolesApi.list,
  })

  const mutation = useMutation({
    mutationFn: (ids: number[]) => usersApi.assignRoles(user.id, ids),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.users.all })
      onDone()
    },
  })

  const initialIds = (user.roles ?? []).map((r) => r.id)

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
          为 <b>{user.username}</b> 选择要分配的角色。
        </>
      }
      onSave={async (ids) => {
        await mutation.mutateAsync(ids)
      }}
      onCancel={onDone}
    />
  )
}
