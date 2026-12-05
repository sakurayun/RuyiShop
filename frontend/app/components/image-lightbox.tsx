"use client"

import * as React from "react"
import { ChevronLeft, ChevronRight, Maximize2, X, ZoomIn, ZoomOut } from "lucide-react"
import { Dialog, DialogContent, DialogTitle } from "~/components/ui/dialog"

export type LightboxImage = { src: string; title?: string }

const MIN_SCALE = 1
const MAX_SCALE = 8

type View = { scale: number; x: number; y: number }
const FIT: View = { scale: 1, x: 0, y: 0 }

// Zooms by `factor`, keeping the picture point under (cx, cy) — relative to the stage centre — where it is.
// Pure: React may run state updaters twice (StrictMode).
function zoomView(v: View, factor: number, cx = 0, cy = 0): View {
  const scale = Math.min(MAX_SCALE, Math.max(MIN_SCALE, v.scale * factor))
  if (scale === 1) return FIT
  const k = scale / v.scale
  return { scale, x: cx - (cx - v.x) * k, y: cy - (cy - v.y) * k }
}

/**
 * 灯箱：全屏看图。滚轮 / 按钮缩放（以光标为中心），拖动平移，双击在「适应窗口」和 2 倍之间切换，
 * ← / → 或两侧按钮切换图片，Esc / ✕ / 点空白处关闭。index 为 null 时关闭。
 */
export function ImageLightbox({
  images,
  index,
  onIndexChange,
  onClose,
}: {
  images: LightboxImage[]
  index: number | null
  onIndexChange: (index: number) => void
  onClose: () => void
}) {
  const open = index !== null && index >= 0 && index < images.length
  const image = open ? images[index] : null
  const [view, setView] = React.useState<View>(FIT)
  const { scale } = view
  const stage = React.useRef<HTMLDivElement>(null)
  const drag = React.useRef<{ x: number; y: number; ox: number; oy: number; moved: boolean } | null>(null)
  const [dragging, setDragging] = React.useState(false)

  React.useEffect(() => setView(FIT), [index])

  const zoomBy = React.useCallback((factor: number, cx = 0, cy = 0) => setView((v) => zoomView(v, factor, cx, cy)), [])
  const fit = React.useCallback(() => setView(FIT), [])

  const step = React.useCallback(
    (d: number) => {
      if (!open || images.length < 2) return
      onIndexChange((index! + d + images.length) % images.length)
    },
    [open, images.length, index, onIndexChange]
  )

  const fromCentre = (clientX: number, clientY: number) => {
    const r = stage.current?.getBoundingClientRect()
    return r ? { cx: clientX - r.left - r.width / 2, cy: clientY - r.top - r.height / 2 } : { cx: 0, cy: 0 }
  }

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        showClose={false}
        className="top-0 left-0 block h-svh w-screen max-w-none translate-x-0 translate-y-0 rounded-none bg-black/90 p-0 text-white ring-0"
        onKeyDown={(e) => {
          if (e.key === "ArrowLeft") step(-1)
          else if (e.key === "ArrowRight") step(1)
          else if (e.key === "+" || e.key === "=") zoomBy(1.5)
          else if (e.key === "-") zoomBy(1 / 1.5)
          else if (e.key === "0") fit()
          else return
          e.preventDefault()
        }}
      >
        <DialogTitle className="sr-only">{image?.title || "图片"}</DialogTitle>
        <div
          ref={stage}
          className="absolute inset-0 touch-none overflow-hidden select-none"
          style={{ cursor: scale > 1 ? (dragging ? "grabbing" : "grab") : "zoom-in" }}
          onWheel={(e) => {
            const { cx, cy } = fromCentre(e.clientX, e.clientY)
            zoomBy(e.deltaY < 0 ? 1.2 : 1 / 1.2, cx, cy)
          }}
          onPointerDown={(e) => {
            drag.current = { x: e.clientX, y: e.clientY, ox: view.x, oy: view.y, moved: false }
            setDragging(true)
            e.currentTarget.setPointerCapture(e.pointerId)
          }}
          onPointerMove={(e) => {
            const d = drag.current
            if (!d) return
            const dx = e.clientX - d.x
            const dy = e.clientY - d.y
            if (Math.abs(dx) + Math.abs(dy) > 3) d.moved = true
            if (scale > 1) setView((v) => ({ ...v, x: d.ox + dx, y: d.oy + dy }))
          }}
          onPointerUp={(e) => {
            const d = drag.current
            drag.current = null
            setDragging(false)
            // A click on the backdrop (not a drag, outside the picture) closes.
            if (d && !d.moved && e.target === e.currentTarget) onClose()
          }}
          onDoubleClick={(e) => {
            const { cx, cy } = fromCentre(e.clientX, e.clientY)
            setView((v) => (v.scale > 1 ? FIT : zoomView(v, 2, cx, cy)))
          }}
        >
          {image && (
            <img
              src={image.src}
              alt={image.title || ""}
              draggable={false}
              className="absolute top-1/2 left-1/2 max-h-[86svh] max-w-[94vw] rounded-md shadow-2xl"
              style={{
                transform: `translate(calc(-50% + ${view.x}px), calc(-50% + ${view.y}px)) scale(${scale})`,
                transition: dragging ? "none" : "transform 120ms ease-out",
              }}
            />
          )}
        </div>

        <div className="pointer-events-none absolute inset-x-0 top-0 flex items-center gap-3 bg-gradient-to-b from-black/60 to-transparent px-4 py-3">
          <div className="min-w-0 flex-1 truncate text-sm font-medium">
            {image?.title}
            {images.length > 1 && (
              <span className="ml-2 text-white/60">
                {index! + 1} / {images.length}
              </span>
            )}
          </div>
          <div className="pointer-events-auto flex items-center gap-1">
            <LightboxButton label="缩小（-）" onClick={() => zoomBy(1 / 1.5)} disabled={scale <= MIN_SCALE}>
              <ZoomOut className="size-4" />
            </LightboxButton>
            <span className="w-12 text-center text-xs tabular-nums text-white/70">{Math.round(scale * 100)}%</span>
            <LightboxButton label="放大（+）" onClick={() => zoomBy(1.5)} disabled={scale >= MAX_SCALE}>
              <ZoomIn className="size-4" />
            </LightboxButton>
            <LightboxButton label="适应窗口（0）" onClick={fit} disabled={scale === 1}>
              <Maximize2 className="size-4" />
            </LightboxButton>
            <LightboxButton label="关闭（Esc）" onClick={onClose}>
              <X className="size-5" />
            </LightboxButton>
          </div>
        </div>

        {images.length > 1 && (
          <>
            <LightboxButton label="上一张（←）" onClick={() => step(-1)} className="absolute top-1/2 left-3 -translate-y-1/2 size-11">
              <ChevronLeft className="size-6" />
            </LightboxButton>
            <LightboxButton label="下一张（→）" onClick={() => step(1)} className="absolute top-1/2 right-3 -translate-y-1/2 size-11">
              <ChevronRight className="size-6" />
            </LightboxButton>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

function LightboxButton({
  label,
  onClick,
  disabled,
  className = "size-8",
  children,
}: {
  label: string
  onClick: () => void
  disabled?: boolean
  className?: string
  children: React.ReactNode
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
      className={`inline-flex items-center justify-center rounded-full bg-white/10 text-white transition-colors hover:bg-white/20 disabled:opacity-40 ${className}`}
    >
      {children}
    </button>
  )
}
