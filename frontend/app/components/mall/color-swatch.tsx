import * as React from "react"

import { cn } from "~/lib/utils"

export type ColorSwatchProps = {
  colorHex?: string
  label: string
  active?: boolean
  disabled?: boolean
  size?: "sm" | "md" | "lg"
  onClick?: () => void
  /** 当 colorHex 缺失时显示该字符作为兜底 */
  fallbackChar?: string
}

const SIZE_CLASS: Record<NonNullable<ColorSwatchProps["size"]>, string> = {
  sm: "size-6",
  md: "size-8",
  lg: "size-10",
}

export function ColorSwatch({
  colorHex,
  label,
  active = false,
  disabled = false,
  size = "md",
  onClick,
  fallbackChar,
}: ColorSwatchProps) {
  const safeColor = sanitizeHex(colorHex)
  const showFallback = !safeColor
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      aria-pressed={active}
      disabled={disabled}
      onClick={onClick}
      style={safeColor ? { background: safeColor } : undefined}
      className={cn(
        "relative inline-flex items-center justify-center rounded-full border-0 outline-none transition-all duration-200 ease-out",
        SIZE_CLASS[size],
        showFallback && "bg-zinc-200 dark:bg-zinc-700",
        active
          ? "ring-2 ring-offset-2 ring-offset-background ring-primary shadow-md scale-110"
          : "shadow-sm hover:scale-105 hover:shadow-md ring-1 ring-black/5 ring-offset-0",
        disabled && "cursor-not-allowed opacity-40 saturate-50 hover:scale-100",
      )}
    >
      {showFallback && (
        <span className="text-[11px] font-medium text-foreground/70">
          {fallbackChar ?? label.slice(0, 1)}
        </span>
      )}
    </button>
  )
}

const HEX_RE = /^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/

function sanitizeHex(s?: string): string | undefined {
  if (!s) return undefined
  const t = s.trim()
  return HEX_RE.test(t) ? t : undefined
}
