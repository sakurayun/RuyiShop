import * as React from "react"

import { Checkbox } from "~/components/ui/checkbox"
import { cn } from "~/lib/utils"
import type { OAuthScopeView } from "~/lib/api/oauth"

/**
 * ScopeChecklist 按分组渲染一组权限节点复选项。
 * 三处复用：管理员配置应用预设节点、用户授权页勾选、用户事后调整授权范围。
 */
export function ScopeChecklist({
  scopes,
  selected,
  onChange,
  className,
  emptyHint = "暂无可选权限节点",
}: {
  scopes: OAuthScopeView[]
  selected: string[]
  onChange: (codes: string[]) => void
  className?: string
  emptyHint?: string
}) {
  const groups = React.useMemo(() => {
    const map = new Map<string, OAuthScopeView[]>()
    for (const s of scopes) {
      const arr = map.get(s.group) ?? []
      arr.push(s)
      map.set(s.group, arr)
    }
    return Array.from(map.entries())
  }, [scopes])

  const selectedSet = React.useMemo(() => new Set(selected), [selected])

  const toggle = (code: string) => {
    const next = new Set(selectedSet)
    if (next.has(code)) next.delete(code)
    else next.add(code)
    // 保持与 scopes 同序，避免顺序抖动。
    onChange(scopes.filter((s) => next.has(s.code)).map((s) => s.code))
  }

  if (scopes.length === 0) {
    return (
      <p className={cn("text-sm text-muted-foreground", className)}>{emptyHint}</p>
    )
  }

  let idx = 0
  return (
    <div className={cn("flex flex-col gap-5", className)}>
      {groups.map(([group, items]) => (
        <div key={group} className="flex flex-col gap-2">
          <div className="flex items-center gap-2 px-0.5">
            <span className="shrink-0 text-xs font-medium text-muted-foreground">
              {group}
            </span>
            <span className="h-px flex-1 bg-border" />
          </div>
          {items.map((s) => {
            const checked = selectedSet.has(s.code)
            const delay = Math.min(idx++, 14) * 35
            return (
              <label
                key={s.code}
                style={{ animationDelay: `${delay}ms` }}
                className={cn(
                  "group flex cursor-pointer items-start gap-3 rounded-xl border p-3 transition-colors duration-150 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-bottom-1",
                  checked
                    ? "border-primary/40 bg-primary/[0.05]"
                    : "border-border bg-card hover:bg-muted/40",
                )}
              >
                <Checkbox
                  checked={checked}
                  onCheckedChange={() => toggle(s.code)}
                  className="mt-0.5 shrink-0"
                  aria-label={s.name}
                />
                <span className="min-w-0 flex-1">
                  <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span className="text-sm font-medium">{s.name}</span>
                    {s.kind === "personal" && (
                      <span className="rounded bg-sky-500/10 px-1.5 py-0.5 text-[10px] font-medium text-sky-600 dark:text-sky-400">
                        个人数据
                      </span>
                    )}
                  </span>
                  {s.description && (
                    <span className="mt-0.5 block text-xs text-pretty text-muted-foreground">
                      {s.description}
                    </span>
                  )}
                  <span className="mt-1 block font-mono text-[10px] text-muted-foreground/50">
                    {s.code}
                  </span>
                </span>
              </label>
            )
          })}
        </div>
      ))}
    </div>
  )
}
