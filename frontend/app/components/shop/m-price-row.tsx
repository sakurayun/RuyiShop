import * as React from "react"

import { cn } from "~/lib/utils"

export type PriceRowProps = {
  label: React.ReactNode
  /** 二级文字（SKU、增项说明等） */
  sub?: React.ReactNode
  /** 单价（已格式化） */
  unit?: string
  qty?: number
  /** 小计（已格式化） */
  total?: string
  /** 行类型：main=主商品，spec=规格描述（仅展示），addon=增项（用绿色） */
  kind?: "main" | "spec" | "addon"
  /** 入场动画延迟，单位 ms */
  delay?: number
}

/**
 * 价格明细行（移动端单列重排）：
 * - 第 1 行：名称 + 副文
 * - 第 2 行：单价 · 数量 = 小计（右对齐）
 */
export function MPriceRow({
  label,
  sub,
  unit,
  qty,
  total,
  kind = "main",
  delay = 0,
}: PriceRowProps) {
  const isSpec = kind === "spec"
  const isAddon = kind === "addon"
  return (
    <div
      className="m-price-row flex flex-col gap-0.5 rounded-xl bg-foreground/[0.02] px-3 py-2"
      style={{ animationDelay: `${delay}ms` }}
    >
      <div className="flex items-baseline justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div
            className={cn(
              "truncate text-[13px] leading-snug",
              isSpec ? "text-foreground/70" : "font-medium text-foreground",
              isAddon && "text-emerald-700",
            )}
          >
            {label}
          </div>
          {sub && (
            <div className="mt-0.5 truncate text-[11px] text-muted-foreground">
              {sub}
            </div>
          )}
        </div>
        {total != null && (
          <div
            className={cn(
              "shrink-0 text-[13px] font-medium tabular-nums tracking-tight",
              isAddon && "text-emerald-700",
            )}
          >
            {total}
          </div>
        )}
      </div>
      {!isSpec && (unit != null || qty != null) && (
        <div className="flex items-baseline justify-end gap-1.5 text-[11px] tabular-nums text-muted-foreground">
          {unit != null && <span>{unit}</span>}
          {unit != null && qty != null && <span className="opacity-50">·</span>}
          {qty != null && <span>×{qty}</span>}
        </div>
      )}
    </div>
  )
}
