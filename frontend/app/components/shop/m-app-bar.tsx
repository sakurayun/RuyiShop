import * as React from "react"
import { Link, useNavigate } from "react-router"
import { ArrowLeftIcon } from "lucide-react"

import { cn } from "~/lib/utils"

type Props = {
  title: React.ReactNode
  /** 返回目标；不传则 navigate(-1) */
  backTo?: string
  /** 右侧自定义槽 */
  right?: React.ReactNode
  /** 显示底部分隔线（仅滚动后） */
  withBorder?: boolean
}

/** 移动端通用顶栏：返回 + 居中标题 + 右槽，sticky + safe-area-top */
export function MAppBar({ title, backTo, right, withBorder = false }: Props) {
  const navigate = useNavigate()
  return (
    <header
      className={cn(
        "sticky top-0 z-30 bg-white/95 backdrop-blur",
        "transition-shadow [transition-timing-function:cubic-bezier(0.22,1,0.36,1)] duration-[280ms]",
        withBorder && "shadow-[0_1px_0_0_rgba(0,0,0,0.05)]",
      )}
      style={{ paddingTop: "env(safe-area-inset-top)" }}
    >
      <div className="flex h-12 items-center gap-1 px-1.5">
        {backTo ? (
          <Link
            to={backTo}
            aria-label="返回"
            className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
          >
            <ArrowLeftIcon className="size-5" />
          </Link>
        ) : (
          <button
            type="button"
            aria-label="返回"
            onClick={() => navigate(-1)}
            className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
          >
            <ArrowLeftIcon className="size-5" />
          </button>
        )}
        <div className="min-w-0 flex-1 text-center text-[16px] font-semibold tracking-tight truncate">
          {title}
        </div>
        <div className="flex h-10 min-w-10 items-center justify-end pr-1">
          {right}
        </div>
      </div>
    </header>
  )
}
