import * as React from "react"

import { cn } from "~/lib/utils"
import { GlobalBackground } from "~/components/global-background"

/**
 * 公共未登录可见路由的红色外壳：仅提供边距与背景色，
 * 内容由调用方自行排布（可以是单个面板，也可以是侧栏+主区两块面板）。
 */
export function PublicShell({
  children,
  className,
}: {
  children: React.ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        // public-shell-bg 提供：品牌色底 + --hero-bg-image 单图 fallback（SSR/JS 加载前）。
        // 多图轮播由内部的 <GlobalBackground /> 接管：crossfade 在 fallback 之上。
        // isolate 保证 -z-10 的轮播层只覆盖在本壳内部，不会逃出影响其它路由。
        "public-shell-bg relative isolate h-svh overflow-clip pt-[0.5vw] pr-[0.5vw] pl-[0.5vw]",
        className,
      )}
    >
      <GlobalBackground />
      {children}
    </div>
  )
}

/**
 * 一个独立的圆角白色面板，浮在红色外壳上。
 */
export function PublicPanel({
  children,
  className,
  asChild = false,
  ...rest
}: React.HTMLAttributes<HTMLDivElement> & {
  asChild?: boolean
}) {
  void asChild
  return (
    <div
      {...rest}
      className={cn(
        // 玻璃面板：默认实色（关闭态），开启后台毛玻璃后由 .glass 接管底色 + backdrop-filter
        "glass overflow-hidden rounded-2xl shadow-[0_2px_6px_rgba(0,0,0,0.15)]",
        className,
      )}
    >
      {children}
    </div>
  )
}

/**
 * 单面板布局：外壳 + 一块铺满的圆角面板。home 等单页使用。
 */
export function PublicFrame({
  children,
  className,
}: {
  children: React.ReactNode
  className?: string
}) {
  return (
    <PublicShell>
      <PublicPanel
        className={cn("min-h-[calc(100svh-1.5vw)]", className)}
      >
        {children}
      </PublicPanel>
    </PublicShell>
  )
}
