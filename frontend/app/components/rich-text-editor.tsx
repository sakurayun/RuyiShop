import * as React from "react"
import { sanitizeRichHTML } from "~/lib/sanitize-html"
import { EditorContent, useEditor } from "@tiptap/react"
import StarterKit from "@tiptap/starter-kit"
import Link from "@tiptap/extension-link"
import Placeholder from "@tiptap/extension-placeholder"
import Image from "@tiptap/extension-image"
import { TaskItem, TaskList } from "@tiptap/extension-list"
import { Table, TableCell, TableHeader, TableRow } from "@tiptap/extension-table"
import { Markdown } from "@tiptap/markdown"
import { mergeAttributes } from "@tiptap/core"
import {
  BoldIcon,
  CodeIcon,
  DownloadIcon,
  EyeIcon,
  ImagePlusIcon,
  ItalicIcon,
  LinkIcon,
  ListIcon,
  ListOrderedIcon,
  ListTodoIcon,
  Loader2Icon,
  PaperclipIcon,
  QuoteIcon,
  RedoIcon,
  RemoveFormattingIcon,
  SeparatorHorizontalIcon,
  StrikethroughIcon,
  TableIcon,
  UndoIcon,
} from "lucide-react"

import { cn } from "~/lib/utils"
import { API_BASE } from "~/lib/api"
import { filesApi } from "~/lib/api/files"
import { toast } from "sonner"
import {
  acquireAuthBlobUrl,
  acquireAuthFileLinkUrl,
  releaseAuthBlobUrl,
  releaseAuthFileLinkUrl,
} from "~/components/auth-image"
import { ImageLightbox, type LightboxImage } from "~/components/image-lightbox"
import { Progress } from "~/components/ui/progress"

// 受控富文本编辑器：value/onChange 用 HTML 字符串。
// 支持 Markdown 的全部排版（代码块除外）：标题 H1–H6、粗体、斜体、删除线、链接、图片、
// 无序 / 有序 / 任务列表、引用、分割线、表格、换行（Shift+Enter）。
// Markdown 语法可以直接敲（如「## 」「- [ ] 」「> 」「---」「**粗**」「~~删~~」），
// 粘贴纯文本 Markdown 时自动转换成对应格式；存储仍是 HTML。
//
// 用 dangerouslySetInnerHTML 在前台展示时，请保证 HTML 来自可信源（管理员）；
// 或在后端做 html sanitize（bluemonday）作为额外保护。

type Props = {
  value: string
  onChange: (html: string) => void
  placeholder?: string
  className?: string
  minRows?: number
  disabled?: boolean
  /** 用于"插入图片"的上传 file scene，默认 mall（公开） */
  imageScene?: string
  /**
   * 用于"插入附件"的上传 file scene，默认 attachment（通用附件，登录可见，不归属店铺；公告、通知等用）。
   * 编辑店铺内容时传 mall-attachment，并同时传 uploadMerchantId：商品内容（详情、交付步骤、Q&A、评价回复）
   * 与店铺资料页的「店铺简介」。
   */
  attachmentScene?: string
  /** 附件归属的店铺（X-Merchant-Id）：商品内容传商品所在店铺，店铺简介传当前店铺；附件记到那家店 */
  uploadMerchantId?: number
  /** 是否显示「插入图片 / 附件」按钮。公开页访客无上传权限，应传 false。默认 true。 */
  allowUploads?: boolean
}

// dataAttr 声明一个可存活于 getHTML() 的自定义 data-* 属性。
function dataAttr(name: string) {
  return {
    default: null as string | null,
    parseHTML: (el: HTMLElement) => el.getAttribute(name),
    renderHTML: (attrs: Record<string, unknown>) =>
      attrs[name] ? { [name]: String(attrs[name]) } : {},
  }
}

// AttachmentLink 扩展 Link，让附件链接携带「是否可下载 / 文件名 / MIME」标记。
// 这些 data-* 属性在 getHTML() 与后端 SanitizeHTML(UGCPolicy + AllowAttrs) 后都会存活，
// RichTextView 据此决定渲染「下载」还是「仅预览」。
const AttachmentLink = Link.extend({
  addAttributes() {
    return {
      ...this.parent?.(),
      "data-attachment": dataAttr("data-attachment"),
      "data-download": dataAttr("data-download"),
      "data-name": dataAttr("data-name"),
      "data-mime": dataAttr("data-mime"),
    }
  },
})

// 编辑器内的 <img>：受保护 /api/v1/files/:id 资源用授权 fetch 拉成 blob URL 显示，
// 节点 attrs.src 保持原始受保护 URL，getHTML() 输出不变（存库 / 给 RichTextView 渲染都正确）。
const AuthAwareImage = Image.extend({
  addNodeView() {
    return ({ node, HTMLAttributes }) => {
      const dom = document.createElement("img")
      const attrs = mergeAttributes(this.options.HTMLAttributes ?? {}, HTMLAttributes)
      for (const [k, v] of Object.entries(attrs)) {
        if (v == null) continue
        dom.setAttribute(k, String(v))
      }
      const rawSrc = (node.attrs.src as string | null) ?? ""
      let acquiredKey: string | null = null
      let cancelled = false
      if (isAppFileUrl(rawSrc)) {
        dom.setAttribute("src", TRANSPARENT_PIXEL)
        acquiredKey = rawSrc
        acquireAuthBlobUrl(rawSrc)
          .then((url) => {
            if (cancelled) return
            dom.setAttribute("src", url)
          })
          .catch(() => {
            // 加载失败保持透明像素占位
          })
      }
      return {
        dom,
        destroy() {
          cancelled = true
          if (acquiredKey) releaseAuthBlobUrl(acquiredKey)
        },
      }
    }
  },
})

// looksLikeMarkdown 粘贴的纯文本是否带 Markdown 语法；普通文字仍按原样粘贴。
const MD_BLOCK_RE =
  /^(?:\s{0,3}#{1,6}\s|\s*[-*+]\s+\[[ xX]\]\s|\s*[-*+]\s|\s*\d+[.)]\s|\s*>\s?|\s*(?:[-*_]\s*){3,}$|\s*\|.*\|\s*$)/m
const MD_INLINE_RE =
  /(\*\*[^*\n]+\*\*|__[^_\n]+__|~~[^~\n]+~~|!?\[[^\]\n]*\]\([^)\s]+\))/
function looksLikeMarkdown(text: string): boolean {
  return MD_BLOCK_RE.test(text) || MD_INLINE_RE.test(text)
}

type MDNode = { type?: string; text?: string; content?: MDNode[] }

// liftBlockImages Markdown 里图片常写在段落中间（![](..)），而本编辑器的图片是块级节点，
// 段落里放不下：把图片拆出来放在段落之间，前后文字各成一段；列表项仍以段落开头。
function liftBlockImages(node: MDNode): MDNode {
  if (!node.content) return node
  const out: MDNode[] = []
  for (const raw of node.content) {
    const child = liftBlockImages(raw)
    if (child.type !== "paragraph" || !child.content?.some((c) => c.type === "image")) {
      out.push(child)
      continue
    }
    let run: MDNode[] = []
    const flush = () => {
      // 拆开后段落首尾的空白（原本夹在图片两侧）去掉，与重新载入 HTML 时的结果一致。
      const first = run[0]
      const last = run[run.length - 1]
      if (first?.type === "text") run[0] = { ...first, text: (first.text ?? "").trimStart() }
      if (last?.type === "text") {
        const cur = run[run.length - 1]
        run[run.length - 1] = { ...cur, text: (cur.text ?? "").trimEnd() }
      }
      run = run.filter((c) => c.type !== "text" || (c.text ?? "") !== "")
      if (run.length > 0) out.push({ ...child, content: run })
      run = []
    }
    for (const c of child.content) {
      if (c.type === "image") {
        flush()
        out.push(c)
      } else {
        run.push(c)
      }
    }
    flush()
  }
  if ((node.type === "listItem" || node.type === "taskItem") && out[0]?.type !== "paragraph") {
    out.unshift({ type: "paragraph" })
  }
  return { ...node, content: out }
}

export function RichTextEditor({
  value,
  onChange,
  placeholder,
  className,
  minRows = 6,
  disabled,
  imageScene = "mall",
  attachmentScene = "attachment",
  uploadMerchantId,
  allowUploads = true,
}: Props) {
  // handlePaste 在 useEditor 之前定义，用 ref 拿到编辑器实例。
  const editorRef = React.useRef<ReturnType<typeof useEditor>>(null)
  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        heading: { levels: [1, 2, 3, 4, 5, 6] },
        // StarterKit v3 自带 link；这里用下面的 AttachmentLink（带附件标记），避免重名冲突。
        link: false,
      }),
      TaskList,
      TaskItem.configure({ nested: true }),
      Table.configure({ resizable: false }),
      TableRow,
      TableHeader,
      TableCell,
      Markdown,
      AttachmentLink.configure({
        openOnClick: false,
        autolink: true,
        protocols: ["http", "https", "mailto"],
        HTMLAttributes: {
          class: "underline underline-offset-2 text-primary",
          rel: "noopener noreferrer nofollow",
          target: "_blank",
        },
      }),
      AuthAwareImage.configure({
        inline: false,
        allowBase64: false,
        HTMLAttributes: {
          class: "max-w-full rounded-md",
        },
      }),
      Placeholder.configure({
        placeholder: placeholder ?? "在此输入…",
        emptyEditorClass:
          "before:content-[attr(data-placeholder)] before:text-muted-foreground before:float-left before:pointer-events-none before:h-0",
      }),
    ],
    content: value || "",
    editable: !disabled,
    immediatelyRender: false,
    editorProps: {
      attributes: {
        class: cn(
          "rte-content focus:outline-none",
          "min-h-(--editor-min-h) px-3 py-2",
        ),
      },
      // 粘贴纯文本 Markdown（没有 text/html 时）→ 解析成对应排版；从网页复制的带格式内容照旧。
      handlePaste: (_view, event) => {
        const data = event.clipboardData
        const text = data?.getData("text/plain") ?? ""
        if (!text || data?.getData("text/html") || !looksLikeMarkdown(text)) return false
        const ed = editorRef.current
        if (!ed?.markdown) return false
        try {
          return ed.commands.insertContent(liftBlockImages(ed.markdown.parse(text)))
        } catch {
          // 结构无法放进当前位置（极少见）：退回浏览器默认的纯文本粘贴。
          return false
        }
      },
    },
    onUpdate: ({ editor }) => {
      const html = editor.getHTML()
      onChange(html === "<p></p>" ? "" : html)
    },
  })

  editorRef.current = editor

  // 外部 value 变化时同步（仅在不是当前用户输入时）
  React.useEffect(() => {
    if (!editor) return
    const current = editor.getHTML()
    const next = value || ""
    if (current === next || (current === "<p></p>" && next === "")) return
    editor.commands.setContent(next || "", { emitUpdate: false })
  }, [value, editor])

  if (!editor) {
    return (
      <div
        className={cn(
          "rounded-md border bg-background",
          className,
        )}
        style={
          {
            "--editor-min-h": `${minRows * 1.5}rem`,
          } as React.CSSProperties
        }
      >
        <div className="px-3 py-2 text-sm text-muted-foreground">加载编辑器…</div>
      </div>
    )
  }

  return (
    <div
      className={cn(
        "rounded-md border bg-background overflow-hidden focus-within:ring-3 focus-within:ring-ring/30 focus-within:border-ring transition-[box-shadow,border-color]",
        disabled && "opacity-60 pointer-events-none",
        className,
      )}
      style={
        {
          "--editor-min-h": `${minRows * 1.5}rem`,
        } as React.CSSProperties
      }
    >
      <Toolbar
        editor={editor}
        imageScene={imageScene}
        attachmentScene={attachmentScene}
        uploadMerchantId={uploadMerchantId}
        allowUploads={allowUploads}
      />
      <EditorContent editor={editor} className="text-sm" />
    </div>
  )
}

function Toolbar({
  editor,
  imageScene,
  attachmentScene,
  uploadMerchantId,
  allowUploads,
}: {
  editor: EditorInstance
  imageScene: string
  attachmentScene: string
  uploadMerchantId?: number
  allowUploads: boolean
}) {
  const imageInputRef = React.useRef<HTMLInputElement>(null)
  const attachInputRef = React.useRef<HTMLInputElement>(null)
  // 附件插入时是否允许用户下载：开→下载按钮；关→仅内联预览。
  const [attachDownloadable, setAttachDownloadable] = React.useState(true)
  const [uploading, setUploading] = React.useState<"image" | "attach" | null>(
    null,
  )
  const [uploadProgress, setUploadProgress] = React.useState<{
    name: string
    loaded: number
    total: number
  } | null>(null)

  const setLink = () => {
    const prev = editor.getAttributes("link").href as string | undefined
    const url = window.prompt("链接 URL（留空则取消链接）", prev ?? "https://")
    if (url === null) return
    if (url === "") {
      editor.chain().focus().extendMarkRange("link").unsetLink().run()
      return
    }
    editor
      .chain()
      .focus()
      .extendMarkRange("link")
      .setLink({ href: url })
      .run()
  }

  // 上传 → 直接以绝对 URL 插入。绝对 URL 让 HTML 跨 origin 可读（编辑器 / 公共详情页都用同一份内容）
  const handleUpload = async (
    file: File,
    scene: string,
    kind: "image" | "attach",
  ) => {
    setUploading(kind)
    setUploadProgress({ name: file.name, loaded: 0, total: file.size })
    try {
      const meta = await filesApi.uploadWithProgress(scene, file, {
        ownerType: "richtext",
        // 店铺只对附件有意义（图片场景不归属店铺）
        merchantId: kind === "attach" ? uploadMerchantId : undefined,
        onProgress: (loaded, total) => {
          setUploadProgress({
            name: file.name,
            loaded,
            total: total || file.size,
          })
        },
      })
      const absoluteUrl = `${API_BASE}${meta.url ?? `/api/v1/files/${meta.public_id}`}`
      if (kind === "image") {
        editor.chain().focus().setImage({ src: absoluteUrl, alt: file.name }).run()
      } else {
        // 附件：插入文件名链接 + 📎，携带 data-* 下载标记，新窗口打开
        const canDownload = attachDownloadable
        editor
          .chain()
          .focus()
          .insertContent({
            type: "text",
            marks: [
              {
                type: "link",
                attrs: {
                  href: absoluteUrl,
                  target: "_blank",
                  "data-attachment": "1",
                  "data-download": canDownload ? "1" : "0",
                  "data-name": file.name,
                  "data-mime": file.type || "",
                },
              },
            ],
            text: `${canDownload ? "📎" : "👁"} ${file.name}`,
          })
          .insertContent(" ")
          .run()
      }
      toast.success(kind === "image" ? "图片已插入" : "附件已插入")
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "上传失败")
    } finally {
      setUploading(null)
      setUploadProgress(null)
    }
  }

  const onPickImage = (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    e.target.value = ""
    if (f) handleUpload(f, imageScene, "image")
  }
  const onPickAttach = (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    e.target.value = ""
    if (f) handleUpload(f, attachmentScene, "attach")
  }

  return (
    <div className="border-b bg-muted/40">
    <div className="flex flex-wrap items-center gap-0.5 px-1.5 py-1">
      <Btn
        title="撤销"
        onClick={() => editor.chain().focus().undo().run()}
        disabled={!editor.can().undo()}
      >
        <UndoIcon />
      </Btn>
      <Btn
        title="重做"
        onClick={() => editor.chain().focus().redo().run()}
        disabled={!editor.can().redo()}
      >
        <RedoIcon />
      </Btn>
      <Sep />
      <HeadingSelect editor={editor} />
      <Sep />
      <Btn
        title="粗体"
        active={editor.isActive("bold")}
        onClick={() => editor.chain().focus().toggleBold().run()}
      >
        <BoldIcon />
      </Btn>
      <Btn
        title="斜体"
        active={editor.isActive("italic")}
        onClick={() => editor.chain().focus().toggleItalic().run()}
      >
        <ItalicIcon />
      </Btn>
      <Btn
        title="删除线（~~文字~~）"
        active={editor.isActive("strike")}
        onClick={() => editor.chain().focus().toggleStrike().run()}
      >
        <StrikethroughIcon />
      </Btn>
      <Btn
        title="行内代码"
        active={editor.isActive("code")}
        onClick={() => editor.chain().focus().toggleCode().run()}
      >
        <CodeIcon />
      </Btn>
      <Btn
        title="清除格式"
        onClick={() => editor.chain().focus().unsetAllMarks().clearNodes().run()}
      >
        <RemoveFormattingIcon />
      </Btn>
      <Sep />
      <Btn
        title="无序列表"
        active={editor.isActive("bulletList")}
        onClick={() => editor.chain().focus().toggleBulletList().run()}
      >
        <ListIcon />
      </Btn>
      <Btn
        title="有序列表"
        active={editor.isActive("orderedList")}
        onClick={() => editor.chain().focus().toggleOrderedList().run()}
      >
        <ListOrderedIcon />
      </Btn>
      <Btn
        title="任务列表（- [ ] ）"
        active={editor.isActive("taskList")}
        onClick={() => editor.chain().focus().toggleTaskList().run()}
      >
        <ListTodoIcon />
      </Btn>
      <Btn
        title="引用"
        active={editor.isActive("blockquote")}
        onClick={() => editor.chain().focus().toggleBlockquote().run()}
      >
        <QuoteIcon />
      </Btn>
      <Btn
        title="分割线（---）"
        onClick={() => editor.chain().focus().setHorizontalRule().run()}
      >
        <SeparatorHorizontalIcon />
      </Btn>
      <Btn
        title="插入表格"
        active={editor.isActive("table")}
        disabled={editor.isActive("table")}
        onClick={() =>
          editor.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run()
        }
      >
        <TableIcon />
      </Btn>
      <Sep />
      <Btn
        title="链接"
        active={editor.isActive("link")}
        onClick={setLink}
      >
        <LinkIcon />
      </Btn>
      {allowUploads && (
        <>
          <Btn
            title="插入图片"
            disabled={uploading !== null}
            onClick={() => imageInputRef.current?.click()}
          >
            {uploading === "image" ? (
              <Loader2Icon className="animate-spin" />
            ) : (
              <ImagePlusIcon />
            )}
          </Btn>
          <Btn
            title="插入附件"
            disabled={uploading !== null}
            onClick={() => attachInputRef.current?.click()}
          >
            {uploading === "attach" ? (
              <Loader2Icon className="animate-spin" />
            ) : (
              <PaperclipIcon />
            )}
          </Btn>
          {/* 附件可下载开关：控制随后插入的附件是「下载」还是「仅预览」 */}
          <button
            type="button"
            onClick={() => setAttachDownloadable((v) => !v)}
            aria-pressed={attachDownloadable}
            title={
              attachDownloadable
                ? "新附件：允许下载（点击切换为仅预览）"
                : "新附件：仅预览（点击切换为允许下载）"
            }
            className={cn(
              "inline-flex h-7 items-center gap-1 rounded-md px-1.5 text-[10px] font-medium tracking-tight transition-colors active:scale-[0.96]",
              attachDownloadable
                ? "text-emerald-700 hover:bg-emerald-50 dark:text-emerald-300"
                : "text-muted-foreground hover:bg-background hover:text-foreground",
            )}
          >
            {attachDownloadable ? (
              <DownloadIcon className="size-3" />
            ) : (
              <EyeIcon className="size-3" />
            )}
            {attachDownloadable ? "可下载" : "仅预览"}
          </button>
          {/* 隐藏的文件选择器 */}
          <input
            ref={imageInputRef}
            type="file"
            accept="image/*"
            className="hidden"
            onChange={onPickImage}
          />
          <input
            ref={attachInputRef}
            type="file"
            className="hidden"
            onChange={onPickAttach}
          />
        </>
      )}
    </div>
      {editor.isActive("table") && <TableBar editor={editor} />}
      {uploading && (
        <div className="flex items-center gap-2 px-3 pb-1.5 text-[11px] text-muted-foreground tabular-nums">
          <span className="inline-flex items-center gap-1">
            <Loader2Icon className="size-3 animate-spin" />
            {uploading === "image" ? "图片上传中" : "附件上传中"}
          </span>
          {uploadProgress && (
            <>
              <span className="truncate text-foreground/70">
                {uploadProgress.name}
              </span>
              {uploadProgress.total > 0 && (
                <span>
                  {Math.round((uploadProgress.loaded / uploadProgress.total) * 100)}%
                </span>
              )}
            </>
          )}
          <Progress
            className="h-1 flex-1"
            value={
              uploadProgress && uploadProgress.total > 0
                ? (uploadProgress.loaded / uploadProgress.total) * 100
                : 0
            }
            indeterminate={!uploadProgress || uploadProgress.total === 0}
          />
        </div>
      )}
    </div>
  )
}

type EditorInstance = NonNullable<ReturnType<typeof useEditor>>

const HEADING_LEVELS = [1, 2, 3, 4, 5, 6] as const

// HeadingSelect 段落 / H1–H6 切换（对应 Markdown 的「# 」到「###### 」）。
function HeadingSelect({ editor }: { editor: EditorInstance }) {
  const current =
    HEADING_LEVELS.find((l) => editor.isActive("heading", { level: l })) ?? 0
  return (
    <select
      aria-label="段落格式"
      title="段落格式"
      value={current}
      onChange={(e) => {
        const level = Number(e.target.value)
        const chain = editor.chain().focus()
        if (level === 0) chain.setParagraph().run()
        else chain.setHeading({ level: level as (typeof HEADING_LEVELS)[number] }).run()
      }}
      className="h-7 rounded-md bg-transparent px-1.5 text-xs font-medium text-foreground/80 transition-colors hover:bg-background focus:bg-background focus:outline-none"
    >
      <option value={0}>正文</option>
      {HEADING_LEVELS.map((l) => (
        <option key={l} value={l}>
          标题 {l}
        </option>
      ))}
    </select>
  )
}

// TableBar 光标在表格内时出现：增删行列、切换表头行、删除表格。
function TableBar({ editor }: { editor: EditorInstance }) {
  const act = (label: string, run: () => boolean, danger = false) => (
    <button
      key={label}
      type="button"
      onClick={() => run()}
      className={cn(
        "inline-flex h-6 items-center rounded-md px-1.5 text-[11px] font-medium transition-colors active:scale-[0.96]",
        danger
          ? "text-destructive hover:bg-destructive/10"
          : "text-foreground/70 hover:bg-background hover:text-foreground",
      )}
    >
      {label}
    </button>
  )
  const c = () => editor.chain().focus()
  return (
    <div className="flex flex-wrap items-center gap-0.5 border-t border-dashed px-1.5 py-1">
      <span className="mr-1 px-1 text-[11px] text-muted-foreground">表格</span>
      {act("上方插入行", () => c().addRowBefore().run())}
      {act("下方插入行", () => c().addRowAfter().run())}
      {act("左侧插入列", () => c().addColumnBefore().run())}
      {act("右侧插入列", () => c().addColumnAfter().run())}
      {act("删除行", () => c().deleteRow().run())}
      {act("删除列", () => c().deleteColumn().run())}
      {act("切换表头行", () => c().toggleHeaderRow().run())}
      {act("删除表格", () => c().deleteTable().run(), true)}
    </div>
  )
}

function Sep() {
  return <span className="mx-1 h-5 w-px bg-border" aria-hidden />
}

function Btn({
  children,
  active,
  disabled,
  title,
  onClick,
}: {
  children: React.ReactNode
  active?: boolean
  disabled?: boolean
  title: string
  onClick: () => void
}) {
  return (
    <button
      type="button"
      title={title}
      aria-pressed={active}
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "inline-flex h-7 w-7 items-center justify-center rounded-md text-foreground/70 transition-colors hover:bg-background hover:text-foreground active:scale-[0.95] disabled:opacity-40 disabled:hover:bg-transparent [&_svg]:size-3.5",
        active && "bg-foreground text-background hover:bg-foreground hover:text-background",
      )}
    >
      {children}
    </button>
  )
}

// 匹配指向受保护文件接口的 URL（相对或绝对）。
// 这些资源需要 Authorization header 才能访问，不能让浏览器原生 <img> / <a> 直接拉。
const PROTECTED_FILE_RE = /(?:^|\/)api\/v1\/files\/[0-9A-Za-z]{32}(?:\?[^\s"]*)?$/

// isAppFileUrl：只有解析后落在本站（当前 origin 或 API_BASE 的 origin）的受保护文件地址
// 才按受保护文件处理（授权拉取）；外站同形地址保持普通外链，不去拉取、不改写。
export function isAppFileUrl(raw: string): boolean {
  if (!raw || /^(blob:|data:)/i.test(raw)) return false
  if (!PROTECTED_FILE_RE.test(raw)) return false
  if (typeof window === "undefined") return false
  let u: URL
  try {
    u = new URL(raw, window.location.href)
  } catch {
    return false
  }
  if (u.protocol !== "http:" && u.protocol !== "https:") return false
  if (u.origin === window.location.origin) return true
  if (!API_BASE) return false
  try {
    return u.origin === new URL(API_BASE, window.location.href).origin
  } catch {
    return false
  }
}

// 「仅预览」的图片附件：点击后在灯箱里用 <img> 显示，不打开 blob 文档。
const PREVIEWABLE_IMAGE_RE = /^image\//i

function isPreviewImageAnchor(a: Element): boolean {
  return (
    a.getAttribute("data-download") === "0" &&
    PREVIEWABLE_IMAGE_RE.test(a.getAttribute("data-mime") ?? "")
  )
}

type ProtectedRefKind = "image" | "link"

function refKey(kind: ProtectedRefKind, raw: string): string {
  return `${kind}:${raw}`
}

// 1x1 透明 PNG，作为图片占位 src，避免浏览器在 effect 跑之前对原始 URL 发起 GET。
const TRANSPARENT_PIXEL =
  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII="

// 在写入 DOM 前预处理 HTML：把 /api/v1/files/:id 的 src/href 暂存到 data-* 上，
// src 替换成 1x1 透明占位，href 替换成 "#"，避免初始渲染就触发 401 GET。
function rewriteProtectedHTML(html: string): string {
  if (!html) return html
  if (typeof document === "undefined") return html
  const tpl = document.createElement("template")
  tpl.innerHTML = html
  // data-auth-* 只能由这里写入；内容里自带的一律去掉。
  for (const el of Array.from(
    tpl.content.querySelectorAll("[data-auth-src],[data-auth-href]"),
  )) {
    el.removeAttribute("data-auth-src")
    el.removeAttribute("data-auth-href")
  }
  for (const img of Array.from(tpl.content.querySelectorAll("img"))) {
    const raw = img.getAttribute("src") ?? ""
    if (!isAppFileUrl(raw)) continue
    img.setAttribute("data-auth-src", raw)
    img.setAttribute("src", TRANSPARENT_PIXEL)
  }
  for (const a of Array.from(tpl.content.querySelectorAll("a"))) {
    const raw = a.getAttribute("href") ?? ""
    if (!isAppFileUrl(raw)) continue
    a.setAttribute("data-auth-href", raw)
    a.setAttribute("href", "#")
  }
  return tpl.innerHTML
}

// decorateRichHTML 展示端的只读修饰：任务清单的复选框只读；表格包一层可横向滚动的容器，
// 窄屏上不把页面撑宽。
function decorateRichHTML(html: string): string {
  if (!html || typeof document === "undefined") return html
  const tpl = document.createElement("template")
  tpl.innerHTML = html
  for (const input of Array.from(tpl.content.querySelectorAll("input"))) {
    // 只有任务清单的复选框是合法内容；其它输入框一律去掉（后端白名单之外的纵深防御）。
    if (input.getAttribute("type") !== "checkbox") {
      input.remove()
      continue
    }
    input.setAttribute("disabled", "")
    input.setAttribute("tabindex", "-1")
  }
  for (const table of Array.from(tpl.content.querySelectorAll("table"))) {
    if (table.parentElement?.classList.contains("rte-table-wrap")) continue
    const wrap = document.createElement("div")
    wrap.className = "rte-table-wrap"
    table.replaceWith(wrap)
    wrap.appendChild(table)
  }
  return tpl.innerHTML
}

type ProtectedRef = { kind: ProtectedRefKind; raw: string }

// 收集 HTML 中所有本站 /api/v1/files/:id 的 src/href，去重返回。
// <img> 与「仅预览」的图片附件按 image 取（<img> 显示）；其余附件按 link 取（只能下载）。
export function collectProtectedRefs(html: string): ProtectedRef[] {
  if (!html || typeof document === "undefined") return []
  const tpl = document.createElement("template")
  tpl.innerHTML = html
  const refs = new Map<string, ProtectedRef>()
  const add = (kind: ProtectedRefKind, raw: string) =>
    refs.set(refKey(kind, raw), { kind, raw })
  for (const img of Array.from(tpl.content.querySelectorAll("img"))) {
    const raw = img.getAttribute("src") ?? ""
    if (isAppFileUrl(raw)) add("image", raw)
  }
  for (const a of Array.from(tpl.content.querySelectorAll("a"))) {
    const raw = a.getAttribute("href") ?? ""
    if (!isAppFileUrl(raw)) continue
    add(isPreviewImageAnchor(a) ? "image" : "link", raw)
  }
  return Array.from(refs.values())
}

// 用已解析的映射（refKey → URL），把占位符 HTML 中的 src/href 替换成真实地址；
// 未解析的保持占位（透明像素 / "#"）。
// 附件链接绝不会成为可导航的同源 blob 文档：
// - blob 地址（本站代理拉取的，类型固定 octet-stream）一律带 download、不开新窗口；
// - 「仅预览」的图片附件不改 href，点击时在灯箱里用 <img> 显示；
// - 签名直链（S3 / CDN，跨源）保持原逻辑：仅预览开新窗口，其余补 download。
export function applyBlobMap(
  safeHtml: string,
  blobMap: Map<string, string>,
): string {
  if (!safeHtml || typeof document === "undefined") return safeHtml
  if (blobMap.size === 0) return safeHtml
  const tpl = document.createElement("template")
  tpl.innerHTML = safeHtml
  for (const img of Array.from(
    tpl.content.querySelectorAll<HTMLImageElement>("img[data-auth-src]"),
  )) {
    const raw = img.getAttribute("data-auth-src") ?? ""
    const url = blobMap.get(refKey("image", raw))
    if (url) img.setAttribute("src", url)
  }
  for (const a of Array.from(
    tpl.content.querySelectorAll<HTMLAnchorElement>("a[data-auth-href]"),
  )) {
    const raw = a.getAttribute("data-auth-href") ?? ""
    if (isPreviewImageAnchor(a)) {
      // 点击由 RichTextView 拦截打开灯箱；href 保持 "#"。
      a.removeAttribute("download")
      a.removeAttribute("target")
      continue
    }
    const url = blobMap.get(refKey("link", raw))
    if (!url) continue
    a.setAttribute("href", url)
    const name = a.getAttribute("data-name") || (a.textContent ?? "").trim()
    if (url.startsWith("blob:")) {
      a.removeAttribute("target")
      a.setAttribute("download", name || "")
      continue
    }
    // 逐附件下载控制：data-download="0" → 仅预览（新窗口打开，不加 download）；
    // 其余（含旧数据无标记）→ 提供下载。
    if (a.getAttribute("data-download") === "0") {
      a.removeAttribute("download")
      a.setAttribute("target", "_blank")
    } else if (!a.hasAttribute("download")) {
      a.setAttribute("download", name || "")
    }
  }
  return tpl.innerHTML
}

// 公共：渲染富文本 HTML（来自可信源）。
// - 渲染前把 /api/v1/files/:id 的 src/href 改成占位符（透明像素 / "#"），
//   避免浏览器以原始 URL 发起 401 GET；
// - 并发用带 Authorization 的 fetch 取 blob URL，全部就绪后一次性替换。
export function RichTextView({
  html,
  className,
}: {
  html: string
  className?: string
}) {
  const safeHtml = React.useMemo(
    () => decorateRichHTML(rewriteProtectedHTML(sanitizeRichHTML(html))),
    [html],
  )
  const [blobMap, setBlobMap] = React.useState<Map<string, string>>(
    () => new Map(),
  )

  React.useEffect(() => {
    const refs = collectProtectedRefs(html)
    if (refs.length === 0) {
      setBlobMap((prev) => (prev.size === 0 ? prev : new Map()))
      return
    }
    let cancelled = false
    const next = new Map<string, string>()
    Promise.all(
      refs.map(({ kind, raw }) =>
        (kind === "image"
          ? acquireAuthBlobUrl(raw)
          : acquireAuthFileLinkUrl(raw)
        )
          .then((url) => {
            next.set(refKey(kind, raw), url)
          })
          .catch(() => {
            // 单个失败不影响其他资源；占位保留即可
          }),
      ),
    ).then(() => {
      if (cancelled) return
      setBlobMap(next)
    })
    return () => {
      cancelled = true
      for (const { kind, raw } of refs) {
        if (kind === "image") releaseAuthBlobUrl(raw)
        else releaseAuthFileLinkUrl(raw)
      }
    }
  }, [html])

  const finalHtml = React.useMemo(
    () => applyBlobMap(safeHtml, blobMap),
    [safeHtml, blobMap],
  )

  // 「仅预览」的图片附件：在灯箱里用 <img> 显示。
  const [preview, setPreview] = React.useState<LightboxImage | null>(null)
  const onClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const a = (e.target as HTMLElement).closest?.("a[data-auth-href]")
    if (!a || !isPreviewImageAnchor(a)) return
    e.preventDefault()
    const raw = a.getAttribute("data-auth-href") ?? ""
    const url = blobMap.get(refKey("image", raw))
    if (!url) return
    setPreview({ src: url, title: a.getAttribute("data-name") || undefined })
  }

  if (!html) return null
  return (
    <>
      <div
        className={cn("rte-content", className)}
        onClick={onClick}
        // 假定 HTML 来自可信管理员后台，前端不再 sanitize；
        // 严格场景请在后端用 bluemonday 做白名单清洗。
        dangerouslySetInnerHTML={{ __html: finalHtml }}
      />
      {preview ? (
        <ImageLightbox
          images={[preview]}
          index={0}
          onIndexChange={() => {}}
          onClose={() => setPreview(null)}
        />
      ) : null}
    </>
  )
}
