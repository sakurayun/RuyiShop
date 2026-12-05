import * as React from "react"
import { useQuery } from "@tanstack/react-query"

import { announcementsApi, type AnnouncementMine } from "~/lib/api/announcements"
import { useAuth } from "~/lib/auth"
import { queryKeys } from "~/lib/query-keys"
import { AnnouncementDialog } from "~/components/announcement-dialog"

// 强制弹窗调度器：登录后拉取 force_popup 未读公告，按优先级队列依次弹出。
// 关闭一条 → 后端 markRead 已由 AnnouncementDialog 在 open 时上报，此处推进队列即可。
export function AnnouncementPopupHost() {
  const { user } = useAuth()
  const [shownIds, setShownIds] = React.useState<Set<number>>(new Set())
  const [activeIdx, setActiveIdx] = React.useState(0)
  const [openFlag, setOpenFlag] = React.useState(false)

  const popupsQuery = useQuery({
    queryKey: queryKeys.announcements.popups(),
    queryFn: () => announcementsApi.popups(),
    enabled: !!user,
    refetchInterval: 60_000, // 兜底轮询；WS 命中时 invalidate 也会触发
    refetchOnWindowFocus: true,
  })

  const queue: AnnouncementMine[] = React.useMemo(() => {
    const items = popupsQuery.data?.items ?? []
    return items.filter((it) => !shownIds.has(it.id))
  }, [popupsQuery.data, shownIds])

  // 当队列非空且当前未打开 → 打开下一条
  React.useEffect(() => {
    if (!openFlag && queue.length > 0) {
      setActiveIdx(0)
      setOpenFlag(true)
    }
  }, [queue.length, openFlag])

  if (!user || queue.length === 0) return null

  const current = queue[Math.min(activeIdx, queue.length - 1)]
  if (!current) return null

  const handleOpenChange = (next: boolean) => {
    if (!next) {
      setShownIds((prev) => {
        const out = new Set(prev)
        out.add(current.id)
        return out
      })
      setOpenFlag(false)
    } else {
      setOpenFlag(true)
    }
  }

  return (
    <AnnouncementDialog
      announcement={current}
      open={openFlag}
      onOpenChange={handleOpenChange}
      blocking
    />
  )
}
