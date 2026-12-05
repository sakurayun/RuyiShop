import * as React from "react"

import { cn } from "~/lib/utils"

type Action = {
  key: string
  label: string
  onClick?: () => void
  href?: string
  disabled?: boolean
  loading?: boolean
}

type Props = {
  /** 主操作（占满剩余宽度） */
  primary?: Action
  /** 次操作（最多 1 个，靠左） */
  secondary?: Action
  /** 左侧额外信息（如金额）；与 secondary 互斥优先使用 secondary */
  leading?: React.ReactNode
}

/** 底部 sticky 动作条：1 主 + 至多 1 次，安全区内嵌 */
export function MActionBar({ primary, secondary, leading }: Props) {
  if (!primary && !secondary) return null
  return (
    <div
      className="fixed inset-x-0 bottom-0 z-30 border-t border-black/[0.06] bg-white/95 backdrop-blur shop-action-bar"
      style={{ paddingBottom: "max(env(safe-area-inset-bottom), 8px)" }}
    >
      <div className="flex items-center gap-2 px-3 pt-2.5">
        {secondary ? (
          <ActionButton variant="outline" action={secondary} />
        ) : leading ? (
          <div className="flex min-w-0 items-baseline gap-1 pl-1 pr-2">
            {leading}
          </div>
        ) : null}
        {primary && <ActionButton variant="primary" action={primary} grow />}
      </div>
    </div>
  )
}

function ActionButton({
  action,
  variant,
  grow,
}: {
  action: Action
  variant: "primary" | "outline"
  grow?: boolean
}) {
  const base =
    "grid h-12 place-items-center rounded-full px-5 text-[14px] font-medium leading-none transition active:scale-[0.97] disabled:opacity-50 disabled:active:scale-100"
  const styles =
    variant === "primary"
      ? "bg-foreground text-white"
      : "bg-white text-foreground ring-1 ring-inset ring-foreground/15"
  const className = cn(base, styles, grow && "flex-1 min-w-0")
  const content = action.loading ? (
    <span className="inline-flex items-center gap-1.5">
      <span className="size-3 animate-spin rounded-full border-2 border-current border-r-transparent" />
      {action.label}
    </span>
  ) : (
    action.label
  )
  if (action.href) {
    return (
      <a
        href={action.href}
        className={className}
        aria-disabled={action.disabled || undefined}
      >
        {content}
      </a>
    )
  }
  return (
    <button
      type="button"
      onClick={action.onClick}
      disabled={action.disabled || action.loading}
      className={className}
    >
      {content}
    </button>
  )
}
