import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, CheckCheckIcon, MegaphoneIcon } from "lucide-react"
import { toast } from "sonner"

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "~/components/animate-ui/components/radix/dialog"
import { Button } from "~/components/ui/button"
import { Badge } from "~/components/ui/badge"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { ScrollArea } from "~/components/ui/scroll-area"
import { RichTextView } from "~/components/rich-text-editor"
import { ApiError } from "~/lib/api"
import { announcementsApi, type AnnouncementMine } from "~/lib/api/announcements"
import { notificationsApi, type Notification } from "~/lib/api/notifications"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"
import {
  NotificationDetailView,
  htmlToText,
  renderDescWithBoldBraces,
} from "~/components/notification/notification-detail"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

type Selection =
  | { kind: "ntf"; data: Notification }
  | { kind: "ann"; data: AnnouncementMine }
  | null

// 商城首页的通知/公告模态：左侧列表，右侧详情。
export function MallNotificationModal({ open, onOpenChange }: Props) {
  const qc = useQueryClient()
  const [tab, setTab] = React.useState<"ntf" | "ann">("ntf")
  const [selected, setSelected] = React.useState<Selection>(null)
  // 移动端 master-detail：默认显示列表，点击条目切到详情；详情头有"返回"按钮
  const [mobileView, setMobileView] = React.useState<"list" | "detail">("list")

  const ntfList = useQuery({
    queryKey: queryKeys.notifications.mine({ page: 1, size: 50 }),
    queryFn: () => notificationsApi.mine({ page: 1, size: 50 }),
    enabled: open,
  })
  const annList = useQuery({
    queryKey: queryKeys.announcements.mine({ page: 1, size: 50 }),
    queryFn: () => announcementsApi.mine({ page: 1, size: 50 }),
    enabled: open,
  })

  const markNtfRead = useMutation({
    mutationFn: (id: number) => notificationsApi.markRead(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.notifications.all }),
  })
  const markAnnRead = useMutation({
    mutationFn: (id: number) => announcementsApi.markRead(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.announcements.all }),
  })
  const markAllNtf = useMutation({
    mutationFn: () => notificationsApi.markAllRead(),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.notifications.all })
      toast.success("已全部标记为已读")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })

  // 关闭时清空选中，避免下次打开闪过旧详情
  React.useEffect(() => {
    if (!open) {
      setSelected(null)
      setMobileView("list")
    }
  }, [open])
  // 切换 Tab 时回到列表视图（移动端）
  React.useEffect(() => {
    setMobileView("list")
  }, [tab])

  // 切换 Tab 时同步选中第一条
  React.useEffect(() => {
    if (!open) return
    if (tab === "ntf") {
      const first = ntfList.data?.items?.[0]
      if (first) {
        setSelected({ kind: "ntf", data: first })
        if (!first.read_at) markNtfRead.mutate(first.id)
      } else {
        setSelected(null)
      }
    } else {
      const first = annList.data?.items?.[0]
      if (first) {
        setSelected({ kind: "ann", data: first })
        if (!first.is_read) markAnnRead.mutate(first.id)
      } else {
        setSelected(null)
      }
    }
    // 仅在 tab 切换或数据首次到达时执行
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, open, ntfList.data, annList.data])

  const ntfItems = ntfList.data?.items ?? []
  const annItems = annList.data?.items ?? []

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="flex h-[92dvh] max-h-[min(92dvh,720px)] w-[calc(100vw-1.5rem)] max-w-4xl flex-col gap-0 rounded-2xl p-0 sm:rounded-3xl sm:max-w-4xl"
      >
        <Tabs
          value={tab}
          onValueChange={(v) => setTab(v as "ntf" | "ann")}
          className="flex min-h-0 flex-1 flex-col"
        >
          <DialogHeader className="flex-row flex-wrap items-center gap-2 sm:gap-3 border-b p-3 pr-12">
            {/* 移动端：详情视图下用"返回列表"替换主标题 */}
            {mobileView === "detail" && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setMobileView("list")}
                className="md:hidden -ml-2 shrink-0"
              >
                <ArrowLeftIcon className="mr-1 size-4" />
                返回列表
              </Button>
            )}
            <DialogTitle
              className={cn(
                "shrink-0",
                mobileView === "detail" && "max-md:sr-only",
              )}
            >
              消息中心
            </DialogTitle>
            <DialogDescription className="sr-only">查看你的通知与公告</DialogDescription>
            <TabsList className={cn(mobileView === "detail" && "max-md:hidden")}>
              <TabsTrigger value="ntf">通知</TabsTrigger>
              <TabsTrigger value="ann">公告</TabsTrigger>
            </TabsList>
            <div className="ml-auto">
              {tab === "ntf" && mobileView === "list" && (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => markAllNtf.mutate()}
                  disabled={markAllNtf.isPending || ntfItems.every((n) => n.read_at)}
                >
                  <CheckCheckIcon className="mr-1 size-3" />
                  <span className="hidden sm:inline">全部已读</span>
                  <span className="sm:hidden">已读</span>
                </Button>
              )}
            </div>
          </DialogHeader>

          <div className="grid min-h-0 flex-1 grid-cols-1 md:grid-cols-[280px_1fr] overflow-hidden">
            {/* 左侧列表（移动端：选中条目后切到详情，列表视图保留） */}
            <ScrollArea
              className={cn(
                "h-full min-h-0 md:border-r",
                mobileView === "detail" && "max-md:hidden",
              )}
            >
              <TabsContent value="ntf" className="m-0 p-2">
                {ntfItems.length === 0 && <EmptyState text="暂无通知" />}
                {ntfItems.map((n) => (
                  <ListCard
                    key={n.id}
                    title={n.title}
                    desc={htmlToText(n.content)}
                    time={n.created_at}
                    unread={!n.read_at}
                    selected={selected?.kind === "ntf" && selected.data.id === n.id}
                    onClick={() => {
                      setSelected({ kind: "ntf", data: n })
                      setMobileView("detail")
                      if (!n.read_at) markNtfRead.mutate(n.id)
                    }}
                  />
                ))}
              </TabsContent>
              <TabsContent value="ann" className="m-0 p-2">
                {annItems.length === 0 && <EmptyState text="暂无公告" />}
                {annItems.map((a) => (
                  <ListCard
                    key={a.id}
                    title={a.title}
                    desc={htmlToText(a.content)}
                    time={a.publish_at}
                    badge={a.priority >= 2 ? "紧急" : a.priority >= 1 ? "重要" : "普通"}
                    badgeTone={
                      a.priority >= 2 ? "destructive" : a.priority >= 1 ? "default" : "outline"
                    }
                    unread={!a.is_read}
                    pinned={a.pinned}
                    selected={selected?.kind === "ann" && selected.data.id === a.id}
                    onClick={() => {
                      setSelected({ kind: "ann", data: a })
                      setMobileView("detail")
                      if (!a.is_read) markAnnRead.mutate(a.id)
                    }}
                  />
                ))}
              </TabsContent>
            </ScrollArea>

            {/* 右侧详情（移动端：列表视图下隐藏） */}
            <ScrollArea
              className={cn(
                "h-full min-h-0",
                mobileView === "list" && "max-md:hidden",
              )}
            >
              <div className="p-4 sm:p-6">
                {selected ? (
                  <Detail
                    selection={selected}
                    onNavigate={() => onOpenChange(false)}
                  />
                ) : (
                  <EmptyDetail />
                )}
              </div>
            </ScrollArea>
          </div>
        </Tabs>
      </DialogContent>
    </Dialog>
  )
}

function EmptyState({ text }: { text: string }) {
  return (
    <div className="flex h-full items-center justify-center py-12 text-sm text-muted-foreground">
      {text}
    </div>
  )
}

function EmptyDetail() {
  return (
    <div className="flex h-full items-center justify-center py-12 text-sm text-muted-foreground">
      <MegaphoneIcon className="mr-2 size-4" />
      请选择左侧条目以查看详情
    </div>
  )
}

function ListCard({
  title,
  desc,
  time,
  badge,
  badgeTone = "outline",
  unread,
  pinned,
  selected,
  onClick,
}: {
  title: string
  desc: string
  time: string
  badge?: string
  badgeTone?: "outline" | "default" | "secondary" | "destructive"
  unread?: boolean
  pinned?: boolean
  selected?: boolean
  onClick: () => void
}) {
  return (
    <button
      onClick={onClick}
      className={cn(
        "mb-1 flex w-full flex-col gap-1 rounded-2xl p-3 text-left transition-colors",
        selected
          ? "bg-[#fafafa] dark:bg-white/5"
          : "hover:bg-accent/40",
        unread && !selected && "bg-primary/5",
      )}
    >
      <div className="flex items-center gap-2">
        {pinned && <Badge variant="outline">置顶</Badge>}
        {badge && <Badge variant={badgeTone}>{badge}</Badge>}
        <span className="line-clamp-1 flex-1 text-sm font-medium">{title}</span>
      </div>
      <div className="line-clamp-2 text-xs text-muted-foreground">
        {renderDescWithBoldBraces(desc)}
      </div>
      <div className="text-[10px] text-muted-foreground">
        {new Date(time).toLocaleString("zh-CN")}
      </div>
    </button>
  )
}

function Detail({
  selection,
  onNavigate,
}: {
  selection: NonNullable<Selection>
  onNavigate: () => void
}) {
  if (selection.kind === "ntf") {
    return <NotificationDetailView n={selection.data} onNavigate={onNavigate} />
  }
  const a = selection.data
  const tone = a.priority >= 2 ? "destructive" : a.priority >= 1 ? "default" : "secondary"
  return (
    <article className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center gap-2">
        {a.pinned && <Badge variant="outline">置顶</Badge>}
        <Badge variant={tone}>
          {a.priority >= 2 ? "紧急" : a.priority >= 1 ? "重要" : "普通"}
        </Badge>
        <h3 className="text-lg font-semibold">{a.title}</h3>
      </header>
      <div className="text-xs text-muted-foreground">
        发布于 {new Date(a.publish_at).toLocaleString("zh-CN")}
        {a.expire_at && ` · 截止 ${new Date(a.expire_at).toLocaleString("zh-CN")}`}
      </div>
      <div className="text-sm leading-6">
        <RichTextView html={a.content} />
      </div>
    </article>
  )
}
