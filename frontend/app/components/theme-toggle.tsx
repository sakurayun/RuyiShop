import * as React from "react"

import {
  AnimatedThemeToggler,
  type TransitionVariant,
} from "~/components/ui/animated-theme-toggler"
import { cn } from "~/lib/utils"

// 默认按钮样式：与原 ThemeToggle 视觉一致（size-8 圆角 hover 着色），
// 让所有既有调用点 <ThemeToggle className="..." /> 不用改动。
const DEFAULT_CLASS =
  "inline-flex size-8 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground [&_svg]:size-4"

// 初始化标志：只在浏览器侧应用一次，避免多个 <ThemeToggle> 共存时反复 toggle。
let themeInitialized = false

function initThemeFromStorage() {
  if (typeof document === "undefined") return
  if (themeInitialized) return
  themeInitialized = true
  let resolved: "light" | "dark"
  try {
    const stored = window.localStorage.getItem("theme")
    if (stored === "light" || stored === "dark") {
      resolved = stored
    } else {
      resolved = window.matchMedia("(prefers-color-scheme: dark)").matches
        ? "dark"
        : "light"
    }
  } catch {
    resolved = "light"
  }
  document.documentElement.classList.toggle("dark", resolved === "dark")
}

export function ThemeToggle({
  className,
  variant = "circle",
  duration = 400,
  fromCenter,
}: {
  className?: string
  /** 视图过渡的展开形状，默认 circle */
  variant?: TransitionVariant
  /** 动画时长（ms） */
  duration?: number
  /** 从视口中心扩散；默认按按钮中心 */
  fromCenter?: boolean
}) {
  // 首次挂载时把 localStorage 持久化的主题应用到 <html>。
  // AnimatedThemeToggler 自己用 MutationObserver 监听 class 变化，会随之同步图标。
  React.useEffect(() => {
    initThemeFromStorage()
  }, [])

  return (
    <AnimatedThemeToggler
      className={cn(DEFAULT_CLASS, className)}
      variant={variant}
      duration={duration}
      fromCenter={fromCenter}
      aria-label="切换亮暗主题"
      title="切换亮暗主题"
    />
  )
}
