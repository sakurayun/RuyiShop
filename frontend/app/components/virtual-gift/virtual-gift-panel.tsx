import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import {
  ArchiveIcon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  FileIcon,
  FileTextIcon,
  ImageIcon,
  KeyRoundIcon,
  Loader2Icon,
  LockIcon,
  MonitorSmartphoneIcon,
  PackageIcon,
  ShieldCheckIcon,
  SparklesIcon,
  VideoIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Progress } from "~/components/ui/progress"
import { Skeleton } from "~/components/ui/skeleton"
import { ApiError, fetchAuthorized } from "~/lib/api"
import {
  attachmentApi,
  giftApi,
  orderApi,
  type GiftStatus,
  type OrderAssetItem,
} from "~/lib/api/mall"
import { fileExt, formatBytes } from "~/lib/format"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

type Props = {
  orderCode: string
  clientDelivery?: boolean
  /** 订单另有应用程序交付时，空礼包/未支付锁卡不再展示，避免和应用面板抢位 */
  hideIfEmpty?: boolean
}

/**
 * 虚拟礼物面板（替代旧的"虚拟商品 · 下单即自动完成"单行卡片）。
 *
 * - hero：emerald 渐变 + Sparkles，与原 ShipmentPanel 视觉延续
 * - 已支付且有素材 → 列出可下载附件，逐项触发鉴权代理下载（fetchAuthorized → blob → a[download]）
 * - Deck 插件订单 → 隐藏下载，提示到 VtubeDeck 打开；混合订单仍可下载其余素材
 * - 已支付但无素材 → 维持极简提示
 * - 未支付 → 锁形 hero，提示"待支付后解锁"
 */
export function VirtualGiftPanel({
  orderCode,
  clientDelivery,
  hideIfEmpty = false,
}: Props) {
  const q = useQuery({
    queryKey: queryKeys.assets.byOrder(orderCode),
    queryFn: () => orderApi.listAssets(orderCode),
    retry: false,
  })

  if (q.isPending) {
    if (hideIfEmpty && !clientDelivery) return null
    return <VirtualGiftSkeleton />
  }

  // 拉取失败：当作"无素材"处理，展示极简卡片，不阻断页面
  if (q.isError || !q.data) {
    if (hideIfEmpty && !clientDelivery) return null
    return clientDelivery ? (
      <ClientDeliveryHero />
    ) : (
      <SimpleHero />
    )
  }

  const { paid, items } = q.data

  if (!paid) {
    if (hideIfEmpty && !clientDelivery) return null
    return <LockedHero />
  }
  if (clientDelivery && items.length === 0)
    return <ClientDeliveryHero />
  if (items.length === 0) {
    if (hideIfEmpty) return null
    return <SimpleHero />
  }

  return (
    <div className="flex flex-col gap-3">
      {clientDelivery && <ClientDeliveryHero />}
      <GiftPackageCard orderCode={orderCode} count={items.length} />
      <Card className="flex flex-col gap-2 p-4">
        <div className="mb-1 flex items-baseline justify-between px-1">
          <h3 className="text-sm font-semibold tracking-tight">
            虚拟礼物 · {items.length} 份素材
          </h3>
          <span className="text-[11px] text-muted-foreground">
            购买后永久可下载
          </span>
        </div>
        <ul className="flex flex-col gap-2">
          {items.map((it, i) => (
            <li
              key={it.id}
              className="vg-row"
              style={{ animationDelay: `${Math.min(i, 8) * 60}ms` }}
            >
              <AssetRow item={it} />
            </li>
          ))}
        </ul>
      </Card>
      <PanelStyles />
    </div>
  )
}

// ============================================================
// 状态卡片
// ============================================================

function SimpleHero() {
  return (
    <Card
      className={cn(
        "flex items-center gap-3 px-4 py-3.5",
        "bg-gradient-to-br from-emerald-50/80 to-emerald-50/30 dark:from-emerald-500/5 dark:to-emerald-500/0",
        "border-emerald-200/60 dark:border-emerald-500/20",
      )}
    >
      <SparklesIcon className="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
      <div className="text-sm text-emerald-900/90 dark:text-emerald-100/90">
        <span className="font-medium">虚拟商品</span>
        <span className="ml-1 text-emerald-900/70 dark:text-emerald-100/70">
          · 下单即自动完成，无需物流配送
        </span>
      </div>
    </Card>
  )
}

function ClientDeliveryHero() {
  const title = "请在 VtubeDeck 客户端中打开"
  const desc = "插件包仅能在 VtubeDeck 内校验与安装，网页不提供下载。"
  return (
    <Card
      className={cn(
        "flex items-center gap-3 px-4 py-3.5",
        "bg-gradient-to-br from-emerald-50/80 to-sky-50/40 dark:from-emerald-500/5 dark:to-sky-500/0",
        "border-emerald-200/60 dark:border-emerald-500/20",
      )}
    >
      <MonitorSmartphoneIcon className="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
      <div className="min-w-0 text-sm text-emerald-900/90 dark:text-emerald-100/90">
        <div className="font-medium">{title}</div>
        <div className="text-xs text-emerald-900/70 dark:text-emerald-100/70">
          {desc}
        </div>
      </div>
    </Card>
  )
}

function LockedHero() {
  return (
    <Card
      className={cn(
        "flex items-center gap-3 px-4 py-3.5",
        "bg-gradient-to-br from-muted/60 to-background",
      )}
    >
      <LockIcon className="size-4 shrink-0 text-muted-foreground" />
      <div className="min-w-0 text-sm">
        <div className="font-medium text-foreground">虚拟礼物 · 待解锁</div>
        <div className="text-xs text-muted-foreground">
          完成支付后，礼物素材将在此显示并支持下载
        </div>
      </div>
    </Card>
  )
}

function VirtualGiftSkeleton() {
  return (
    <Card className="flex flex-col gap-3 p-4">
      <Skeleton className="h-5 w-40" />
      <Skeleton className="h-12 w-full rounded-xl" />
      <Skeleton className="h-12 w-full rounded-xl" />
    </Card>
  )
}

// ============================================================
// 单行素材
// ============================================================

type DownloadState = "idle" | "fetching" | "done"

function AssetRow({ item }: { item: OrderAssetItem }) {
  const [state, setState] = React.useState<DownloadState>("idle")
  const ext = fileExt(item.name, item.content_type)
  const Icon = pickIcon(item.content_type, item.name)

  const onDownload = async () => {
    if (state === "fetching") return
    setState("fetching")
    try {
      const res = await fetchAuthorized(attachmentApi.downloadURL(item.id))
      if (!res.ok) {
        if (res.status === 401) throw new ApiError("请先登录", 401)
        if (res.status === 403) throw new ApiError("暂无下载权限", 403)
        if (res.status === 404) throw new ApiError("文件不存在", 404)
        throw new ApiError("下载失败", res.status)
      }
      const blob = await res.blob()
      triggerBrowserDownload(blob, item.name)
      setState("done")
      window.setTimeout(() => setState("idle"), 1600)
    } catch (err) {
      setState("idle")
      const msg =
        err instanceof ApiError
          ? err.status === 403 || err.status === 404
            ? "暂无下载权限或文件不存在"
            : err.status === 503
              ? "下载服务繁忙，请稍后再试"
              : err.status === 429
                ? "同时下载的文件太多或下载过于频繁，请等当前下载完成后再试"
                : err.message || "下载失败，请稍后重试"
          : "下载失败，请稍后重试"
      toast.error(msg)
    }
  }

  return (
    <div
      className={cn(
        "group flex items-center gap-3 rounded-xl bg-[#fafafa] px-3 py-2.5",
        "dark:bg-white/5",
        "transition-colors duration-200 hover:bg-[#f3f3f3] dark:hover:bg-white/10",
      )}
    >
      <div
        aria-hidden
        className={cn(
          "flex size-9 shrink-0 items-center justify-center rounded-lg",
          "bg-emerald-100/80 text-emerald-700",
          "dark:bg-emerald-500/15 dark:text-emerald-300",
        )}
      >
        <Icon className="size-4" />
      </div>

      <div className="min-w-0 flex-1">
        <div
          className="truncate text-sm font-medium text-foreground"
          title={item.name}
        >
          {item.name}
        </div>
        <div className="mt-0.5 flex items-center gap-1.5 truncate text-[11px] text-muted-foreground tabular-nums">
          <span className="rounded bg-foreground/5 px-1.5 py-0.5 font-medium uppercase tracking-wide text-foreground/70">
            {ext ?? "FILE"}
          </span>
          <span className="text-muted-foreground/50">·</span>
          <span>{formatBytes(item.size_bytes)}</span>
        </div>
      </div>

      <Button
        size="sm"
        variant={state === "done" ? "secondary" : "outline"}
        disabled={state === "fetching"}
        onClick={onDownload}
        className={cn(
          "h-8 min-w-[5.25rem] tabular-nums",
          "transition-[background,color,transform] duration-200",
          state === "done" &&
            "bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100",
        )}
      >
        <DownloadButtonInner state={state} />
      </Button>
    </div>
  )
}

function DownloadButtonInner({ state }: { state: DownloadState }) {
  if (state === "fetching") {
    return (
      <span
        key="fetching"
        className="inline-flex items-center gap-1.5 motion-safe:animate-in motion-safe:fade-in"
      >
        <Loader2Icon className="size-3.5 animate-spin" />
        <span>下载中…</span>
      </span>
    )
  }
  if (state === "done") {
    return (
      <span
        key="done"
        className="inline-flex items-center gap-1.5 motion-safe:animate-in motion-safe:zoom-in-95 motion-safe:fade-in"
      >
        <CheckIcon className="size-3.5" />
        <span>已下载</span>
      </span>
    )
  }
  return (
    <span
      key="idle"
      className="inline-flex items-center gap-1.5 motion-safe:animate-in motion-safe:fade-in"
    >
      <DownloadIcon className="size-3.5" />
      <span>下载</span>
    </span>
  )
}

// ============================================================
// 工具
// ============================================================

function pickIcon(contentType?: string, name?: string) {
  const ct = (contentType || "").toLowerCase()
  const lower = (name || "").toLowerCase()
  if (ct.startsWith("image/")) return ImageIcon
  if (ct.startsWith("video/")) return VideoIcon
  if (ct === "application/pdf" || lower.endsWith(".pdf")) return FileTextIcon
  if (
    ct.includes("zip") ||
    ct.includes("rar") ||
    ct.includes("7z") ||
    /\.(zip|rar|7z|tar|gz)$/.test(lower)
  ) {
    return ArchiveIcon
  }
  if (lower.endsWith(".txt") || ct.startsWith("text/")) return FileTextIcon
  if (!contentType && !name) return PackageIcon
  return FileIcon
}

function triggerBrowserDownload(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement("a")
  a.href = url
  a.download = filename || "download"
  document.body.appendChild(a)
  a.click()
  a.remove()
  // 异步释放，避免某些浏览器在 click 派发前回收
  window.setTimeout(() => URL.revokeObjectURL(url), 1500)
}

// ============================================================
// 一次性加密包下载（异步任务 + 轮询 + 一次性密钥）
// ============================================================

type GiftStage =
  | "idle"
  | "submitting"
  | "polling"
  | "downloading"
  | "done"
  | "error"

/**
 * GiftPackageCard
 *
 * 用户点击"打包下载（一次性密钥）"后：
 *   1. POST prepare 拿 jobId
 *   2. 1.5s 间隔轮询 status，最长 5 分钟
 *   3. state=ready 时拿到 {key, token, filename}：
 *      - fetchAuthorized(downloadURL(token)) → blob
 *      - triggerBrowserDownload(blob, filename)；filename 形如 "{key}.zip"，去掉 .zip 即解压密码
 *      - 弹出"复制密码"toast，30s 内可复制
 *   4. 离开/刷新页面后密钥不再可见（"一次性发送不保存"）
 */
function GiftPackageCard({
  orderCode,
  count,
}: {
  orderCode: string
  count: number
}) {
  const [stage, setStage] = React.useState<GiftStage>("idle")
  const [progress, setProgress] = React.useState<{
    processed: number
    total: number
    currentFile?: string
  } | null>(null)
  // 真实下载字节进度，仅在 stage="downloading" 时填充。
  const [downloadProgress, setDownloadProgress] = React.useState<{
    loaded: number
    total: number
  } | null>(null)
  // 派生指标：下载速率 + ETA。每 500ms 节流刷新一次，避免每个 chunk 都 setState。
  const [downloadStats, setDownloadStats] = React.useState<{
    bytesPerSec: number
    etaSec: number
  } | null>(null)
  // 速率窗口：保留最近 ~3s 的 (ts, loaded) 样本，做滚动平均
  const speedWindowRef = React.useRef<Array<{ ts: number; loaded: number }>>([])
  const lastStatPushRef = React.useRef(0)

  const [savedKey, setSavedKey] = React.useState<string | null>(null)
  const cancelRef = React.useRef(false)
  // 当前下载流的 reader：取消按钮用它强制中止 fetch body
  const readerRef = React.useRef<ReadableStreamDefaultReader<Uint8Array> | null>(
    null,
  )

  React.useEffect(() => {
    return () => {
      cancelRef.current = true
      // 卸载时如果还在下载，主动 cancel reader 让 fetch promise 立刻 reject
      readerRef.current?.cancel().catch(() => {})
    }
  }, [])

  const onCancel = () => {
    cancelRef.current = true
    readerRef.current?.cancel().catch(() => {})
  }

  const onClick = async () => {
    if (stage === "submitting" || stage === "polling" || stage === "downloading") {
      return
    }
    cancelRef.current = false
    setStage("submitting")
    setProgress(null)
    setDownloadStats(null)
    speedWindowRef.current = []
    lastStatPushRef.current = 0
    setSavedKey(null)
    try {
      const { job_id: jobId } = await giftApi.prepare(orderCode)
      setStage("polling")
      const ready = await pollUntilReady(orderCode, jobId, (s) => {
        if (s.total_files != null && s.processed_files != null) {
          setProgress({
            processed: s.processed_files,
            total: s.total_files,
            currentFile: s.current_file,
          })
        }
      }, () => cancelRef.current)
      if (cancelRef.current) return
      if (!ready.token || !ready.key || !ready.filename) {
        throw new Error("加密包就绪但密钥缺失")
      }
      setStage("downloading")
      setDownloadProgress({ loaded: 0, total: 0 })
      speedWindowRef.current = [{ ts: Date.now(), loaded: 0 }]
      const res = await fetchAuthorized(giftApi.downloadURL(ready.token))
      if (!res.ok) {
        if (res.status === 404) throw new ApiError("下载令牌已失效", 404)
        if (res.status === 403) throw new ApiError("暂无下载权限", 403)
        throw new ApiError("下载失败", res.status)
      }
      // 流式读取以拿到实时进度（fetch 自带 progress 事件没有，但可以读 body stream）
      const total = Number(res.headers.get("content-length") || "0")
      const blob = await readBodyWithProgress(
        res,
        total,
        (loaded, t) => {
          if (cancelRef.current) return
          setDownloadProgress({ loaded, total: t })
          // 速率/ETA：每 500ms 计一次，窗口取最近 3s
          const now = Date.now()
          const win = speedWindowRef.current
          win.push({ ts: now, loaded })
          // 修剪窗口：保留最近 3000ms
          while (win.length > 1 && now - win[0].ts > 3000) win.shift()
          if (now - lastStatPushRef.current >= 500) {
            lastStatPushRef.current = now
            const oldest = win[0]
            const dt = (now - oldest.ts) / 1000
            const dBytes = loaded - oldest.loaded
            const bps = dt > 0 ? dBytes / dt : 0
            const eta = bps > 0 && t > 0 ? (t - loaded) / bps : 0
            setDownloadStats({ bytesPerSec: bps, etaSec: eta })
          }
        },
        () => cancelRef.current,
        (r) => {
          readerRef.current = r
        },
      )
      triggerBrowserDownload(blob, ready.filename)
      setSavedKey(ready.key)
      setStage("done")
      // 持久 toast 提示密钥用法
      toast.success("已开始下载", {
        duration: 30_000,
        description: (
          <div className="flex flex-col gap-2 text-xs">
            <span>
              文件名（去掉 <code>.zip</code>）即为解压密码，请妥善保存：
            </span>
            <code className="break-all rounded bg-muted px-1.5 py-1 font-mono text-[11px]">
              {ready.key}
            </code>
            <span className="text-muted-foreground">密码仅展示这一次。</span>
          </div>
        ),
        action: {
          label: "复制密码",
          onClick: () => {
            void navigator.clipboard.writeText(ready.key!)
            toast.success("密码已复制")
          },
        },
      })
      // 30 秒后自动隐藏密钥状态，避免长时间留在页面上
      window.setTimeout(() => setSavedKey(null), 30_000)
      setDownloadProgress(null)
      setDownloadStats(null)
      readerRef.current = null
    } catch (err) {
      readerRef.current = null
      if (cancelRef.current) {
        // 用户主动取消：静默回到 idle，不弹错误 toast
        setStage("idle")
        setDownloadProgress(null)
        setDownloadStats(null)
        setProgress(null)
        return
      }
      setStage("error")
      setDownloadProgress(null)
      setDownloadStats(null)
      const msg =
        err instanceof ApiError
          ? err.message
          : err instanceof Error
            ? err.message
            : "打包下载失败"
      toast.error(msg)
      window.setTimeout(() => setStage("idle"), 1500)
    }
  }

  const busy =
    stage === "submitting" || stage === "polling" || stage === "downloading"

  return (
    <Card
      className={cn(
        "relative flex flex-col gap-3 overflow-hidden p-4",
        "bg-gradient-to-br from-emerald-50/60 to-amber-50/30",
        "dark:from-emerald-500/8 dark:to-amber-500/5",
        "border-emerald-200/60 dark:border-emerald-500/20",
      )}
    >
      <div className="flex items-start gap-3">
        <div
          aria-hidden
          className={cn(
            "flex size-10 shrink-0 items-center justify-center rounded-xl",
            "bg-emerald-100 text-emerald-700",
            "dark:bg-emerald-500/15 dark:text-emerald-300",
          )}
        >
          <ShieldCheckIcon className="size-5" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="text-sm font-semibold tracking-tight">
            打包下载
          </div>
          <div className="mt-0.5 text-[12px] leading-relaxed text-muted-foreground">
            把所有素材一次性打包下载；
            <span className="text-foreground/80">
              {" "}
              保存好下载文件名，将其作为解压密码（密码仅展示一次）
            </span>
            。
          </div>
        </div>
        <Button
          size="sm"
          variant={stage === "done" ? "secondary" : "default"}
          disabled={busy}
          onClick={onClick}
          className="h-9 shrink-0 tabular-nums"
        >
          <span className="inline-flex items-center gap-1.5">
            <GiftButtonInner stage={stage} count={count} />
          </span>
        </Button>
      </div>

      {/* 进度面板：打包/下载阶段独立展示，承担所有进度可视化 */}
      {busy && (
        <GiftProgressPanel
          stage={stage}
          packing={progress}
          downloadProgress={downloadProgress}
          downloadStats={downloadStats}
          onCancel={onCancel}
        />
      )}

      {savedKey && stage === "done" && (
        <div
          className={cn(
            "flex items-center gap-2 rounded-lg border border-emerald-200/70 bg-white/70 px-3 py-2 text-[12px]",
            "dark:border-emerald-500/30 dark:bg-emerald-500/5",
          )}
        >
          <KeyRoundIcon className="size-3.5 shrink-0 text-emerald-700 dark:text-emerald-300" />
          <code className="flex-1 truncate font-mono text-foreground/80">
            {savedKey}
          </code>
          <Button
            size="icon-sm"
            variant="ghost"
            onClick={() => {
              void navigator.clipboard.writeText(savedKey)
              toast.success("密码已复制")
            }}
            aria-label="复制密码"
          >
            <CopyIcon className="size-3.5" />
          </Button>
        </div>
      )}
    </Card>
  )
}

function GiftButtonInner({
  stage,
  count,
}: {
  stage: GiftStage
  count: number
}) {
  if (stage === "submitting") {
    return (
      <>
        <Loader2Icon className="size-3.5 animate-spin" />
        <span>正在创建任务…</span>
      </>
    )
  }
  if (stage === "polling") {
    return (
      <>
        <Loader2Icon className="size-3.5 animate-spin" />
        <span>正在加密打包…</span>
      </>
    )
  }
  if (stage === "downloading") {
    return (
      <>
        <Loader2Icon className="size-3.5 animate-spin" />
        <span>正在下载…</span>
      </>
    )
  }
  if (stage === "done") {
    return (
      <>
        <CheckIcon className="size-3.5" />
        <span>已下载</span>
      </>
    )
  }
  return (
    <>
      <ArchiveIcon className="size-3.5" />
      <span>打包 {count} 份</span>
    </>
  )
}

/**
 * GiftProgressPanel 展开在按钮下方的进度面板。
 *
 * - polling / submitting：显示打包进度（processed/total），副行展示当前文件名
 * - downloading：显示字节进度，副行展示 已下载/总量 · 速率 · ETA
 * - 右上角 ✕ 中止按钮：cancel 流并把 stage 回退到 idle
 */
function GiftProgressPanel({
  stage,
  packing,
  downloadProgress,
  downloadStats,
  onCancel,
}: {
  stage: GiftStage
  packing: { processed: number; total: number; currentFile?: string } | null
  downloadProgress: { loaded: number; total: number } | null
  downloadStats: { bytesPerSec: number; etaSec: number } | null
  onCancel: () => void
}) {
  const isPacking = stage === "submitting" || stage === "polling"
  const isDownloading = stage === "downloading"

  // 阶段头：图标 + 标题 + 百分比
  let headIcon = <Loader2Icon className="size-3.5 animate-spin" />
  let title = "正在准备…"
  let pct = 0
  let indeterminate = false
  if (isPacking) {
    headIcon = <PackageIcon className="size-3.5 text-emerald-700 dark:text-emerald-300" />
    title = "正在加密打包"
    if (packing && packing.total > 0) {
      pct = Math.max(
        0,
        Math.min(100, Math.round((packing.processed / packing.total) * 100)),
      )
    } else {
      indeterminate = true
    }
  } else if (isDownloading) {
    headIcon = <DownloadIcon className="size-3.5 text-emerald-700 dark:text-emerald-300" />
    title = "正在下载"
    pct = downloadPct(downloadProgress)
    if (downloadProgress && downloadProgress.total <= 0) indeterminate = false
  }

  return (
    <div
      className={cn(
        "relative flex flex-col gap-2 rounded-lg px-3 py-2.5",
        "bg-white/60",
        "dark:bg-emerald-500/5",
      )}
      role="status"
      aria-live="polite"
    >
      <div className="flex items-center gap-2">
        {headIcon}
        <span className="text-[12px] font-medium tracking-tight">{title}</span>
        <span className="ml-auto text-[12px] tabular-nums text-muted-foreground">
          {indeterminate ? "…" : `${pct}%`}
        </span>
        <button
          type="button"
          aria-label="取消"
          onClick={onCancel}
          className={cn(
            "ml-1 inline-flex size-5 items-center justify-center rounded-md",
            "text-muted-foreground hover:bg-foreground/8 hover:text-foreground",
            "transition-colors",
          )}
        >
          <XIcon className="size-3" />
        </button>
      </div>

      <Progress
        value={pct}
        indeterminate={indeterminate}
        className="bg-emerald-500/10"
      />

      <div className="flex items-center gap-2 text-[11px] tabular-nums text-muted-foreground">
        {isPacking ? (
          <>
            <span className="shrink-0">
              {packing
                ? `${packing.processed} / ${packing.total}`
                : "排队中…"}
            </span>
            {packing?.currentFile && (
              <span
                className="min-w-0 flex-1 truncate text-foreground/60"
                title={packing.currentFile}
              >
                · {packing.currentFile}
              </span>
            )}
          </>
        ) : isDownloading ? (
          <>
            <span className="shrink-0">
              {downloadProgress
                ? `${formatBytes(downloadProgress.loaded)} / ${
                    downloadProgress.total > 0
                      ? formatBytes(downloadProgress.total)
                      : "?"
                  }`
                : "0 B"}
            </span>
            {downloadStats && downloadStats.bytesPerSec > 0 && (
              <span className="shrink-0">
                · {formatBytes(downloadStats.bytesPerSec)}/s
              </span>
            )}
            {downloadStats &&
              downloadStats.etaSec > 0 &&
              isFinite(downloadStats.etaSec) && (
                <span className="shrink-0">
                  · 剩余 {formatEta(downloadStats.etaSec)}
                </span>
              )}
          </>
        ) : (
          <span>排队中…</span>
        )}
      </div>
    </div>
  )
}

/** 把秒数格式化为 "Xs" 或 "Xm Ys"。 */
function formatEta(sec: number): string {
  const s = Math.max(0, Math.round(sec))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  const r = s % 60
  return r > 0 ? `${m}m ${r}s` : `${m}m`
}

/** 把 downloadProgress 折算成 0-100 整数百分比，未知 total 时用脉冲式返回 0。 */
function downloadPct(p: { loaded: number; total: number } | null): number {
  if (!p) return 0
  if (p.total <= 0) {
    // Content-Length 缺失时的兜底：按 1MB 一档显示 5% 步进，避免长时间停在 0
    return Math.min(95, Math.round((p.loaded / (1024 * 1024)) * 5))
  }
  return Math.max(0, Math.min(100, Math.round((p.loaded / p.total) * 100)))
}

/**
 * readBodyWithProgress 用 ReadableStream reader 边读边回调进度，最后拼成 Blob。
 *
 * fetch API 没有原生上传/下载 progress 事件，但响应体 body 是 ReadableStream，
 * 自己读取 chunk 即可累计 loaded 字节数。content-length 缺失时 total=0，UI 走兜底估算。
 */
async function readBodyWithProgress(
  res: Response,
  total: number,
  onProgress: (loaded: number, total: number) => void,
  isCancelled?: () => boolean,
  onReader?: (r: ReadableStreamDefaultReader<Uint8Array>) => void,
): Promise<Blob> {
  const reader = res.body?.getReader()
  if (!reader) {
    // 极少数环境（旧浏览器 / 跨域兜底）拿不到 body stream，退化为整体 blob
    return res.blob()
  }
  onReader?.(reader)
  const chunks: Uint8Array[] = []
  let loaded = 0
  try {
    // eslint-disable-next-line no-constant-condition
    while (true) {
      if (isCancelled?.()) {
        // 主动中止流，让底层 fetch 释放连接
        await reader.cancel().catch(() => {})
        throw new Error("cancelled")
      }
      const { done, value } = await reader.read()
      if (done) break
      if (value) {
        chunks.push(value)
        loaded += value.length
        onProgress(loaded, total)
      }
    }
  } finally {
    try {
      reader.releaseLock()
    } catch {
      /* 已 cancel 后释放可能抛错，吞掉 */
    }
  }
  return new Blob(chunks as BlobPart[], {
    type: res.headers.get("content-type") || "application/zip",
  })
}

async function pollUntilReady(
  orderCode: string,
  jobId: number,
  onTick: (s: GiftStatus) => void,
  isCancelled: () => boolean,
): Promise<GiftStatus> {
  const intervalMs = 1500
  const timeoutMs = 5 * 60_000
  const startedAt = Date.now()
  // 首次轻微延迟，给后端入队时间
  await wait(400)
  for (;;) {
    if (isCancelled()) throw new Error("cancelled")
    if (Date.now() - startedAt > timeoutMs) {
      throw new Error("打包超时，请稍后重试")
    }
    const s = await giftApi.status(orderCode, jobId)
    onTick(s)
    if (s.state === "ready") return s
    if (s.state === "failed") {
      throw new Error(s.error || "打包失败")
    }
    if (s.state === "expired") {
      throw new Error("任务已过期，请重新发起")
    }
    if (s.state === "downloaded") {
      throw new Error("该任务已被消费，请重新发起")
    }
    await wait(intervalMs)
  }
}

function wait(ms: number) {
  return new Promise<void>((res) => window.setTimeout(res, ms))
}

function PanelStyles() {
  return (
    <style>{`
      @keyframes vg-row-in {
        from { opacity: 0; transform: translateY(4px); }
        to   { opacity: 1; transform: translateY(0); }
      }
      .vg-row {
        animation: vg-row-in 320ms cubic-bezier(0.22, 1, 0.36, 1) both;
      }
      /* 下载按钮内的扫光高亮：从左往右穿过 */
      @keyframes gift-scan {
        0%   { transform: translateX(-100%); }
        100% { transform: translateX(100%); }
      }
      @media (prefers-reduced-motion: reduce) {
        .vg-row { animation: none !important; }
      }
    `}</style>
  )
}
