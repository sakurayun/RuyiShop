import * as React from "react"

import { cn } from "~/lib/utils"

// Parse any CSS color string (rgb, oklch, hsl, …) into an [r,g,b] tuple by
// letting the browser normalise it through a canvas. Returns null for fully
// transparent or unparseable values.
function parseCssColor(c: string): [number, number, number, number] | null {
  if (!c) return null
  try {
    const canvas = document.createElement("canvas")
    canvas.width = canvas.height = 1
    const ctx = canvas.getContext("2d")
    if (!ctx) return null
    ctx.clearRect(0, 0, 1, 1)
    ctx.fillStyle = "rgba(0,0,0,0)"
    ctx.fillStyle = c
    ctx.fillRect(0, 0, 1, 1)
    const d = ctx.getImageData(0, 0, 1, 1).data
    return [d[0], d[1], d[2], d[3] / 255]
  } catch {
    return null
  }
}

// Walk up the ancestor chain to find the first element with an opaque
// background color. Returns the rgb tuple or null if everything is transparent.
function findAncestorBackground(el: HTMLElement | null): [number, number, number] | null {
  let cur: HTMLElement | null = el?.parentElement ?? null
  while (cur) {
    const parsed = parseCssColor(getComputedStyle(cur).backgroundColor)
    if (parsed && parsed[3] > 0.01) {
      return [parsed[0], parsed[1], parsed[2]]
    }
    cur = cur.parentElement
  }
  return null
}

const isNear = (rgb: [number, number, number], target: number, tol = 4) =>
  Math.abs(rgb[0] - target) <= tol &&
  Math.abs(rgb[1] - target) <= tol &&
  Math.abs(rgb[2] - target) <= tol

// Pick the opposite of the ancestor's background between #fff and #fafafa,
// so the Card always reads as a distinct surface from its container.
// Returns undefined when the ancestor isn't one of those two shades, in which
// case we fall back to the default `bg-card` token.
function pickAdaptiveBg(rgb: [number, number, number] | null): string | undefined {
  if (!rgb) return undefined
  if (isNear(rgb, 255)) return "#fafafa"
  if (isNear(rgb, 245)) return "#ffffff"
  return undefined
}

function useAdaptiveCardBg(ref: React.RefObject<HTMLDivElement | null>) {
  const [bg, setBg] = React.useState<string | undefined>(undefined)

  React.useEffect(() => {
    const compute = () => {
      const next = pickAdaptiveBg(findAncestorBackground(ref.current))
      setBg((prev) => (prev === next ? prev : next))
    }
    compute()
    // Re-evaluate when the theme class on <html> flips (light/dark, sera/luma),
    // which can change the ancestor's effective background.
    const observer = new MutationObserver(compute)
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class", "data-theme"],
    })
    return () => observer.disconnect()
  }, [ref])

  return bg
}

function Card({
  className,
  size = "default",
  style,
  ...props
}: React.ComponentProps<"div"> & { size?: "default" | "sm" }) {
  const ref = React.useRef<HTMLDivElement | null>(null)
  const adaptiveBg = useAdaptiveCardBg(ref)

  return (
    <div
      ref={ref}
      data-slot="card"
      data-size={size}
      style={adaptiveBg ? { backgroundColor: adaptiveBg, ...style } : style}
      className={cn(
        "group/card flex flex-col gap-6 overflow-hidden rounded-4xl bg-card py-6 text-sm text-card-foreground has-[>img:first-child]:pt-0 data-[size=sm]:gap-4 data-[size=sm]:py-4 *:[img:first-child]:rounded-t-4xl *:[img:last-child]:rounded-b-4xl",
        className
      )}
      {...props}
    />
  )
}

function CardHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-header"
      className={cn(
        "group/card-header @container/card-header grid auto-rows-min items-start gap-1.5 rounded-t-4xl px-6 group-data-[size=sm]/card:px-4 has-data-[slot=card-action]:grid-cols-[1fr_auto] has-data-[slot=card-description]:grid-rows-[auto_auto] [.border-b]:pb-6 group-data-[size=sm]/card:[.border-b]:pb-4",
        className
      )}
      {...props}
    />
  )
}

function CardTitle({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-title"
      className={cn("font-heading text-base font-medium", className)}
      {...props}
    />
  )
}

function CardDescription({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-description"
      className={cn("text-sm text-muted-foreground", className)}
      {...props}
    />
  )
}

function CardAction({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-action"
      className={cn(
        "col-start-2 row-span-2 row-start-1 self-start justify-self-end",
        className
      )}
      {...props}
    />
  )
}

function CardContent({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-content"
      className={cn("px-6 group-data-[size=sm]/card:px-4", className)}
      {...props}
    />
  )
}

function CardFooter({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="card-footer"
      className={cn(
        "flex items-center rounded-b-4xl px-6 group-data-[size=sm]/card:px-4 [.border-t]:pt-6 group-data-[size=sm]/card:[.border-t]:pt-4",
        className
      )}
      {...props}
    />
  )
}

export {
  Card,
  CardHeader,
  CardFooter,
  CardTitle,
  CardAction,
  CardDescription,
  CardContent,
}
