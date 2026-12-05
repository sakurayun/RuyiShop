import * as React from "react"

import { useNarrowStore } from "~/lib/shop-paths"

/**
 * 前台页面的「桌面版 / 手机版」二选一：同一个地址，宽屏渲染桌面版（在三段式商城壳里），
 * 窄屏渲染手机版（独立的移动端外观）。窗口宽度跨过断点时自动切换。
 */
export function responsivePage(Desktop: React.ComponentType, Mobile: React.ComponentType) {
  function StorePage() {
    return useNarrowStore() ? <Mobile /> : <Desktop />
  }
  StorePage.displayName = `Responsive(${Desktop.displayName ?? Desktop.name})`
  return StorePage
}
