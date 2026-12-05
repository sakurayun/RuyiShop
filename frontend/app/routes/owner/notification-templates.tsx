import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { PencilIcon, PlusIcon, Trash2Icon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Label } from "~/components/ui/label"
import { Badge } from "~/components/ui/badge"
import { Checkbox } from "~/components/ui/checkbox"
import { RichTextEditor } from "~/components/rich-text-editor"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  notificationsApi,
  type NotificationTemplate,
  type TemplateInput,
} from "~/lib/api/notifications"
import { queryKeys } from "~/lib/query-keys"

export default function NotificationTemplatesPage() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const { open, close } = useRightPanel()

  const listQuery = useQuery({
    queryKey: queryKeys.notifications.templates(),
    queryFn: () => notificationsApi.templates.list(),
  })

  const removeMutation = useMutation({
    mutationFn: (id: number) => notificationsApi.templates.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.notifications.all })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const handleNew = () =>
    open({
      title: "新建通知模板",
      content: <TemplateForm onDone={close} />,
    })
  const handleEdit = (t: NotificationTemplate) =>
    open({
      title: `编辑 · ${t.code}`,
      content: <TemplateForm initial={t} onDone={close} />,
    })

  const items = listQuery.data?.items ?? []

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex items-start justify-between">
        <div>
          <h1 className="text-2xl font-semibold">通知模板</h1>
          <p className="text-sm text-muted-foreground">共 {items.length} 个</p>
        </div>
        <Button onClick={handleNew}>
          <PlusIcon className="mr-1 size-4" />
          新建
        </Button>
      </header>

      <div className="overflow-hidden rounded-md border">
        <table className="w-full text-sm">
          <thead className="bg-muted/30">
            <tr className="text-left">
              <th className="p-3 font-medium">Code</th>
              <th className="p-3 font-medium">标题</th>
              <th className="p-3 font-medium">分类</th>
              <th className="p-3 font-medium">启用</th>
              <th className="p-3 font-medium" />
            </tr>
          </thead>
          <tbody>
            {items.length === 0 && (
              <tr>
                <td colSpan={5} className="p-6 text-center text-muted-foreground">
                  暂无模板
                </td>
              </tr>
            )}
            {items.map((t) => (
              <tr key={t.id} className="border-t">
                <td className="p-3 font-mono text-xs">{t.code}</td>
                <td className="p-3">{t.title}</td>
                <td className="p-3">
                  <Badge variant="outline">{t.category}</Badge>
                </td>
                <td className="p-3">
                  {t.enabled ? <Badge>启用</Badge> : <Badge variant="secondary">停用</Badge>}
                </td>
                <td className="p-3 text-right">
                  <Button variant="ghost" size="icon-sm" onClick={() => handleEdit(t)}>
                    <PencilIcon className="size-4" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    onClick={async () => {
                      const ok = await ask({
                        title: `删除模板 "${t.code}"？`,
                        tone: "destructive",
                      })
                      if (ok) removeMutation.mutate(t.id)
                    }}
                  >
                    <Trash2Icon className="size-4" />
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function TemplateForm({
  initial,
  onDone,
}: {
  initial?: NotificationTemplate
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [code, setCode] = React.useState(initial?.code ?? "")
  const [title, setTitle] = React.useState(initial?.title ?? "")
  const [content, setContent] = React.useState(initial?.content ?? "")
  const [category, setCategory] = React.useState(initial?.category ?? "system")
  const [enabled, setEnabled] = React.useState(initial?.enabled ?? true)
  const [err, setErr] = React.useState<string | null>(null)

  const mutation = useMutation({
    mutationFn: async () => {
      const input: TemplateInput = { code, title, content, category, enabled }
      if (initial) return notificationsApi.templates.update(initial.id, input)
      return notificationsApi.templates.create(input)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.notifications.all })
      toast.success(initial ? "已保存" : "已创建")
      onDone()
    },
    onError: (e) => setErr(e instanceof ApiError ? e.message : "保存失败"),
  })

  return (
    <form
      id="ntf-template-form"
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        setErr(null)
        if (!code.trim() || !title.trim() || !content.trim()) {
          setErr("Code/标题/内容必填")
          return
        }
        mutation.mutate()
      }}
    >
      <div>
        <Label className="mb-2 block text-xs">Code（唯一标识）</Label>
        <Input
          value={code}
          onChange={(e) => setCode(e.target.value)}
          placeholder="e.g. order.paid"
          disabled={!!initial}
        />
      </div>
      <div>
        <Label className="mb-2 block text-xs">标题（支持 {"{var}"} 变量）</Label>
        <Input value={title} onChange={(e) => setTitle(e.target.value)} />
      </div>
      <div>
        <Label className="mb-2 block text-xs">内容（支持 {"{var}"} 变量）</Label>
        <RichTextEditor
          value={content}
          onChange={setContent}
          minRows={6}
          placeholder="支持富文本，可在文本中使用 {变量名} 占位…"
        />
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <Label className="mb-2 block text-xs">分类</Label>
          <Input value={category} onChange={(e) => setCategory(e.target.value)} />
        </div>
        <div className="flex items-end pb-1">
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={enabled} onCheckedChange={(v) => setEnabled(!!v)} />
            启用
          </label>
        </div>
      </div>
      {err && <div className="text-sm text-destructive">{err}</div>}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="ntf-template-form" disabled={mutation.isPending}>
          {mutation.isPending ? "保存中..." : initial ? "保存" : "创建"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}
