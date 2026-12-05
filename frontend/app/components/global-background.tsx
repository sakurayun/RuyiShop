import * as React from "react"
import { useQuery } from "@tanstack/react-query"

import { systemSettingApi } from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"

/**
 * 全局背景轮播：单一真相在 <BackgroundCarouselProvider />（挂在 root 顶层）。
 *
 * 渲染消费者：
 *   - <GlobalBackground />      ：PublicShell 底层视觉，crossfade 双层 layer。
 *   - <BackgroundCarouselDock /> ：路由页面（/home）放置的"翻页 + 进度条"操作条。
 *
 * 为什么把状态拎出来：
 *   - Dock 与背景必须严格同步（同一索引 / 同一进度），否则用户点 → 视觉不动 = bug。
 *   - 自动轮播节奏 + 用户主动翻页 + 进度条三件事在同一个状态机里更不容易错。
 *   - 无消费者时（urls<2 或 reduced-motion）provider 不开 RAF / Timer，零成本。
 */

type Ctx = {
  /** 已解析为可直接 GET 的图片 URL 列表（已过滤空值） */
  urls: string[]
  /** 当前正在前景显示的 layer：0 或 1 */
  activeLayer: 0 | 1
  /** layer 0 当前承载的 url 索引 */
  aIdx: number
  /** layer 1 当前承载的 url 索引 */
  bIdx: number
  /** 当前显示图片在图集里的索引（= activeLayer === 0 ? aIdx : bIdx） */
  currentIdx: number
  /** 距离下一次自动切换的进度，0..1 */
  progress: number
  /** 单张图保持显示的毫秒数 */
  intervalMs: number
  /** crossfade 毫秒数 */
  transitionMs: number
  /** 上一张：立即触发 crossfade，并重置进度 */
  prev: () => void
  /** 下一张 */
  next: () => void
}

const Context = React.createContext<Ctx | null>(null)

export function useBackgroundCarousel(): Ctx | null {
  return React.useContext(Context)
}

export function BackgroundCarouselProvider({
  children,
}: {
  children: React.ReactNode
}) {
  const { data: cfg } = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })

  // 从配置解析出可直接消费的图集（按 hero.mode 决定是否生效）。
  const urls = React.useMemo(() => {
    // 配置加载失败或旧接口缺少 hero 时使用默认背景，不阻断登录页。
    if (cfg?.hero?.mode !== "image") return [] as string[]
    const list = cfg.hero.image_urls?.length
      ? cfg.hero.image_urls
      : cfg.hero.image_url
        ? [cfg.hero.image_url]
        : []
    return list
      .map((u) => resolveFileUrl(u) || "")
      .filter((u): u is string => Boolean(u))
  }, [cfg])

  const intervalMs = Math.max(1500, cfg?.hero?.carousel_interval_ms ?? 6000)
  const transitionMs = Math.max(100, cfg?.hero?.carousel_transition_ms ?? 1200)

  // 单一 reducer 管理 (activeLayer, aIdx, bIdx, version)。
  // version 在每次 go() 后自增，作为 RAF 副作用"看到一次切换就重置 startedAt"的触发信号。
  // 用 reducer 是为了避免之前 setActiveLayer / setBIdx 混用直值 + 函数式更新导致的并发读旧值问题——
  // 现在 goRef 闭包只读 reducer 的最新 state（通过 stateRef），dispatch 单次原子更新。
  type CarouselState = {
    activeLayer: 0 | 1
    aIdx: number
    bIdx: number
    version: number
  }
  const [state, dispatch] = React.useReducer(
    (
      s: CarouselState,
      a:
        | { type: "go"; dir: 1 | -1; total: number }
        | { type: "reset"; total: number },
    ): CarouselState => {
      if (a.type === "reset") {
        return {
          activeLayer: 0,
          aIdx: 0,
          bIdx: a.total > 1 ? 1 : 0,
          version: s.version + 1,
        }
      }
      if (a.total < 2) return s
      const cur = s.activeLayer === 0 ? s.aIdx : s.bIdx
      const nextIdx = (cur + a.dir + a.total) % a.total
      return s.activeLayer === 0
        ? {
            activeLayer: 1,
            aIdx: s.aIdx,
            bIdx: nextIdx,
            version: s.version + 1,
          }
        : {
            activeLayer: 0,
            aIdx: nextIdx,
            bIdx: s.bIdx,
            version: s.version + 1,
          }
    },
    { activeLayer: 0, aIdx: 0, bIdx: 0, version: 0 },
  )
  const { activeLayer, aIdx, bIdx, version } = state

  const [progress, setProgress] = React.useState(0)

  // 计时基准：每次 version 变化（= 切换发生）后由副作用重置；RAF 持续推进 progress。
  const startedAtRef = React.useRef<number>(
    typeof performance !== "undefined" ? performance.now() : 0,
  )

  const urlsKey = urls.join("|")

  // urls 变化：重置 reducer 到首张。version 自增让计时副作用接住。
  React.useEffect(() => {
    dispatch({ type: "reset", total: urls.length })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [urlsKey])

  // 任何切换（自动 / 手动 / urls 重置）都会让 version 跳一次：
  // 这里同步把 startedAt 拨回当下并把 progress 归零。RAF 闭包读 ref 拿到新基准。
  React.useEffect(() => {
    startedAtRef.current =
      typeof performance !== "undefined" ? performance.now() : 0
    setProgress(0)
  }, [version])

  const prev = React.useCallback(
    () => dispatch({ type: "go", dir: -1, total: urls.length }),
    [urls.length],
  )
  const next = React.useCallback(
    () => dispatch({ type: "go", dir: 1, total: urls.length }),
    [urls.length],
  )

  // 主循环：reduced-motion 下停摆并固定 progress=0；标签页隐藏时暂停推进。
  // 自动切到下一张 = dispatch({ type:'go', dir:1 })，与手动按钮走同一条路径，
  // 避免两套切换路径互相不知道对方改了 startedAt 而出现进度条不更新。
  React.useEffect(() => {
    if (urls.length < 2) {
      setProgress(0)
      return
    }
    const reduced =
      typeof window !== "undefined" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches
    if (reduced) return

    let raf = 0
    let cancelled = false
    const loop = (now: number) => {
      if (cancelled) return
      if (document.hidden) {
        // 隐藏：把基准随当前时间往前移，避免回到前台时一次性补帧。
        startedAtRef.current = now
      } else {
        const elapsed = now - startedAtRef.current
        const p = Math.min(1, elapsed / intervalMs)
        setProgress(p)
        if (elapsed >= intervalMs) {
          dispatch({ type: "go", dir: 1, total: urls.length })
          // 不在此处改 startedAt：交给 [version] 那个 effect 统一 reset，唯一来源。
        }
      }
      raf = requestAnimationFrame(loop)
    }
    raf = requestAnimationFrame(loop)
    return () => {
      cancelled = true
      cancelAnimationFrame(raf)
    }
  }, [urlsKey, intervalMs, urls.length])

  const value: Ctx = {
    urls,
    activeLayer,
    aIdx,
    bIdx,
    currentIdx: activeLayer === 0 ? aIdx : bIdx,
    progress,
    intervalMs,
    transitionMs,
    prev,
    next,
  }

  return <Context.Provider value={value}>{children}</Context.Provider>
}

/**
 * GlobalBackground 全局背景视觉层。
 * 仅当 hero.mode = image 且 ≥ 1 张图时挂载；其余情况不渲染（PublicShell 自身的
 * 品牌色 + --hero-bg-image fallback 兜底）。
 */
export function GlobalBackground() {
  const ctx = useBackgroundCarousel()
  if (!ctx || ctx.urls.length === 0) return null
  const { urls, activeLayer, aIdx, bIdx, transitionMs } = ctx

  const layerStyle = (idx: number, isActive: boolean): React.CSSProperties => ({
    backgroundImage: `url("${urls[idx]}")`,
    backgroundSize: "cover",
    backgroundPosition: "center",
    opacity: isActive ? 1 : 0,
    transition: `opacity ${transitionMs}ms cubic-bezier(0.22, 1, 0.36, 1)`,
    willChange: "opacity",
  })

  return (
    <>
      {/* 预加载所有图：浏览器在切换前完成解码，避免首切黑闪。 */}
      <div aria-hidden style={{ display: "none" }}>
        {urls.map((u) => (
          <img key={u} src={u} alt="" decoding="async" />
        ))}
      </div>
      <div
        aria-hidden
        className="pointer-events-none absolute inset-0 -z-10 overflow-hidden"
      >
        <div
          className="global-bg-layer absolute inset-0"
          style={layerStyle(aIdx, activeLayer === 0)}
        />
        <div
          className="global-bg-layer absolute inset-0"
          style={layerStyle(bIdx, activeLayer === 1)}
        />
        <div className="global-bg-dark-veil pointer-events-none absolute inset-0" />
      </div>
    </>
  )
}

/**
 * 翻页 + 进度条操作条。仅在 ≥ 2 张图时渲染，否则隐身（不占空间）。
 *
 * 视觉规则（make-interfaces-feel-better）：
 *   - 箭头 hit area 36×36，hover 微亮 + 轻位移，按下 scale(0.94)。
 *   - 进度条整段长度按 currentIdx / urls.length 跳台阶，再叠 progress 在当前段内
 *     线性填充——视觉上"长条进度"既能看到大局也能看到本张剩余时间。
 *   - 用 will-change: transform 做硬件加速，减少 main-thread layout。
 */
export function BackgroundCarouselDock({
  className,
  tone = "neutral",
}: {
  className?: string
  /**
   * 配色方案：
   *  - "neutral"：箭头 / 进度条用 foreground 中性灰，适合白底 / 卡片内嵌。
   *  - "brand"  ：箭头 / 填充用后端可配置的 --brand-primary，适合浮在多彩背景图上。
   */
  tone?: "neutral" | "brand"
}) {
  const ctx = useBackgroundCarousel()
  if (!ctx || ctx.urls.length < 2) return null
  const { urls, currentIdx, progress, prev, next } = ctx

  const total = urls.length
  // 段长 = 1/total；当前段填充 progress。
  const overall = (currentIdx + progress) / total

  // brand：所有可见笔触统一走 --brand-primary，与全站品牌主色保持一致。
  const isBrand = tone === "brand"
  const btnClass = isBrand
    ? "carousel-dock-btn inline-flex size-9 items-center justify-center rounded-full text-[var(--brand-primary)] transition-[color,transform,background-color] duration-150 hover:bg-[var(--brand-primary)]/10 active:scale-[0.94]"
    : "carousel-dock-btn inline-flex size-9 items-center justify-center rounded-full text-foreground/70 transition-[color,transform,background-color] duration-150 hover:text-foreground hover:bg-foreground/5 active:scale-[0.94]"
  const trackClass = isBrand
    ? "carousel-dock-track relative h-[3px] flex-1 overflow-hidden rounded-full bg-[var(--brand-primary)]/15"
    : "carousel-dock-track relative h-[3px] flex-1 overflow-hidden rounded-full bg-foreground/15"
  const fillClass = isBrand
    ? "carousel-dock-fill absolute inset-y-0 left-0 rounded-full bg-[var(--brand-primary)]"
    : "carousel-dock-fill absolute inset-y-0 left-0 rounded-full bg-foreground"

  return (
    <div
      className={
        "carousel-dock flex items-center gap-4 select-none " + (className ?? "")
      }
      role="group"
      aria-label="背景图翻页"
    >
      <button
        type="button"
        onClick={prev}
        aria-label="上一张背景图"
        className={btnClass}
      >
        <svg
          xmlns="http://www.w3.org/2000/svg"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.6"
          strokeLinecap="round"
          strokeLinejoin="round"
          className="size-5"
          aria-hidden
        >
          <path d="M15 6l-6 6 6 6" />
        </svg>
      </button>

      <div
        className={trackClass}
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={total}
        aria-valuenow={currentIdx + 1}
        aria-valuetext={`第 ${currentIdx + 1} / ${total} 张`}
      >
        <div
          className={fillClass}
          style={{
            width: `${Math.max(0, Math.min(1, overall)) * 100}%`,
            // progress 部分用 60ms linear 收尾，让 RAF 推进看起来更连续；
            // 跨段的"突跳"由 prev/next 触发，仍走相同的过渡，视觉上自然。
            transition: "width 60ms linear",
            willChange: "width",
          }}
        />
      </div>

      <button
        type="button"
        onClick={next}
        aria-label="下一张背景图"
        className={btnClass}
      >
        <svg
          xmlns="http://www.w3.org/2000/svg"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.6"
          strokeLinecap="round"
          strokeLinejoin="round"
          className="size-5"
          aria-hidden
        >
          <path d="M9 6l6 6-6 6" />
        </svg>
      </button>
    </div>
  )
}
