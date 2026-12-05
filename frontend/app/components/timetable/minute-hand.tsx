import { cn } from "~/lib/utils"
import { Triangle } from "./triangle"
import { useTimetable } from "./use-timetable"

export const MinuteHand = () => {
  const { now, startAt, endAt, getItemX } = useTimetable()

  // 当前时间不在可视范围（用户翻到了过去/未来），就不渲染
  if (now.isBefore(startAt) || now.isAfter(endAt)) return null

  const x = getItemX(now)

  return (
    <div
      role="presentation"
      aria-hidden
      // w-0 让 items-center 把 pill 与竖线以 x 为中线左右对称
      className={cn(
        "pointer-events-none absolute left-0 top-0 z-10 box-border flex h-full w-0 select-none flex-col items-center pt-2",
      )}
      style={{ transform: `translateX(${x}px)` }}
    >
      <time
        dateTime={now.toISOString()}
        className={cn(
          "relative shrink-0 grow-0 rounded-full px-2.5 py-2 text-white",
        )}
        style={{
          backgroundColor: "var(--brand-primary)",
          boxShadow:
            "0 6px 16px -4px color-mix(in oklab, var(--brand-primary) 55%, transparent), 0 2px 6px -2px color-mix(in oklab, var(--brand-primary) 45%, transparent)",
        }}
      >
        <span className="my-auto block text-sm font-semibold leading-none tabular-nums">
          {now.format("HH:mm")}
        </span>

        <div className="absolute -bottom-[11px] left-0 right-0">
          <Triangle className="mx-auto fill-[var(--brand-primary)]" />
        </div>
      </time>

      <div
        className="w-0 shrink grow border-r"
        style={{ borderColor: "color-mix(in oklab, var(--brand-primary) 55%, transparent)" }}
      />
    </div>
  )
}
