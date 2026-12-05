import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  closestCenter,
  DndContext,
  KeyboardSensor,
  PointerSensor,
  useSensor,
  useSensors,
  type CollisionDetection,
  type DragEndEvent,
} from "@dnd-kit/core"
import {
  restrictToParentElement,
  restrictToVerticalAxis,
} from "@dnd-kit/modifiers"
import {
  arrayMove,
  SortableContext,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from "@dnd-kit/sortable"
import { CSS } from "@dnd-kit/utilities"
import {
  ArrowDownIcon,
  ArrowUpIcon,
  ChevronRightIcon,
  ChevronsDownUpIcon,
  ChevronsUpDownIcon,
  FolderIcon,
  GripVerticalIcon,
  LockIcon,
  LockOpenIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  SearchIcon,
  ShieldIcon,
  TagIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Tabs, TabsList, TabsTrigger } from "~/components/ui/tabs"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "~/components/ui/tooltip"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { Skeleton } from "~/components/ui/skeleton"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { CategoryTreeSelect } from "~/components/category-tree-select"
import { useConfirm } from "~/components/confirm-dialog"
import { CopyButton } from "~/components/copy-button"
import {
  FileUploaderUrl,
  resolveFileUrl,
} from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import {
  categoryApi,
  type CategoryInput,
  type ProductCategory,
} from "~/lib/api/mall"
import { useAuth } from "~/lib/auth"
import { queryKeys } from "~/lib/query-keys"
import {
  buildTree,
  descendantIds,
  type CategoryNode,
} from "~/lib/category-tree"
import { cn } from "~/lib/utils"

/** 系统预置分类（与后端 IsReservedCategoryCode 一致）：不可删除、禁用或改 code。 */
const RESERVED_CODES = new Set(["deck_plugin", "application"])

type FilterKey = "all" | "super_only" | "disabled" | "reserved"

const FILTERS: {
  value: FilterKey
  label: string
  test?: (c: ProductCategory) => boolean
}[] = [
  { value: "all", label: "全部" },
  { value: "super_only", label: "仅超管可选", test: (c) => !!c.super_only },
  { value: "disabled", label: "已禁用", test: (c) => !c.is_enabled },
  {
    value: "reserved",
    label: "系统预置",
    test: (c) => RESERVED_CODES.has(c.code),
  },
]

const COLLAPSED_KEY = "owner:categories:collapsed"

function readCollapsed(): Set<number> {
  try {
    const raw = window.localStorage.getItem(COLLAPSED_KEY)
    const ids = raw ? (JSON.parse(raw) as unknown) : []
    return new Set(Array.isArray(ids) ? ids.filter(Number.isFinite) : [])
  } catch {
    return new Set()
  }
}

function writeCollapsed(ids: Set<number>) {
  try {
    window.localStorage.setItem(COLLAPSED_KEY, JSON.stringify([...ids]))
  } catch {
    // 隐私模式等存不了就算了，只是下次进来全部展开
  }
}

/** 保留命中的节点和它们的祖先；返回裁剪后的树与命中集合。 */
function filterTree(
  nodes: CategoryNode[],
  match: (n: CategoryNode) => boolean
): { tree: CategoryNode[]; matched: Set<number> } {
  const matched = new Set<number>()
  const walk = (list: CategoryNode[]): CategoryNode[] => {
    const out: CategoryNode[] = []
    for (const n of list) {
      const kids = walk(n.children)
      const hit = match(n)
      if (hit) matched.add(n.id)
      if (hit || kids.length > 0) out.push({ ...n, children: kids })
    }
    return out
  }
  return { tree: walk(nodes), matched }
}

type TreeActions = {
  onEdit: (n: CategoryNode) => void
  onAddChild: (n: CategoryNode) => void
  onToggleEnabled: (n: CategoryNode) => void
  onSetSuperOnly: (
    n: CategoryNode,
    value: boolean,
    includeChildren: boolean
  ) => void
  onMove: (n: CategoryNode, dir: -1 | 1) => void
  onDelete: (n: CategoryNode) => void
}

type TreeCtx = TreeActions & {
  canWrite: boolean
  dragEnabled: boolean
  /** 搜索 / 筛选中：全部展开，没命中的祖先行淡化 */
  filtering: boolean
  matched: Set<number> | null
  keyword: string
  collapsed: Set<number>
  toggleOpen: (id: number) => void
  /** 完整树里的同级顺序（筛选时也按完整顺序上移 / 下移） */
  siblingIds: (parentId: number | null) => number[]
  /** 完整树里的后代（不含自身） */
  descendantsOf: (id: number) => CategoryNode[]
}

const TreeContext = React.createContext<TreeCtx | null>(null)

function useTree() {
  const ctx = React.useContext(TreeContext)
  if (!ctx) throw new Error("useTree must be used inside the category tree")
  return ctx
}

/**
 * 商品分类：全局一棵树，超管维护，各店铺给商品选用。
 * 列表按自身宽度（容器查询）自适应：窄时缩进更紧、操作收进「⋯」，宽时露出排序手柄与常用操作。
 */
export default function MallCategoriesPage() {
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const { isSuperAdmin } = useAuth()

  const listQuery = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
  })
  const rows = listQuery.data
  const tree = React.useMemo(() => (rows ? buildTree(rows) : []), [rows])

  const [filter, setFilter] = React.useState<FilterKey>("all")
  const [query, setQuery] = React.useState("")
  const keyword = query.trim().toLowerCase()
  const [collapsed, setCollapsed] = React.useState<Set<number>>(() => new Set())
  React.useEffect(() => setCollapsed(readCollapsed()), [])
  const updateCollapsed = (next: Set<number>) => {
    setCollapsed(next)
    writeCollapsed(next)
  }

  const counts = React.useMemo(() => {
    const m = new Map<FilterKey, number>()
    for (const f of FILTERS) {
      m.set(
        f.value,
        f.test ? (rows ?? []).filter(f.test).length : (rows?.length ?? 0)
      )
    }
    return m
  }, [rows])

  const filtering = filter !== "all" || keyword !== ""
  const { visibleTree, matched } = React.useMemo(() => {
    if (!filtering) return { visibleTree: tree, matched: null }
    const test = FILTERS.find((f) => f.value === filter)?.test
    const r = filterTree(
      tree,
      (n) =>
        (!test || test(n)) &&
        (!keyword ||
          n.name.toLowerCase().includes(keyword) ||
          n.code.toLowerCase().includes(keyword))
    )
    return { visibleTree: r.tree, matched: r.matched }
  }, [tree, filter, keyword, filtering])

  // 完整树的索引：同级顺序、后代
  const { siblingMap, nodeMap } = React.useMemo(() => {
    const siblingMap = new Map<number | null, number[]>()
    const nodeMap = new Map<number, CategoryNode>()
    const walk = (list: CategoryNode[], parentId: number | null) => {
      siblingMap.set(
        parentId,
        list.map((n) => n.id)
      )
      for (const n of list) {
        nodeMap.set(n.id, n)
        walk(n.children, n.id)
      }
    }
    walk(tree, null)
    return { siblingMap, nodeMap }
  }, [tree])
  const parentIds = React.useMemo(
    () =>
      [...nodeMap.values()]
        .filter((n) => n.children.length > 0)
        .map((n) => n.id),
    [nodeMap]
  )
  const allCollapsed =
    parentIds.length > 0 && parentIds.every((id) => collapsed.has(id))

  const invalidate = () =>
    qc.invalidateQueries({ queryKey: queryKeys.categories.all })
  const errMsg = (e: unknown, fallback: string) =>
    e instanceof ApiError ? e.message : fallback

  const setStatusMut = useMutation({
    mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) =>
      categoryApi.adminSetStatus(id, enabled),
    onSuccess: invalidate,
    onError: (e) => toast.error(errMsg(e, "保存失败")),
  })

  const superOnlyMut = useMutation({
    mutationFn: (v: {
      node: CategoryNode
      value: boolean
      includeChildren: boolean
    }) => categoryApi.adminSetSuperOnly(v.node.id, v.value, v.includeChildren),
    onSuccess: (res, v) => {
      invalidate()
      if (v.includeChildren) {
        toast.success(
          res.updated > 0
            ? `已${v.value ? "锁定" : "开放"} ${res.updated} 个分类`
            : "没有需要改动的分类"
        )
      } else {
        toast.success(
          v.value
            ? `「${v.node.name}」仅超管可选`
            : `「${v.node.name}」已对所有店铺开放`
        )
      }
    },
    onError: (e) => toast.error(errMsg(e, "保存失败")),
  })

  const adminKey = queryKeys.categories.adminList()
  const reorderMut = useMutation({
    mutationFn: (v: { parentId: number | null; ids: number[] }) =>
      categoryApi.adminReorder(v.parentId, v.ids),
    // 先在本地排好，拖完不回弹；失败再还原
    onMutate: async (v) => {
      await qc.cancelQueries({ queryKey: adminKey })
      const prev = qc.getQueryData<ProductCategory[]>(adminKey)
      if (prev) {
        const order = new Map(v.ids.map((id, i) => [id, (i + 1) * 10]))
        qc.setQueryData<ProductCategory[]>(
          adminKey,
          prev
            .map((c) =>
              order.has(c.id) ? { ...c, sort_order: order.get(c.id)! } : c
            )
            .sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
        )
      }
      return { prev }
    },
    onError: (e, _v, ctx) => {
      if (ctx?.prev) qc.setQueryData(adminKey, ctx.prev)
      toast.error(errMsg(e, "排序失败"))
    },
    onSettled: invalidate,
  })

  const deleteMut = useMutation({
    mutationFn: (id: number) => categoryApi.adminDelete(id),
    onSuccess: () => {
      invalidate()
      toast.success("已删除")
    },
    onError: (e) => toast.error(errMsg(e, "删除失败")),
  })

  const openCreate = (parent: CategoryNode | null) =>
    open({
      title: parent ? `新建子分类 · ${parent.name}` : "新建顶级分类",
      content: (
        <CategoryForm
          key={`new-${parent?.id ?? "root"}`}
          initialParentId={parent?.id ?? null}
          onDone={close}
        />
      ),
    })

  const openEdit = (node: ProductCategory) =>
    open({
      title: `编辑分类 · ${node.name}`,
      content: (
        <CategoryForm key={`edit-${node.id}`} category={node} onDone={close} />
      ),
    })

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, {
      coordinateGetter: sortableKeyboardCoordinates,
    })
  )
  // 只在同级之间排序：碰撞检测只看同一父级下的行
  const siblingCollision = React.useCallback<CollisionDetection>(
    (args) =>
      closestCenter({
        ...args,
        droppableContainers: args.droppableContainers.filter(
          (c) => c.data.current?.parentId === args.active.data.current?.parentId
        ),
      }),
    []
  )
  const reorder = (parentId: number | null, from: number, to: number) => {
    const ids = siblingMap.get(parentId) ?? []
    if (from < 0 || to < 0 || from >= ids.length || to >= ids.length) return
    if (from === to) return
    reorderMut.mutate({ parentId, ids: arrayMove(ids, from, to) })
  }
  const onDragEnd = ({ active, over }: DragEndEvent) => {
    if (!over || active.id === over.id) return
    const parentId = (active.data.current?.parentId ?? null) as number | null
    if ((over.data.current?.parentId ?? null) !== parentId) return
    const ids = siblingMap.get(parentId) ?? []
    reorder(
      parentId,
      ids.indexOf(Number(active.id)),
      ids.indexOf(Number(over.id))
    )
  }

  const ctx: TreeCtx = {
    canWrite: isSuperAdmin,
    dragEnabled: isSuperAdmin && !filtering,
    filtering,
    matched,
    keyword,
    collapsed,
    toggleOpen: (id) => {
      const next = new Set(collapsed)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      updateCollapsed(next)
    },
    siblingIds: (parentId) => siblingMap.get(parentId) ?? [],
    descendantsOf: (id) => {
      const root = nodeMap.get(id)
      if (!root) return []
      const out: CategoryNode[] = []
      const stack = [...root.children]
      while (stack.length) {
        const n = stack.pop()!
        out.push(n)
        stack.push(...n.children)
      }
      return out
    },
    onEdit: openEdit,
    onAddChild: (n) => openCreate(n),
    onToggleEnabled: (n) =>
      setStatusMut.mutate({ id: n.id, enabled: !n.is_enabled }),
    onSetSuperOnly: (node, value, includeChildren) =>
      superOnlyMut.mutate({ node, value, includeChildren }),
    onMove: (n, dir) => {
      const ids = siblingMap.get(n.parent_id ?? null) ?? []
      const from = ids.indexOf(n.id)
      reorder(n.parent_id ?? null, from, from + dir)
    },
    onDelete: async (n) => {
      const ok = await ask({
        title: `删除分类「${n.name}」？`,
        description: `code：${n.code}。删除后不可恢复。`,
        tone: "destructive",
      })
      if (ok) deleteMut.mutate(n.id)
    },
  }

  const total = rows?.length ?? 0
  const loading = listQuery.isPending

  return (
    <div className="@container/page flex flex-col gap-4 p-4 sm:gap-5 sm:p-6">
      <header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            商品分类
          </h1>
          <p className="text-sm text-pretty text-muted-foreground tabular-nums">
            分类树全局共用：超管维护，各店铺给商品选用。
            {loading ? " 加载中…" : ` 共 ${total} 个，顶级 ${tree.length} 个。`}
          </p>
        </div>
        {isSuperAdmin ? (
          <Button
            className="w-full @lg/page:w-auto"
            onClick={() => openCreate(null)}
          >
            <PlusIcon data-icon="inline-start" />
            新建顶级分类
          </Button>
        ) : null}
      </header>

      {!isSuperAdmin ? (
        <div className="flex items-start gap-2.5 rounded-xl border bg-muted/30 px-3.5 py-3 text-sm text-pretty text-muted-foreground">
          <LockIcon className="mt-0.5 size-4 shrink-0" />
          <p>
            分类树由超管维护，这里只能查看。标有「仅超管可选」的分类，新建商品或修改商品分类时不能选。
          </p>
        </div>
      ) : null}

      <div className="flex flex-col gap-3 @3xl/page:flex-row @3xl/page:items-center @3xl/page:justify-between">
        {/* 窄屏时筛选页签横向滑动，贴边显示，不撑宽页面 */}
        <div className="-mx-4 min-w-0 overflow-x-auto px-4 [scrollbar-width:none] sm:mx-0 sm:px-0 [&::-webkit-scrollbar]:hidden">
          <Tabs value={filter} onValueChange={(v) => setFilter(v as FilterKey)}>
            <TabsList>
              {FILTERS.map((f) => (
                <TabsTrigger key={f.value} value={f.value}>
                  {f.label}
                  <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[10px] font-medium text-muted-foreground tabular-nums">
                    {counts.get(f.value) ?? 0}
                  </span>
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <div className="relative min-w-0 flex-1 @3xl/page:w-64 @3xl/page:flex-none">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              type="search"
              placeholder="搜索名称 / code"
              aria-label="搜索分类"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="pl-9"
            />
          </div>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="icon"
                disabled={filtering || parentIds.length === 0}
                onClick={() =>
                  updateCollapsed(allCollapsed ? new Set() : new Set(parentIds))
                }
                aria-label={allCollapsed ? "全部展开" : "全部收起"}
              >
                {allCollapsed ? <ChevronsUpDownIcon /> : <ChevronsDownUpIcon />}
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              {allCollapsed ? "全部展开" : "全部收起"}
            </TooltipContent>
          </Tooltip>
        </div>
      </div>

      {listQuery.isError ? (
        <div
          role="alert"
          className="rounded-xl border border-destructive/30 bg-destructive/5 px-4 py-2 text-sm text-destructive"
        >
          {errMsg(listQuery.error, "加载失败")}
        </div>
      ) : null}

      <Card
        className={cn(
          "@container/list gap-0 overflow-hidden rounded-2xl border border-border py-0"
        )}
      >
        {/* 容器查询管不到容器自身，缩进变量放在里面这层：
            行首留白 / 每级缩进随列表宽度变化，超管宽屏时行首再留出拖动手柄的位置 */}
        <div
          className={cn(
            "[--indent:1rem] [--row-x:0.5rem] @2xl/list:[--indent:1.5rem]",
            isSuperAdmin
              ? "@2xl/list:[--row-x:2.5rem]"
              : "@2xl/list:[--row-x:1rem]"
          )}
        >
          {loading ? (
            <TreeSkeleton />
          ) : tree.length === 0 ? (
            <div className="flex flex-col items-center gap-3 px-4 py-14 text-center text-sm text-muted-foreground">
              <FolderIcon className="size-8 opacity-40" />
              <span>还没有分类</span>
              {isSuperAdmin ? (
                <Button size="sm" onClick={() => openCreate(null)}>
                  <PlusIcon data-icon="inline-start" />
                  创建第一个
                </Button>
              ) : null}
            </div>
          ) : visibleTree.length === 0 ? (
            <div className="flex flex-col items-center gap-3 px-4 py-14 text-center text-sm text-muted-foreground">
              <span>没有符合条件的分类</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setFilter("all")
                  setQuery("")
                }}
              >
                清除筛选
              </Button>
            </div>
          ) : (
            <TreeContext.Provider value={ctx}>
              <DndContext
                id="category-tree"
                sensors={sensors}
                collisionDetection={siblingCollision}
                modifiers={[restrictToVerticalAxis, restrictToParentElement]}
                onDragEnd={onDragEnd}
              >
                <CategoryList nodes={visibleTree} depth={0} parentId={null} />
              </DndContext>
            </TreeContext.Provider>
          )}
        </div>
      </Card>

      {isSuperAdmin && total > 0 ? (
        <p className="text-xs text-pretty text-muted-foreground">
          宽屏下拖动行首的
          <GripVerticalIcon className="mx-0.5 inline size-3.5 align-[-2px]" />
          调整同级顺序，手机上用「⋯」里的上移 /
          下移。「仅超管可选」只管分类自身，子分类需要单独设置，或用「整支设为仅超管可选」一次设好；已在分类里的商品不受影响。
        </p>
      ) : null}
    </div>
  )
}

function CategoryList({
  nodes,
  depth,
  parentId,
}: {
  nodes: CategoryNode[]
  depth: number
  parentId: number | null
}) {
  return (
    <SortableContext
      items={nodes.map((n) => n.id)}
      strategy={verticalListSortingStrategy}
    >
      {/* 根列表上移 1px：第一行的分隔线藏到卡片边框下 */}
      <ul role="list" className={cn("relative", depth === 0 && "-mt-px")}>
        {depth > 0 ? (
          // 树的引导线：对齐父级展开按钮的中线
          <span
            aria-hidden
            className="pointer-events-none absolute top-0 bottom-5 z-[1] w-px bg-border"
            style={{
              left: `calc(var(--row-x) + ${depth - 1} * var(--indent) + 0.875rem)`,
            }}
          />
        ) : null}
        {nodes.map((n) => (
          <CategoryItem key={n.id} node={n} depth={depth} parentId={parentId} />
        ))}
      </ul>
    </SortableContext>
  )
}

function CategoryItem({
  node,
  depth,
  parentId,
}: {
  node: CategoryNode
  depth: number
  parentId: number | null
}) {
  const t = useTree()
  const {
    attributes,
    listeners,
    setNodeRef,
    setActivatorNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({
    id: node.id,
    data: { parentId },
    disabled: !t.dragEnabled,
  })
  const hasChildren = node.children.length > 0
  const isOpen = t.filtering || !t.collapsed.has(node.id)

  return (
    <li
      ref={setNodeRef}
      style={{ transform: CSS.Translate.toString(transform), transition }}
      className={cn(
        "relative bg-card",
        isDragging && "z-20 rounded-xl shadow-lg ring-1 ring-border"
      )}
    >
      <CategoryRow
        node={node}
        depth={depth}
        isOpen={isOpen}
        dragHandle={
          t.dragEnabled ? (
            <button
              ref={setActivatorNodeRef}
              type="button"
              {...attributes}
              {...listeners}
              aria-label={`拖动排序：${node.name}`}
              className="absolute top-1/2 left-2 hidden size-7 -translate-y-1/2 cursor-grab touch-none place-items-center rounded-md text-muted-foreground/60 transition-colors hover:bg-muted hover:text-foreground active:cursor-grabbing @2xl/list:grid"
            >
              <GripVerticalIcon className="size-4" />
            </button>
          ) : null
        }
      />
      {hasChildren && isOpen ? (
        <CategoryList
          nodes={node.children}
          depth={depth + 1}
          parentId={node.id}
        />
      ) : null}
    </li>
  )
}

function CategoryRow({
  node: n,
  depth,
  isOpen,
  dragHandle,
}: {
  node: CategoryNode
  depth: number
  isOpen: boolean
  dragHandle: React.ReactNode
}) {
  const t = useTree()
  const hasChildren = n.children.length > 0
  const reserved = RESERVED_CODES.has(n.code)
  const dim = t.matched != null && !t.matched.has(n.id)

  return (
    <div
      className="group/row relative flex min-h-15 items-center gap-2 border-t border-border/70 py-2 pr-2 transition-colors hover:bg-muted/40 motion-reduce:transition-none @2xl/list:gap-3 @2xl/list:pr-3"
      style={{ paddingLeft: `calc(var(--row-x) + ${depth} * var(--indent))` }}
    >
      {dragHandle}
      {hasChildren ? (
        <button
          type="button"
          onClick={() => t.toggleOpen(n.id)}
          disabled={t.filtering}
          className="grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground active:scale-95 disabled:pointer-events-none motion-reduce:transition-none"
          aria-label={isOpen ? `收起 ${n.name}` : `展开 ${n.name}`}
          aria-expanded={isOpen}
        >
          <ChevronRightIcon
            className={cn(
              "size-4 transition-transform duration-200 ease-out motion-reduce:transition-none",
              isOpen && "rotate-90"
            )}
          />
        </button>
      ) : (
        <span aria-hidden className="size-7 shrink-0" />
      )}

      <CategoryIcon node={n} className={cn(dim && "opacity-40")} />

      <div
        className={cn(
          "flex min-w-0 flex-1 flex-col gap-0.5",
          (!n.is_enabled || dim) && "opacity-55"
        )}
      >
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          {t.canWrite ? (
            <button
              type="button"
              onClick={() => t.onEdit(n)}
              className="max-w-full truncate text-left font-medium underline-offset-2 hover:underline"
              title={`编辑 ${n.name}`}
            >
              <Highlight text={n.name} keyword={t.keyword} />
            </button>
          ) : (
            <span className="max-w-full truncate font-medium">
              <Highlight text={n.name} keyword={t.keyword} />
            </span>
          )}
          {n.super_only ? (
            <Badge
              variant="outline"
              className="border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300"
              title="店铺成员给商品选分类时不能选它"
            >
              <LockIcon />
              仅超管可选
            </Badge>
          ) : null}
          {reserved ? (
            <Badge
              variant="secondary"
              title="系统预置：不可删除、禁用或改 code"
              aria-label="系统预置"
            >
              <ShieldIcon />
              {/* 窄列表只留图标，省一行 */}
              <span className="hidden @md/list:inline">系统</span>
            </Badge>
          ) : null}
          {!n.is_enabled ? (
            <Badge variant="outline" className="text-muted-foreground">
              已禁用
            </Badge>
          ) : null}
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 text-xs text-muted-foreground tabular-nums">
          <span className="inline-flex min-w-0 items-center gap-0.5">
            <span className="truncate font-mono">
              <Highlight text={n.code} keyword={t.keyword} />
            </span>
            {t.canWrite ? (
              <CopyButton value={n.code} successMessage="已复制分类 code" />
            ) : null}
          </span>
          {n.product_count != null ? (
            <span>{n.product_count} 个商品</span>
          ) : null}
          {hasChildren ? (
            <span className="hidden @md/list:inline">
              {n.children.length} 个子分类
            </span>
          ) : null}
        </div>
      </div>

      {t.canWrite ? <RowActions node={n} reserved={reserved} /> : null}
    </div>
  )
}

function RowActions({
  node: n,
  reserved,
}: {
  node: CategoryNode
  reserved: boolean
}) {
  const t = useTree()
  const siblings = t.siblingIds(n.parent_id ?? null)
  const index = siblings.indexOf(n.id)
  const descendants = t.descendantsOf(n.id)
  const subtree = [n, ...descendants]
  const anyUnlocked = subtree.some((c) => !c.super_only)
  const anyLocked = subtree.some((c) => c.super_only)
  const deleteBlocked = reserved
    ? "系统预置"
    : n.children.length > 0
      ? "有子分类"
      : n.product_count
        ? `${n.product_count} 个商品在用`
        : null

  return (
    <div className="flex shrink-0 items-center gap-0.5 @2xl/list:gap-1">
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-pressed={!!n.super_only}
            aria-label={n.super_only ? "取消仅超管可选" : "设为仅超管可选"}
            onClick={() => t.onSetSuperOnly(n, !n.super_only, false)}
            className={cn(
              "hidden @2xl/list:inline-flex",
              n.super_only
                ? "text-amber-600 hover:text-amber-700 dark:text-amber-400"
                : "text-muted-foreground group-hover/row:opacity-100 focus-visible:opacity-100 [@media(hover:hover)]:opacity-0"
            )}
          >
            {n.super_only ? <LockIcon /> : <LockOpenIcon />}
          </Button>
        </TooltipTrigger>
        <TooltipContent>
          {n.super_only
            ? "仅超管可选 · 点击对所有店铺开放"
            : "所有店铺可选 · 点击设为仅超管可选"}
        </TooltipContent>
      </Tooltip>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={`在 ${n.name} 下新建子分类`}
            onClick={() => t.onAddChild(n)}
            className="hidden text-muted-foreground group-hover/row:opacity-100 focus-visible:opacity-100 @2xl/list:inline-flex [@media(hover:hover)]:opacity-0"
          >
            <PlusIcon />
          </Button>
        </TooltipTrigger>
        <TooltipContent>新建子分类</TooltipContent>
      </Tooltip>
      <Switch
        nativeButton
        checked={n.is_enabled}
        disabled={reserved && n.is_enabled}
        onCheckedChange={() => t.onToggleEnabled(n)}
        aria-label={n.is_enabled ? `禁用 ${n.name}` : `启用 ${n.name}`}
        title={
          reserved
            ? "系统预置分类不能禁用"
            : n.is_enabled
              ? "已启用：前台展示"
              : "已禁用：前台不展示"
        }
        className="mx-1"
      />
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={`${n.name} 的更多操作`}
          >
            <MoreHorizontalIcon />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-60">
          <DropdownMenuGroup>
            <DropdownMenuItem onClick={() => t.onEdit(n)}>
              <PencilIcon /> 编辑
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => t.onAddChild(n)}>
              <PlusIcon /> 新建子分类
            </DropdownMenuItem>
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuCheckboxItem
              checked={!!n.super_only}
              onCheckedChange={(v) => t.onSetSuperOnly(n, !!v, false)}
            >
              <LockIcon /> 仅超管可选
            </DropdownMenuCheckboxItem>
            {descendants.length > 0 ? (
              <>
                <DropdownMenuItem
                  disabled={!anyUnlocked}
                  onClick={() => t.onSetSuperOnly(n, true, true)}
                >
                  <LockIcon />
                  <span className="flex-1">整支设为仅超管可选</span>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {subtree.length} 个
                  </span>
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={!anyLocked}
                  onClick={() => t.onSetSuperOnly(n, false, true)}
                >
                  <LockOpenIcon />
                  <span className="flex-1">整支对所有店铺开放</span>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {subtree.length} 个
                  </span>
                </DropdownMenuItem>
              </>
            ) : null}
          </DropdownMenuGroup>
          {siblings.length > 1 ? (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem
                  disabled={index <= 0}
                  onClick={() => t.onMove(n, -1)}
                >
                  <ArrowUpIcon /> 上移
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={index < 0 || index >= siblings.length - 1}
                  onClick={() => t.onMove(n, 1)}
                >
                  <ArrowDownIcon /> 下移
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </>
          ) : null}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            variant="destructive"
            disabled={!!deleteBlocked}
            onClick={() => t.onDelete(n)}
          >
            <Trash2Icon />
            <span className="flex-1">删除</span>
            {deleteBlocked ? (
              <span className="text-xs text-muted-foreground">
                {deleteBlocked}
              </span>
            ) : null}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

function CategoryIcon({
  node,
  className,
}: {
  node: CategoryNode
  className?: string
}) {
  const [broken, setBroken] = React.useState(false)
  const src = node.icon_url ? resolveFileUrl(node.icon_url) : undefined
  const Fallback = node.children.length > 0 ? FolderIcon : TagIcon
  return (
    <span
      className={cn(
        "grid size-9 shrink-0 place-items-center overflow-hidden rounded-lg bg-muted text-muted-foreground",
        node.super_only && "bg-amber-500/10 text-amber-700 dark:text-amber-300",
        className
      )}
    >
      {src && !broken ? (
        <img
          src={src}
          alt=""
          className="size-full object-cover"
          onError={() => setBroken(true)}
        />
      ) : (
        <Fallback className="size-4" />
      )}
    </span>
  )
}

function Highlight({ text, keyword }: { text: string; keyword: string }) {
  if (!keyword) return <>{text}</>
  const i = text.toLowerCase().indexOf(keyword)
  if (i < 0) return <>{text}</>
  return (
    <>
      {text.slice(0, i)}
      <mark className="rounded-sm bg-yellow-200/70 text-inherit dark:bg-yellow-400/30">
        {text.slice(i, i + keyword.length)}
      </mark>
      {text.slice(i + keyword.length)}
    </>
  )
}

function TreeSkeleton() {
  return (
    <ul role="list" aria-busy className="divide-y divide-border">
      {Array.from({ length: 5 }).map((_, i) => (
        <li
          key={i}
          className="flex items-center gap-3 px-3 py-3"
          style={{ paddingLeft: i % 3 === 2 ? 40 : 12 }}
        >
          <Skeleton className="size-9 shrink-0 rounded-lg" />
          <div className="flex flex-1 flex-col gap-1.5">
            <Skeleton className="h-4 w-36 max-w-full" />
            <Skeleton className="h-3 w-24 max-w-full" />
          </div>
          <Skeleton className="h-5 w-8 rounded-full" />
        </li>
      ))}
    </ul>
  )
}

function CategoryForm({
  category,
  initialParentId = null,
  onDone,
}: {
  category?: ProductCategory
  initialParentId?: number | null
  onDone: () => void
}) {
  const isEdit = !!category
  const qc = useQueryClient()
  const catsQuery = useQuery({
    queryKey: queryKeys.categories.adminList(),
    queryFn: () => categoryApi.adminList(),
  })
  const rows = React.useMemo(() => catsQuery.data ?? [], [catsQuery.data])
  const tree = React.useMemo(() => buildTree(rows), [rows])
  const reserved = category ? RESERVED_CODES.has(category.code) : false

  // 新分类默认排在同级最后
  const nextSortOrder = (parent: number | null) =>
    rows
      .filter((r) => (r.parent_id ?? null) === parent)
      .reduce((max, r) => Math.max(max, r.sort_order), 0) + 10
  const initialParent =
    initialParentId != null
      ? rows.find((r) => r.id === initialParentId)
      : undefined

  const [parentId, setParentId] = React.useState<number | null>(
    category?.parent_id ?? initialParentId ?? null
  )
  const [name, setName] = React.useState(category?.name ?? "")
  const [code, setCode] = React.useState(category?.code ?? "")
  const [iconURL, setIconURL] = React.useState(category?.icon_url ?? "")
  const [sortOrder, setSortOrder] = React.useState<number>(
    category?.sort_order ?? nextSortOrder(initialParentId ?? null)
  )
  const [sortTouched, setSortTouched] = React.useState(isEdit)
  // 新建子分类默认沿用父分类的「仅超管可选」
  const [superOnly, setSuperOnly] = React.useState(
    category?.super_only ?? initialParent?.super_only ?? false
  )
  const [applyToChildren, setApplyToChildren] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  const selfAndDescendants = React.useMemo(
    () => (category ? descendantIds(tree, category.id) : []),
    [tree, category]
  )
  const descendantCount = Math.max(0, selfAndDescendants.length - 1)
  const excludeIds = React.useMemo(
    () => (category ? new Set(selfAndDescendants) : undefined),
    [category, selfAndDescendants]
  )

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    setSubmitting(true)
    const body: CategoryInput = {
      // 0 = 顶级（后端 nil 表示不改父级，移到顶级必须传 0）
      parent_id: parentId ?? 0,
      code: code.trim(),
      name: name.trim(),
      icon_url: iconURL.trim(),
      sort_order: Number(sortOrder) || 0,
      super_only: superOnly,
    }
    try {
      if (isEdit) {
        await categoryApi.adminUpdate(category!.id, body)
        if (applyToChildren && descendantCount > 0) {
          await categoryApi.adminSetSuperOnly(category!.id, superOnly, true)
        }
      } else {
        await categoryApi.adminCreate(body)
      }
      qc.invalidateQueries({ queryKey: queryKeys.categories.all })
      toast.success(isEdit ? "已保存" : `已创建「${body.name}」`)
      onDone()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "保存失败")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form id="category-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="cat-name">名称</FieldLabel>
          <Input
            id="cat-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoFocus={!isEdit}
            required
            placeholder="周边"
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="cat-code">Code</FieldLabel>
          <Input
            id="cat-code"
            value={code}
            onChange={(e) => setCode(e.target.value)}
            required
            disabled={reserved}
            placeholder="merch"
            className="font-mono"
          />
          <FieldDescription>
            {reserved
              ? "系统预置分类的 code 不能修改。"
              : "稳定标识，全局唯一；建议小写英文，前台链接和筛选会用到。"}
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel>父分类</FieldLabel>
          <CategoryTreeSelect
            value={parentId}
            onChange={(id) => {
              setParentId(id)
              if (!sortTouched) setSortOrder(nextSortOrder(id))
            }}
            includeDisabled
            // 不能挂到自己或自己的子孙下面（会成环）
            excludeIds={excludeIds}
            placeholder="不选 = 顶级分类"
          />
        </Field>

        <label className="flex items-start justify-between gap-3 rounded-2xl border bg-muted/30 p-3.5">
          <span className="flex flex-col gap-0.5">
            <span className="flex items-center gap-1.5 text-sm font-medium">
              <LockIcon className="size-3.5" />
              仅超管可选
            </span>
            <span className="text-xs text-pretty text-muted-foreground">
              开启后，店铺成员新建商品、修改商品分类或从B站导入时不能选这个分类；超管不受限，已在此分类下的商品不受影响。
              {!isEdit && initialParent
                ? `默认沿用父分类「${initialParent.name}」的设置。`
                : ""}
            </span>
          </span>
          <Switch
            nativeButton
            checked={superOnly}
            onCheckedChange={(v) => setSuperOnly(!!v)}
            aria-label="仅超管可选"
            className="mt-0.5"
          />
        </label>
        {isEdit && descendantCount > 0 ? (
          <label className="-mt-3 flex items-center gap-2 px-1 text-sm">
            <Checkbox
              nativeButton
              checked={applyToChildren}
              onCheckedChange={(v) => setApplyToChildren(!!v)}
            />
            子分类一并{superOnly ? "设为仅超管可选" : "对所有店铺开放"}
            <span className="text-muted-foreground tabular-nums">
              （{descendantCount} 个）
            </span>
          </label>
        ) : null}

        <Field>
          <FieldLabel>图标</FieldLabel>
          <FileUploaderUrl
            scene="mall"
            mode="image"
            ownerType={`mall.category.${category?.id ?? "new"}.icon`}
            value={iconURL}
            onChange={setIconURL}
          />
          <Input
            aria-label="图标地址"
            value={iconURL}
            onChange={(e) => setIconURL(e.target.value)}
            placeholder="或粘贴图片地址，可留空"
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="cat-sort">排序</FieldLabel>
          <Input
            id="cat-sort"
            type="number"
            inputMode="numeric"
            value={sortOrder}
            onChange={(e) => {
              setSortTouched(true)
              setSortOrder(Number(e.target.value))
            }}
          />
          <FieldDescription>
            数字越小越靠前，只在同级之间比较；也可以在列表里拖动调整。
          </FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">
            {error}
          </FieldDescription>
        </Field>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={submitting}
        >
          取消
        </Button>
        <Button type="submit" form="category-form" disabled={submitting}>
          {submitting ? "保存中…" : isEdit ? "保存" : "创建"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}
