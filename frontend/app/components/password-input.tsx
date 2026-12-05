import * as React from "react"
import { EyeIcon, EyeOffIcon } from "lucide-react"

import { Input } from "~/components/ui/input"
import { cn } from "~/lib/utils"

// 带"眼睛"显示/隐藏切换的密码输入框。
// 切换动效：双层 Eye / EyeOff 用 blur+scale+opacity 200ms 交叉淡入淡出 (transitions-dev: icon-swap)。
// PC `mall/my-account` 与 移动端 `shop/account-password` 共用。

export function PasswordInput({
  value,
  onChange,
  visible,
  onToggleVisible,
  autoComplete,
  placeholder,
  invalid,
  className,
  inputClassName,
}: {
  value: string
  onChange: (v: string) => void
  visible: boolean
  onToggleVisible: () => void
  autoComplete: "current-password" | "new-password"
  placeholder?: string
  invalid?: boolean
  className?: string
  inputClassName?: string
}) {
  return (
    <div className={cn("relative", className)}>
      <Input
        type={visible ? "text" : "password"}
        autoComplete={autoComplete}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        aria-invalid={invalid || undefined}
        // 16px 起步防 iOS Safari 缩放
        className={cn(
          "h-10 pr-10 text-[16px]",
          invalid &&
            "border-rose-400 focus-visible:ring-rose-400/40 dark:border-rose-500/50",
          inputClassName,
        )}
      />
      <button
        type="button"
        onClick={onToggleVisible}
        aria-label={visible ? "隐藏密码" : "显示密码"}
        aria-pressed={visible}
        className="absolute right-1 top-1/2 grid size-8 -translate-y-1/2 place-items-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <span className="relative grid size-4 place-items-center">
          <EyeIcon
            className={cn(
              "absolute size-4 transition-[opacity,filter,transform] duration-200 ease-in-out",
              visible
                ? "scale-100 opacity-100 blur-0"
                : "scale-50 opacity-0 blur-[2px]",
            )}
            aria-hidden
          />
          <EyeOffIcon
            className={cn(
              "absolute size-4 transition-[opacity,filter,transform] duration-200 ease-in-out",
              visible
                ? "scale-50 opacity-0 blur-[2px]"
                : "scale-100 opacity-100 blur-0",
            )}
            aria-hidden
          />
        </span>
      </button>
    </div>
  )
}
