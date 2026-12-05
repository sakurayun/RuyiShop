import * as React from "react"
import {
  CheckCircle2Icon,
  Loader2Icon,
  XCircleIcon,
  StopCircleIcon,
  RefreshCwIcon,
  Minimize2Icon,
} from "lucide-react"

import { Button } from "~/components/ui/button"
import { Progress } from "~/components/ui/progress"
import { Badge } from "~/components/ui/badge"
import { cn } from "~/lib/utils"
import { useAsyncTask } from "~/hooks/use-async-task"
import { isTerminal, type AsyncTask, type AsyncTaskStatus } from "~/lib/api/async-task"

/**
 * <TaskProgress />
 *
 * 通用的实时任务进度卡片，订阅 backend AsyncTask SSE。
 *
 * Props:
 *   taskId         - 后端返回的 task id；变化时自动重订阅
 *   title          - 标题文字
 *   onSuccess      - task 进入 success 终态时调用一次（用于刷新外层列表）
 *   onTerminal     - task 进入任意终态时调用一次（含失败/取消）
 *   onClose        - 用户点关闭/完成时调用；进行中默认禁用关闭
 *   compact        - 紧凑模式（去掉外框，嵌入面板内使用）
 *   floating       - 浮窗模式（用更强阴影 + 圆角 + min-w）
 *   autoCloseSuccessMs - 成功后自动 close（仅 floating 浮窗模式默认开 5s；compact / 嵌入模式不自动关）
 */
export type TaskProgressProps = {
  taskId: number | null
  title?: React.ReactNode
  onSuccess?: (task: AsyncTask) => void
  onTerminal?: (task: AsyncTask) => void
  onClose?: () => void
  compact?: boolean
  floating?: boolean
  autoCloseSuccessMs?: number
  className?: string
  /** 渲染失败列表 / 自定义结果区 */
  renderResult?: (task: AsyncTask) => React.ReactNode
  /**
   * 自定义右侧指示器文案（同时覆盖最小化态的 `xx%` 文本）。
   * 典型用途：成功后展示重启倒计时（"15s" 等）。null/undefined 时恢复默认百分比。
   */
  valueLabel?: React.ReactNode
}

export function TaskProgress({
  taskId,
  title,
  onSuccess,
  onTerminal,
  onClose,
  compact,
  floating,
  autoCloseSuccessMs,
  className,
  renderResult,
  valueLabel,
}: TaskProgressProps) {
  const { task, error, reconnecting, trail, cancel } = useAsyncTask(taskId)
  const [elapsed, setElapsed] = React.useState(0)
  const startedAtRef = React.useRef<number | null>(null)
  const [minimized, setMinimized] = React.useState(false)

  // reconnecting 至少展示 200ms 防闪
  const [reconShown, setReconShown] = React.useState(false)
  React.useEffect(() => {
    if (reconnecting) {
      setReconShown(true)
      return
    }
    const t = setTimeout(() => setReconShown(false), 200)
    return () => clearTimeout(t)
  }, [reconnecting])

  // 计时
  React.useEffect(() => {
    if (!task) return
    if (!startedAtRef.current && task.started_at) {
      startedAtRef.current = new Date(task.started_at).getTime()
    } else if (!startedAtRef.current) {
      startedAtRef.current = Date.now()
    }
    const id = setInterval(() => {
      const start = startedAtRef.current ?? Date.now()
      const end = task.finished_at ? new Date(task.finished_at).getTime() : Date.now()
      setElapsed(Math.max(0, Math.round((end - start) / 1000)))
    }, 250)
    return () => clearInterval(id)
  }, [task])

  // 终态钩子
  const firedTerminalRef = React.useRef(false)
  React.useEffect(() => {
    if (!task || firedTerminalRef.current) return
    if (isTerminal(task.status)) {
      firedTerminalRef.current = true
      onTerminal?.(task)
      if (task.status === "success") onSuccess?.(task)
    }
  }, [task, onSuccess, onTerminal])

  // 成功后自动关闭（floating 浮窗默认 5s；其他形态不自动关）
  React.useEffect(() => {
    if (!task || task.status !== "success" || !onClose) return
    const ms = autoCloseSuccessMs ?? (floating ? 5000 : 0)
    if (ms <= 0) return
    const t = setTimeout(() => onClose(), ms)
    return () => clearTimeout(t)
  }, [task, autoCloseSuccessMs, floating, onClose])

  if (!taskId) return null

  const status: AsyncTaskStatus = (task?.status as AsyncTaskStatus) ?? "pending"
  const running = !isTerminal(status)
  const progress = task?.progress ?? 0

  // 浮窗最小化态
  if (floating && minimized) {
    return (
      <button
        type="button"
        onClick={() => setMinimized(false)}
        className={cn(
          "ps-task-shadow flex items-center gap-2 rounded-full border bg-card px-3 py-2 text-xs font-medium",
          "active:scale-[0.96] transition-[transform,colors] duration-150",
          className,
        )}
      >
        <StatusIcon status={status} />
        <span className="tabular-nums">{valueLabel ?? `${progress}%`}</span>
        <span className="text-muted-foreground">展开</span>
      </button>
    )
  }

  return (
    <div
      className={cn(
        compact && "flex flex-col gap-3",
        floating && "ps-task-shadow rounded-2xl border border-border/60 bg-card p-4",
        !compact && !floating && "flex flex-col gap-3 rounded-2xl border border-border/60 bg-card p-4 shadow-sm",
        floating && "flex flex-col gap-3",
        className,
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <StatusIcon status={status} />
          <div className="min-w-0 flex-1">
            <div className="text-sm font-medium text-balance">
              {title ?? defaultTitle(task?.code)}
            </div>
            <StageText
              stage={task?.stage}
              message={task?.message}
              fallback={running ? "排队中..." : ""}
            />
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {reconShown && (
            <Badge
              variant="outline"
              className="gap-1 border-amber-400/40 bg-amber-50 text-amber-800"
              aria-live="polite"
            >
              <RefreshCwIcon className="size-3 animate-spin" />
              重连中
            </Badge>
          )}
          <StatusBadge status={status} />
          {floating && running && (
            <Button
              type="button"
              size="icon-sm"
              variant="ghost"
              aria-label="最小化"
              onClick={() => setMinimized(true)}
            >
              <Minimize2Icon className="size-3.5" />
            </Button>
          )}
        </div>
      </div>

      <div className="flex items-center gap-3">
        <Progress
          value={progress}
          indeterminate={running && progress === 0}
          className="h-2"
        />
        {valueLabel != null ? (
          <span
            className="min-w-[3ch] text-right text-xs font-medium tabular-nums text-foreground"
            style={{ fontFeatureSettings: '"tnum"' }}
          >
            {valueLabel}
          </span>
        ) : (
          <PercentValue value={progress} />
        )}
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <div className="flex items-center gap-3">
          <span>
            已用 <span className="font-mono tabular-nums">{formatElapsed(elapsed)}</span>
          </span>
          {task?.started_at && (
            <span className="text-muted-foreground/70">
              开始 {new Date(task.started_at).toLocaleTimeString()}
            </span>
          )}
        </div>
        <div className="flex items-center gap-1">
          {running && (
            <Button
              type="button"
              size="default"
              variant="ghost"
              onClick={cancel}
              className="text-destructive hover:text-destructive"
              title="软取消：业务循环到下一个 ctx.Done 检查点会停下"
            >
              <StopCircleIcon className="size-3.5" />
              取消
            </Button>
          )}
          {!running && onClose && (
            <Button type="button" size="default" variant="ghost" onClick={onClose}>
              关闭
            </Button>
          )}
        </div>
      </div>

      {error && (
        <div
          role="alert"
          className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
        >
          {error}
        </div>
      )}

      {task && status === "failed" && task.message && (
        <div
          role="alert"
          className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
        >
          失败原因：{task.message}
        </div>
      )}

      {task && renderResult && isTerminal(status) && renderResult(task)}

      {trail.length > 0 && running && (
        <details className="text-xs text-muted-foreground">
          <summary className="cursor-pointer select-none">
            最近 <span className="font-mono tabular-nums">{trail.length}</span> 条进度日志
          </summary>
          <ul className="mt-1 max-h-40 space-y-0.5 overflow-auto rounded-md bg-muted/40 p-2 font-mono">
            {trail.slice(-20).map((m, i) => (
              <li key={i} className="break-all">
                · {m}
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

function StatusIcon({ status }: { status: AsyncTaskStatus }) {
  const cls = "size-4 shrink-0"
  if (status === "running" || status === "pending") {
    return <Loader2Icon className={cn(cls, "animate-spin text-primary")} />
  }
  if (status === "success") {
    return <CheckCircle2Icon className={cn(cls, "text-emerald-600")} />
  }
  if (status === "failed") {
    return <XCircleIcon className={cn(cls, "text-destructive")} />
  }
  if (status === "canceled") {
    return <StopCircleIcon className={cn(cls, "text-muted-foreground")} />
  }
  return null
}

function StatusBadge({ status }: { status: AsyncTaskStatus }) {
  const map: Record<AsyncTaskStatus, { label: string; cls: string }> = {
    pending: { label: "等待中", cls: "border-muted-foreground/30 text-muted-foreground" },
    running: { label: "进行中", cls: "border-primary/40 bg-primary/10 text-primary" },
    success: { label: "成功", cls: "border-emerald-400/40 bg-emerald-100 text-emerald-800" },
    failed: { label: "失败", cls: "border-destructive/40 bg-destructive/5 text-destructive" },
    canceled: { label: "已取消", cls: "border-muted-foreground/30 text-muted-foreground" },
  }
  const m = map[status]
  return (
    <Badge variant="outline" className={cn("h-5 px-1.5 text-[10px]", m.cls)}>
      {m.label}
    </Badge>
  )
}

/**
 * StageText
 *
 * 在 stage / message 切换时让文本"换帧"（fade + 上滑 + 轻微模糊）。
 * 用 key 强制重挂载触发 ps-stage-swap 动画；reduced-motion 由 CSS 守卫直接禁用。
 */
function StageText({
  stage,
  message,
  fallback,
}: {
  stage?: string
  message?: string
  fallback?: string
}) {
  const next = message || stage || fallback || ""
  const [shown, setShown] = React.useState(next)
  const [animKey, setAnimKey] = React.useState(0)
  React.useEffect(() => {
    if (next !== shown) {
      setShown(next)
      setAnimKey((k) => k + 1)
    }
  }, [next, shown])
  // 中文+数字混排：整段不强制 mono，避免汉字被等宽
  return (
    <div className="relative h-4 overflow-hidden text-xs text-muted-foreground">
      <div key={animKey} className="ps-stage-swap truncate">
        {shown || ""}
      </div>
    </div>
  )
}

/**
 * PercentValue —— 进度百分比单独抽出，把数字部分用 ps-num-pop 在变化时弹一下。
 */
function PercentValue({ value }: { value: number }) {
  return (
    <span className="shrink-0 text-xs text-muted-foreground">
      <span key={value} className="ps-num-pop font-mono tabular-nums">
        {value}
      </span>
      %
    </span>
  )
}

function defaultTitle(code?: string) {
  switch (code) {
    case "bili.fetch":
      return "正在拉取 B 站收益数据"
    case "bili.cycle.create":
      return "正在生成发放周期"
    case "bili.payout.issue":
      return "正在发放积分"
    case "bili.payout.revoke":
      return "正在撤销积分发放"
    default:
      return "任务进行中"
  }
}

function formatElapsed(s: number): string {
  const m = Math.floor(s / 60)
  const sec = s % 60
  if (m === 0) return `${sec}s`
  return `${m}m ${sec.toString().padStart(2, "0")}s`
}
