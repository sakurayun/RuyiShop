import * as React from "react"
import { PrefetchPageLinks, useLocation, useNavigation } from "react-router"

/**
 * 页面跳转的「快」与「有反馈」。
 *
 * 背景：路由按页面拆成独立的 JS chunk，点击跳转时 react-router 要先把目标页的 chunk
 * 下载完才切换页面（数据本身是进页面后再用 useQuery 取的，不阻塞跳转）。chunk 大、
 * 网络慢时，用户点了之后界面纹丝不动，像是「要等数据加载完才跳」。
 *
 * 这里做三件事：
 *   1. 意图预加载：鼠标移到 / 手指按下 / 键盘聚焦到站内链接时，就开始下载目标页代码，
 *      等真正点下去通常已经下载好了。
 *   2. 空闲预加载：页面稳定后，把当前页面上能看到的站内链接也预热一遍（省流量模式跳过）。
 *   3. 顶部进度条：仍需等待时立刻给出反馈，而不是「点了没反应」。
 */
export function NavigationFeedback() {
  return (
    <>
      <NavigationProgress />
      <RoutePrefetcher />
    </>
  )
}

/** 同时挂载的预加载页面上限；只影响 <link rel="modulepreload"> 的数量，浏览器自带去重。 */
const MAX_PREFETCH = 40

function internalPath(a: HTMLAnchorElement): string | null {
  if (a.target && a.target !== "_self") return null
  if (a.hasAttribute("download")) return null
  let url: URL
  try {
    url = new URL(a.href, window.location.href)
  } catch {
    return null
  }
  if (url.origin !== window.location.origin) return null
  // 后端接口、文件下载不是前端路由。
  if (/^\/(api|swagger|files|ws)(\/|$)/.test(url.pathname)) return null
  return url.pathname
}

function saveData(): boolean {
  const c = (
    navigator as Navigator & {
      connection?: { saveData?: boolean; effectiveType?: string }
    }
  ).connection
  return !!c && (c.saveData === true || /(^|-)2g$/.test(c.effectiveType ?? ""))
}

function RoutePrefetcher() {
  const [pages, setPages] = React.useState<string[]>([])
  const { pathname } = useLocation()
  const navigation = useNavigation()

  const add = React.useCallback((paths: string[]) => {
    setPages((prev) => {
      const fresh = paths.filter(
        (p) => p !== window.location.pathname && !prev.includes(p)
      )
      if (fresh.length === 0) return prev
      return [...prev, ...fresh].slice(-MAX_PREFETCH)
    })
  }, [])

  // 1. 意图预加载（事件委托，覆盖全站所有 <Link> / <a>）。
  React.useEffect(() => {
    const onIntent = (e: Event) => {
      const a = (e.target as Element | null)?.closest?.("a[href]")
      if (!(a instanceof HTMLAnchorElement)) return
      const p = internalPath(a)
      if (p) add([p])
    }
    document.addEventListener("pointerover", onIntent, { passive: true })
    document.addEventListener("touchstart", onIntent, { passive: true })
    document.addEventListener("focusin", onIntent)
    return () => {
      document.removeEventListener("pointerover", onIntent)
      document.removeEventListener("touchstart", onIntent)
      document.removeEventListener("focusin", onIntent)
    }
  }, [add])

  // 2. 空闲预加载：当前页的站内链接（侧栏菜单、商品卡片等）。
  React.useEffect(() => {
    if (navigation.state !== "idle" || saveData()) return
    const run = () => {
      const seen = new Set<string>()
      for (const a of Array.from(document.querySelectorAll("a[href]"))) {
        const p = internalPath(a as HTMLAnchorElement)
        if (p) seen.add(p)
        if (seen.size >= MAX_PREFETCH) break
      }
      add(Array.from(seen))
    }
    const w = window as Window & {
      requestIdleCallback?: (cb: () => void, o?: { timeout: number }) => number
      cancelIdleCallback?: (id: number) => void
    }
    // 给当前页先把自己的数据请求发出去，再用空闲时间预热。
    const t = window.setTimeout(() => {
      if (w.requestIdleCallback) w.requestIdleCallback(run, { timeout: 3000 })
      else run()
    }, 1500)
    return () => window.clearTimeout(t)
  }, [pathname, navigation.state, add])

  return (
    <>
      {pages.map((p) => (
        <PrefetchPageLinks key={p} page={p} />
      ))}
    </>
  )
}

/** 顶部细进度条：跳转等待超过 80ms 才出现，避免已缓存时一闪而过。 */
function NavigationProgress() {
  const navigation = useNavigation()
  const busy = navigation.state !== "idle"
  const [visible, setVisible] = React.useState(false)
  React.useEffect(() => {
    if (!busy) {
      setVisible(false)
      return
    }
    const t = window.setTimeout(() => setVisible(true), 80)
    return () => window.clearTimeout(t)
  }, [busy])
  if (!visible) return null
  return (
    <div
      role="progressbar"
      aria-label="页面加载中"
      aria-busy="true"
      className="pointer-events-none fixed inset-x-0 top-0 z-[100] h-0.5 overflow-hidden"
    >
      <div className="nav-progress-bar h-full w-1/3 rounded-full bg-primary" />
    </div>
  )
}
