import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ExternalLinkIcon, RotateCcwIcon, SaveIcon } from "lucide-react"
import { toast } from "sonner"

import { LegalBody, legalMeta } from "~/components/legal-page"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Checkbox } from "~/components/ui/checkbox"
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "~/components/ui/tabs"
import {
  formatLegalTime,
  legalApi,
  type LegalAdminDoc,
  type LegalDocKey,
} from "~/lib/api/legal"

const DOCS: { key: LegalDocKey; label: string }[] = [
  { key: "terms", label: "用户协议" },
  { key: "privacy", label: "隐私政策" },
]

const adminKey = (key: LegalDocKey) => ["settings", "legal", key] as const

/**
 * 系统设置 → 用户协议与隐私政策。
 *
 * 正文用 Markdown 编辑，保存后立即生效：商城的 /legal 页面和桌面应用的协议窗口
 * 显示的都是这里的内容。勾选「发布为新版本」时版本号更新为保存日期，之后登录的用户
 * 同意的是新版本（登录记录里能看到）。
 */
export default function SystemLegalPage() {
  const [doc, setDoc] = React.useState<LegalDocKey>("terms")
  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-6 p-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight text-balance">
          用户协议与隐私政策
        </h1>
        <p className="mt-1 text-sm text-pretty text-muted-foreground">
          保存后立即生效：商城网页和桌面应用显示的都是这里的正文，用户登录时需要勾选同意。
        </p>
      </header>
      <Tabs value={doc} onValueChange={(v) => setDoc(v as LegalDocKey)}>
        <TabsList>
          {DOCS.map((d) => (
            <TabsTrigger key={d.key} value={d.key}>
              {d.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
      <DocLoader key={doc} docKey={doc} />
    </div>
  )
}

function DocLoader({ docKey }: { docKey: LegalDocKey }) {
  const q = useQuery({
    queryKey: adminKey(docKey),
    queryFn: () => legalApi.adminGet(docKey),
  })
  if (q.isPending) return <Skeleton className="h-[640px] w-full rounded-2xl" />
  if (q.isError || !q.data) {
    return (
      <div className="text-sm text-destructive" role="alert">
        无法加载：{q.error instanceof Error ? q.error.message : ""}
      </div>
    )
  }
  return <Editor docKey={docKey} initial={q.data} />
}

/** 停止输入一会儿再更新预览，避免每个字都请求一次。 */
function useDebounced<T>(value: T, ms: number) {
  const [v, setV] = React.useState(value)
  React.useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms)
    return () => window.clearTimeout(t)
  }, [value, ms])
  return v
}

function Editor({
  docKey,
  initial,
}: {
  docKey: LegalDocKey
  initial: LegalAdminDoc
}) {
  const qc = useQueryClient()
  const [view, setView] = React.useState(initial)
  const [text, setText] = React.useState(initial.markdown)
  const [newVersion, setNewVersion] = React.useState(true)
  const dirty = text !== view.markdown
  const label = DOCS.find((d) => d.key === docKey)?.label ?? ""

  const debounced = useDebounced(text, 400)
  const preview = useQuery({
    queryKey: ["settings", "legal-preview", debounced] as const,
    queryFn: () => legalApi.preview(debounced),
    placeholderData: (prev) => prev,
    staleTime: Infinity,
  })

  const save = useMutation({
    mutationFn: () =>
      legalApi.adminPut(docKey, { markdown: text, new_version: newVersion }),
    onSuccess: (next) => {
      qc.setQueryData(adminKey(docKey), next)
      qc.invalidateQueries({ queryKey: ["legal", docKey] })
      setView(next)
      setText(next.markdown)
      toast.success(
        newVersion
          ? `已发布新版本 ${next.version}，立即生效`
          : "已保存，立即生效"
      )
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  React.useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener("beforeunload", warn)
    return () => window.removeEventListener("beforeunload", warn)
  }, [dirty])

  const updated = formatLegalTime(view.updated_at)

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        <span>
          当前版本{" "}
          <span className="font-mono text-foreground">{view.version}</span>
          {updated ? ` · 更新于 ${updated}` : ""}
        </span>
        <Badge variant={view.customized ? "secondary" : "outline"}>
          {view.customized ? "已自定义" : "默认正文"}
        </Badge>
        {dirty && (
          <Badge
            variant="outline"
            className="border-amber-400/40 text-amber-700"
          >
            有未保存的修改
          </Badge>
        )}
        <a
          href={`/legal/${docKey}`}
          target="_blank"
          rel="noreferrer"
          className="ml-auto inline-flex items-center gap-1 text-foreground underline-offset-4 hover:underline"
        >
          查看线上页面 <ExternalLinkIcon className="size-3.5" />
        </a>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card className="flex flex-col gap-2 p-4">
          <div className="text-sm font-medium">{label}正文（Markdown）</div>
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            spellCheck={false}
            aria-label={`${label}正文`}
            className="min-h-[560px] w-full resize-y rounded-md border border-input bg-transparent p-3 font-mono text-[13px] leading-6 outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
          />
          <p className="text-xs text-muted-foreground">
            第一行「# 标题」就是页面标题；支持「## 小节」、列表、表格、**加粗**
            和 [链接](https://…)，不支持
            HTML。版本号和更新时间会自动显示在标题下面，正文里不用写。
          </p>
        </Card>
        <Card className="flex flex-col gap-2 p-4">
          <div className="flex items-center justify-between text-sm font-medium">
            预览
            {preview.isFetching && (
              <span className="text-xs font-normal text-muted-foreground">
                更新中…
              </span>
            )}
          </div>
          <div className="max-h-[640px] min-h-[560px] overflow-y-auto rounded-md border border-border p-4">
            {preview.data ? (
              <LegalBody html={preview.data.html} meta={legalMeta(view)} />
            ) : preview.isError ? (
              <p className="text-sm text-destructive">
                {preview.error instanceof Error
                  ? preview.error.message
                  : "预览失败"}
              </p>
            ) : (
              <Skeleton className="h-40 w-full" />
            )}
          </div>
        </Card>
      </div>

      <Card className="flex flex-wrap items-center gap-4 p-4">
        <label className="flex items-start gap-2 text-sm">
          <Checkbox
            checked={newVersion}
            onCheckedChange={(v) => setNewVersion(v === true)}
            className="mt-0.5"
          />
          <span>
            发布为新版本
            <span className="block text-xs text-muted-foreground">
              版本号更新为保存日期，之后登录的用户同意的是新版本。只改错别字可以不勾。
            </span>
          </span>
        </label>
        <div className="ml-auto flex flex-wrap gap-2">
          <Button
            type="button"
            variant="outline"
            disabled={text === view.default_markdown}
            onClick={() => {
              setText(view.default_markdown)
              toast.info("已填入默认正文，保存后生效")
            }}
          >
            <RotateCcwIcon />
            恢复默认正文
          </Button>
          <Button
            type="button"
            disabled={!dirty || save.isPending || !text.trim()}
            onClick={() => save.mutate()}
          >
            <SaveIcon />
            {save.isPending ? "保存中…" : "保存并生效"}
          </Button>
        </div>
      </Card>
    </div>
  )
}
