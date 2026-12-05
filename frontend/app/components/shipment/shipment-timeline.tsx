import * as React from "react"
import { cn } from "~/lib/utils"
import type { ShipmentEvent, ShipmentStatusValue } from "~/lib/api/mall"

type Props = {
  events: ShipmentEvent[]
  status?: ShipmentStatusValue
  className?: string
  /** 默认折叠到 N 条；为 0 表示总是展开 */
  collapseAfter?: number
}

const DOT_COLOR_BY_STATUS: Record<string, string> = {
  pending: "bg-muted-foreground/40",
  dispatched: "bg-sky-500",
  in_transit: "bg-sky-500",
  delivering: "bg-amber-500",
  delivered: "bg-emerald-500",
  exception: "bg-rose-500",
}

export function ShipmentTimeline({
  events,
  status,
  className,
  collapseAfter = 5,
}: Props) {
  const [expanded, setExpanded] = React.useState(false)
  const totalLen = events.length
  const showAll = collapseAfter === 0 || expanded || totalLen <= collapseAfter
  const visible = showAll ? events : events.slice(0, collapseAfter)

  if (totalLen === 0) {
    return (
      <div
        className={cn(
          "rounded-xl border border-dashed bg-muted/30 px-4 py-8 text-center text-sm text-muted-foreground",
          className,
        )}
      >
        暂无物流轨迹，待快递公司更新
      </div>
    )
  }

  return (
    <div className={cn("relative", className)}>
      <ol className="relative ml-1 border-l border-border/70">
        {visible.map((ev, i) => {
          const isLatest = i === 0
          const dotClass = isLatest
            ? DOT_COLOR_BY_STATUS[status ?? ""] ?? "bg-foreground"
            : "bg-muted-foreground/40"
          const delay = Math.min(i * 40, 240)
          return (
            <li
              key={`${ev.time}-${i}`}
              className={cn(
                "relative pb-5 pl-5 last:pb-0",
                "[--enter-delay:0ms] motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-left-1",
                "duration-300",
              )}
              style={{ animationDelay: `${delay}ms`, animationFillMode: "both" } as React.CSSProperties}
            >
              {/* dot */}
              <span
                className={cn(
                  "absolute left-[-5px] top-1 size-2.5 rounded-full ring-2 ring-background",
                  dotClass,
                  isLatest && "shadow-[0_0_0_3px_rgba(0,0,0,0.04)]",
                )}
                aria-hidden
              />
              {isLatest && (
                <span
                  className={cn(
                    /* 与小圆点同心：dot 圆心位于 (left:-5px + 5px, top:4px + 5px) = (0, 9)。
                       ping 直径 20px，因此 left = 0-10 = -10px，top = 9-10 = -1px。 */
                    "absolute left-[-10px] top-[-1px] size-5 rounded-full opacity-50",
                    dotClass,
                    "motion-safe:animate-ping motion-reduce:hidden",
                  )}
                  aria-hidden
                />
              )}
              <div
                className={cn(
                  "text-xs font-mono tabular-nums",
                  isLatest ? "text-foreground" : "text-muted-foreground/80",
                )}
              >
                {ev.time}
              </div>
              <div
                className={cn(
                  "mt-1 text-sm leading-relaxed text-pretty",
                  isLatest ? "text-foreground" : "text-foreground/80",
                )}
              >
                {ev.context}
              </div>
            </li>
          )
        })}
      </ol>

      {!showAll && totalLen > collapseAfter && (
        <button
          type="button"
          onClick={() => setExpanded(true)}
          className={cn(
            "mt-2 ml-5 text-xs text-muted-foreground hover:text-foreground",
            "underline-offset-4 hover:underline transition-colors",
          )}
        >
          展开全部 {totalLen} 条
        </button>
      )}
    </div>
  )
}
