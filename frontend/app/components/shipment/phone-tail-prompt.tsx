import * as React from "react"
import { Dialog as DialogPrimitive } from "radix-ui"
import { PackageSearchIcon, XIcon } from "lucide-react"

import { cn } from "~/lib/utils"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Drawer,
  DrawerContent,
  DrawerHeader,
  DrawerTitle,
  DrawerDescription,
  DrawerFooter,
} from "~/components/ui/drawer"
import { useIsMobile } from "~/hooks/use-mobile"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** 提交收件人手机号后四位，由父组件据此发起带尾号的物流刷新。 */
  onSubmit: (tail: string) => void
  /** 正在查询中（刷新请求进行中）。 */
  submitting?: boolean
  /** 上一次尝试失败时的提示（如尾号不正确）。 */
  errorText?: string | null
  /** 快递公司名，用于文案。 */
  carrierName?: string
}

/**
 * PhoneTailPrompt 收件人手机号后四位补填弹窗。
 *
 * 顺丰等快递必须随单号传手机尾号才能查到物流轨迹。当后端返回「需要手机号」时，
 * 由此组件让用户补填后四位 —— 桌面端居中模态框，移动端底部抽屉。
 * 提交成功后后端会锁定该尾号，之后用户 / 管理员刷新都不再弹此窗。
 */
export function PhoneTailPrompt({
  open,
  onOpenChange,
  onSubmit,
  submitting,
  errorText,
  carrierName,
}: Props) {
  const isMobile = useIsMobile()
  const [tail, setTail] = React.useState("")

  // 每次打开重置输入
  React.useEffect(() => {
    if (open) setTail("")
  }, [open])

  const valid = /^\d{4}$/.test(tail)
  const submit = React.useCallback(() => {
    if (valid && !submitting) onSubmit(tail)
  }, [valid, submitting, onSubmit, tail])

  const carrierLabel = carrierName ? `「${carrierName}」` : "该快递"

  const field = (
    <div className="flex flex-col gap-3">
      <Input
        autoFocus
        inputMode="numeric"
        pattern="\d*"
        maxLength={4}
        placeholder="0000"
        value={tail}
        onChange={(e) =>
          setTail(e.target.value.replace(/\D/g, "").slice(0, 4))
        }
        onKeyDown={(e) => {
          if (e.key === "Enter") submit()
        }}
        className="h-12 text-center text-2xl font-semibold tracking-[0.5em] tabular-nums"
        aria-label="收件人手机号后四位"
      />
      <p
        className={cn(
          "text-center text-[13px]",
          errorText ? "text-destructive" : "text-muted-foreground",
        )}
      >
        {errorText ?? "用于核对收件人身份，不会用于其他用途"}
      </p>
    </div>
  )

  const submitBtn = (
    <Button
      type="button"
      disabled={!valid || submitting}
      onClick={submit}
      className="h-11 flex-1 text-[15px] transition-transform active:scale-[0.97]"
    >
      {submitting ? "查询中…" : "查询物流"}
    </Button>
  )

  // === 移动端：底部抽屉 ===
  if (isMobile) {
    return (
      <Drawer open={open} onOpenChange={onOpenChange}>
        <DrawerContent>
          <DrawerHeader>
            <DrawerTitle>需要手机号后四位</DrawerTitle>
            <DrawerDescription>
              {carrierLabel}需核对收件人手机号才能查询物流轨迹，请输入收件人手机号的后四位。
            </DrawerDescription>
          </DrawerHeader>
          <div className="px-4">{field}</div>
          <DrawerFooter>
            {submitBtn}
            <Button
              type="button"
              variant="ghost"
              className="h-10"
              onClick={() => onOpenChange(false)}
            >
              取消
            </Button>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>
    )
  }

  // === 桌面端：居中模态框 ===
  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0" />
        <DialogPrimitive.Content
          className={cn(
            "fixed top-1/2 left-1/2 z-50 flex w-[min(calc(100%-2rem),400px)] -translate-x-1/2 -translate-y-1/2 flex-col gap-4 p-6",
            "rounded-2xl border bg-background shadow-[0_8px_32px_-12px_rgba(0,0,0,0.3),0_2px_8px_-3px_rgba(0,0,0,0.05)]",
            "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 duration-200",
          )}
        >
          <DialogPrimitive.Close asChild>
            <Button
              variant="ghost"
              size="icon"
              className="absolute top-3 right-3 size-8"
              aria-label="关闭"
            >
              <XIcon />
            </Button>
          </DialogPrimitive.Close>

          <div className="flex flex-col items-center gap-2 text-center">
            <div className="flex size-11 items-center justify-center rounded-2xl bg-[var(--brand-primary)]/10 text-[var(--brand-primary)]">
              <PackageSearchIcon className="size-5" />
            </div>
            <DialogPrimitive.Title className="text-base font-semibold tracking-tight">
              需要手机号后四位
            </DialogPrimitive.Title>
            <DialogPrimitive.Description className="text-[13px] leading-relaxed text-muted-foreground">
              {carrierLabel}需核对收件人手机号才能查询物流轨迹，
              <br />
              请输入收件人手机号的后四位。
            </DialogPrimitive.Description>
          </div>

          {field}

          <div className="flex items-stretch gap-2">
            <Button
              type="button"
              variant="outline"
              className="h-11 flex-1"
              onClick={() => onOpenChange(false)}
            >
              取消
            </Button>
            {submitBtn}
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
