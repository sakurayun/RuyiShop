import * as React from "react"
import { useLocation } from "react-router"

import { cn } from "~/lib/utils"

type PageTransitionProps = {
  children: React.ReactNode
  className?: string
}

export function PageTransition({ children, className }: PageTransitionProps) {
  const { pathname } = useLocation()
  const ref = React.useRef<HTMLDivElement>(null)

  React.useEffect(() => {
    const el = ref.current
    if (!el) return
    el.classList.remove("is-page-enter")
    void el.offsetHeight
    el.classList.add("is-page-enter")
    const onEnd = (e: AnimationEvent) => {
      if (e.animationName === "t-page-enter-anim") {
        el.classList.remove("is-page-enter")
      }
    }
    el.addEventListener("animationend", onEnd)
    return () => el.removeEventListener("animationend", onEnd)
  }, [pathname])

  return (
    <div ref={ref} className={cn("t-page-enter is-page-enter h-full", className)}>
      {children}
    </div>
  )
}
