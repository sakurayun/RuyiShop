import * as React from "react"

import { cn } from "~/lib/utils"

type AnimatedNumberProps = {
  value: number | string
  className?: string
}

export function AnimatedNumber({ value, className }: AnimatedNumberProps) {
  const ref = React.useRef<HTMLSpanElement>(null)
  const str = String(value)

  React.useEffect(() => {
    const el = ref.current
    if (!el) return
    el.classList.remove("is-animating")
    void el.offsetHeight
    el.classList.add("is-animating")
  }, [str])

  const chars = str.split("")
  return (
    <span ref={ref} className={cn("t-digit-group is-animating", className)}>
      {chars.map((ch, i) => {
        const stagger =
          i === chars.length - 2
            ? "1"
            : i === chars.length - 1
              ? "2"
              : undefined
        return (
          <span key={`${i}-${ch}`} className="t-digit" data-stagger={stagger}>
            {ch}
          </span>
        )
      })}
    </span>
  )
}
