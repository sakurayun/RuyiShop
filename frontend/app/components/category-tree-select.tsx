import * as React from "react"
import { Link } from "react-router"
import { useQuery } from "@tanstack/react-query"
import {
  CheckIcon,
  ChevronDownIcon,
  FolderIcon,
  LockIcon,
  SearchIcon,
  TagIcon,
} from "lucide-react"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "~/components/ui/popover"
import { categoryApi } from "~/lib/api/mall"
import { useAuth } from "~/lib/auth"
import { queryKeys } from "~/lib/query-keys"
import { buildTree, findPath, type CategoryNode } from "~/lib/category-tree"
import { cn } from "~/lib/utils"

const SEARCH_THRESHOLD = 8

type Props = {
  value: number | null | undefined
  onChange: (id: number | null) => void
  /** 包含禁用项；默认 false（仅启用项），后台管理页传 true 以挂任意分类。 */
  includeDisabled?: boolean
  /** 不允许选择的 id 集合（编辑分类自身、避免环）。 */
  excludeIds?: Set<number>
  /** 显示在按钮上的占位。 */
  placeholder?: string
  className?: string
  /** 允许"清空"为 null。默认 true。 */
  allowClear?: boolean
  /** 给商品选分类用：非超管不能选「仅超管可选」的分类（带锁、置灰；当前已选中的照常显示）。
   *  超管照常可选，只看到一个锁标记。 */
  forProduct?: boolean
}

/** 商品分类树形选择器：可弹出层 + 递归渲染 + 选中后写回。
 *  无限层级，深度为 0、1、2… 的节点用 paddingLeft 缩进。 */
export function CategoryTreeSelect({
  value,
  onChange,
  includeDisabled = false,
  excludeIds,
  placeholder = "选择分类",
  className,
  allowClear = true,
  forProduct = false,
}: Props) {
  const [open, setOpen] = React.useState(false)
  const { isSuperAdmin } = useAuth()
  const lockSuperOnly = forProduct && !isSuperAdmin
  const catQuery = useQuery({
    queryKey: includeDisabled
      ? queryKeys.categories.adminList()
      : queryKeys.categories.publicList(),
    queryFn: () =>
      includeDisabled ? categoryApi.adminList() : categoryApi.publicList(),
  })
  const tree = React.useMemo(
    () => (catQuery.data ? buildTree(catQuery.data) : []),
    [catQuery.data],
  )
  const path = React.useMemo(
    () => (value == null ? [] : findPath(tree, value)),
    [tree, value],
  )
  const label =
    path.length > 0 ? path.map((n) => n.name).join(" / ") : placeholder

  const select = (id: number | null) => {
    onChange(id)
    setOpen(false)
  }

  // 搜索过滤：保留命中节点 + 其祖先链；空查询不过滤。
  const [search, setSearch] = React.useState("")
  const totalCount = catQuery.data?.length ?? 0
  const showSearch = totalCount >= SEARCH_THRESHOLD
  const filteredTree = React.useMemo(() => {
    const kw = search.trim().toLowerCase()
    if (!kw) return tree
    function filter(nodes: CategoryNode[]): CategoryNode[] {
      const out: CategoryNode[] = []
      for (const n of nodes) {
        const matched =
          n.name.toLowerCase().includes(kw) ||
          n.code.toLowerCase().includes(kw)
        const kept = filter(n.children)
        if (matched || kept.length > 0) {
          out.push({ ...n, children: kept })
        }
      }
      return out
    }
    return filter(tree)
  }, [tree, search])

  // 关闭时重置搜索框，再次打开是干净状态
  React.useEffect(() => {
    if (!open) setSearch("")
  }, [open])

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          className={cn(
            "group/cts w-full justify-between font-normal",
            className,
          )}
        >
          <span
            className={cn(
              "truncate",
              path.length === 0 && "text-muted-foreground",
            )}
          >
            {label}
          </span>
          <ChevronDownIcon
            className="size-4 shrink-0 opacity-60 transition-transform duration-200 ease-out group-data-[state=open]/cts:rotate-180 motion-reduce:transition-none"
          />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-[var(--radix-popover-trigger-width)] min-w-72 p-1">
        {showSearch && (
          <div className="flex items-center gap-2 border-b px-2 pb-1.5">
            <SearchIcon className="size-3.5 shrink-0 text-muted-foreground" />
            <Input
              autoFocus
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="搜索分类..."
              className="h-7 border-0 bg-transparent px-0 shadow-none focus-visible:ring-0"
            />
          </div>
        )}
        {allowClear && (
          <button
            type="button"
            onClick={() => select(null)}
            className={cn(
              "mt-1 flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm transition-colors hover:bg-accent motion-reduce:transition-none",
              value == null && "bg-accent",
            )}
          >
            <FolderIcon className="size-4 opacity-60" />
            <span className="flex-1 text-left">不分类</span>
            {value == null && <CheckIcon className="size-4" />}
          </button>
        )}
        {lockSuperOnly && catQuery.data?.some((c) => c.super_only) ? (
          <p className="mx-2 mt-1 flex items-center gap-1.5 text-[11px] text-muted-foreground">
            <LockIcon className="size-3 shrink-0" />
            带锁的分类仅超管可选
          </p>
        ) : null}
        <div className="mt-1 max-h-72 overflow-y-auto pb-1">
          {catQuery.isPending ? (
            <div className="flex flex-col gap-1 px-2 py-1">
              {Array.from({ length: 3 }).map((_, i) => (
                <div
                  key={i}
                  className="h-7 w-full animate-pulse rounded-md bg-muted/60"
                />
              ))}
            </div>
          ) : tree.length === 0 ? (
            <div className="flex flex-col items-center gap-2 px-3 py-6 text-center text-xs text-muted-foreground">
              <span>尚无分类</span>
              {includeDisabled && (
                <Button asChild size="sm" variant="outline">
                  <Link to="/owner/mall/categories">去创建</Link>
                </Button>
              )}
            </div>
          ) : filteredTree.length === 0 ? (
            <div className="px-3 py-6 text-center text-xs text-muted-foreground">
              没有匹配的分类
            </div>
          ) : (
            filteredTree.map((n) => (
              <Branch
                key={n.id}
                node={n}
                depth={0}
                value={value ?? null}
                excludeIds={excludeIds}
                showLocks={forProduct}
                lockSuperOnly={lockSuperOnly}
                onSelect={select}
              />
            ))
          )}
        </div>
      </PopoverContent>
    </Popover>
  )
}

function Branch({
  node,
  depth,
  value,
  excludeIds,
  showLocks,
  lockSuperOnly,
  onSelect,
}: {
  node: CategoryNode
  depth: number
  value: number | null
  excludeIds?: Set<number>
  showLocks: boolean
  lockSuperOnly: boolean
  onSelect: (id: number | null) => void
}) {
  const isSelected = value === node.id
  const locked = lockSuperOnly && !!node.super_only && !isSelected
  const disabled = (excludeIds?.has(node.id) ?? false) || locked
  return (
    <>
      <button
        type="button"
        disabled={disabled}
        onClick={() => onSelect(node.id)}
        className={cn(
          "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm transition-colors motion-reduce:transition-none",
          isSelected
            ? "bg-accent text-accent-foreground"
            : "hover:bg-accent/60",
          disabled && "opacity-40 cursor-not-allowed",
          !node.is_enabled && "text-muted-foreground",
        )}
        style={{ paddingLeft: 8 + depth * 14 }}
        title={locked ? `${node.name}（仅超管可选）` : node.name}
      >
        <TagIcon className="size-3.5 shrink-0 opacity-60" />
        <span className="flex-1 truncate text-left">{node.name}</span>
        {!node.is_enabled && (
          <span className="text-[10px] text-muted-foreground">已禁用</span>
        )}
        {showLocks && node.super_only && (
          <LockIcon
            className="size-3 shrink-0 text-muted-foreground"
            aria-label="仅超管可选"
          />
        )}
        {isSelected && <CheckIcon className="size-4 shrink-0" />}
      </button>
      {node.children.map((c) => (
        <Branch
          key={c.id}
          node={c}
          depth={depth + 1}
          value={value}
          excludeIds={excludeIds}
          showLocks={showLocks}
          lockSuperOnly={lockSuperOnly}
          onSelect={onSelect}
        />
      ))}
    </>
  )
}
