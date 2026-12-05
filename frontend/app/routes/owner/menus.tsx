import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronDownIcon,
  ChevronRightIcon,
  EyeOffIcon,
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
import { MenuForm } from "~/components/owner/menu-form"
import { MenuRolesForm } from "~/components/owner/menu-roles-form"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { ApiError } from "~/lib/api"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"
import { menusApi } from "~/lib/api/menus"
import type { Menu } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"

type Node = Menu & { children: Node[]; depth: number }

function buildTree(menus: Menu[]): Node[] {
  const byParent = new Map<number | null, Menu[]>()
  for (const m of menus) {
    const key = m.parent_id ?? null
    if (!byParent.has(key)) byParent.set(key, [])
    byParent.get(key)!.push(m)
  }
  const sortFn = (a: Menu, b: Menu) =>
    (a.sort ?? 0) - (b.sort ?? 0) || a.id - b.id
  for (const arr of byParent.values()) arr.sort(sortFn)

  const visit = (parent: number | null, depth: number): Node[] =>
    (byParent.get(parent) ?? []).map((m) => ({
      ...m,
      depth,
      children: visit(m.id, depth + 1),
    }))
  return visit(null, 0)
}

function flatten(nodes: Node[], expanded: Set<number>): Node[] {
  const out: Node[] = []
  const walk = (arr: Node[]) => {
    for (const n of arr) {
      out.push(n)
      if (n.children.length && expanded.has(n.id)) walk(n.children)
    }
  }
  walk(nodes)
  return out
}

export default function MenusPage() {
  const [expanded, setExpanded] = React.useState<Set<number>>(new Set())
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)

  const listQuery = useQuery({
    queryKey: queryKeys.menus.list(),
    queryFn: menusApi.list,
  })

  // Auto-expand top-level once data arrives.
  const dataLen = listQuery.data?.length ?? 0
  React.useEffect(() => {
    if (!listQuery.data) return
    setExpanded((prev) => {
      if (prev.size > 0) return prev
      return new Set(
        listQuery.data!
          .filter((m) => m.parent_id == null)
          .map((m) => m.id),
      )
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dataLen])

  const deleteMutation = useMutation({
    mutationFn: (id: number) => menusApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.menus.all })
      toast.success("菜单已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const tree = React.useMemo(
    () => (listQuery.data ? buildTree(listQuery.data) : []),
    [listQuery.data],
  )
  const rows = React.useMemo(() => flatten(tree, expanded), [tree, expanded])

  const toggle = (id: number) =>
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  const handleCreate = () =>
    open({
      title: "新建菜单",
      content: <MenuForm allMenus={listQuery.data ?? []} onDone={close} />,
    })

  const handleEdit = (m: Menu) =>
    open({
      title: `编辑 ${m.title}`,
      content: (
        <MenuForm
          initial={m}
          allMenus={listQuery.data ?? []}
          onDone={close}
        />
      ),
    })

  const handleAssign = (m: Menu) =>
    open({
      title: `角色 · ${m.title}`,
      content: <MenuRolesForm menu={m} onDone={close} />,
    })

  const handleDelete = async (m: Menu) => {
    const ok = await ask({
      title: `删除菜单 "${m.title}"？`,
      tone: "destructive",
    })
    if (ok) deleteMutation.mutate(m.id)
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">菜单</h1>
          <p className="text-sm text-muted-foreground">
            导航菜单树，按角色控制可见性。
            {listQuery.isPending
              ? " 加载中..."
              : ` 共 ${listQuery.data?.length ?? 0} 条`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<Node>
        headerSlot={headerSlot}
        data={rows}
        loading={listQuery.isPending}
        errorText={
          listQuery.isError
            ? listQuery.error instanceof ApiError
              ? listQuery.error.message
              : "加载失败"
            : null
        }
        rowId={(n) => n.id}
        emptyText='还没有菜单，点击"新建菜单"开始添加。'
        tabs={[
          { value: "all", label: "全部" },
          {
            value: "top",
            label: "顶级",
            filter: (n) => n.depth === 0,
          },
          {
            value: "hidden",
            label: "隐藏",
            filter: (n) => !!n.hidden,
          },
        ]}
        toolbar={
          <Button onClick={handleCreate}>
            <PlusIcon data-icon="inline-start" />
            新建菜单
          </Button>
        }
        columns={[
          {
            id: "title",
            header: "标题",
            cell: (n) => (
              <div
                className="flex min-w-0 items-center gap-1"
                style={{ paddingLeft: n.depth * 16 }}
              >
                {n.children.length > 0 ? (
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    onClick={() => toggle(n.id)}
                    aria-label={expanded.has(n.id) ? "收起" : "展开"}
                  >
                    {expanded.has(n.id) ? (
                      <ChevronDownIcon />
                    ) : (
                      <ChevronRightIcon />
                    )}
                  </Button>
                ) : (
                  <span className="size-7 shrink-0" />
                )}
                <span className="truncate font-medium">{n.title}</span>
                {n.hidden && (
                  <Badge variant="outline" className="ml-1 gap-1">
                    <EyeOffIcon className="size-3" /> 隐藏
                  </Badge>
                )}
              </div>
            ),
          },
          {
            id: "code",
            header: "代码",
            field: "code",
            cell: (n) => <span className="font-mono text-xs">{n.code}</span>,
          },
          {
            id: "path",
            header: "路径",
            field: "path",
            cell: (n) => (
              <span className="truncate text-muted-foreground">
                {n.path || "—"}
              </span>
            ),
          },
          {
            id: "perm_code",
            header: "权限码",
            field: "perm_code",
            cell: (n) => (
              <span className="text-muted-foreground">
                {n.perm_code || "—"}
              </span>
            ),
          },
          {
            id: "actions",
            header: "",
            width: 60,
            pin: "end",
            cell: (n) => (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm">
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onClick={() => handleEdit(n)}>
                      <PencilIcon /> 编辑
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => handleAssign(n)}>
                      <KeyRoundIcon /> 分配角色
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => handleDelete(n)}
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
