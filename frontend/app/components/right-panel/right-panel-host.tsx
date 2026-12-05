import * as React from "react"
import { GripVerticalIcon, XIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { ScrollArea } from "~/components/ui/scroll-area"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { cn } from "~/lib/utils"

const DEFAULT_WIDTH = 480
const MIN_WIDTH = 320
const MAX_FRACTION = 0.7
const STORAGE_KEY = "right-panel:width"

function readStoredWidth(): number {
  if (typeof window === "undefined") return DEFAULT_WIDTH
  const v = window.localStorage.getItem(STORAGE_KEY)
  if (!v) return DEFAULT_WIDTH
  const n = Number(v)
  return Number.isFinite(n) && n >= MIN_WIDTH ? n : DEFAULT_WIDTH
}

/**
 * RightPanelHost 的视觉形态。
 *
 * - **framed**（默认，给 admin 后台用）：aside 走 `bg-canvas` 灰底，白卡左边贴齐
 *   aside 边界、上/右/下留 8px 灰条；与 SidebarInset 那种"白卡浮在灰底上"的语言一致。
 * - **floating**（用户端 mall 用）：圆角白卡，上 / 右 / 下与窗口边缘留出和 mall 主面板一致的外边距
 *   （与左边主面板之间的间距由主面板的右外边距留出），无描边。
 */
export type RightPanelHostVariant = "framed" | "floating"

export function RightPanelHost({
  variant = "framed",
}: {
  variant?: RightPanelHostVariant
} = {}) {
  const { isOpen, title, content, close, setFooterNode } = useRightPanel()
  const [width, setWidth] = React.useState<number>(DEFAULT_WIDTH)
  const draggingRef = React.useRef(false)
  const asideRef = React.useRef<HTMLElement | null>(null)

  React.useEffect(() => {
    setWidth(readStoredWidth())
  }, [])

  // 关闭面板时，若焦点还停在面板内（关闭按钮、表单控件…），
  // 把焦点先撤出，避免 aria-hidden / inert 应用到"含焦点元素"被浏览器警告。
  React.useEffect(() => {
    if (isOpen) return
    const el = asideRef.current
    if (!el) return
    const active = document.activeElement as HTMLElement | null
    if (active && el.contains(active)) {
      active.blur()
    }
  }, [isOpen])

  React.useEffect(() => {
    if (typeof window === "undefined") return
    window.localStorage.setItem(STORAGE_KEY, String(width))
  }, [width])

  // 把当前面板的"占用宽度"写到根 CSS 变量上，方便页面里的
  // 底部 sticky 栏 / 浮窗用 calc(... - var(--right-panel-width)) 让位
  React.useEffect(() => {
    if (typeof document === "undefined") return
    const root = document.documentElement
    const occupied = isOpen ? width : 0
    root.style.setProperty("--right-panel-width", `${occupied}px`)
    return () => {
      root.style.setProperty("--right-panel-width", "0px")
    }
  }, [isOpen, width])

  const onPointerDown = React.useCallback((e: React.PointerEvent) => {
    e.preventDefault()
    draggingRef.current = true
    const target = e.currentTarget as HTMLElement
    target.setPointerCapture(e.pointerId)
    document.body.style.cursor = "col-resize"
    document.body.style.userSelect = "none"
  }, [])

  const onPointerMove = React.useCallback((e: React.PointerEvent) => {
    if (!draggingRef.current) return
    const max = Math.floor(window.innerWidth * MAX_FRACTION)
    const next = Math.min(Math.max(window.innerWidth - e.clientX, MIN_WIDTH), max)
    setWidth(next)
  }, [])

  const endDrag = React.useCallback((e: React.PointerEvent) => {
    if (!draggingRef.current) return
    draggingRef.current = false
    const target = e.currentTarget as HTMLElement
    if (target.hasPointerCapture(e.pointerId))
      target.releasePointerCapture(e.pointerId)
    document.body.style.cursor = ""
    document.body.style.userSelect = ""
  }, [])

  const hasContent = title !== null || content !== null
  const shouldRender = isOpen || hasContent

  return (
    <aside
      ref={asideRef}
      // 用原生 inert 替代 aria-hidden：
      //   - inert 同时屏蔽焦点 + AT，避免"祖先 aria-hidden 但后代仍有焦点"的告警
      //   - 仅在关闭时启用，开启时移除以便键盘可达
      {...(!isOpen ? { inert: true } : {})}
      style={{ width: isOpen ? width : 0 }}
      className={cn(
        "t-resize relative shrink-0 overflow-hidden max-w-full",
        // 高度：
        //   - framed（admin）：直接铺满视口（h-svh）
        //   - floating（mall）：跟随父级 flex row（上半 row = 视口高度 - 底部红条），
        //     此时禁用 h-svh，否则会越过 row 边界把下方红条压住、看起来"被拉长"。
        // 二者都用 min-h-0 让内层 flex-1 / ScrollArea 的滚动计算成立。
        variant === "framed" ? "h-svh max-h-svh" : "h-full min-h-0",
        // 提高层级到 z-30：避免被左侧 SidebarInset 的 shadow / 圆角堆叠上下文遮住手柄
        "z-30",
        // framed（管理后台）：跟随系统主题
        //   light → #fafafa（与左侧白色 SidebarInset 形成轻微灰底差）
        //   dark  → #171717（与左侧深色 SidebarInset 形成黑底差）
        // floating（用户端）：透明——让网页（含 appearance 主题图）背景透出来
        variant === "framed" && "bg-[#fafafa] dark:bg-[#171717]",
        // 移动端：打开时占满整屏宽，关闭仍保持 0
        isOpen && "max-md:!w-full",
        !isOpen && "pointer-events-none",
        draggingRef.current && "!transition-none",
      )}
    >
      {shouldRender && (
        <>
          <div
            role="separator"
            aria-orientation="vertical"
            aria-label="调整面板宽度"
            onPointerDown={onPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={endDrag}
            onPointerCancel={endDrag}
            className="group/handle absolute top-0 left-0 z-50 hidden h-full w-px cursor-col-resize items-center justify-center after:absolute after:inset-y-0 after:left-1/2 after:w-3 after:-translate-x-1/2 md:flex"
          >
            <div className="z-50 flex h-4 w-3 items-center justify-center rounded-sm border bg-border transition-colors group-hover/handle:bg-primary/50">
              <GripVerticalIcon className="size-2.5" />
            </div>
          </div>
          <div
            style={{ width }}
            className={cn(
              // min-h-0 让 flex 子项允许收缩到比内容更小，否则 overflow 不会触发
              "t-panel-slide flex h-full min-h-0 max-w-full flex-col overflow-hidden",
              // framed：上/右/下 8px，左侧贴齐 aside（白卡贴 SidebarInset 边沿）
              // floating：上 / 右 / 下留出与 mall 主面板相同的外边距（左侧间距由主面板的右外边距提供）
              variant === "framed" ? "py-2 pr-2" : "py-[0.6vw] pr-[0.6vw]",
              // 移动端：占满父容器、彻底取消边距
              "max-md:!w-full max-md:p-0",
            )}
            data-open={isOpen ? "true" : "false"}
          >
            {/* 内层卡片回到白底（bg-background），rounded-xl 与左侧主面板一致；
                由于外层 aside 是灰底，p-2 间隙会让这块白卡"浮"在灰底上，圆角清晰可见；
                不加 border / shadow，靠纯色对比即可形成层次。 */}
            <div className="bg-background relative flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl">
              <header className="flex h-(--header-height) shrink-0 items-center justify-between gap-2 border-b px-4 lg:px-6">
                <h2 className="truncate text-base font-medium">{title}</h2>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  onClick={close}
                  aria-label="关闭面板"
                >
                  <XIcon />
                </Button>
              </header>
              {/* min-h-0 是 flex-1 在 flex-col 里能滚动的必备条件 */}
              <ScrollArea className="min-h-0 flex-1">
                <div className="p-4">{content}</div>
              </ScrollArea>
              <div
                ref={setFooterNode}
                className="flex shrink-0 items-center justify-end gap-2 border-t px-4 py-3 empty:hidden"
              />
            </div>
          </div>
        </>
      )}
    </aside>
  )
}
