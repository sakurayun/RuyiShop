import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { IdsPicker } from "~/components/owner/ids-picker"
import { groupsApi } from "~/lib/api/groups"
import { usersApi } from "~/lib/api/users"
import type { Group } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  group: Group
  onDone: () => void
}

export function GroupUsersForm({ group, onDone }: Props) {
  const qc = useQueryClient()
  const usersQuery = useQuery({
    queryKey: queryKeys.users.list({ size: 200 }),
    queryFn: () => usersApi.list({ size: 200 }),
  })

  const mutation = useMutation({
    mutationFn: (ids: number[]) => groupsApi.assignUsers(group.id, ids),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.groups.all })
      onDone()
    },
  })

  const initialIds = (group.users ?? []).map((u) => u.id)

  return (
    <IdsPicker
      options={
        usersQuery.data?.items?.map((u) => ({
          id: u.id,
          primary: u.nickname || u.username,
          secondary: u.email,
        })) ?? []
      }
      initialIds={initialIds}
      loading={usersQuery.isPending}
      saveLabel="分配成员"
      description={
        <>
          选择用户组 <b>{group.name}</b> 的成员。
        </>
      }
      onSave={async (ids) => {
        await mutation.mutateAsync(ids)
      }}
      onCancel={onDone}
    />
  )
}
