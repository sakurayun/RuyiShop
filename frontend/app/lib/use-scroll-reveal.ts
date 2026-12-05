import * as React from "react"
import { gsap } from "gsap"
import { ScrollTrigger } from "gsap/ScrollTrigger"

// SSR 安全：服务端无 DOM，layout 阶段的隐藏逻辑只能在客户端跑，
// 否则首屏 HTML 会带着 visibility:hidden 输出（不利于无 JS / SEO）。
const useIsomorphicLayoutEffect =
  typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect

// 字体（fontsource variable）回流会改变文字高度，进而影响触发点位置。
// 全局只需在字体就绪后刷新一次，用模块级标记避免每个调用方重复绑定。
let fontsRefreshBound = false
function refreshAfterFonts() {
  if (fontsRefreshBound) return
  if (typeof document === "undefined" || !document.fonts?.ready) return
  fontsRefreshBound = true
  document.fonts.ready.then(() => ScrollTrigger.refresh()).catch(() => {})
}

export interface ScrollRevealOptions {
  /** 触发位置：trigger 顶部到达视口该处时进场。默认 "top 88%"。 */
  start?: string
  /** 进场前的下移距离（px）。默认 16。 */
  y?: number
  /** 单元素进场时长（秒）。默认 0.5。 */
  duration?: number
  /** 同批进入视口元素的错落间隔（秒）。默认 0.08。 */
  stagger?: number
  /** 进场元素选择器。默认 "[data-reveal]"。 */
  selector?: string
}

/**
 * 在 scope 容器内，对匹配 selector 的元素做「滚动进入视口才播放」的进场动画，
 * 同一批进入视口的元素自动错落（ScrollTrigger.batch + stagger）。
 *
 * 设计取舍：
 * - **SSR 安全**：仅客户端在 layout 阶段隐藏元素，首屏 HTML 保持可见。
 * - **尊重 prefers-reduced-motion**：用户要求减少动态时不隐藏、不动画（gsap.matchMedia）。
 * - **异步列表**：把数据状态放进 deps（如 [items.length]），数据到达后重建，纳入新卡片。
 * - **清理**：gsap.context 收集本作用域内的动画 / matchMedia / ScrollTrigger，卸载时整体 revert。
 */
export function useScrollReveal(
  scopeRef: React.RefObject<HTMLElement | null>,
  deps: React.DependencyList = [],
  options: ScrollRevealOptions = {},
) {
  const {
    start = "top 88%",
    y = 16,
    duration = 0.5,
    stagger = 0.08,
    selector = "[data-reveal]",
  } = options

  useIsomorphicLayoutEffect(() => {
    const scope = scopeRef.current
    if (!scope) return

    gsap.registerPlugin(ScrollTrigger)

    const ctx = gsap.context(() => {
      const mm = gsap.matchMedia()
      // 仅在用户未要求「减少动态」时启用进场动画；reduce 分支留空 = 元素保持可见。
      mm.add("(prefers-reduced-motion: no-preference)", () => {
        const items = gsap.utils.toArray<HTMLElement>(
          scope.querySelectorAll(selector),
        )
        if (!items.length) return
        // 在 paint 前同步隐藏，避免「先可见后隐藏」的闪烁。
        gsap.set(items, { autoAlpha: 0, y })
        ScrollTrigger.batch(items, {
          start,
          once: true, // 进场只播一次，到位后自动 kill 该 trigger
          onEnter: (batch) =>
            gsap.to(batch, {
              autoAlpha: 1,
              y: 0,
              duration,
              ease: "power2.out",
              stagger,
              overwrite: true,
            }),
        })
      })
    }, scope)

    refreshAfterFonts()

    return () => ctx.revert()
  }, deps)
}
