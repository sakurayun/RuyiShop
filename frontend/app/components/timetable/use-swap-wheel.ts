import { useEffect, type RefObject } from "react"

export const useSwapWheel = (
  ref?: RefObject<HTMLElement | null>,
): void => {
  useEffect(() => {
    if (ref?.current == null) return
    const el = ref.current
    const handleWheel = (e: WheelEvent): void => {
      e.preventDefault()
      el.scrollBy(e.deltaY, e.deltaX)
    }
    el.addEventListener("wheel", handleWheel, { passive: false })
    return () => {
      el.removeEventListener("wheel", handleWheel)
    }
  }, [ref])
}
