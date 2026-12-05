import type { Dayjs } from "dayjs"
import { memo } from "react"

import { cn } from "~/lib/utils"
import { useInView } from "./use-in-view"
import { useTimetable } from "./use-timetable"

export interface SpellProps {
  readonly date: Readonly<Dayjs>
  readonly size: number
}

const SpellPure = (props: SpellProps) => {
  const { date, size } = props
  const {
    scale,
    interval,
    getItemX,
    ref: timetable,
    itemHeight,
  } = useTimetable()

  const { ref, inView } = useInView<HTMLHeadingElement>({
    root: timetable.current,
    rootMargin: "200px",
    // 不用 dayjs() 计算初值（避免 SSR/CSR 时间不同导致水合错位）；
    // 客户端挂载后 IntersectionObserver 会立即决定真实可见态。
    initialInView: false,
  })

  const width = scale * interval
  // 00:00 居中：从 -width/2 起始
  const x = getItemX(date) - width / 2
  // 跨天分界点
  const isMidnight = date.hour() === 0 && date.minute() === 0

  return (
    <h2
      id={date.toISOString()}
      ref={ref}
      className={cn(
        "absolute h-full transition-opacity duration-500",
        inView ? "opacity-100" : "opacity-0",
      )}
      style={{ width, transform: `translateX(${x}px)` }}
    >
      <a
        href={`#${date.toISOString()}`}
        aria-label={`${date.format("YYYY-MM-DD HH:mm")} 之后的日程`}
        className={cn(
          "group flex min-h-full w-full flex-col items-center",
          // 不显示焦点/点击描边
          "outline-none focus:outline-none focus-visible:outline-none",
        )}
      >
        <time
          dateTime={date.toISOString()}
          className={cn(
            "block shrink-0 grow-0 whitespace-nowrap p-3 text-center font-semibold tabular-nums",
            // 跨天分界（00:00）：红色 + 放大；其他刻度：常规色 + text-sm
            isMidnight
              ? "text-base text-[var(--brand-primary)]"
              : "text-sm text-foreground/80 group-focus:text-primary",
          )}
        >
          {isMidnight
            ? date.format("MM-DD HH:mm")
            : date.format("HH:mm")}
        </time>

        <div
          role="presentation"
          aria-hidden
          className="w-0 min-h-full grow border-r border-border"
          style={{ height: `${itemHeight * size}px` }}
        />
      </a>
    </h2>
  )
}

export const Spell = memo(SpellPure)
