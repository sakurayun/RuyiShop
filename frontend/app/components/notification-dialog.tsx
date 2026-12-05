import * as React from "react"

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "~/components/animate-ui/components/radix/dialog"
import { NotificationDetailView } from "~/components/notification/notification-detail"
import type { Notification } from "~/lib/api/notifications"

type Props = {
  notification: Notification | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

// 后台「通知铃铛」点开某条通知后的详情弹窗。
// 标题 / 打开链接 / 时间 / 正文（含可点击的订单·物流徽章）全部由
// NotificationDetailView 渲染，与商城前台消息中心保持一致。
export function NotificationDialog({ notification, open, onOpenChange }: Props) {
  if (!notification) return null

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl gap-0 p-0">
        {/* 标题等可见信息由 NotificationDetailView 内部渲染，
            这里仅保留供读屏无障碍用的隐藏标题。 */}
        <DialogHeader className="sr-only">
          <DialogTitle>{notification.title}</DialogTitle>
          <DialogDescription>通知详情</DialogDescription>
        </DialogHeader>
        <div className="max-h-[80vh] overflow-y-auto p-4 pr-12 sm:p-6 sm:pr-12">
          <NotificationDetailView
            n={notification}
            onNavigate={() => onOpenChange(false)}
          />
        </div>
      </DialogContent>
    </Dialog>
  )
}
