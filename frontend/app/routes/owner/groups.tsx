import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  KeyRoundIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
  UsersIcon,
} from "lucide-react"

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
import { GroupForm } from "~/components/owner/group-form"
import { GroupRolesForm } from "~/components/owner/group-roles-form"
import { GroupUsersForm } from "~/components/owner/group-users-form"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { ApiError } from "~/lib/api"
import { groupsApi } from "~/lib/api/groups"
import type { Group } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"

export default function GroupsPage() {
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)

  const listQuery = useQuery({
    queryKey: queryKeys.groups.list(),
    queryFn: groupsApi.list,
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => groupsApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.groups.all })
      toast.success("用户组已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const handleCreate = () =>
    open({
      title: "新建用户组",
      content: <GroupForm onDone={close} />,
    })

  const handleEdit = (g: Group) =>
    open({
      title: `编辑 ${g.name}`,
      content: <GroupForm initial={g} onDone={close} />,
    })

  const handleAssignUsers = (g: Group) =>
    open({
      title: `成员 · ${g.name}`,
      content: <GroupUsersForm group={g} onDone={close} />,
    })

  const handleAssignRoles = (g: Group) =>
    open({
      title: `角色 · ${g.name}`,
      content: <GroupRolesForm group={g} onDone={close} />,
    })

  const handleDelete = async (g: Group) => {
    const ok = await ask({
      title: `删除用户组 "${g.name}"？`,
      tone: "destructive",
    })
    if (ok) deleteMutation.mutate(g.id)
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">用户组</h1>
          <p className="text-sm text-muted-foreground">
            共享同一组角色的用户集合。
            {listQuery.isPending
              ? " 加载中..."
              : ` 共 ${listQuery.data?.length ?? 0} 个`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<Group>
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
        rowId={(g) => g.id}
        emptyText='还没有用户组，点击"新建用户组"开始添加。'
        tabs={[
          { value: "all", label: "全部" },
          {
            value: "with_users",
            label: "有成员",
            filter: (g) => (g.users?.length ?? 0) > 0,
          },
          {
            value: "empty",
            label: "无成员",
            filter: (g) => (g.users?.length ?? 0) === 0,
          },
        ]}
        toolbar={
          <Button onClick={handleCreate}>
            <PlusIcon data-icon="inline-start" />
            新建用户组
          </Button>
        }
        columns={[
          {
            id: "code",
            header: "代码",
            field: "code",
            cell: (g) => <span className="font-mono text-xs">{g.code}</span>,
          },
          {
            id: "name",
            header: "名称",
            field: "name",
            cell: (g) => <span className="font-medium">{g.name}</span>,
          },
          {
            id: "users",
            header: "成员数",
            cell: (g) => (
              <span className="text-muted-foreground">
                {g.users?.length ?? 0}
              </span>
            ),
          },
          {
            id: "roles",
            header: "角色数",
            cell: (g) => (
              <span className="text-muted-foreground">
                {g.roles?.length ?? 0}
              </span>
            ),
          },
          {
            id: "actions",
            header: "",
            width: 60,
            pin: "end",
            cell: (g) => (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm">
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onClick={() => handleEdit(g)}>
                      <PencilIcon /> 编辑
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => handleAssignUsers(g)}>
                      <UsersIcon /> 分配成员
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => handleAssignRoles(g)}>
                      <KeyRoundIcon /> 分配角色
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => handleDelete(g)}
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
