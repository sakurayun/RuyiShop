import * as React from "react"
import { SearchIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { Input } from "~/components/ui/input"
import { Field, FieldDescription } from "~/components/ui/field"
import { ApiError } from "~/lib/api"
import { AnimatedText } from "~/components/animated-text"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"

export type PickerOption = {
  id: number
  primary: string
  secondary?: string
}

type IdsPickerProps = {
  options: PickerOption[]
  initialIds: number[]
  loading?: boolean
  description?: React.ReactNode
  saveLabel?: string
  onSave: (ids: number[]) => Promise<void>
  onCancel: () => void
}

export function IdsPicker({
  options,
  initialIds,
  loading,
  description,
  saveLabel = "Save",
  onSave,
  onCancel,
}: IdsPickerProps) {
  const [selected, setSelected] = React.useState<Set<number>>(
    () => new Set(initialIds),
  )
  const [query, setQuery] = React.useState("")
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  React.useEffect(() => {
    setSelected(new Set(initialIds))
  }, [initialIds])

  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return options
    return options.filter(
      (o) =>
        o.primary.toLowerCase().includes(q) ||
        (o.secondary?.toLowerCase().includes(q) ?? false),
    )
  }, [options, query])

  const toggle = (id: number) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    setSubmitting(true)
    try {
      await onSave(Array.from(selected))
    } catch (err) {
      setError(
        err instanceof ApiError
          ? err.message
          : err instanceof Error
            ? err.message
            : "保存失败",
      )
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form id="ids-picker-form" className="flex flex-col gap-4" onSubmit={handleSubmit}>
      {description && (
        <FieldDescription>{description}</FieldDescription>
      )}
      <div className="relative">
        <SearchIcon className="absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          placeholder="搜索..."
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          className="pl-8"
        />
      </div>
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>
          已选 {selected.size} · 显示 {filtered.length}
        </span>
        <button
          type="button"
          className="hover:underline"
          onClick={() => {
            if (selected.size === filtered.length && filtered.length > 0) {
              setSelected(new Set())
            } else {
              setSelected(new Set(filtered.map((o) => o.id)))
            }
          }}
        >
          {selected.size === filtered.length && filtered.length > 0
            ? "清空当前显示"
            : "全选当前显示"}
        </button>
      </div>
      <div className="flex max-h-[420px] flex-col gap-1 overflow-auto rounded-md border bg-background p-1">
        {loading ? (
          <div className="px-3 py-6 text-center text-sm text-muted-foreground">
            加载中...
          </div>
        ) : filtered.length === 0 ? (
          <div className="px-3 py-6 text-center text-sm text-muted-foreground">
            没有匹配项
          </div>
        ) : (
          filtered.map((opt) => (
            <label
              key={opt.id}
              className="flex cursor-pointer items-center gap-3 rounded-sm px-3 py-2 text-sm hover:bg-accent"
            >
              <Checkbox
                checked={selected.has(opt.id)}
                onCheckedChange={() => toggle(opt.id)}
              />
              <div className="flex-1 truncate">
                <div className="font-medium">{opt.primary}</div>
                {opt.secondary && (
                  <div className="truncate text-xs text-muted-foreground">
                    {opt.secondary}
                  </div>
                )}
              </div>
            </label>
          ))
        )}
      </div>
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
          onClick={onCancel}
          disabled={submitting}
        >
          取消
        </Button>
        <Button type="submit" form="ids-picker-form" disabled={submitting}>
          <AnimatedText value={submitting ? "保存中..." : saveLabel} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}
