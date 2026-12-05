import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { IdsPicker } from "~/components/owner/ids-picker"
import { menusApi } from "~/lib/api/menus"
import { rolesApi } from "~/lib/api/roles"
import type { Menu } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  menu: Menu
  onDone: () => void
}

export function MenuRolesForm({ menu, onDone }: Props) {
  const qc = useQueryClient()
  const rolesQuery = useQuery({
    queryKey: queryKeys.roles.list(),
    queryFn: rolesApi.list,
  })

  const mutation = useMutation({
    mutationFn: (ids: number[]) => menusApi.assignRoles(menu.id, ids),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.menus.all })
      onDone()
    },
  })

  const initialIds = (menu.roles ?? []).map((r) => r.id)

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
          可见 <b>{menu.title}</b> 的角色。
        </>
      }
      onSave={async (ids) => {
        await mutation.mutateAsync(ids)
      }}
      onCancel={onDone}
    />
  )
}
