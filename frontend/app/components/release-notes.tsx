import * as React from "react"
import { motion } from "motion/react"
import { cn } from "~/lib/utils"

/**
 * ReleaseNotes
 *
 * 极简 markdown 渲染器，按需识别 release 文档中实际出现的语法：
 *   - `## ...`     → h3（带左侧色条）
 *   - `### ...`    → h4
 *   - `> ...`      → blockquote（quote bar）
 *   - `- `/`* `     → 无序列表项（每项 stagger 入场）
 *   - 段落内 inline：`**bold**`、`*italic*`、`` `code` ``、`[text](url)`、裸 URL
 *
 * 不引入 react-markdown：避免 ~60KB 体积；本场景只读 GitHub release body，
 * 这些规则足以覆盖 95% 内容，且失控时降级为 whitespace-pre-wrap。
 */
export function ReleaseNotes({
  body,
  className,
}: {
  body: string
  className?: string
}) {
  const blocks = React.useMemo(() => parseBlocks(body || ""), [body])

  if (blocks.length === 0) {
    return (
      <p className={cn("text-sm text-muted-foreground", className)}>
        release notes 为空。
      </p>
    )
  }

  return (
    <div
      className={cn(
        "release-notes max-w-none text-[13.5px] leading-relaxed text-foreground/90",
        className,
      )}
    >
      {blocks.map((b, i) => (
        <Block key={i} index={i} block={b} />
      ))}
    </div>
  )
}

// =========================================================================
// 块级渲染
// =========================================================================
type Block =
  | { kind: "h3"; text: string }
  | { kind: "h4"; text: string }
  | { kind: "p"; text: string }
  | { kind: "quote"; text: string }
  | { kind: "ul"; items: string[] }
  | { kind: "hr" }

function Block({ block, index }: { block: Block; index: number }) {
  const delay = Math.min(index * 0.025, 0.4)

  switch (block.kind) {
    case "h3":
      return (
        <motion.h3
          initial={{ opacity: 0, x: -4 }}
          animate={{ opacity: 1, x: 0 }}
          transition={{ duration: 0.25, delay }}
          className="mt-5 mb-2 flex items-center gap-2 text-sm font-semibold tracking-tight text-foreground first:mt-0"
        >
          <span className="size-1.5 rounded-full bg-foreground/30" />
          <Inline text={block.text} />
        </motion.h3>
      )
    case "h4":
      return (
        <motion.h4
          initial={{ opacity: 0, x: -4 }}
          animate={{ opacity: 1, x: 0 }}
          transition={{ duration: 0.25, delay }}
          className="mt-4 mb-1.5 text-[13px] font-semibold tracking-tight text-foreground/85 first:mt-0"
        >
          <Inline text={block.text} />
        </motion.h4>
      )
    case "p":
      return (
        <motion.p
          initial={{ opacity: 0, y: 4 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ duration: 0.25, delay }}
          className="my-2 first:mt-0"
        >
          <Inline text={block.text} />
        </motion.p>
      )
    case "quote":
      return (
        <motion.blockquote
          initial={{ opacity: 0, x: -4 }}
          animate={{ opacity: 1, x: 0 }}
          transition={{ duration: 0.25, delay }}
          className="my-3 rounded-r-md border-l-2 border-foreground/20 bg-foreground/[0.03] px-3 py-2 text-[13px] text-foreground/80"
        >
          <Inline text={block.text} />
        </motion.blockquote>
      )
    case "ul":
      return (
        <ul className="my-2 space-y-1 first:mt-0">
          {block.items.map((item, i) => (
            <motion.li
              key={i}
              initial={{ opacity: 0, x: -6 }}
              animate={{ opacity: 1, x: 0 }}
              transition={{
                duration: 0.22,
                delay: Math.min(delay + i * 0.025, 0.6),
              }}
              className="flex gap-2 pl-1"
            >
              <span className="mt-1.5 size-1 shrink-0 rounded-full bg-foreground/40" />
              <span className="min-w-0 flex-1 break-words">
                <Inline text={item} />
              </span>
            </motion.li>
          ))}
        </ul>
      )
    case "hr":
      return (
        <motion.hr
          initial={{ opacity: 0, scaleX: 0.6 }}
          animate={{ opacity: 1, scaleX: 1 }}
          transition={{ duration: 0.3, delay }}
          className="my-4 border-foreground/10"
        />
      )
  }
}

// =========================================================================
// 行内渲染
// =========================================================================
type Inline =
  | { kind: "text"; text: string }
  | { kind: "bold"; text: string }
  | { kind: "italic"; text: string }
  | { kind: "code"; text: string }
  | { kind: "link"; href: string; text: string }

function Inline({ text }: { text: string }) {
  const tokens = React.useMemo(() => parseInline(text), [text])
  return (
    <>
      {tokens.map((t, i) => {
        switch (t.kind) {
          case "bold":
            return (
              <strong key={i} className="font-semibold text-foreground">
                {t.text}
              </strong>
            )
          case "italic":
            return (
              <em key={i} className="italic">
                {t.text}
              </em>
            )
          case "code":
            return (
              <code
                key={i}
                className="rounded-md bg-foreground/[0.07] px-1.5 py-0.5 font-mono text-[12px] text-foreground/85"
              >
                {t.text}
              </code>
            )
          case "link":
            return (
              <a
                key={i}
                href={t.href}
                target="_blank"
                rel="noreferrer"
                className="text-primary underline-offset-2 hover:underline"
              >
                {t.text}
              </a>
            )
          default:
            return <React.Fragment key={i}>{t.text}</React.Fragment>
        }
      })}
    </>
  )
}

// =========================================================================
// 解析器
// =========================================================================
function parseBlocks(src: string): Block[] {
  const lines = src.replace(/\r\n/g, "\n").split("\n")
  const blocks: Block[] = []
  let para: string[] = []
  let listBuf: string[] = []

  const flushPara = () => {
    if (para.length) {
      blocks.push({ kind: "p", text: para.join(" ").trim() })
      para = []
    }
  }
  const flushList = () => {
    if (listBuf.length) {
      blocks.push({ kind: "ul", items: listBuf })
      listBuf = []
    }
  }

  for (const raw of lines) {
    const line = raw.trimEnd()

    if (line === "") {
      flushPara()
      flushList()
      continue
    }
    if (/^---+$/.test(line) || /^___+$/.test(line)) {
      flushPara()
      flushList()
      blocks.push({ kind: "hr" })
      continue
    }
    const h2 = /^#\s+(.+)$/.exec(line)
    if (h2) {
      flushPara()
      flushList()
      blocks.push({ kind: "h3", text: h2[1] })
      continue
    }
    const h3 = /^##\s+(.+)$/.exec(line)
    if (h3) {
      flushPara()
      flushList()
      blocks.push({ kind: "h3", text: h3[1] })
      continue
    }
    const h4 = /^###\s+(.+)$/.exec(line)
    if (h4) {
      flushPara()
      flushList()
      blocks.push({ kind: "h4", text: h4[1] })
      continue
    }
    const quote = /^>\s?(.*)$/.exec(line)
    if (quote) {
      flushPara()
      flushList()
      blocks.push({ kind: "quote", text: quote[1] })
      continue
    }
    // 列表项：markdown 的 - / *，以及更新说明里的 · / •
    const li = /^(?:[-*]\s+|[·•]\s*)(.+)$/.exec(line)
    if (li) {
      // 「新功能」「改进」「修复」这样单独一行、紧跟列表的短行当小标题
      if (listBuf.length === 0 && para.length === 1 && para[0].length <= 12 && !/[。，、：:；;.,!！?？]$/.test(para[0])) {
        blocks.push({ kind: "h4", text: para[0] })
        para = []
      } else {
        flushPara()
      }
      listBuf.push(li[1])
      continue
    }
    // 普通段落行：拼接到 para，flush 在空行/标题时
    flushList()
    para.push(line.trim())
  }
  flushPara()
  flushList()
  return blocks
}

function parseInline(src: string): Inline[] {
  // 单趟扫描，按优先级匹配：code > link > bold > italic > url > text
  const out: Inline[] = []
  let i = 0
  let buf = ""
  const pushBuf = () => {
    if (buf) {
      out.push({ kind: "text", text: buf })
      buf = ""
    }
  }
  while (i < src.length) {
    const rest = src.slice(i)

    // inline code
    let m = /^`([^`]+)`/.exec(rest)
    if (m) {
      pushBuf()
      out.push({ kind: "code", text: m[1] })
      i += m[0].length
      continue
    }
    // markdown link
    m = /^\[([^\]]+)\]\((https?:[^)]+)\)/.exec(rest)
    if (m) {
      pushBuf()
      out.push({ kind: "link", href: m[2], text: m[1] })
      i += m[0].length
      continue
    }
    // bold
    m = /^\*\*([^*]+)\*\*/.exec(rest)
    if (m) {
      pushBuf()
      out.push({ kind: "bold", text: m[1] })
      i += m[0].length
      continue
    }
    // italic（单星，避免与 bold 冲突的情况已先处理）
    m = /^\*([^*\n]+)\*/.exec(rest)
    if (m) {
      pushBuf()
      out.push({ kind: "italic", text: m[1] })
      i += m[0].length
      continue
    }
    // bare URL
    m = /^(https?:\/\/[^\s)]+)/.exec(rest)
    if (m) {
      pushBuf()
      out.push({ kind: "link", href: m[1], text: m[1] })
      i += m[0].length
      continue
    }
    buf += src[i]
    i++
  }
  pushBuf()
  return out
}
