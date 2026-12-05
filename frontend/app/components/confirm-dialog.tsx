import * as React from "react"
import { Dialog as DialogPrimitive } from "radix-ui"
import { TriangleAlertIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { cn } from "~/lib/utils"

// 全局 confirm 对话框 —— 替代浏览器原生 window.confirm。
// 通过 useConfirm() 拿到 confirm(opts) → Promise<boolean>。

type Tone = "default" | "destructive"

export type ConfirmOptions = {
  title: React.ReactNode
  description?: React.ReactNode
  confirmText?: string
  cancelText?: string
  tone?: Tone
}

type Pending = ConfirmOptions & { resolve: (v: boolean) => void }

type ConfirmContextValue = (opts: ConfirmOptions) => Promise<boolean>

const ConfirmContext = React.createContext<ConfirmContextValue | null>(null)

export function ConfirmProvider({ children }: { children: React.ReactNode }) {
  const [pending, setPending] = React.useState<Pending | null>(null)

  const confirm = React.useCallback<ConfirmContextValue>((opts) => {
    return new Promise((resolve) => {
      setPending({ ...opts, resolve })
    })
  }, [])

  const close = (value: boolean) => {
    if (!pending) return
    pending.resolve(value)
    setPending(null)
  }

  const tone: Tone = pending?.tone ?? "default"
  const open = pending !== null

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <DialogPrimitive.Root
        open={open}
        onOpenChange={(o) => {
          if (!o) close(false)
        }}
      >
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0" />
          <DialogPrimitive.Content
            className={cn(
              "fixed top-1/2 left-1/2 z-50 w-[min(calc(100%-2rem),420px)] -translate-x-1/2 -translate-y-1/2",
              "rounded-2xl border bg-background p-5 shadow-[0_8px_32px_-12px_rgba(0,0,0,0.3),0_2px_8px_-3px_rgba(0,0,0,0.05)]",
              "data-[state=open]:animate-in data-[state=closed]:animate-out",
              "data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0",
              "data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95",
              "duration-150",
            )}
          >
            <div className="flex items-start gap-3">
              {tone === "destructive" && (
                <span className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-full bg-destructive/10 text-destructive">
                  <TriangleAlertIcon className="size-4" />
                </span>
              )}
              <div className="flex-1 min-w-0">
                <DialogPrimitive.Title className="text-base font-medium tracking-tight text-balance">
                  {pending?.title}
                </DialogPrimitive.Title>
                {pending?.description && (
                  <DialogPrimitive.Description className="mt-1.5 text-sm text-muted-foreground text-pretty">
                    {pending.description}
                  </DialogPrimitive.Description>
                )}
              </div>
            </div>
            <div className="mt-5 flex justify-end gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => close(false)}
              >
                {pending?.cancelText ?? "取消"}
              </Button>
              <Button
                type="button"
                size="sm"
                variant={tone === "destructive" ? "destructive" : "default"}
                onClick={() => close(true)}
                autoFocus
              >
                {pending?.confirmText ??
                  (tone === "destructive" ? "删除" : "确定")}
              </Button>
            </div>
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>
    </ConfirmContext.Provider>
  )
}

export function useConfirm(): ConfirmContextValue {
  const ctx = React.useContext(ConfirmContext)
  if (!ctx) {
    throw new Error("useConfirm must be used within <ConfirmProvider>")
  }
  return ctx
}
