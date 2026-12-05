import * as React from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import { SendIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Label } from "~/components/ui/label"
import { RichTextEditor } from "~/components/rich-text-editor"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { TargetSelector } from "~/components/owner/target-selector"
import { ApiError } from "~/lib/api"
import { notificationsApi, type NotificationSendInput } from "~/lib/api/notifications"
import type { RecipientTarget } from "~/lib/api/announcements"
import { queryKeys } from "~/lib/query-keys"

// 一次性发送通知（管理员）。可手填，也可选择已有模板（仅渲染服务端，前端只传 code+vars）。
export default function NotificationsPage() {
  const [target, setTarget] = React.useState<RecipientTarget>({})
  const [title, setTitle] = React.useState("")
  const [content, setContent] = React.useState("")
  const [linkURL, setLinkURL] = React.useState("")
  const [category, setCategory] = React.useState("system")
  const [templateCode, setTemplateCode] = React.useState("")
  const [varsJSON, setVarsJSON] = React.useState("")
  const [err, setErr] = React.useState<string | null>(null)

  const tplQuery = useQuery({
    queryKey: queryKeys.notifications.templates(),
    queryFn: () => notificationsApi.templates.list(),
  })

  const sendMutation = useMutation({
    mutationFn: (input: NotificationSendInput) => notificationsApi.send(input),
    onSuccess: (data) => {
      toast.success(`已发送给 ${data.sent} 位用户`)
      setTitle("")
      setContent("")
      setLinkURL("")
      setVarsJSON("")
    },
    onError: (e) => setErr(e instanceof ApiError ? e.message : "发送失败"),
  })

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setErr(null)
    if (!target.all && (target.role_ids?.length ?? 0) + (target.group_ids?.length ?? 0) === 0) {
      setErr("请至少选择一种受众")
      return
    }
    const input: NotificationSendInput = { target, category, link_url: linkURL || undefined }
    if (templateCode) {
      input.template = templateCode
      if (varsJSON.trim()) {
        try {
          input.vars = JSON.parse(varsJSON)
        } catch {
          setErr("变量必须是合法 JSON")
          return
        }
      }
    } else {
      if (!title.trim() || !content.trim()) {
        setErr("标题与内容必填，或改用模板")
        return
      }
      input.title = title
      input.content = content
    }
    sendMutation.mutate(input)
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header>
        <h1 className="text-2xl font-semibold">发送通知</h1>
        <p className="text-sm text-muted-foreground">
          直接编辑或选择一个模板，受众采用并集模式投递。
        </p>
      </header>

      <form className="grid gap-4 max-w-2xl" onSubmit={handleSubmit}>
        <div>
          <Label className="mb-2 block text-xs">使用模板（可选）</Label>
          <Select
            value={templateCode === "" ? "__none" : templateCode}
            onValueChange={(v) => setTemplateCode(v === "__none" ? "" : v)}
          >
            <SelectTrigger className="w-full">
              <SelectValue placeholder="— 不使用模板，手填标题/内容 —" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__none">— 不使用模板，手填标题/内容 —</SelectItem>
              {(tplQuery.data?.items ?? [])
                .filter((t) => t.enabled)
                .map((t) => (
                  <SelectItem key={t.id} value={t.code}>
                    {t.code} · {t.title}
                  </SelectItem>
                ))}
            </SelectContent>
          </Select>
        </div>

        {!templateCode && (
          <>
            <div>
              <Label className="mb-2 block text-xs">标题</Label>
              <Input value={title} onChange={(e) => setTitle(e.target.value)} />
            </div>
            <div>
              <Label className="mb-2 block text-xs">内容</Label>
              <RichTextEditor
                value={content}
                onChange={setContent}
                minRows={6}
                placeholder="支持富文本…"
              />
            </div>
          </>
        )}

        {templateCode && (
          <div>
            <Label className="mb-2 block text-xs">模板变量（JSON，e.g. {"{"}"username":"张三"{"}"}）</Label>
            {/* 结构化 JSON 输入：保持原生 textarea，富文本编辑器会破坏 JSON 格式 */}
            <textarea
              className="min-h-[80px] w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs"
              value={varsJSON}
              onChange={(e) => setVarsJSON(e.target.value)}
              placeholder='{"username":"张三","amount":"100"}'
            />
          </div>
        )}

        <div className="grid grid-cols-2 gap-3">
          <div>
            <Label className="mb-2 block text-xs">分类</Label>
            <Input value={category} onChange={(e) => setCategory(e.target.value)} />
          </div>
          <div>
            <Label className="mb-2 block text-xs">点击跳转的站内路径（可选）</Label>
            <Input
              value={linkURL}
              placeholder="/orders/订单号"
              onChange={(e) => setLinkURL(e.target.value)}
            />
          </div>
        </div>

        <TargetSelector value={target} onChange={setTarget} />

        {err && <div className="text-sm text-destructive">{err}</div>}

        <div className="flex justify-end">
          <Button type="submit" disabled={sendMutation.isPending}>
            <SendIcon className="mr-2 size-4" />
            {sendMutation.isPending ? "发送中..." : "发送"}
          </Button>
        </div>
      </form>
    </div>
  )
}
