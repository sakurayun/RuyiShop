import * as React from "react"

import { cn } from "~/lib/utils"

export type StatusTab = {
  key: string
  label: string
  /** 数量徽章（仅大于 0 时显示） */
  count?: number
}

type Props = {
  tabs: ReadonlyArray<StatusTab>
  value: string
  onChange: (key: string) => void
  /** 是否粘附在顶栏下；用于切换底色 */
  stuck?: boolean
}

/** 横滚 Tab 条：选中下划线 + 数量徽章；底色随粘附状态切换 */
export function MStatusTabs({ tabs, value, onChange, stuck }: Props) {
  const railRef = React.useRef<HTMLDivElement | null>(null)
  const activeRef = React.useRef<HTMLButtonElement | null>(null)

  // 选中变化时把当前 tab 滚到视口居中
  React.useEffect(() => {
    const el = activeRef.current
    const rail = railRef.current
    if (!el || !rail) return
    const target = el.offsetLeft - (rail.clientWidth - el.clientWidth) / 2
    rail.scrollTo({ left: target, behavior: "smooth" })
  }, [value])

  return (
    <div
      className={cn(
        "sticky top-12 z-20 transition-[background-color,box-shadow] duration-[280ms] [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]",
        stuck
          ? "bg-white shadow-[0_2px_8px_-6px_rgba(0,0,0,0.12)]"
          : "bg-[#fafafa]",
      )}
    >
      <div
        ref={railRef}
        className="no-scrollbar flex items-center gap-0.5 overflow-x-auto px-2"
        role="tablist"
        aria-label="订单状态筛选"
      >
        {tabs.map((t) => {
          const active = t.key === value
          return (
            <button
              key={t.key}
              ref={active ? activeRef : null}
              role="tab"
              aria-selected={active}
              type="button"
              onClick={() => onChange(t.key)}
              className={cn(
                "relative flex h-10 min-w-16 shrink-0 items-center justify-center gap-1 px-3 text-[14px] leading-none transition-colors active:scale-[0.96]",
                active ? "font-semibold text-foreground" : "text-foreground/60",
              )}
            >
              <span>{t.label}</span>
              {t.count != null && t.count > 0 && (
                <span
                  className={cn(
                    "ml-0.5 grid h-4 min-w-[16px] place-items-center rounded-full px-1 text-[10px] leading-none tabular-nums",
                    active
                      ? "bg-[var(--brand-primary)] text-white"
                      : "bg-foreground/10 text-foreground/70",
                  )}
                >
                  {t.count > 99 ? "99+" : t.count}
                </span>
              )}
              <span
                aria-hidden
                className={cn(
                  "absolute inset-x-3 bottom-0 h-[2px] rounded-full transition-[opacity,transform] duration-[280ms] [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]",
                  active
                    ? "bg-foreground opacity-100"
                    : "scale-x-0 bg-foreground/30 opacity-0",
                )}
              />
            </button>
          )
        })}
      </div>
    </div>
  )
}
