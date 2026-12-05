import * as React from "react"
import { createPortal } from "react-dom"
import { Grid, useClientDataSource } from "@1771technologies/lytenyte-core"

import { Card } from "~/components/ui/card"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { cn } from "~/lib/utils"

export type OwnerColumn<T> = {
  id: string
  header: React.ReactNode
  field?: keyof T | ((row: T) => unknown)
  width?: number
  pin?: "start" | "end"
  cell?: (row: T) => React.ReactNode
  className?: string
}

export type OwnerTab<T> = {
  value: string
  label: React.ReactNode
  /** Optional row predicate; rows that fail are excluded for this tab. */
  filter?: (row: T) => boolean
  /** Optional explicit count override; if absent, computed from filter. */
  count?: number
}

export type OwnerDataGridProps<T> = {
  data: T[] | undefined | null
  loading?: boolean
  errorText?: string | null
  rowId: (row: T) => string | number
  columns: OwnerColumn<T>[]
  tabs?: OwnerTab<T>[]
  /**
   * Render style for the tabs control. "tabs" (default) shows a pill-style tab
   * list; "select" shows a single dropdown — useful when there are many options.
   */
  tabsVariant?: "tabs" | "select"
  /** Placeholder for select variant (e.g. "选择分组"). */
  tabsSelectPlaceholder?: string
  /** Controlled tab value */
  tab?: string
  defaultTab?: string
  onTabChange?: (value: string) => void
  /** Right-side toolbar slot (e.g. "新建" button) */
  toolbar?: React.ReactNode
  /**
   * DOM node to portal the tabs + toolbar into. Typically a `<div ref={setSlot} />`
   * placed in the page header right side. When omitted the toolbar isn't rendered.
   */
  headerSlot?: HTMLElement | null
  /** Minimum height of the grid body (used for the loading / empty placeholder). */
  minHeight?: number
  /** Row height in pixels. Defaults to 44 — bump for cells with rich/multi-line content. */
  rowHeight?: number
  emptyText?: React.ReactNode
  /** Optional footer slot (e.g. pagination). Hidden when not provided. */
  footer?: React.ReactNode
  className?: string
}

export function OwnerDataGrid<T extends object>({
  data,
  loading,
  errorText,
  rowId,
  columns,
  tabs,
  tabsVariant = "tabs",
  tabsSelectPlaceholder,
  tab,
  defaultTab,
  onTabChange,
  toolbar,
  headerSlot,
  minHeight = 220,
  rowHeight,
  emptyText = "暂无数据",
  footer,
  className,
}: OwnerDataGridProps<T>) {
  const [internalTab, setInternalTab] = React.useState<string>(
    () => defaultTab ?? tabs?.[0]?.value ?? "all",
  )
  const activeTab = tab ?? internalTab
  const setTab = (v: string) => {
    if (tab === undefined) setInternalTab(v)
    onTabChange?.(v)
  }

  const allRows = React.useMemo<T[]>(() => data ?? [], [data])

  const visibleRows = React.useMemo<T[]>(() => {
    if (!tabs) return allRows
    const t = tabs.find((x) => x.value === activeTab)
    if (!t || !t.filter) return allRows
    return allRows.filter(t.filter)
  }, [allRows, tabs, activeTab])

  // 把外部 columns 转换为 lytenyte 列定义
  const buildLyteColumns = React.useCallback(
    (cols: OwnerColumn<T>[], widthOverrides: Record<string, number>) => {
      const mapOne = (c: OwnerColumn<T>) => {
        const field = c.field
        const lyteField =
          typeof field === "function"
            ? ({ row }: { row: { data?: T } }) =>
                row.data ? (field as (r: T) => unknown)(row.data) : undefined
            : (field as string | number | undefined)

        const col: Record<string, unknown> = {
          id: c.id,
          name: typeof c.header === "string" ? c.header : c.id,
          field: lyteField,
          pin: c.pin,
          resizable: true,
          widthFlex: 0, // 业务列不 flex，避免相互争抢导致拖动失灵
        }
        const overridden = widthOverrides[c.id]
        if (overridden != null) col.width = overridden
        else if (c.width != null) col.width = c.width
        if (typeof c.header !== "string") {
          col.headerRenderer = () => <>{c.header}</>
        }
        if (c.cell) {
          col.cellRenderer = ({ row }: { row: { data?: T } }) => {
            const rowData = row.data
            if (!rowData) return null
            return (
              <div
                className={cn(
                  "flex h-full w-full items-center px-2",
                  c.className,
                )}
                onPointerDown={(e) => e.stopPropagation()}
                onClick={(e) => e.stopPropagation()}
              >
                {c.cell!(rowData)}
              </div>
            )
          }
        }
        return col
      }

      // 关键：lytenyte 按列在数组中的位置渲染。
      // 如果把 widthFlex:1 的 __filler__ 追加到末尾，它会被放在 end-pinned
      // 列（如「详情」）的**右侧**，把 pin 挤出视口，导致"详情"被遮住、被左右滚动带走。
      // 解决：按 pin 拆三段——start-pinned / 中间(含 filler) / end-pinned。
      const start: ReturnType<typeof mapOne>[] = []
      const middle: ReturnType<typeof mapOne>[] = []
      const end: ReturnType<typeof mapOne>[] = []
      for (const c of cols) {
        const m = mapOne(c)
        if (c.pin === "start") start.push(m)
        else if (c.pin === "end") end.push(m)
        else middle.push(m)
      }
      // 末尾追加一个虚拟"填充列"专门吃中间段的剩余空间，其它列都是固定 width，
      // 这样拖动任何业务列时左右都能自由调整，不会和 flex 争抢。
      middle.push({
        id: "__filler__",
        name: "",
        widthFlex: 1,
        widthMin: 0,
        resizable: false,
        headerRenderer: () => null,
        cellRenderer: () => null,
      })

      return [...start, ...middle, ...end]
    },
    [],
  )

  // lytenyte 是受控的：columns 必须由父组件 useState 管理，
  // onColumnsChange 时 setState，否则用户拖拽的列宽会被父组件 re-render 覆盖。
  // 我们用 ref 存 width override，每当外部 columns 引用变化时合并进 state。
  const widthOverridesRef = React.useRef<Record<string, number>>({})
  const [lyteColumns, setLyteColumns] = React.useState<unknown[]>(() =>
    buildLyteColumns(columns, widthOverridesRef.current),
  )
  // 跟踪上一次 outer columns 的浅引用，外部 cells/headers 变化时重建（保留 width override）
  const prevColumnsRef = React.useRef(columns)
  React.useEffect(() => {
    if (prevColumnsRef.current !== columns) {
      prevColumnsRef.current = columns
      setLyteColumns(buildLyteColumns(columns, widthOverridesRef.current))
    }
  }, [columns, buildLyteColumns])

  const rowSource = useClientDataSource<T>({
    data: visibleRows,
    leafIdFn: (row) => String(rowId(row)),
  })

  const showSkeleton = loading && !data
  const showEmpty = !loading && visibleRows.length === 0

  const ROW_HEIGHT = rowHeight ?? 44
  const HEADER_HEIGHT = 40
  // 关键：resizable 必须放在 columnBase 才能可靠生效（lytenyte 官方文档要求）；
  // 不再设 widthFlex / columnSizeToFit，避免覆盖用户拖拽后的列宽。
  const columnBase = React.useMemo(
    () => ({ width: 160, widthMin: 80, resizable: true }),
    [],
  )
  // Show every row in full — no cap, no internal vertical scrollbar.
  // Sized exactly to header + rows. The last row's bottom border is removed
  // via CSS so nothing collides with the card's outer stroke.
  const computedHeight = showSkeleton || showEmpty
    ? minHeight
    : HEADER_HEIGHT + visibleRows.length * ROW_HEIGHT

  const renderTabsControl = () => {
    if (!tabs || tabs.length === 0) return null
    const tabWithCount = tabs.map((t) => ({
      ...t,
      _count:
        t.count ??
        (t.filter ? allRows.filter(t.filter).length : allRows.length),
    }))
    if (tabsVariant === "select") {
      return (
        <Select value={activeTab} onValueChange={setTab}>
          <SelectTrigger className="min-w-40">
            <SelectValue placeholder={tabsSelectPlaceholder ?? "选择"} />
          </SelectTrigger>
          <SelectContent>
            {tabWithCount.map((t) => (
              <SelectItem key={t.value} value={t.value}>
                <span className="flex items-center gap-2">
                  <span>{t.label}</span>
                  <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[10px] font-medium text-muted-foreground">
                    {t._count}
                  </span>
                </span>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    }
    return (
      <Tabs value={activeTab} onValueChange={setTab}>
        <TabsList>
          {tabWithCount.map((t) => (
            <TabsTrigger key={t.value} value={t.value}>
              {t.label}
              <span className="ml-1.5 inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[10px] font-medium text-muted-foreground">
                {t._count}
              </span>
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
    )
  }

  const headerContent =
    (tabs && tabs.length > 0) || toolbar ? (
      <div className="flex flex-wrap items-center justify-end gap-3">
        {renderTabsControl()}
        {toolbar && <div className="flex items-center gap-2">{toolbar}</div>}
      </div>
    ) : null

  return (
    <Card
      className={cn(
        "flex flex-col gap-0 overflow-hidden rounded-xl border border-border p-0",
        className,
      )}
    >
      {headerSlot && headerContent && createPortal(headerContent, headerSlot)}

      {errorText && (
        <div className="border-b bg-destructive/5 px-4 py-2 text-xs text-destructive">
          {errorText}
        </div>
      )}

      <div className="relative" style={{ height: computedHeight }}>
        {showSkeleton ? (
          <div className="space-y-2 p-4">
            {Array.from({ length: 6 }).map((_, i) => (
              <Skeleton key={i} className="h-9 w-full" />
            ))}
          </div>
        ) : showEmpty ? (
          <div className="flex h-full items-center justify-center px-4 py-12 text-sm text-muted-foreground">
            {emptyText}
          </div>
        ) : (
          <div
            className="ln-grid ln-shadcn h-full"
            style={{ height: "100%" }}
          >
            <Grid
              columns={lyteColumns as never}
              columnBase={columnBase as never}
              rowSource={rowSource}
              rowHeight={ROW_HEIGHT}
              headerHeight={HEADER_HEIGHT}
              /* 受控：lytenyte 改列宽/列序时回调，setState 即可。
                 同步更新 width override，以便外部 columns 重建时保留拖拽结果。 */
              onColumnsChange={(next: Array<{ id: string; width?: number }>) => {
                for (const c of next) {
                  if (c.width != null) {
                    widthOverridesRef.current[c.id] = c.width
                  }
                }
                setLyteColumns(next as unknown[])
              }}
            />
            {/* resize 把柄样式：参考 lytenyte 官方主题 CSS，最小化干扰 */}
            <style>{`
              .ln-grid [data-ln-header-resizer] {
                background-color: transparent;
                cursor: col-resize;
                transition: background-color 200ms ease-in-out;
              }
              .ln-grid [data-ln-header-resizer]:hover {
                background-color: color-mix(in oklch, var(--primary) 25%, transparent);
              }
              /* 键盘聚焦 cell 时显示外框，便于无障碍导航 */
              .ln-grid [role="gridcell"]:focus-within {
                outline: 2px solid var(--primary);
                outline-offset: -2px;
                border-radius: 2px;
              }
              /* Zebra：lytenyte 实际 DOM 是 [role="gridcell"][data-ln-rowindex]，
                 用 data-ln-rowindex 末位为奇数选偶数行（rowindex 从 0 起；
                 1/3/5/7/9 即第 2/4/6/8/10 行）。
                 cell 自带 inline background-color，需 !important 覆盖。 */
              .ln-grid [role="gridcell"] {
                transition: background-color 120ms ease;
              }
              .ln-grid [role="gridcell"][data-ln-rowindex$="1"]:not([data-ln-rowindex$="11"]):not([data-ln-rowindex$="21"]):not([data-ln-rowindex$="31"]):not([data-ln-rowindex$="41"]):not([data-ln-rowindex$="51"]):not([data-ln-rowindex$="61"]):not([data-ln-rowindex$="71"]):not([data-ln-rowindex$="81"]):not([data-ln-rowindex$="91"]),
              .ln-grid [role="gridcell"][data-ln-rowindex$="3"],
              .ln-grid [role="gridcell"][data-ln-rowindex$="5"],
              .ln-grid [role="gridcell"][data-ln-rowindex$="7"],
              .ln-grid [role="gridcell"][data-ln-rowindex$="9"] {
                background-color: oklch(0.97 0 0) !important;
              }
              .dark .ln-grid [role="gridcell"][data-ln-rowindex$="1"]:not([data-ln-rowindex$="11"]):not([data-ln-rowindex$="21"]):not([data-ln-rowindex$="31"]):not([data-ln-rowindex$="41"]):not([data-ln-rowindex$="51"]):not([data-ln-rowindex$="61"]):not([data-ln-rowindex$="71"]):not([data-ln-rowindex$="81"]):not([data-ln-rowindex$="91"]),
              .dark .ln-grid [role="gridcell"][data-ln-rowindex$="3"],
              .dark .ln-grid [role="gridcell"][data-ln-rowindex$="5"],
              .dark .ln-grid [role="gridcell"][data-ln-rowindex$="7"],
              .dark .ln-grid [role="gridcell"][data-ln-rowindex$="9"] {
                background-color: color-mix(in oklch, var(--foreground) 8%, transparent) !important;
              }
              /* hover 优先级最高，覆盖 zebra */
              .ln-grid [role="row"]:hover [role="gridcell"] {
                background-color: color-mix(in oklch, var(--foreground) 6%, transparent) !important;
              }
              .dark .ln-grid [role="row"]:hover [role="gridcell"] {
                background-color: color-mix(in oklch, var(--foreground) 12%, transparent) !important;
              }
            `}</style>
          </div>
        )}
      </div>
      {footer && (
        <div className="flex items-center justify-between border-t px-4 py-3 text-sm">
          {footer}
        </div>
      )}
    </Card>
  )
}
