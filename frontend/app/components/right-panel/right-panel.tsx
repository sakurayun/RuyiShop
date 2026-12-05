import * as React from "react"
import { createPortal } from "react-dom"
import { Slot } from "radix-ui"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { XIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { ScrollArea } from "~/components/ui/scroll-area"
import { Separator } from "~/components/ui/separator"
import { cn } from "~/lib/utils"

type RightPanelProps = {
  title: React.ReactNode
  onClose: () => void
  children?: React.ReactNode
  className?: string
}

type PanelContextValue = {
  open: boolean
  setOpen: (open: boolean) => void
  titleNode: HTMLSpanElement | null
  bodyNode: HTMLDivElement | null
}

const PanelContext = React.createContext<PanelContextValue | null>(null)

function usePanelContext() {
  const context = React.useContext(PanelContext)
  if (!context) throw new Error("Panel components require Panel")
  return context
}

/** 将页面内受控表单挂到现有右侧卡片，保留原上下文与实时状态。 */
export function Panel({
  open,
  onOpenChange,
  children,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  children: React.ReactNode
}) {
  const panel = useRightPanel()
  const id = React.useId()
  const kind = `page-panel-${id}`
  const [titleNode, setTitleNode] = React.useState<HTMLSpanElement | null>(null)
  const [bodyNode, setBodyNode] = React.useState<HTMLDivElement | null>(null)
  const latest = React.useRef({ panel, onOpenChange })
  latest.current = { panel, onOpenChange }
  const claimed = React.useRef(false)
  const openPanel = panel.open

  React.useEffect(() => {
    if (!open) return
    claimed.current = false
    openPanel({
      kind,
      title: <span ref={setTitleNode} />,
      content: <div ref={setBodyNode} className="min-w-0" />,
    })
    return () => {
      if (latest.current.panel.kind === kind) latest.current.panel.close()
      claimed.current = false
    }
  }, [open, kind, openPanel])

  React.useEffect(() => {
    if (!open) return
    if (panel.kind === kind && panel.isOpen) {
      claimed.current = true
    } else if (claimed.current) {
      // 顶部关闭、路由变化或另一面板替换，都同步到页面的受控状态。
      claimed.current = false
      latest.current.onOpenChange(false)
    }
  }, [open, kind, panel.kind, panel.isOpen])

  return (
    <PanelContext.Provider
      value={{ open, setOpen: onOpenChange, titleNode, bodyNode }}
    >
      {children}
    </PanelContext.Provider>
  )
}

export function PanelContent({
  children,
  className,
  ...props
}: React.ComponentProps<"div">) {
  const { open, setOpen, bodyNode } = usePanelContext()
  if (!open || !bodyNode) return null
  return createPortal(
    <div
      {...props}
      data-slot="right-panel-content"
      className={cn("flex min-w-0 flex-col", className)}
      onKeyDown={(event) => {
        props.onKeyDown?.(event)
        if (event.key === "Escape" && !event.defaultPrevented) {
          event.preventDefault()
          setOpen(false)
        }
      }}
    >
      {children}
    </div>,
    bodyNode
  )
}

export function PanelTitle({
  children,
  className,
}: React.ComponentProps<"span">) {
  const { titleNode } = usePanelContext()
  return titleNode
    ? createPortal(<span className={className}>{children}</span>, titleNode)
    : null
}

export function PanelHeader({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("flex flex-col gap-1.5 px-2 pb-4", className)}
      {...props}
    />
  )
}

export function PanelDescription({
  className,
  ...props
}: React.ComponentProps<"p">) {
  return (
    <p className={cn("text-sm text-muted-foreground", className)} {...props} />
  )
}

export function PanelFooter({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("mt-auto flex flex-col gap-2 p-4", className)}
      {...props}
    />
  )
}

export function PanelTrigger({
  asChild,
  ...props
}: React.ComponentProps<"button"> & { asChild?: boolean }) {
  const { open, setOpen } = usePanelContext()
  const Component = asChild ? Slot.Root : "button"
  return (
    <Component
      type="button"
      {...props}
      aria-expanded={open}
      onClick={(event) => {
        props.onClick?.(event)
        if (!event.defaultPrevented) setOpen(true)
      }}
    />
  )
}

export function PanelClose({
  asChild,
  ...props
}: React.ComponentProps<"button"> & { asChild?: boolean }) {
  const { setOpen } = usePanelContext()
  const Component = asChild ? Slot.Root : "button"
  return (
    <Component
      type="button"
      {...props}
      onClick={(event) => {
        props.onClick?.(event)
        if (!event.defaultPrevented) setOpen(false)
      }}
    />
  )
}

export function RightPanel({
  title,
  onClose,
  children,
  className,
}: RightPanelProps) {
  return (
    <div className={cn("flex h-full flex-col bg-background", className)}>
      <header className="flex items-center justify-between gap-2 px-4 py-3">
        <h2 className="truncate text-sm font-semibold">{title}</h2>
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={onClose}
          aria-label="关闭面板"
        >
          <XIcon />
        </Button>
      </header>
      <Separator />
      <ScrollArea className="flex-1">
        <div className="p-4">{children}</div>
      </ScrollArea>
    </div>
  )
}
