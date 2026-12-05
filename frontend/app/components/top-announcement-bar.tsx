import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { MegaphoneIcon } from "lucide-react"

import { announcementsApi } from "~/lib/api/announcements"
import { useAuth } from "~/lib/auth"
import { queryKeys } from "~/lib/query-keys"
import { MarqueeLine } from "~/components/marquee-line"

// 商城底部公告条：最高优先级 + 最新的一条公告；没有公告（或未登录）时整条不渲染。
// 公告 service.ListMine 已按 (pinned DESC, priority DESC, publish_at DESC) 排序，取首条即可。
// 标题与正文分两行显示；正文超长时横向滚动播放（hover 暂停）。移动端隐藏，腾出可视区。
export function TopAnnouncementBar() {
  const { user } = useAuth()
  const query = useQuery({
    queryKey: queryKeys.announcements.mine({ page: 1, size: 1 }),
    queryFn: () => announcementsApi.mine({ page: 1, size: 1 }),
    enabled: !!user,
    refetchInterval: 60_000,
  })

  const top = query.data?.items?.[0]
  if (!top) return null

  return (
    <div className="hidden shrink-0 items-center justify-center bg-sidebar px-4 pb-2 text-sidebar-foreground md:flex">
      <div className="flex min-w-0 max-w-3xl flex-1 items-start gap-2">
        <MegaphoneIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5 leading-tight">
          <MarqueeLine className="text-sm font-semibold">{top.title}</MarqueeLine>
          <MarqueeLine className="text-xs text-muted-foreground">
            {htmlToText(top.content)}
          </MarqueeLine>
        </div>
      </div>
    </div>
  )
}

function htmlToText(html: string): string {
  if (!html) return ""
  if (typeof window === "undefined") return html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim()
  const div = document.createElement("div")
  div.innerHTML = html
  return (div.textContent || div.innerText || "").trim()
}
