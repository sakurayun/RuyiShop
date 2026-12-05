import { useQuery } from "@tanstack/react-query"
import { PublicShell } from "~/components/public-frame"
import {
  formatLegalTime,
  legalApi,
  type LegalDoc,
  type LegalDocKey,
} from "~/lib/api/legal"
import { sanitizeRichHTML } from "~/lib/sanitize-html"
import { cn } from "~/lib/utils"

/**
 * 《用户协议》《隐私政策》页面。正文在后台编辑、保存即生效（每次打开都读最新的），
 * 与桌面应用里显示的是同一份。
 */
export function LegalPage({ docKey }: { docKey: LegalDocKey }) {
  const q = useQuery({
    queryKey: ["legal", docKey] as const,
    queryFn: () => legalApi.get(docKey),
  })

  return (
    <PublicShell className="h-auto min-h-svh overflow-visible">
      <div className="mx-auto flex min-h-svh w-full max-w-3xl flex-col px-4 py-8 md:py-12">
        <article className="rounded-2xl bg-card p-6 text-card-foreground shadow-sm md:p-10">
          {q.isPending ? (
            <p className="text-sm text-muted-foreground">正在加载…</p>
          ) : q.isError ? (
            <p className="text-sm text-destructive">
              加载失败，请刷新页面重试。
            </p>
          ) : (
            <LegalBody html={q.data.html} meta={legalMeta(q.data)} />
          )}
        </article>
      </div>
    </PublicShell>
  )
}

/** 「版本：2026-10-02 · 更新于 2026-10-02 10:30」。 */
export function legalMeta(doc: Pick<LegalDoc, "version" | "updated_at">) {
  const updated = formatLegalTime(doc.updated_at)
  return `版本：${doc.version}${updated ? ` · 更新于 ${updated}` : ""}`
}

/**
 * 渲染好的协议正文（标题之后插入版本行）。后台编辑页的预览也用它，所见即所得。
 */
export function LegalBody({
  html,
  meta,
  className,
}: {
  html: string
  meta?: string
  className?: string
}) {
  // 版本行放在第一个标题后面：正文里不再手写「版本：」。
  const withMeta =
    meta && html.includes("</h1>")
      ? html.replace(
          "</h1>",
          `</h1><p class="legal-meta">${meta.replace(/[<>&]/g, "")}</p>`
        )
      : html
  return (
    <div
      className={cn(
        "text-sm leading-7 [&_.legal-meta]:text-muted-foreground [&_h1]:mb-2 [&_h1]:text-2xl [&_h1]:font-semibold [&_h2]:mt-8 [&_h2]:mb-3 [&_h2]:text-base [&_h2]:font-semibold [&_h3]:mt-5 [&_h3]:mb-2 [&_h3]:font-semibold [&_li]:my-1 [&_ol]:my-2 [&_ol]:list-decimal [&_ol]:pl-6 [&_p]:my-3 [&_strong]:font-semibold [&_table]:my-4 [&_table]:w-full [&_table]:border-collapse [&_table]:text-left [&_td]:border-b [&_td]:border-border [&_td]:px-2 [&_td]:py-2 [&_td]:align-top [&_th]:border-b [&_th]:border-border [&_th]:px-2 [&_th]:py-2 [&_th]:font-semibold [&_ul]:my-2 [&_ul]:list-disc [&_ul]:pl-6",
        className
      )}
      dangerouslySetInnerHTML={{ __html: sanitizeRichHTML(withMeta) }}
    />
  )
}
