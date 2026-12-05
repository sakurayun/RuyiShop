import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  SendIcon,
  Trash2Icon,
  Undo2Icon,
} from "lucide-react"

import { Button } from "~/components/ui/button"
import { Badge } from "~/components/ui/badge"
import { Input } from "~/components/ui/input"
import { Label } from "~/components/ui/label"
import { Checkbox } from "~/components/ui/checkbox"
import { RichTextEditor } from "~/components/rich-text-editor"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { TargetSelector } from "~/components/owner/target-selector"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  announcementsApi,
  type Announcement,
  type AnnouncementInput,
  type RecipientTarget,
} from "~/lib/api/announcements"
import { queryKeys } from "~/lib/query-keys"

const STATUS_LABEL: Record<number, { label: string; tone: "secondary" | "default" | "destructive" }> = {
  0: { label: "草稿", tone: "secondary" },
  1: { label: "已发布", tone: "default" },
  2: { label: "已撤回", tone: "destructive" },
}

const PRIORITY_LABEL: Record<number, string> = {
  0: "普通",
  1: "重要",
  2: "紧急",
}

export default function AnnouncementsPage() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const { open, close } = useRightPanel()
  const [page, setPage] = React.useState(1)
  const size = 20

  const listQuery = useQuery({
    queryKey: queryKeys.announcements.adminList({ page, size }),
    queryFn: () => announcementsApi.list({ page, size }),
    placeholderData: (prev) => prev,
  })

  const publishMutation = useMutation({
    mutationFn: (id: number) => announcementsApi.publish(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.announcements.all })
      toast.success("已发布")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "发布失败"),
  })
  const withdrawMutation = useMutation({
    mutationFn: (id: number) => announcementsApi.withdraw(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.announcements.all })
      toast.success("已撤回")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "撤回失败"),
  })
  const deleteMutation = useMutation({
    mutationFn: (id: number) => announcementsApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.announcements.all })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const handleCreate = () =>
    open({ title: "新建公告", content: <AnnouncementForm onDone={close} /> })

  const handleEdit = (a: Announcement) =>
    open({ title: `编辑 · ${a.title}`, content: <AnnouncementForm initial={a} onDone={close} /> })

  const items = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">公告</h1>
          <p className="text-sm text-muted-foreground">共 {total} 条</p>
        </div>
        <Button onClick={handleCreate}>
          <PlusIcon className="mr-1 size-4" />
          新建公告
        </Button>
      </header>

      <div className="overflow-hidden rounded-md border">
        <table className="w-full text-sm">
          <thead className="bg-muted/30">
            <tr className="text-left">
              <th className="p-3 font-medium">标题</th>
              <th className="p-3 font-medium">优先级</th>
              <th className="p-3 font-medium">状态</th>
              <th className="p-3 font-medium">受众</th>
              <th className="p-3 font-medium">发布时间</th>
              <th className="p-3 font-medium" />
            </tr>
          </thead>
          <tbody>
            {items.length === 0 && (
              <tr>
                <td colSpan={6} className="p-6 text-center text-muted-foreground">
                  暂无公告
                </td>
              </tr>
            )}
            {items.map((a) => {
              const st = STATUS_LABEL[a.status] ?? STATUS_LABEL[0]
              return (
                <tr key={a.id} className="border-t">
                  <td className="p-3">
                    <div className="flex items-center gap-2 font-medium">
                      {a.pinned && <Badge variant="outline">置顶</Badge>}
                      {a.force_popup && <Badge>必读</Badge>}
                      <span>{a.title}</span>
                    </div>
                  </td>
                  <td className="p-3">{PRIORITY_LABEL[a.priority] ?? "普通"}</td>
                  <td className="p-3">
                    <Badge variant={st.tone}>{st.label}</Badge>
                  </td>
                  <td className="p-3 text-xs text-muted-foreground">
                    {a.target_all ? "全员" : null}
                    {!a.target_all && (
                      <span>
                        {(a.target_roles?.length ?? 0) > 0 && `角色 ${a.target_roles?.length} `}
                        {(a.target_groups?.length ?? 0) > 0 && `用户组 ${a.target_groups?.length} `}
                        {(a.target_users?.length ?? 0) > 0 && `用户 ${a.target_users?.length}`}
                      </span>
                    )}
                  </td>
                  <td className="p-3 text-xs text-muted-foreground">
                    {new Date(a.publish_at).toLocaleString("zh-CN")}
                  </td>
                  <td className="p-3 text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon-sm">
                          <MoreHorizontalIcon className="size-4" />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem onClick={() => handleEdit(a)}>
                          <PencilIcon className="mr-2 size-4" /> 编辑
                        </DropdownMenuItem>
                        {a.status !== 1 ? (
                          <DropdownMenuItem onClick={() => publishMutation.mutate(a.id)}>
                            <SendIcon className="mr-2 size-4" /> 发布
                          </DropdownMenuItem>
                        ) : (
                          <DropdownMenuItem onClick={() => withdrawMutation.mutate(a.id)}>
                            <Undo2Icon className="mr-2 size-4" /> 撤回
                          </DropdownMenuItem>
                        )}
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          onClick={async () => {
                            const ok = await ask({
                              title: `删除公告 "${a.title}"？`,
                              tone: "destructive",
                            })
                            if (ok) deleteMutation.mutate(a.id)
                          }}
                        >
                          <Trash2Icon className="mr-2 size-4" /> 删除
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>

      <div className="flex items-center justify-end gap-2">
        <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage((p) => p - 1)}>
          上一页
        </Button>
        <span className="text-xs text-muted-foreground">第 {page} 页</span>
        <Button
          variant="outline"
          size="sm"
          disabled={page * size >= total}
          onClick={() => setPage((p) => p + 1)}
        >
          下一页
        </Button>
      </div>
    </div>
  )
}

function AnnouncementForm({
  initial,
  onDone,
}: {
  initial?: Announcement
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [title, setTitle] = React.useState(initial?.title ?? "")
  const [content, setContent] = React.useState(initial?.content ?? "")
  const [priority, setPriority] = React.useState<number>(initial?.priority ?? 0)
  const [pinned, setPinned] = React.useState<boolean>(initial?.pinned ?? false)
  const [forcePopup, setForcePopup] = React.useState<boolean>(initial?.force_popup ?? false)
  const [publishAt, setPublishAt] = React.useState<string>(
    initial?.publish_at ? toLocalInput(initial.publish_at) : "",
  )
  const [expireAt, setExpireAt] = React.useState<string>(
    initial?.expire_at ? toLocalInput(initial.expire_at) : "",
  )
  const [target, setTarget] = React.useState<RecipientTarget>(() => ({
    all: initial?.target_all ?? false,
    role_ids: initial?.target_roles?.map((r) => r.id) ?? [],
    group_ids: initial?.target_groups?.map((g) => g.id) ?? [],
    user_ids: initial?.target_users?.map((u) => u.id) ?? [],
  }))
  const [submitErr, setSubmitErr] = React.useState<string | null>(null)
  const [publishImmediately, setPublishImmediately] = React.useState<boolean>(!initial)

  const mutation = useMutation({
    mutationFn: async () => {
      if (!title.trim() || !content.trim()) throw new Error("标题与内容必填")
      if (!target.all && (target.role_ids?.length ?? 0) + (target.group_ids?.length ?? 0) + (target.user_ids?.length ?? 0) === 0) {
        throw new Error("请至少选择一种受众")
      }
      const input: AnnouncementInput = {
        title,
        content,
        priority,
        pinned,
        force_popup: forcePopup,
        publish_at: publishAt ? new Date(publishAt).toISOString() : undefined,
        expire_at: expireAt ? new Date(expireAt).toISOString() : null,
        status: publishImmediately ? 1 : 0,
        target,
      }
      if (initial) {
        return announcementsApi.update(initial.id, input)
      }
      return announcementsApi.create(input)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.announcements.all })
      toast.success(initial ? "已保存" : "已创建")
      onDone()
    },
    onError: (e) => setSubmitErr(e instanceof Error ? e.message : "保存失败"),
  })

  return (
    <form
      id="announcement-form"
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        setSubmitErr(null)
        mutation.mutate()
      }}
    >
      <div>
        <Label className="mb-2 block text-xs">标题</Label>
        <Input value={title} onChange={(e) => setTitle(e.target.value)} required />
      </div>
      <div>
        <Label className="mb-2 block text-xs">内容</Label>
        <RichTextEditor
          value={content}
          onChange={setContent}
          minRows={8}
          placeholder="支持富文本：标题/列表/链接/图片/附件…"
        />
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <Label className="mb-2 block text-xs">优先级</Label>
          <Select
            value={String(priority)}
            onValueChange={(v) => setPriority(Number(v))}
          >
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="0">普通</SelectItem>
              <SelectItem value="1">重要</SelectItem>
              <SelectItem value="2">紧急</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="flex items-end gap-4 pb-1">
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={pinned} onCheckedChange={(v) => setPinned(!!v)} />
            置顶
          </label>
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={forcePopup} onCheckedChange={(v) => setForcePopup(!!v)} />
            强制弹窗
          </label>
        </div>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <Label className="mb-2 block text-xs">发布时间（留空=立即）</Label>
          <Input type="datetime-local" value={publishAt} onChange={(e) => setPublishAt(e.target.value)} />
        </div>
        <div>
          <Label className="mb-2 block text-xs">过期时间（留空=永不）</Label>
          <Input type="datetime-local" value={expireAt} onChange={(e) => setExpireAt(e.target.value)} />
        </div>
      </div>

      <TargetSelector value={target} onChange={setTarget} />

      {!initial && (
        <label className="flex items-center gap-2 text-sm">
          <Checkbox
            checked={publishImmediately}
            onCheckedChange={(v) => setPublishImmediately(!!v)}
          />
          保存后立即发布并推送给受众
        </label>
      )}

      {submitErr && <div className="text-sm text-destructive">{submitErr}</div>}

      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="announcement-form" disabled={mutation.isPending}>
          {mutation.isPending ? "保存中..." : initial ? "保存" : "创建"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function toLocalInput(iso: string): string {
  const d = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}
