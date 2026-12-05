import * as React from "react"
import { BellIcon, CheckCheckIcon, Trash2Icon } from "lucide-react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Badge } from "~/components/ui/badge"
import {
  Panel,
  PanelContent,
  PanelDescription,
  PanelHeader,
  PanelTitle,
  PanelTrigger,
} from "~/components/right-panel/right-panel"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { ScrollArea } from "~/components/ui/scroll-area"
import { ApiError } from "~/lib/api"
import { announcementsApi, type AnnouncementMine } from "~/lib/api/announcements"
import { notificationsApi, type Notification } from "~/lib/api/notifications"
import { queryKeys } from "~/lib/query-keys"
import { useAuth } from "~/lib/auth"
import { AnnouncementDialog } from "~/components/announcement-dialog"
import { NotificationDialog } from "~/components/notification-dialog"
import { cn } from "~/lib/utils"
import {
  htmlToText,
  renderDescWithBoldBraces,
} from "~/components/notification/notification-detail"

export function NotificationBell() {
  const { user } = useAuth()
  const qc = useQueryClient()
  const [open, setOpen] = React.useState(false)
  const [activeAnn, setActiveAnn] = React.useState<AnnouncementMine | null>(null)
  const [activeNtf, setActiveNtf] = React.useState<Notification | null>(null)

  const annUnread = useQuery({
    queryKey: queryKeys.announcements.unread(),
    queryFn: () => announcementsApi.unreadCount(),
    enabled: !!user,
    refetchInterval: 60_000,
  })
  const ntfUnread = useQuery({
    queryKey: queryKeys.notifications.unread(),
    queryFn: () => notificationsApi.unreadCount(),
    enabled: !!user,
    refetchInterval: 60_000,
  })
  const total = (annUnread.data?.unread ?? 0) + (ntfUnread.data?.unread ?? 0)

  const annList = useQuery({
    queryKey: queryKeys.announcements.mine({ page: 1, size: 20 }),
    queryFn: () => announcementsApi.mine({ page: 1, size: 20 }),
    enabled: !!user && open,
  })
  const ntfList = useQuery({
    queryKey: queryKeys.notifications.mine({ page: 1, size: 20 }),
    queryFn: () => notificationsApi.mine({ page: 1, size: 20 }),
    enabled: !!user && open,
  })

  const markNtfRead = useMutation({
    mutationFn: (id: number) => notificationsApi.markRead(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.notifications.all }),
  })
  const markAllNtfRead = useMutation({
    mutationFn: () => notificationsApi.markAllRead(),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.notifications.all })
      toast.success("已全部标记为已读")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })
  const removeNtf = useMutation({
    mutationFn: (id: number) => notificationsApi.remove(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.notifications.all }),
  })

  if (!user) return null

  return (
    <>
      <Panel open={open} onOpenChange={setOpen}>
        <PanelTrigger asChild>
          <Button variant="ghost" size="icon-sm" className="relative" aria-label="消息中心">
            <BellIcon className="size-4" />
            {total > 0 && (
              <span className="absolute -right-1 -top-1 inline-flex h-4 min-w-[16px] items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-medium text-destructive-foreground">
                {total > 99 ? "99+" : total}
              </span>
            )}
          </Button>
        </PanelTrigger>
        <PanelContent className="flex flex-col p-0 ">
          <PanelHeader>
            <PanelTitle>消息中心</PanelTitle>
            <PanelDescription>查看你的通知与公告</PanelDescription>
          </PanelHeader>
          <Tabs defaultValue="notifications" className="flex flex-1 flex-col overflow-hidden px-2">
            <TabsList className="mx-4">
              <TabsTrigger value="notifications">
                通知
                {(ntfUnread.data?.unread ?? 0) > 0 && (
                  <Badge variant="destructive" className="ml-2">
                    {ntfUnread.data?.unread}
                  </Badge>
                )}
              </TabsTrigger>
              <TabsTrigger value="announcements">
                公告
                {(annUnread.data?.unread ?? 0) > 0 && (
                  <Badge variant="destructive" className="ml-2">
                    {annUnread.data?.unread}
                  </Badge>
                )}
              </TabsTrigger>
            </TabsList>

            <TabsContent value="notifications" className="flex-1 overflow-hidden">
              <div className="flex items-center justify-between px-4 pt-2">
                <span className="text-xs text-muted-foreground">
                  共 {ntfList.data?.total ?? 0} 条
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => markAllNtfRead.mutate()}
                  disabled={(ntfUnread.data?.unread ?? 0) === 0}
                >
                  <CheckCheckIcon className="mr-1 size-3" />
                  全部已读
                </Button>
              </div>
              <ScrollArea className="h-full">
                <div className="flex flex-col gap-2 p-4">
                  {(ntfList.data?.items ?? []).length === 0 && (
                    <div className="py-8 text-center text-sm text-muted-foreground">
                      暂无通知
                    </div>
                  )}
                  {(ntfList.data?.items ?? []).map((n) => (
                    <NotificationRow
                      key={n.id}
                      n={n}
                      onClick={() => {
                        if (!n.read_at) markNtfRead.mutate(n.id)
                        setActiveNtf(n)
                      }}
                      onDelete={() => removeNtf.mutate(n.id)}
                    />
                  ))}
                </div>
              </ScrollArea>
            </TabsContent>

            <TabsContent value="announcements" className="flex-1 overflow-hidden">
              <ScrollArea className="h-full">
                <div className="flex flex-col gap-2 p-4">
                  {(annList.data?.items ?? []).length === 0 && (
                    <div className="py-8 text-center text-sm text-muted-foreground">
                      暂无公告
                    </div>
                  )}
                  {(annList.data?.items ?? []).map((a) => (
                    <AnnouncementRow
                      key={a.id}
                      a={a}
                      onClick={() => {
                        setActiveAnn(a)
                      }}
                    />
                  ))}
                </div>
              </ScrollArea>
            </TabsContent>
          </Tabs>
        </PanelContent>
      </Panel>

      <AnnouncementDialog
        announcement={activeAnn}
        open={!!activeAnn}
        onOpenChange={(o) => {
          if (!o) setActiveAnn(null)
        }}
      />
      <NotificationDialog
        notification={activeNtf}
        open={!!activeNtf}
        onOpenChange={(o) => {
          if (!o) setActiveNtf(null)
        }}
      />
    </>
  )
}

function NotificationRow({
  n,
  onClick,
  onDelete,
}: {
  n: Notification
  onClick: () => void
  onDelete: () => void
}) {
  // 卡片样式与商城前台「消息中心」的 ListCard 保持一致：
  // 标题（单行）+ 正文预览（{占位符} 加粗、两行截断）+ 时间；未读用底色区分。
  // 删除按钮悬停时浮现于右上角，不占据内容布局。
  return (
    <div
      className={cn(
        "group relative rounded-2xl transition-colors",
        !n.read_at ? "bg-primary/5" : "hover:bg-accent/40",
      )}
    >
      <button
        onClick={onClick}
        className="flex w-full cursor-pointer flex-col gap-1 rounded-2xl p-3 text-left"
      >
        <span className="line-clamp-1 pr-7 text-sm font-medium">{n.title}</span>
        <div className="line-clamp-2 text-xs text-muted-foreground">
          {renderDescWithBoldBraces(htmlToText(n.content))}
        </div>
        <div className="text-[10px] text-muted-foreground">
          {new Date(n.created_at).toLocaleString("zh-CN")}
        </div>
      </button>
      <Button
        variant="ghost"
        size="icon-sm"
        className="absolute right-1.5 top-1.5 opacity-0 transition-opacity group-hover:opacity-100"
        onClick={(e) => {
          e.stopPropagation()
          onDelete()
        }}
        aria-label="删除"
      >
        <Trash2Icon className="size-3" />
      </Button>
    </div>
  )
}

// 卡片样式与商城前台「消息中心」的 ListCard 保持一致：
// 置顶 / 优先级徽章 + 标题（单行）+ 正文预览（两行截断）+ 时间；未读用底色区分。
function AnnouncementRow({ a, onClick }: { a: AnnouncementMine; onClick: () => void }) {
  const tone =
    a.priority >= 2 ? "destructive" : a.priority >= 1 ? "default" : "outline"
  return (
    <button
      onClick={onClick}
      className={cn(
        "flex w-full cursor-pointer flex-col gap-1 rounded-2xl p-3 text-left transition-colors",
        !a.is_read ? "bg-primary/5" : "hover:bg-accent/40",
      )}
    >
      <div className="flex items-center gap-2">
        {a.pinned && <Badge variant="outline">置顶</Badge>}
        <Badge variant={tone}>
          {a.priority >= 2 ? "紧急" : a.priority >= 1 ? "重要" : "普通"}
        </Badge>
        <span className="line-clamp-1 flex-1 text-sm font-medium">{a.title}</span>
      </div>
      <div className="line-clamp-2 text-xs text-muted-foreground">
        {renderDescWithBoldBraces(htmlToText(a.content))}
      </div>
      <div className="text-[10px] text-muted-foreground">
        {new Date(a.publish_at).toLocaleString("zh-CN")}
      </div>
    </button>
  )
}
