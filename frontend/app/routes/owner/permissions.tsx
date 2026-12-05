import * as React from "react"
import { useQuery } from "@tanstack/react-query"

import { Badge } from "~/components/ui/badge"
import { Input } from "~/components/ui/input"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import { ApiError } from "~/lib/api"
import {
  permissionsApi,
  type AdminPermission,
} from "~/lib/api/permissions"
import { queryKeys } from "~/lib/query-keys"

export default function PermissionsPage() {
  const [query, setQuery] = React.useState("")
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)

  const listQuery = useQuery({
    queryKey: queryKeys.permissions.list(),
    queryFn: permissionsApi.list,
  })

  const filtered = React.useMemo(() => {
    if (!listQuery.data) return []
    const q = query.trim().toLowerCase()
    if (!q) return listQuery.data
    return listQuery.data.filter(
      (p) =>
        p.code.toLowerCase().includes(q) ||
        (p.name?.toLowerCase().includes(q) ?? false) ||
        (p.group?.toLowerCase().includes(q) ?? false),
    )
  }, [listQuery.data, query])

  const groupValues = React.useMemo(() => {
    const set = new Set<string>()
    for (const p of listQuery.data ?? []) set.add(p.group || "general")
    return Array.from(set).sort()
  }, [listQuery.data])

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">权限</h1>
          <p className="text-sm text-muted-foreground">
            只读目录，权限由后端预置。
            {listQuery.isPending
              ? " 加载中..."
              : ` 共 ${listQuery.data?.length ?? 0} 项`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<AdminPermission>
        headerSlot={headerSlot}
        data={filtered}
        loading={listQuery.isPending}
        errorText={
          listQuery.isError
            ? listQuery.error instanceof ApiError
              ? listQuery.error.message
              : "加载失败"
            : null
        }
        rowId={(p) => p.id}
        emptyText={query ? `没有匹配 "${query}" 的权限` : "暂无权限"}
        tabsVariant="select"
        tabsSelectPlaceholder="选择分组"
        tabs={[
          { value: "all", label: "全部" },
          ...groupValues.map((g) => ({
            value: g,
            label: g,
            filter: (p: AdminPermission) => (p.group || "general") === g,
          })),
        ]}
        toolbar={
          <Input
            placeholder="搜索代码、名称或分组..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="max-w-xs"
          />
        }
        columns={[
          {
            id: "group",
            header: "分组",
            cell: (p) => (
              <Badge variant="secondary">{p.group || "general"}</Badge>
            ),
          },
          {
            id: "code",
            header: "代码",
            field: "code",
            cell: (p) => <span className="font-mono text-xs">{p.code}</span>,
          },
          {
            id: "name",
            header: "名称",
            field: "name",
            cell: (p) => <span>{p.name}</span>,
          },
          {
            id: "description",
            header: "说明",
            cell: (p) => (
              <span className="text-muted-foreground">
                {p.description ?? "—"}
              </span>
            ),
          },
        ]}
      />
    </div>
  )
}
