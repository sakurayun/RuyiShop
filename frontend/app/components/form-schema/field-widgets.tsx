import * as React from "react"
import { PlusIcon, StarIcon, XIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { FileUploaderUrl } from "~/components/upload/file-uploader-url"
import { RichTextView } from "~/components/rich-text-editor"
import type { FormFieldOption } from "~/lib/api/form-schema"
import { cn } from "~/lib/utils"

// 选项标签：优先渲染富文本（可含图片），否则回退纯文本。
export function OptionLabel({ option }: { option: FormFieldOption }) {
  if (option.label_rich && option.label_rich.trim()) {
    return <RichTextView html={option.label_rich} className="text-sm [&_p]:my-0" />
  }
  return <span>{option.label}</span>
}

// 星级 / 爱心评分
export function RatingInput({
  value,
  onChange,
  max = 5,
  icon = "star",
  disabled,
}: {
  value: number
  onChange: (v: number) => void
  max?: number
  icon?: "star" | "heart"
  disabled?: boolean
}) {
  const [hover, setHover] = React.useState(0)
  const active = hover || value || 0
  const items = Array.from({ length: Math.max(1, Math.min(max, 10)) }, (_, i) => i + 1)
  return (
    <div className="flex items-center gap-1" onMouseLeave={() => setHover(0)}>
      {items.map((n) => {
        const on = n <= active
        return (
          <button
            key={n}
            type="button"
            disabled={disabled}
            aria-label={`${n} 分`}
            onMouseEnter={() => !disabled && setHover(n)}
            onClick={() => !disabled && onChange(n === value ? 0 : n)}
            className={cn(
              "inline-flex size-10 items-center justify-center rounded-md transition-transform active:scale-[0.9] disabled:cursor-not-allowed",
              on ? "text-amber-500" : "text-muted-foreground/40 hover:text-amber-400",
            )}
          >
            {icon === "heart" ? (
              <HeartGlyph filled={on} className="size-6" />
            ) : (
              <StarIcon className={cn("size-6", on && "fill-current")} />
            )}
          </button>
        )
      })}
      {value > 0 && (
        <span className="ml-1 text-xs tabular-nums text-muted-foreground">
          {value} / {max}
        </span>
      )}
    </div>
  )
}

// 滑块
export function SliderInput({
  value,
  onChange,
  min = 0,
  max = 100,
  step = 1,
  unit,
  disabled,
}: {
  value: number | ""
  onChange: (v: number) => void
  min?: number
  max?: number
  step?: number
  unit?: string
  disabled?: boolean
}) {
  const v = typeof value === "number" ? value : min
  return (
    <div className="flex items-center gap-3">
      <input
        type="range"
        min={min}
        max={max}
        step={step || 1}
        value={v}
        disabled={disabled}
        onChange={(e) => onChange(Number(e.target.value))}
        className="h-2 flex-1 cursor-pointer appearance-none rounded-full bg-muted accent-foreground disabled:cursor-not-allowed"
      />
      <span className="min-w-14 text-right text-sm tabular-nums font-medium">
        {v}
        {unit ? <span className="ml-0.5 text-muted-foreground">{unit}</span> : null}
      </span>
    </div>
  )
}

// 多文件上传
export function MultiFileInput({
  value,
  onChange,
  scene,
  ownerType,
  maxCount,
  disabled,
}: {
  value: string[]
  onChange: (v: string[]) => void
  scene: string
  ownerType: string
  maxCount?: number
  disabled?: boolean
}) {
  const files = Array.isArray(value) ? value.filter(Boolean) : []
  const canAdd = !maxCount || files.length < maxCount

  const removeAt = (i: number) => onChange(files.filter((_, idx) => idx !== i))
  const addNew = (url: string) => {
    if (url) onChange([...files, url])
  }

  return (
    <div className="flex flex-col gap-2">
      {files.map((u, i) => (
        <div key={`${u}-${i}`} className="flex items-center gap-2">
          <div className="min-w-0 flex-1">
            <FileUploaderUrl
              scene={scene}
              value={u}
              onChange={(url) =>
                onChange(files.map((f, idx) => (idx === i ? url : f)).filter(Boolean))
              }
              mode="any"
              ownerType={`${ownerType}.${i}`}
              disabled={disabled}
            />
          </div>
          {!disabled && (
            <Button
              type="button"
              size="icon-sm"
              variant="ghost"
              onClick={() => removeAt(i)}
              aria-label="移除文件"
              className="text-rose-600 hover:bg-rose-50 hover:text-rose-700"
            >
              <XIcon className="size-3.5" />
            </Button>
          )}
        </div>
      ))}
      {canAdd && !disabled && (
        <FileUploaderUrl
          key={`add-${files.length}`}
          scene={scene}
          value=""
          onChange={addNew}
          mode="any"
          ownerType={`${ownerType}.new`}
          disabled={disabled}
        />
      )}
      {maxCount ? (
        <span className="text-[11px] tabular-nums text-muted-foreground">
          <PlusIcon className="mr-0.5 inline size-3" />
          最多 {maxCount} 个 · 已 {files.length}
        </span>
      ) : null}
    </div>
  )
}

function HeartGlyph({
  filled,
  className,
}: {
  filled?: boolean
  className?: string
}) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill={filled ? "currentColor" : "none"}
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z" />
    </svg>
  )
}
