import * as React from "react"
import {
  CheckIcon,
  ChevronDownIcon,
  PlusIcon,
  SearchIcon,
  XIcon,
} from "lucide-react"

import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "~/components/ui/popover"
import { cn } from "~/lib/utils"

// 触发器外观与 SelectTrigger 一致（圆角药丸 + bg-input/50），宽度撑满表单字段。
const triggerClass =
  "flex h-9 w-full items-center justify-between gap-1.5 rounded-3xl border border-transparent bg-input/50 px-3 py-2 text-sm transition-[color,box-shadow,background-color] outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30 disabled:cursor-not-allowed disabled:opacity-50"

const contentClass =
  "w-(--radix-popover-trigger-width) min-w-56 overflow-hidden p-0"

function ComboSearch({
  value,
  onChange,
  onEnter,
  placeholder,
}: {
  value: string
  onChange: (v: string) => void
  onEnter: () => void
  placeholder: string
}) {
  return (
    <div className="flex items-center gap-2 border-b px-3">
      <SearchIcon className="size-4 shrink-0 text-muted-foreground" />
      <input
        autoFocus
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault()
            onEnter()
          }
        }}
        placeholder={placeholder}
        className="h-9 w-full bg-transparent text-sm outline-none placeholder:text-muted-foreground"
      />
    </div>
  )
}

function ComboRow({
  active,
  onSelect,
  children,
}: {
  active?: boolean
  onSelect: () => void
  children: React.ReactNode
}) {
  return (
    <button
      type="button"
      onClick={onSelect}
      className={cn(
        "flex w-full items-center gap-2 rounded-2xl px-2.5 py-2 text-left text-sm transition-colors hover:bg-accent hover:text-accent-foreground",
        active && "font-medium",
      )}
    >
      {children}
    </button>
  )
}

function ComboList({ children }: { children: React.ReactNode }) {
  return <div className="max-h-64 overflow-y-auto p-1">{children}</div>
}

function useFiltered(options: string[], search: string) {
  return React.useMemo(() => {
    const s = search.trim().toLowerCase()
    if (!s) return options
    return options.filter((o) => o.toLowerCase().includes(s))
  }, [options, search])
}

export type ComboboxProps = {
  value: string
  onChange: (next: string) => void
  options: string[]
  placeholder?: string
  searchPlaceholder?: string
  emptyText?: string
  /** 是否允许提交不在 options 内的自由输入值，默认 true。 */
  allowCustom?: boolean
  id?: string
  disabled?: boolean
}

/** 单选下拉：预设选项 + 搜索 + 自由输入。外观为 SelectTrigger 风格。 */
export function Combobox({
  value,
  onChange,
  options,
  placeholder = "选择或输入",
  searchPlaceholder = "搜索或输入新值…",
  emptyText = "无匹配项",
  allowCustom = true,
  id,
  disabled,
}: ComboboxProps) {
  const [open, setOpen] = React.useState(false)
  const [search, setSearch] = React.useState("")
  const filtered = useFiltered(options, search)
  const trimmed = search.trim()
  const canAddCustom =
    allowCustom && trimmed !== "" && !options.includes(trimmed)

  const select = (v: string) => {
    onChange(v)
    setOpen(false)
    setSearch("")
  }

  return (
    <Popover
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) setSearch("")
      }}
    >
      <PopoverTrigger
        id={id}
        role="combobox"
        disabled={disabled}
        className={cn(triggerClass, !value && "text-muted-foreground")}
      >
        <span className="truncate">{value || placeholder}</span>
        <ChevronDownIcon className="size-4 shrink-0 text-muted-foreground" />
      </PopoverTrigger>
      <PopoverContent align="start" className={contentClass}>
        <ComboSearch
          value={search}
          onChange={setSearch}
          placeholder={searchPlaceholder}
          onEnter={() => {
            if (filtered.length > 0) select(filtered[0]!)
            else if (canAddCustom) select(trimmed)
          }}
        />
        <ComboList>
          {value && (
            <ComboRow onSelect={() => select("")}>
              <XIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="text-muted-foreground">清除选择</span>
            </ComboRow>
          )}
          {filtered.map((o) => (
            <ComboRow key={o} active={o === value} onSelect={() => select(o)}>
              <span className="truncate">{o}</span>
              {o === value && (
                <CheckIcon className="ml-auto size-4 shrink-0" />
              )}
            </ComboRow>
          ))}
          {canAddCustom && (
            <ComboRow onSelect={() => select(trimmed)}>
              <PlusIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="truncate">添加“{trimmed}”</span>
            </ComboRow>
          )}
          {filtered.length === 0 && !canAddCustom && (
            <div className="px-3 py-6 text-center text-xs text-muted-foreground">
              {emptyText}
            </div>
          )}
        </ComboList>
      </PopoverContent>
    </Popover>
  )
}

export type MultiComboboxProps = {
  value: string[]
  onChange: (next: string[]) => void
  options: string[]
  placeholder?: string
  searchPlaceholder?: string
  id?: string
  disabled?: boolean
}

/** 多选下拉：预设选项勾选 + 搜索 + 自由添加。外观为 SelectTrigger 风格。 */
export function MultiCombobox({
  value,
  onChange,
  options,
  placeholder = "选择或输入",
  searchPlaceholder = "搜索或输入新标签…",
  id,
  disabled,
}: MultiComboboxProps) {
  const [open, setOpen] = React.useState(false)
  const [search, setSearch] = React.useState("")
  const filtered = useFiltered(options, search)
  const trimmed = search.trim()
  const canAddCustom =
    trimmed !== "" && !options.includes(trimmed) && !value.includes(trimmed)

  const toggle = (v: string) => {
    onChange(value.includes(v) ? value.filter((x) => x !== v) : [...value, v])
  }
  const addCustom = () => {
    if (!canAddCustom) return
    onChange([...value, trimmed])
    setSearch("")
  }

  return (
    <Popover
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) setSearch("")
      }}
    >
      <PopoverTrigger
        id={id}
        role="combobox"
        disabled={disabled}
        className={cn(triggerClass, value.length === 0 && "text-muted-foreground")}
      >
        <span className="truncate">
          {value.length > 0 ? value.join("、") : placeholder}
        </span>
        <span className="flex shrink-0 items-center gap-1.5">
          {value.length > 0 && (
            <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1 text-[10px] font-medium text-muted-foreground tabular-nums">
              {value.length}
            </span>
          )}
          <ChevronDownIcon className="size-4 text-muted-foreground" />
        </span>
      </PopoverTrigger>
      <PopoverContent align="start" className={contentClass}>
        <ComboSearch
          value={search}
          onChange={setSearch}
          placeholder={searchPlaceholder}
          onEnter={addCustom}
        />
        <ComboList>
          {filtered.map((o) => {
            const checked = value.includes(o)
            return (
              <ComboRow key={o} active={checked} onSelect={() => toggle(o)}>
                <span
                  className={cn(
                    "flex size-4 shrink-0 items-center justify-center rounded border",
                    checked
                      ? "border-primary bg-primary text-primary-foreground"
                      : "border-input",
                  )}
                >
                  {checked && <CheckIcon className="size-3" />}
                </span>
                <span className="truncate">{o}</span>
              </ComboRow>
            )
          })}
          {canAddCustom && (
            <ComboRow onSelect={addCustom}>
              <PlusIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="truncate">添加“{trimmed}”</span>
            </ComboRow>
          )}
          {filtered.length === 0 && !canAddCustom && (
            <div className="px-3 py-6 text-center text-xs text-muted-foreground">
              无匹配项
            </div>
          )}
        </ComboList>
        {value.length > 0 && (
          <div className="flex flex-wrap gap-1 border-t p-2">
            {value.map((t) => (
              <span
                key={t}
                className="inline-flex items-center gap-1 rounded bg-secondary px-1.5 py-0.5 text-xs font-medium text-secondary-foreground"
              >
                {t}
                <button
                  type="button"
                  onClick={() => onChange(value.filter((x) => x !== t))}
                  className="rounded-sm text-secondary-foreground/55 transition-colors hover:text-foreground"
                  aria-label={`移除 ${t}`}
                >
                  <XIcon className="size-3" />
                </button>
              </span>
            ))}
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
