import * as React from "react"

import { cn } from "~/lib/utils"

type Props = {
  title: React.ReactNode
  /** 右侧小字/动作 */
  right?: React.ReactNode
  children: React.ReactNode
  className?: string
}

/** 详情段：小标题 + 内容容器，统一节奏 */
export function MSection({ title, right, children, className }: Props) {
  return (
    <section className={cn("flex flex-col gap-2", className)}>
      <div className="flex items-baseline justify-between px-1">
        <h2 className="text-[13px] font-semibold tracking-tight text-foreground/80">
          {title}
        </h2>
        {right && (
          <div className="text-[11px] text-muted-foreground">{right}</div>
        )}
      </div>
      {children}
    </section>
  )
}
