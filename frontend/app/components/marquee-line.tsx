import * as React from "react"

import { cn } from "~/lib/utils"

// 单行文本，仅在溢出时启用横向无限滚动；鼠标悬停暂停。
// 文本宽度 ≤ 容器时直接静态显示，避免无意义的动画。
export function MarqueeLine({
  children,
  className,
  speedPxPerSec = 60,
  gap = "3rem",
}: {
  children: React.ReactNode
  className?: string
  speedPxPerSec?: number
  gap?: string
}) {
  const containerRef = React.useRef<HTMLDivElement>(null)
  const innerRef = React.useRef<HTMLSpanElement>(null)
  const [overflow, setOverflow] = React.useState(false)
  const [duration, setDuration] = React.useState("20s")

  React.useEffect(() => {
    const c = containerRef.current
    const i = innerRef.current
    if (!c || !i) return
    const measure = () => {
      const cw = c.clientWidth
      const iw = i.scrollWidth
      const isOver = iw > cw + 1
      setOverflow(isOver)
      if (isOver) {
        setDuration(`${Math.max(8, Math.round(iw / speedPxPerSec))}s`)
      }
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(c)
    ro.observe(i)
    return () => ro.disconnect()
  }, [children, speedPxPerSec])

  if (!overflow) {
    return (
      <div ref={containerRef} className={cn("min-w-0 overflow-hidden whitespace-nowrap", className)}>
        <span ref={innerRef} className="inline-block max-w-full truncate align-middle">
          {children}
        </span>
      </div>
    )
  }

  return (
    <div
      ref={containerRef}
      className={cn("min-w-0 overflow-hidden whitespace-nowrap", className)}
      style={
        {
          "--ps-marquee-duration": duration,
          "--ps-marquee-gap": gap,
        } as React.CSSProperties
      }
    >
      <div className="ps-marquee-track">
        <span ref={innerRef} className="inline-block">
          {children}
        </span>
        {/* 复制一份保证滚出后无缝衔接 */}
        <span aria-hidden className="inline-block">
          {children}
        </span>
      </div>
    </div>
  )
}
