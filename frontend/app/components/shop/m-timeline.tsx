import * as React from "react"

import { cn } from "~/lib/utils"

export type TimelineNode = {
  key: string
  label: string
  /** 二级说明 */
  sub?: string
  /** 时间戳（已格式化） */
  time?: string
  /** done=已发生（实心）；active=当前节点（高亮）；todo=未到达（空心） */
  state: "done" | "active" | "todo"
}

type Props = {
  nodes: ReadonlyArray<TimelineNode>
  className?: string
}

/** 紧凑竖排时间线：左侧节点 + 连线，右侧标签/时间 */
export function MTimeline({ nodes, className }: Props) {
  return (
    <ol
      className={cn(
        "relative flex flex-col gap-3 rounded-2xl bg-white p-4 shop-card",
        className,
      )}
    >
      {nodes.map((n, i) => {
        const last = i === nodes.length - 1
        return (
          <li key={n.key} className="relative flex gap-3">
            {/* 节点圆点 + 连线 */}
            <div className="relative flex flex-col items-center">
              <span
                className={cn(
                  "z-[1] mt-1 size-2.5 rounded-full transition-colors",
                  n.state === "done" &&
                    "bg-foreground ring-2 ring-white shadow-[0_0_0_1px_rgba(0,0,0,0.08)]",
                  n.state === "active" &&
                    "bg-[var(--brand-primary)] ring-2 ring-white shadow-[0_0_0_3px_rgba(0,0,0,0.06)]",
                  n.state === "todo" &&
                    "border border-foreground/25 bg-white",
                )}
              />
              {!last && (
                <span
                  className={cn(
                    "absolute left-1/2 top-2.5 w-px -translate-x-1/2",
                    "h-[calc(100%+0.75rem)]",
                    n.state === "done"
                      ? "bg-foreground/25"
                      : "bg-foreground/10",
                  )}
                />
              )}
            </div>
            {/* 文本 */}
            <div className="min-w-0 flex-1 pb-0.5">
              <div className="flex items-baseline justify-between gap-2">
                <span
                  className={cn(
                    "text-[14px] leading-snug tracking-tight",
                    n.state === "todo"
                      ? "text-foreground/40"
                      : "font-medium text-foreground",
                  )}
                >
                  {n.label}
                </span>
                {n.time && (
                  <span className="shrink-0 text-[11px] tabular-nums text-muted-foreground">
                    {n.time}
                  </span>
                )}
              </div>
              {n.sub && (
                <p className="mt-0.5 line-clamp-2 text-[12px] text-muted-foreground">
                  {n.sub}
                </p>
              )}
            </div>
          </li>
        )
      })}
    </ol>
  )
}
