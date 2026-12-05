import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import {
  FileSearch2Icon,
  Loader2Icon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  UploadCloudIcon,
  XIcon,
  SearchIcon,
  ClockIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldLabel,
} from "~/components/ui/field"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table"
import { Skeleton } from "~/components/ui/skeleton"
import { ApiError } from "~/lib/api"
import {
  pageWatermarkApi,
  type PageWatermarkAudit,
  type PageWatermarkLookupResult,
} from "~/lib/api/page-watermark"
import { cn } from "~/lib/utils"

/**
 * 页面盲水印溯源
 *
 * 功能：
 *   1. 拖拽上传疑似泄露截图 → 浏览器内 BlindWatermark.decode() 提取隐形水印
 *   2. 展示解码出的水印图（可视化），并从中读取 token
 *   3. 填入 token → 调 lookup API 反查并展示访问者/IP/UA/时间/页面
 *   4. 展示最近登记列表（audits API）
 *
 * 注意：decode 是纯浏览器 canvas 算法，全程不上传截图到服务端。
 */
export default function SystemPageWatermarkPage() {
  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight">
            <FileSearch2Icon className="size-5 text-emerald-600" />
            页面盲水印溯源
          </h1>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">
            用于安全侧：将疑似泄漏的截图在浏览器内解码提取隐形水印，读取嵌入的
            token，再反查登记时的访问者身份 / IP / UA / 页面路径。截图不上传服务器，decode
            算法全程在浏览器内执行。
          </p>
        </div>
      </header>

      <DecodeCard />
      <LookupCard />
      <AuditsCard />

      <Card className="flex items-start gap-3 rounded-2xl bg-amber-50/50 p-4 text-sm text-amber-900 ring-1 ring-amber-300/30 dark:bg-amber-950/30 dark:text-amber-100">
        <ShieldAlertIcon className="size-4 shrink-0 translate-y-0.5" />
        <div className="space-y-1">
          <div className="font-medium">说明</div>
          <ul className="list-disc space-y-1 pl-5 text-xs leading-relaxed">
            <li>
              盲水印嵌入在全站每个页面视口，肉眼不可见；用户截屏后仍可从截图中解码出 token。
            </li>
            <li>
              <span className="font-medium">登录用户</span>的 token 登记时关联 uid + username；
              <span className="font-medium">未登录访客</span>则关联 localStorage 持久化的 guest-id。
            </li>
            <li>
              decode 是浏览器 canvas 算法（watermark-js-plus），截图不会离开本地。
              提取到水印图后，手动从图中读取 token 填入「token 反查」框。
            </li>
            <li>
              每个浏览器会话（sessionStorage）绑定一个 token；同一账号在不同设备/标签页 token 不同，便于精确定位泄露源头。
            </li>
          </ul>
        </div>
      </Card>
    </div>
  )
}

// ==================== 解码区 ====================

/**
 * DecodeCard：拖拽上传截图，在浏览器内调用 BlindWatermark.decode()，
 * 展示提取出的水印图（可视化），用户从中读取 token。
 */
function DecodeCard() {
  const [file, setFile] = React.useState<File | null>(null)
  const [dragOver, setDragOver] = React.useState(false)
  const [decoding, setDecoding] = React.useState(false)
  const [decodedUrl, setDecodedUrl] = React.useState<string | null>(null)
  const [decodeError, setDecodeError] = React.useState<string | null>(null)
  // compositeTimes 控制「color-burn 加深」迭代次数：
  // 库默认值 3 对原始截图即可显影；JPEG 二次压缩/多次转发后水印变淡，可调高重试
  const [compositeTimes, setCompositeTimes] = React.useState(3)
  const inputRef = React.useRef<HTMLInputElement>(null)

  const onPick = (f: File | undefined | null) => {
    if (!f) return
    setFile(f)
    setDecodedUrl(null)
    setDecodeError(null)
  }

  const onClear = () => {
    setFile(null)
    setDecodedUrl((old) => {
      if (old) URL.revokeObjectURL(old)
      return null
    })
    setDecodeError(null)
  }

  // 卸载时释放 blob URL
  React.useEffect(() => {
    return () => {
      if (decodedUrl) URL.revokeObjectURL(decodedUrl)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const handleDecode = React.useCallback(async () => {
    if (!file) return
    setDecoding(true)
    setDecodeError(null)
    setDecodedUrl(null)

    try {
      // 将 File 读成 data URL 传给 BlindWatermark.decode
      const dataUrl = await fileToDataUrl(file)

      // 动态 import，确保只在客户端执行（SSR 安全）
      const { BlindWatermark } = await import("watermark-js-plus")

      await new Promise<void>((resolve) => {
        BlindWatermark.decode({
          // decode 算法：画图 → 设 color-burn → 用 fillColor 反复 fillRect compositeTimes 次，
          // 把 globalAlpha:0.005 的极淡水印加深显影。
          // 这三个参数与库 1.6.3 源码默认值完全对齐
          compositeOperation: "color-burn",
          compositeTimes,
          fillColor: "#000",
          url: dataUrl,
          onSuccess(src: string) {
            // src 是解码后的水印可视化 base64 图
            setDecodedUrl(src)
            resolve()
          },
        })
        // 兜底超时：若 onSuccess 未触发，10s 后 resolve（图中可能无水印）
        setTimeout(() => resolve(), 10_000)
      })
    } catch (err) {
      setDecodeError(err instanceof Error ? err.message : "解码失败，请检查图片格式")
      toast.error("盲水印解码失败")
    } finally {
      setDecoding(false)
    }
  }, [file, compositeTimes])

  return (
    <Card className="flex flex-col gap-5 p-6">
      <div>
        <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
          <UploadCloudIcon className="size-4 text-foreground/70" />
          第一步：上传截图解码水印
        </h2>
        <p className="mt-1 text-xs text-muted-foreground">
          将疑似泄漏的截图拖拽或点击上传，系统在浏览器内解码提取隐形水印，截图不会上传到服务器。
        </p>
      </div>

      <Field>
        <FieldLabel>选择截图文件</FieldLabel>
        <div
          onClick={() => inputRef.current?.click()}
          onDragOver={(e) => {
            e.preventDefault()
            setDragOver(true)
          }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => {
            e.preventDefault()
            setDragOver(false)
            onPick(e.dataTransfer.files?.[0])
          }}
          className={cn(
            "flex cursor-pointer flex-col items-center justify-center gap-2 rounded-lg border border-dashed bg-muted/30 px-4 py-8 text-sm transition-colors",
            dragOver && "border-primary bg-primary/5",
          )}
        >
          <UploadCloudIcon className="size-6 text-muted-foreground" />
          <div className="text-center">
            <span className="font-medium">点击或拖拽选择截图</span>
            <span className="text-muted-foreground"> · 支持 PNG / JPG</span>
          </div>
          <span className="text-xs text-muted-foreground">
            decode 在浏览器本地执行，不上传服务器
          </span>
          <input
            ref={inputRef}
            type="file"
            accept="image/png,image/jpeg,image/jpg"
            className="hidden"
            onChange={(e) => {
              onPick(e.target.files?.[0])
              e.target.value = ""
            }}
          />
        </div>
        {file && (
          <div className="flex items-center justify-between rounded-md border bg-card px-3 py-2 text-xs">
            <span className="truncate font-medium">{file.name}</span>
            <Button
              size="icon-sm"
              variant="ghost"
              onClick={onClear}
              aria-label="移除"
            >
              <XIcon />
            </Button>
          </div>
        )}
        <FieldDescription>
          上传后点击「开始解码」；若截图中含有页面盲水印，解码图将在下方展示。
        </FieldDescription>
      </Field>

      <Field>
        <FieldLabel>加深迭代次数（compositeTimes）</FieldLabel>
        <div className="flex items-center gap-3">
          <Input
            type="number"
            min={1}
            max={12}
            value={compositeTimes}
            onChange={(e) => {
              const v = Math.round(Number(e.target.value))
              if (v >= 1 && v <= 12) setCompositeTimes(v)
            }}
            className="w-24 font-mono"
          />
          <span className="text-xs text-muted-foreground">
            默认 3（库源码默认值）；JPEG 二次压缩 / 多次转发后水印变淡时可调高至 6~12 重试
          </span>
        </div>
        <FieldDescription>
          decode 算法用 color-burn 混合模式反复叠加纯黑，把 globalAlpha:0.005 的极淡水印加深显影。
          迭代越多显影越深，但超过 12 会引入噪声干扰，建议每次 +3 递增重试。
        </FieldDescription>
      </Field>

      <div className="flex justify-end">
        <Button
          disabled={!file || decoding}
          onClick={handleDecode}
        >
          {decoding ? (
            <>
              <Loader2Icon className="size-4 animate-spin" />
              解码中…
            </>
          ) : (
            "开始解码"
          )}
        </Button>
      </div>

      {decodeError && (
        <div className="rounded-lg border border-destructive/40 bg-destructive/5 px-4 py-3 text-sm text-destructive">
          {decodeError}
        </div>
      )}

      {decodedUrl && (
        <div className="flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
              <ShieldCheckIcon className="size-3.5" />
              解码成功 · 水印可视化
            </Badge>
            <span className="text-xs text-muted-foreground">
              从下图中读取 token（通常为 16 位十六进制字符串），填入下方反查框
            </span>
          </div>
          <div className="overflow-hidden rounded-xl border bg-muted/20">
            <img
              src={decodedUrl}
              alt="盲水印解码结果"
              className="w-full object-contain"
            />
          </div>
        </div>
      )}
    </Card>
  )
}

// ==================== 反查区 ====================

/**
 * LookupCard：输入从水印图中读取的 token，调 lookup API 反查登记信息。
 */
function LookupCard() {
  const [token, setToken] = React.useState("")
  const [result, setResult] = React.useState<PageWatermarkLookupResult | null>(null)
  const [loading, setLoading] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  const handleLookup = async () => {
    const t = token.trim()
    if (!t) return
    setLoading(true)
    setError(null)
    setResult(null)
    try {
      const data = await pageWatermarkApi.lookup(t)
      setResult(data)
      if (!data.found) toast.warning("未找到该 token 的登记记录")
      else toast.success("反查成功")
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : "反查失败"
      setError(msg)
      toast.error(msg)
    } finally {
      setLoading(false)
    }
  }

  return (
    <Card className="flex flex-col gap-5 p-6">
      <div>
        <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
          <SearchIcon className="size-4 text-foreground/70" />
          第二步：token 反查访问者
        </h2>
        <p className="mt-1 text-xs text-muted-foreground">
          将从水印图中读取到的 token（16 位 hex）填入下方，查询当时的登记记录。
        </p>
      </div>

      <div className="flex gap-2">
        <Input
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder="例如：a3f82c1d9e0b4567"
          className="font-mono"
          onKeyDown={(e) => {
            if (e.key === "Enter") void handleLookup()
          }}
        />
        <Button
          disabled={!token.trim() || loading}
          onClick={() => void handleLookup()}
        >
          {loading ? (
            <>
              <Loader2Icon className="size-4 animate-spin" />
              查询中…
            </>
          ) : (
            "查询"
          )}
        </Button>
      </div>

      {error && (
        <div className="rounded-lg border border-destructive/40 bg-destructive/5 px-4 py-3 text-sm text-destructive">
          {error}
        </div>
      )}

      {result && <LookupResultCard result={result} />}
    </Card>
  )
}

function LookupResultCard({ result }: { result: PageWatermarkLookupResult }) {
  if (!result.found || !result.audit) {
    return (
      <div className="flex items-center gap-2 rounded-lg border border-amber-300/40 bg-amber-50/60 px-4 py-3 text-sm text-amber-900 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100">
        <ShieldAlertIcon className="size-4 shrink-0" />
        未找到该 token 的登记记录，可能已过期或 token 有误。
      </div>
    )
  }
  const { audit, user } = result
  return (
    <div className="flex flex-col gap-4 rounded-xl border bg-card p-4">
      <div className="flex flex-wrap items-center gap-2">
        <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
          <ShieldCheckIcon className="size-3.5" />
          {audit.is_guest ? "访客登记" : "用户登记"}
        </Badge>
        <span className="font-mono text-xs text-muted-foreground">{audit.token}</span>
      </div>

      <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-3">
        <KV k="登记时间" v={formatTime(audit.created_at)} />
        <KV k="页面路径" v={audit.page || "—"} mono />
        <KV k="访问 IP" v={audit.access_ip || "—"} mono />
        {audit.is_guest ? (
          <KV k="访客 ID" v={audit.guest_id || "—"} mono />
        ) : (
          <>
            <KV k="用户 ID" v={audit.user_id != null ? String(audit.user_id) : "—"} />
            <KV k="嵌入时用户名" v={audit.username || "—"} />
          </>
        )}
        <KV k="User-Agent" v={audit.user_agent || "—"} span={2} />
      </div>

      {user && (
        <div className="rounded-lg border bg-muted/20 p-3">
          <div className="mb-2 text-xs font-medium text-muted-foreground">
            当前数据库中的用户信息
          </div>
          <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
            <KV k="用户 ID" v={String(user.id)} />
            <KV k="用户名" v={user.username} />
            <KV k="昵称" v={user.nickname || "—"} />
            <KV k="邮箱" v={user.email || "—"} />
          </div>
        </div>
      )}
    </div>
  )
}

// ==================== 最近登记列表 ====================

/**
 * AuditsCard：展示最近 20 条盲水印登记记录，便于批量排查。
 */
function AuditsCard() {
  const auditsQuery = useQuery({
    queryKey: ["admin", "watermark", "page", "audits"],
    queryFn: () => pageWatermarkApi.audits(1, 20),
    staleTime: 30_000,
  })

  return (
    <Card className="flex flex-col gap-4 p-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
            <ClockIcon className="size-4 text-foreground/70" />
            最近登记记录
          </h2>
          <p className="mt-1 text-xs text-muted-foreground">
            最近 20 条页面盲水印 token 登记，可结合「token 反查」定位泄漏来源。
          </p>
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => auditsQuery.refetch()}
          disabled={auditsQuery.isFetching}
        >
          {auditsQuery.isFetching ? (
            <Loader2Icon className="size-3.5 animate-spin" />
          ) : (
            "刷新"
          )}
        </Button>
      </div>

      {auditsQuery.isPending ? (
        <div className="flex flex-col gap-2">
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="h-9 w-full" />
          ))}
        </div>
      ) : auditsQuery.isError ? (
        <div className="rounded-lg border border-destructive/40 bg-destructive/5 px-4 py-3 text-sm text-destructive">
          加载失败：{auditsQuery.error instanceof Error ? auditsQuery.error.message : ""}
        </div>
      ) : (
        <div className="overflow-x-auto rounded-xl">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-12">ID</TableHead>
                <TableHead>Token</TableHead>
                <TableHead>类型</TableHead>
                <TableHead>用户/访客</TableHead>
                <TableHead>页面</TableHead>
                <TableHead>IP</TableHead>
                <TableHead>时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {auditsQuery.data?.items.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={7} className="text-muted-foreground">
                    暂无记录。
                  </TableCell>
                </TableRow>
              ) : (
                auditsQuery.data?.items.map((audit) => (
                  <AuditRow key={audit.id} audit={audit} />
                ))
              )}
            </TableBody>
          </Table>
        </div>
      )}

      {auditsQuery.data && (
        <div className="text-right text-xs text-muted-foreground tabular-nums">
          共 {auditsQuery.data.total} 条，当前显示最近 {auditsQuery.data.items.length} 条
        </div>
      )}
    </Card>
  )
}

function AuditRow({ audit }: { audit: PageWatermarkAudit }) {
  return (
    <TableRow>
      <TableCell className="tabular-nums text-muted-foreground">{audit.id}</TableCell>
      <TableCell className="font-mono text-xs">{audit.token}</TableCell>
      <TableCell>
        {audit.is_guest ? (
          <Badge variant="outline" className="text-muted-foreground">访客</Badge>
        ) : (
          <Badge variant="outline" className="border-sky-400/40 bg-sky-50 text-sky-700 dark:bg-sky-950/30 dark:text-sky-300">
            用户
          </Badge>
        )}
      </TableCell>
      <TableCell className="max-w-[9rem] truncate text-xs">
        {audit.is_guest
          ? (audit.guest_id ? `guest:${audit.guest_id.slice(0, 8)}…` : "—")
          : (audit.username || `uid:${audit.user_id}` || "—")}
      </TableCell>
      <TableCell className="max-w-[8rem] truncate font-mono text-xs text-muted-foreground">
        {audit.page || "—"}
      </TableCell>
      <TableCell className="font-mono text-xs text-muted-foreground">
        {audit.access_ip || "—"}
      </TableCell>
      <TableCell className="text-xs text-muted-foreground tabular-nums">
        {formatTime(audit.created_at)}
      </TableCell>
    </TableRow>
  )
}

// ==================== 工具函数 ====================

/** 将 File 读取为 data URL（用于 BlindWatermark.decode 的 url 参数）*/
function fileToDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result as string)
    reader.onerror = () => reject(new Error("读取文件失败"))
    reader.readAsDataURL(file)
  })
}

function KV({
  k,
  v,
  mono,
  span,
}: {
  k: string
  v: React.ReactNode
  mono?: boolean
  span?: number
}) {
  return (
    <div className={cn(span === 2 && "col-span-2", "flex flex-col gap-0.5")}>
      <span className="text-[11px] uppercase tracking-wide text-muted-foreground">{k}</span>
      <span
        className={cn("truncate text-sm", mono && "font-mono text-[12px]")}
        title={typeof v === "string" ? v : undefined}
      >
        {v}
      </span>
    </div>
  )
}

function formatTime(iso: string | null | undefined): string {
  if (!iso) return "—"
  try {
    const d = new Date(iso)
    if (Number.isNaN(d.getTime())) return iso
    return d.toLocaleString("zh-CN", { hour12: false })
  } catch {
    return iso
  }
}
