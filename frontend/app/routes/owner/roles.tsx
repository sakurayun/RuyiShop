import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  KeyRoundIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import { RoleForm } from "~/components/owner/role-form"
import { RolePermissionsForm } from "~/components/owner/role-permissions-form"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { ApiError } from "~/lib/api"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"
import { rolesApi } from "~/lib/api/roles"
import type { Role } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

export default function RolesPage() {
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)

  const listQuery = useQuery({
    queryKey: queryKeys.roles.list(),
    queryFn: rolesApi.list,
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => rolesApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.roles.all })
      toast.success("角色已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const handleCreate = () =>
    open({
      title: "新建角色",
      content: <RoleForm onDone={close} />,
    })

  const handleEdit = (role: Role) =>
    open({
      title: `编辑 ${role.name}`,
      content: <RoleForm initial={role} onDone={close} />,
    })

  const handleAssign = (role: Role) =>
    open({
      title: `权限 · ${role.name}`,
      content: <RolePermissionsForm role={role} onDone={close} />,
    })

  const handleDelete = async (role: Role) => {
    const ok = await ask({
      title: `删除角色 "${role.name}"？`,
      tone: "destructive",
    })
    if (ok) deleteMutation.mutate(role.id)
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">角色</h1>
          <p className="text-sm text-muted-foreground">
            指派给用户或用户组的权限集合。
            {listQuery.isPending
              ? " 加载中..."
              : ` 共 ${listQuery.data?.length ?? 0} 个`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<Role>
        headerSlot={headerSlot}
        data={listQuery.data}
        loading={listQuery.isPending}
        errorText={
          listQuery.isError
            ? listQuery.error instanceof ApiError
              ? listQuery.error.message
              : "加载失败"
            : null
        }
        rowId={(r) => r.id}
        emptyText='还没有角色，点击"新建角色"开始添加。'
        tabs={[
          { value: "all", label: "全部" },
          {
            value: "sensitive",
            label: "敏感",
            filter: (r) => !!r.sensitive,
          },
          {
            value: "normal",
            label: "普通",
            filter: (r) => !r.sensitive,
          },
        ]}
        toolbar={
          <Button onClick={handleCreate}>
            <PlusIcon data-icon="inline-start" />
            新建角色
          </Button>
        }
        columns={[
          {
            id: "code",
            header: "代码",
            cell: (r) => (
              <span className="font-mono text-xs">
                {r.code}
                {r.sensitive && (
                  <Badge variant="outline" className="ml-2">
                    敏感
                  </Badge>
                )}
              </span>
            ),
          },
          {
            id: "name",
            header: "名称",
            field: "name",
            cell: (r) => <span className="font-medium">{r.name}</span>,
          },
          {
            id: "permissions",
            header: "权限",
            cell: (r) => (
              <span className="text-muted-foreground">
                {r.permissions?.length ? `${r.permissions.length} 项权限` : "—"}
              </span>
            ),
          },
          {
            id: "actions",
            header: "",
            width: 60,
            pin: "end",
            cell: (r) => (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm">
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onClick={() => handleEdit(r)}>
                      <PencilIcon /> 编辑
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => handleAssign(r)}>
                      <KeyRoundIcon /> 分配权限
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => handleDelete(r)}
                  >
                    <Trash2Icon /> 删除
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ),
          },
        ]}
      />
    </div>
  )
}
