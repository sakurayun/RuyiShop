import * as React from "react"
import { useQuery } from "@tanstack/react-query"

import { Checkbox } from "~/components/ui/checkbox"
import { Label } from "~/components/ui/label"
import { Badge } from "~/components/ui/badge"
import { rolesApi } from "~/lib/api/roles"
import { groupsApi } from "~/lib/api/groups"
import { queryKeys } from "~/lib/query-keys"
import type { RecipientTarget } from "~/lib/api/announcements"
import { cn } from "~/lib/utils"

type Props = {
  value: RecipientTarget
  onChange: (next: RecipientTarget) => void
}

export function TargetSelector({ value, onChange }: Props) {
  const rolesQuery = useQuery({
    queryKey: queryKeys.roles.list(),
    queryFn: rolesApi.list,
  })
  const groupsQuery = useQuery({
    queryKey: queryKeys.groups.list(),
    queryFn: groupsApi.list,
  })

  const toggleAll = (next: boolean) => {
    onChange({ ...value, all: next })
  }
  const toggleRole = (id: number) => {
    const cur = new Set(value.role_ids ?? [])
    if (cur.has(id)) cur.delete(id)
    else cur.add(id)
    onChange({ ...value, role_ids: Array.from(cur) })
  }
  const toggleGroup = (id: number) => {
    const cur = new Set(value.group_ids ?? [])
    if (cur.has(id)) cur.delete(id)
    else cur.add(id)
    onChange({ ...value, group_ids: Array.from(cur) })
  }

  const allChecked = !!value.all
  const summary =
    (value.all ? 1 : 0) +
    (value.user_ids?.length ?? 0) +
    (value.role_ids?.length ?? 0) +
    (value.group_ids?.length ?? 0)

  return (
    <div className="flex flex-col gap-4 rounded-md border p-4">
      <div className="flex items-center justify-between">
        <div className="text-sm font-medium">受众配置（并集）</div>
        <Badge variant={summary > 0 ? "default" : "outline"}>
          已选 {summary} 项
        </Badge>
      </div>

      <label className="flex cursor-pointer items-center gap-2 rounded-md border p-2 hover:bg-accent/30">
        <Checkbox checked={allChecked} onCheckedChange={(v) => toggleAll(!!v)} />
        <span className="text-sm font-medium">全员</span>
      </label>

      <div className={cn(allChecked && "opacity-50 pointer-events-none")}>
        <Label className="mb-2 block text-xs text-muted-foreground">角色</Label>
        <div className="flex flex-wrap gap-2">
          {(rolesQuery.data ?? []).map((r) => {
            const on = value.role_ids?.includes(r.id) ?? false
            return (
              <button
                type="button"
                key={r.id}
                onClick={() => toggleRole(r.id)}
                className={cn(
                  "rounded-full border px-3 py-1 text-xs transition-colors",
                  on ? "border-primary bg-primary/10 text-primary" : "hover:bg-accent/30",
                )}
              >
                {r.name}
                <span className="ml-1 font-mono text-[10px] text-muted-foreground">
                  {r.code}
                </span>
              </button>
            )
          })}
        </div>
      </div>

      <div className={cn(allChecked && "opacity-50 pointer-events-none")}>
        <Label className="mb-2 block text-xs text-muted-foreground">用户组</Label>
        <div className="flex flex-wrap gap-2">
          {(groupsQuery.data ?? []).length === 0 && (
            <span className="text-xs text-muted-foreground">暂无用户组</span>
          )}
          {(groupsQuery.data ?? []).map((g) => {
            const on = value.group_ids?.includes(g.id) ?? false
            return (
              <button
                type="button"
                key={g.id}
                onClick={() => toggleGroup(g.id)}
                className={cn(
                  "rounded-full border px-3 py-1 text-xs transition-colors",
                  on ? "border-primary bg-primary/10 text-primary" : "hover:bg-accent/30",
                )}
              >
                {g.name}
              </button>
            )
          })}
        </div>
      </div>

      <p className="text-xs text-muted-foreground">
        注：个人用户精确投递可在后端调用 API 时通过 user_ids 指定；此处简化界面只暴露角色与用户组维度。
      </p>
    </div>
  )
}
