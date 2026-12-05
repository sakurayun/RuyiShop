import * as React from "react"

import { cn } from "~/lib/utils"

type AnimatedTextProps = {
  value: string
  className?: string
}

export function AnimatedText({ value, className }: AnimatedTextProps) {
  const ref = React.useRef<HTMLSpanElement>(null)
  const prev = React.useRef(value)
  const [display, setDisplay] = React.useState(value)

  React.useEffect(() => {
    if (value === prev.current) return
    const el = ref.current
    if (!el) return
    const dur =
      parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue(
          "--text-swap-dur",
        ),
      ) || 200
    el.classList.add("is-exit")
    const t = window.setTimeout(() => {
      setDisplay(value)
      el.classList.remove("is-exit")
      el.classList.add("is-enter-start")
      void el.offsetHeight
      el.classList.remove("is-enter-start")
    }, dur)
    prev.current = value
    return () => window.clearTimeout(t)
  }, [value])

  return (
    <span ref={ref} className={cn("t-text-swap", className)}>
      {display}
    </span>
  )
}
