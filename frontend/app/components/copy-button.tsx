import * as React from "react"
import { CheckIcon, CopyIcon } from "lucide-react"
import { toast } from "sonner"

import { cn } from "~/lib/utils"

type Props = {
  value: string
  /** 仅图标按钮（无字） */
  iconOnly?: boolean
  className?: string
  successMessage?: string
}

// 小巧的复制按钮：点击 → 写剪贴板 → 200ms 切到 ✓ → 1.4s 后还原。
// 优先 navigator.clipboard，降级到 execCommand。
export function CopyButton({
  value,
  iconOnly = true,
  className,
  successMessage,
}: Props) {
  const [done, setDone] = React.useState(false)
  const timerRef = React.useRef<number | null>(null)

  const onCopy = async (e: React.MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(value)
      } else {
        const ta = document.createElement("textarea")
        ta.value = value
        ta.style.position = "fixed"
        ta.style.opacity = "0"
        document.body.appendChild(ta)
        ta.select()
        document.execCommand("copy")
        document.body.removeChild(ta)
      }
      setDone(true)
      if (successMessage) toast.success(successMessage)
      if (timerRef.current) window.clearTimeout(timerRef.current)
      timerRef.current = window.setTimeout(() => setDone(false), 1400)
    } catch {
      toast.error("复制失败")
    }
  }

  return (
    <button
      type="button"
      onClick={onCopy}
      aria-label={done ? "已复制" : `复制 ${value}`}
      title={done ? "已复制" : value}
      className={cn(
        "inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground active:scale-[0.95] [transition-property:background-color,color,scale] [transition-duration:120ms]",
        className,
      )}
    >
      <span className="relative inline-flex size-3.5 items-center justify-center">
        <CopyIcon
          className={cn(
            "absolute size-3.5 transition-[opacity,scale] duration-150",
            done ? "scale-50 opacity-0" : "scale-100 opacity-100",
          )}
        />
        <CheckIcon
          className={cn(
            "absolute size-3.5 text-emerald-600 transition-[opacity,scale] duration-150",
            done ? "scale-100 opacity-100" : "scale-50 opacity-0",
          )}
        />
      </span>
      {!iconOnly && <span>{done ? "已复制" : "复制"}</span>}
    </button>
  )
}
