import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { SearchIcon, XIcon } from "lucide-react"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Checkbox } from "~/components/ui/checkbox"
import { Input } from "~/components/ui/input"
import { ScrollArea } from "~/components/ui/scroll-area"
import { Skeleton } from "~/components/ui/skeleton"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { usersApi, type UserListRow } from "~/lib/api/users"
import { cn } from "~/lib/utils"

export type UserMultiSelectValue = {
  id: number
  /** 展示用，用于已选 chip。后端最终只看 id。 */
  label: string
  bili_uid?: string
  nickname?: string
  avatar?: string
}

export type UserMultiSelectProps = {
  value: UserMultiSelectValue[]
  onChange: (next: UserMultiSelectValue[]) => void
  /** 搜索结果中标灰但不禁用的 id 集合（如"已在名单中"提示） */
  highlightIds?: number[]
  /** 搜索结果每页大小，默认 20 */
  pageSize?: number
  /** 自定义占位文案 */
  placeholder?: string
  /** 列表可见行数（决定 ScrollArea 高度，默认 7 行≈336px） */
  visibleRows?: number
  /** 最多可选人数；1 时再选会替换当前人选 */
  maxSelected?: number
  /** 零选时 chip 区提示 */
  emptyLabel?: string
}

const ROW_PX = 48

/**
 * 通用「用户多选 + 服务端搜索」组件。
 *
 * - 顶部搜索框，按 username/nickname/bili_uid 模糊（防抖 300ms via useDeferredValue）
 * - 已选 chip 区，单点 × 即可移除
 * - 结果列表，行 = 头像 + 主名 + 副名 + checkbox
 * - 不在结果列表里的"已选"用户也会保留在 chip 区不丢失
 */
export function UserMultiSelect({
  value,
  onChange,
  highlightIds,
  pageSize = 20,
  placeholder = "搜索用户名 / 昵称 / B 站 UID",
  visibleRows = 7,
  maxSelected,
  emptyLabel = "尚未选择任何用户",
}: UserMultiSelectProps) {
  const [keyword, setKeyword] = React.useState("")
  // useDeferredValue 把输入交给低优先级，相当于浏览器空闲时再触发 query 重算，
  // 不需要手写 setTimeout 防抖，减少一次状态。
  const deferredKeyword = React.useDeferredValue(keyword.trim())

  const query = useQuery({
    queryKey: ["admin-user-search", deferredKeyword, pageSize],
    queryFn: () =>
      usersApi.list({
        page: 1,
        size: pageSize,
        q: deferredKeyword || undefined,
      }),
    // 输入飞快时频繁切 queryKey，placeholderData 让旧结果占位，避免界面闪烁
    placeholderData: (prev) => prev,
  })

  const selectedMap = React.useMemo(() => {
    const m = new Map<number, UserMultiSelectValue>()
    for (const v of value) m.set(v.id, v)
    return m
  }, [value])

  const highlightSet = React.useMemo(
    () => new Set(highlightIds ?? []),
    [highlightIds]
  )

  const toggle = (u: UserListRow) => {
    if (selectedMap.has(u.id)) {
      onChange(value.filter((v) => v.id !== u.id))
      return
    }
    const next: UserMultiSelectValue = {
      id: u.id,
      label: u.nickname || u.username || `#${u.id}`,
      bili_uid: u.bili_uid,
      nickname: u.nickname,
      avatar: u.avatar,
    }
    if (maxSelected === 1) {
      onChange([next])
      return
    }
    if (maxSelected != null && value.length >= maxSelected) return
    onChange([...value, next])
  }

  const remove = (id: number) => {
    onChange(value.filter((v) => v.id !== id))
  }

  const rows = query.data?.items ?? []
  const showSkeleton = query.isPending

  return (
    <div className="flex flex-col gap-3">
      {/* 已选 chip 区：固定区，零选时仍渲染（带"暂无"提示）保持高度稳定 */}
      <div className="min-h-[44px] rounded-md border bg-muted/30 px-2 py-2">
        {value.length === 0 ? (
          <div className="px-1 py-1 text-xs text-muted-foreground">
            {emptyLabel}
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="secondary" className="tabular-nums">
              已选 {value.length}
            </Badge>
            {value.map((v) => (
              <button
                key={v.id}
                type="button"
                onClick={() => remove(v.id)}
                className="group inline-flex items-center gap-1 rounded-full border bg-background px-2 py-0.5 text-xs hover:border-destructive/40 hover:text-destructive"
                aria-label={`移除 ${v.label}`}
              >
                <span className="max-w-[140px] truncate">{v.label}</span>
                {v.bili_uid && (
                  <span className="text-[10px] text-muted-foreground tabular-nums">
                    {v.bili_uid}
                  </span>
                )}
                <XIcon className="size-3 opacity-60 group-hover:opacity-100" />
              </button>
            ))}
          </div>
        )}
      </div>

      {/* 搜索 */}
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder={placeholder}
          className="pl-8"
        />
      </div>

      {/* 结果列表 */}
      <ScrollArea
        className="rounded-md border"
        style={{ height: visibleRows * ROW_PX }}
      >
        {showSkeleton ? (
          <div className="space-y-2 p-2">
            {Array.from({ length: visibleRows }).map((_, i) => (
              <Skeleton key={i} className="h-9 w-full" />
            ))}
          </div>
        ) : rows.length === 0 ? (
          <div className="flex h-full items-center justify-center px-4 py-12 text-sm text-muted-foreground">
            {deferredKeyword ? "没有匹配的用户" : "暂无用户"}
          </div>
        ) : (
          <ul className="divide-y">
            {rows.map((u) => {
              const checked = selectedMap.has(u.id)
              const highlight = highlightSet.has(u.id)
              const avatar = resolveFileUrl(u.avatar)
              const primary = u.nickname || u.username
              const subtitle = u.bili_uid
                ? `B 站 ${u.bili_uid}`
                : u.email || `#${u.id}`
              return (
                <li
                  key={u.id}
                  className={cn(
                    "flex cursor-pointer items-center gap-2 px-2 py-2 transition-colors hover:bg-accent/40",
                    checked && "bg-accent/30",
                    highlight && "bg-amber-50/60 dark:bg-amber-500/[0.06]"
                  )}
                  onClick={() => toggle(u)}
                  role="button"
                  aria-pressed={checked}
                >
                  <Checkbox
                    checked={checked}
                    onCheckedChange={() => toggle(u)}
                    onClick={(e) => e.stopPropagation()}
                    aria-label={`选择 ${primary}`}
                  />
                  <Avatar className="size-7 shrink-0">
                    {avatar && <AvatarImage src={avatar} alt={primary} />}
                    <AvatarFallback className="text-[11px]">
                      {(primary || "?").slice(0, 1).toUpperCase()}
                    </AvatarFallback>
                  </Avatar>
                  <div className="min-w-0 flex-1 leading-tight">
                    <div className="truncate text-sm font-medium">
                      {primary}
                    </div>
                    <div className="truncate text-[11px] text-muted-foreground tabular-nums">
                      {subtitle}
                    </div>
                  </div>
                  {highlight && (
                    <Badge
                      variant="outline"
                      className="border-amber-500/30 text-[10px] text-amber-700 dark:text-amber-300"
                    >
                      已在名单
                    </Badge>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </ScrollArea>
      {query.data && query.data.total > rows.length && (
        <div className="text-[11px] text-muted-foreground tabular-nums">
          共 {query.data.total} 人 · 仅显示前 {rows.length}{" "}
          个，输入关键词缩小范围
        </div>
      )}
    </div>
  )
}
