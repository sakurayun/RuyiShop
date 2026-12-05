import * as React from "react"
import { cn } from "~/lib/utils"

/**
 * RevokeHoldButton —— 撤销操作专用的「按住 1s 才触发」按钮。
 *
 * 与发放的 HoldToConfirm 用红色不同，撤销用 amber/warn 配色，区分两种危险动作。
 *
 * 行为：
 *   - 按下进度条匀速涨满；松手取消复位
 *   - 整体 scale-[0.98] 给即时触感
 *   - 文字层 mix-blend-difference 自适应反色（避免 50% 时硬切）
 *   - prefers-reduced-motion：跳过逐帧 RAF，setTimeout 1s 后触发
 *
 * 复用：周期详情页单条 / 批量撤销弹窗，列表页一键撤周期弹窗，都共用此按钮。
 */
export function RevokeHoldButton({
  onConfirm,
  disabled,
  pendingLabel = "撤销中...",
  idleLabel = "按住 1 秒确认撤销",
}: {
  onConfirm: () => void
  disabled?: boolean
  pendingLabel?: string
  idleLabel?: string
}) {
  const HOLD_MS = 1000
  const [progress, setProgress] = React.useState(0)
  const [pressed, setPressed] = React.useState(false)
  const startedAt = React.useRef<number | null>(null)
  const rafRef = React.useRef<number | null>(null)
  const timeoutRef = React.useRef<ReturnType<typeof setTimeout> | null>(null)
  const firedRef = React.useRef(false)

  const reducedMotion = React.useMemo(
    () =>
      typeof window !== "undefined" &&
      window.matchMedia &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches,
    [],
  )

  const tick = React.useCallback(() => {
    if (startedAt.current === null) return
    const elapsed = Date.now() - startedAt.current
    const p = Math.min(100, (elapsed / HOLD_MS) * 100)
    setProgress(p)
    if (p >= 100) {
      if (!firedRef.current) {
        firedRef.current = true
        onConfirm()
      }
      return
    }
    rafRef.current = requestAnimationFrame(tick)
  }, [onConfirm])

  const start = () => {
    if (disabled) return
    firedRef.current = false
    setPressed(true)
    startedAt.current = Date.now()
    if (reducedMotion) {
      setProgress(100)
      timeoutRef.current = setTimeout(() => {
        if (!firedRef.current) {
          firedRef.current = true
          onConfirm()
        }
      }, HOLD_MS)
      return
    }
    rafRef.current = requestAnimationFrame(tick)
  }
  const cancel = () => {
    setPressed(false)
    startedAt.current = null
    if (rafRef.current) cancelAnimationFrame(rafRef.current)
    rafRef.current = null
    if (timeoutRef.current) clearTimeout(timeoutRef.current)
    timeoutRef.current = null
    if (!firedRef.current) setProgress(0)
  }
  React.useEffect(() => () => cancel(), [])

  return (
    <button
      type="button"
      disabled={disabled}
      onMouseDown={start}
      onMouseUp={cancel}
      onMouseLeave={cancel}
      onTouchStart={(e) => {
        e.preventDefault()
        start()
      }}
      onTouchEnd={cancel}
      className={cn(
        "relative flex h-12 w-full items-center justify-center overflow-hidden rounded-xl border-2 border-amber-500/50 bg-amber-50 font-medium text-amber-800 select-none",
        "transition-[transform,background-color,box-shadow] duration-150",
        disabled && "cursor-not-allowed opacity-50",
        !disabled && "hover:bg-amber-100",
        pressed && "scale-[0.98] shadow-inner",
      )}
    >
      <span
        aria-hidden
        className="absolute inset-y-0 left-0 bg-amber-500 transition-[width] duration-75 ease-linear"
        style={{ width: `${progress}%` }}
      />
      <span
        className="relative z-10 mix-blend-difference text-white"
        style={{ filter: "drop-shadow(0 0 0.5px rgba(0,0,0,0.6))" }}
      >
        {progress >= 100 ? pendingLabel : idleLabel}
      </span>
    </button>
  )
}
