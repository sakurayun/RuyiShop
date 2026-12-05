import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/animate-ui/components/radix/dialog"
import { Button } from "~/components/ui/button"
import { Badge } from "~/components/ui/badge"
import { announcementsApi, type AnnouncementMine } from "~/lib/api/announcements"
import { queryKeys } from "~/lib/query-keys"
import { RichTextView } from "~/components/rich-text-editor"

const PRIORITY_LABEL: Record<number, { label: string; tone: string }> = {
  0: { label: "普通", tone: "secondary" },
  1: { label: "重要", tone: "default" },
  2: { label: "紧急", tone: "destructive" },
}

type Props = {
  announcement: AnnouncementMine | null
  open: boolean
  onOpenChange: (open: boolean) => void
  /** 当强制弹窗时，关闭按钮文案与是否禁止 ESC 退出可在此控制 */
  blocking?: boolean
}

export function AnnouncementDialog({ announcement, open, onOpenChange, blocking }: Props) {
  const qc = useQueryClient()
  const markReadMutation = useMutation({
    mutationFn: (id: number) => announcementsApi.markRead(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.announcements.all })
    },
  })

  // 打开瞬间静默上报已读（fire-and-forget）。若已读则后端 ON CONFLICT DO NOTHING。
  React.useEffect(() => {
    if (open && announcement && !announcement.is_read) {
      markReadMutation.mutate(announcement.id)
    }
    // 仅依赖 announcement.id / open
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, announcement?.id])

  const handleOpenChange = (next: boolean) => {
    if (!next && blocking) {
      // 强制弹窗：用户点击关闭 = 视为已读，由父组件推进队列
    }
    onOpenChange(next)
  }

  if (!announcement) return null

  const meta = PRIORITY_LABEL[announcement.priority] ?? PRIORITY_LABEL[0]

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className="max-w-xl"
        showCloseButton={!blocking}
        onEscapeKeyDown={(e) => {
          if (blocking) e.preventDefault()
        }}
        onPointerDownOutside={(e) => {
          if (blocking) e.preventDefault()
        }}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Badge variant={meta.tone as "secondary" | "default" | "destructive"}>
              {meta.label}
            </Badge>
            <span>{announcement.title}</span>
          </DialogTitle>
          <DialogDescription>
            发布于 {new Date(announcement.publish_at).toLocaleString("zh-CN")}
            {announcement.expire_at &&
              ` · 截止 ${new Date(announcement.expire_at).toLocaleString("zh-CN")}`}
          </DialogDescription>
        </DialogHeader>
        <div className="max-h-[60vh] overflow-y-auto text-sm leading-6">
          <RichTextView html={announcement.content} />
        </div>
        <DialogFooter>
          <Button onClick={() => onOpenChange(false)}>
            {blocking ? "我已知晓" : "关闭"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
