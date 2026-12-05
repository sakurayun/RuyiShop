import * as React from "react"
import { useLocation } from "react-router"

type OpenConfig = {
  title: React.ReactNode
  content: React.ReactNode
  /** 用于区分当前展示的是哪一种业务面板（如 "cart" / "orders"），
   *  让顶栏多个触发按钮可以分别判断各自的高亮态。 */
  kind?: string
}

type RightPanelContextValue = {
  isOpen: boolean
  title: React.ReactNode
  content: React.ReactNode
  /** 当前打开的业务面板标识；未打开或未指定时为 null。 */
  kind: string | null
  open: (cfg: OpenConfig) => void
  close: () => void
  footerNode: HTMLElement | null
  setFooterNode: (n: HTMLElement | null) => void
}

const RightPanelContext = React.createContext<RightPanelContextValue | null>(
  null,
)

export function RightPanelProvider({
  children,
  closeOnRouteChange = true,
}: {
  children: React.ReactNode
  /** 路由切换时是否自动关闭面板。默认 true（owner 后台行为）。
   *  商城下购物车面板需要在用户点击商品卡片跳转详情后保持打开，传 false。 */
  closeOnRouteChange?: boolean
}) {
  const [isOpen, setIsOpen] = React.useState(false)
  const [title, setTitle] = React.useState<React.ReactNode>(null)
  const [content, setContent] = React.useState<React.ReactNode>(null)
  const [kind, setKind] = React.useState<string | null>(null)
  const [footerNode, setFooterNode] = React.useState<HTMLElement | null>(null)

  const open = React.useCallback((cfg: OpenConfig) => {
    setTitle(cfg.title)
    setContent(cfg.content)
    setKind(cfg.kind ?? null)
    setIsOpen(true)
  }, [])

  const close = React.useCallback(() => {
    setIsOpen(false)
  }, [])

  // Close on route change so a stale form from page A doesn't bleed into page B.
  const { pathname } = useLocation()
  const firstRender = React.useRef(true)
  React.useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false
      return
    }
    if (closeOnRouteChange) setIsOpen(false)
  }, [pathname, closeOnRouteChange])

  // After the close transition we can drop content to free memory.
  React.useEffect(() => {
    if (!isOpen) {
      const id = window.setTimeout(() => {
        setContent(null)
        setTitle(null)
        setKind(null)
      }, 400)
      return () => window.clearTimeout(id)
    }
  }, [isOpen])

  const value = React.useMemo<RightPanelContextValue>(
    () => ({
      isOpen,
      title,
      content,
      kind,
      open,
      close,
      footerNode,
      setFooterNode,
    }),
    [isOpen, title, content, kind, open, close, footerNode],
  )

  return (
    <RightPanelContext.Provider value={value}>
      {children}
    </RightPanelContext.Provider>
  )
}

export function useRightPanel(): RightPanelContextValue {
  const ctx = React.useContext(RightPanelContext)
  if (!ctx) {
    throw new Error("useRightPanel must be used within RightPanelProvider")
  }
  return ctx
}
