import { useEffect, useRef, useState } from "react"

export interface UseInViewOptions {
  readonly root?: HTMLElement | null
  readonly rootMargin?: string
  readonly initialInView?: boolean
}

export const useInView = <T extends HTMLElement>(
  options: UseInViewOptions = {},
) => {
  const { root, rootMargin, initialInView = false } = options
  const [inView, setInView] = useState(initialInView)
  const ref = useRef<T | null>(null)

  useEffect(() => {
    const node = ref.current
    if (node == null || typeof IntersectionObserver === "undefined") return
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) setInView(entry.isIntersecting)
      },
      { root: root ?? null, rootMargin },
    )
    observer.observe(node)
    return () => observer.disconnect()
  }, [root, rootMargin])

  return { ref, inView }
}
