import * as React from "react"

import { cn } from "~/lib/utils"

/**
 * Progress
 *
 * 极简水平进度条，用于上传 / 异步任务的可视反馈。
 *
 *   - value: 0-100；超出范围会被 clamp
 *   - indeterminate: 不确定模式（未知总长度时的左右往复动画）
 *
 * 设计：用 inline width 而不是 transform，避免抖动；过渡时长 200ms 与按钮态对齐。
 */
type ProgressProps = React.HTMLAttributes<HTMLDivElement> & {
  value?: number
  indeterminate?: boolean
}

export function Progress({
  value = 0,
  indeterminate = false,
  className,
  ...rest
}: ProgressProps) {
  const v = Math.max(0, Math.min(100, value))
  return (
    <div
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={indeterminate ? undefined : v}
      className={cn(
        "relative h-1.5 w-full overflow-hidden rounded-full bg-foreground/8",
        className,
      )}
      {...rest}
    >
      {indeterminate ? (
        <span
          aria-hidden
          className="absolute inset-y-0 -left-1/3 w-1/3 rounded-full bg-primary/80 motion-safe:animate-[progress-indet_1.2s_ease-in-out_infinite]"
        />
      ) : (
        <span
          aria-hidden
          className="block h-full rounded-full bg-primary transition-[width] duration-200 ease-out"
          style={{ width: `${v}%` }}
        />
      )}
      <style>{`
        @keyframes progress-indet {
          0%   { left: -33%; }
          50%  { left: 50%; }
          100% { left: 100%; }
        }
      `}</style>
    </div>
  )
}
