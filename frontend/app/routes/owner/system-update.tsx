import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { AnimatePresence, motion } from "motion/react"
import {
  ArrowRightIcon,
  BeakerIcon,
  CheckCircle2Icon,
  CircleAlertIcon,
  CloudDownloadIcon,
  ExternalLinkIcon,
  GaugeIcon,
  GitCommitHorizontalIcon,
  Loader2Icon,
  MoonIcon,
  MoonStarIcon,
  PackageIcon,
  RadioIcon,
  RefreshCwIcon,
  SaveIcon,
  ShieldCheckIcon,
  SparklesIcon,
  UsersIcon,
  WandSparklesIcon,
  ZapIcon,
} from "lucide-react"
import { gsap } from "gsap"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Badge } from "~/components/ui/badge"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { Checkbox } from "~/components/ui/checkbox"
import { Switch } from "~/components/animate-ui/components/base/switch"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { TaskProgress } from "~/components/task-progress"
import { ReleaseNotes } from "~/components/release-notes"
import { useAuth } from "~/lib/auth"
import { cn } from "~/lib/utils"
import {
  CHANNEL_META,
  formatBytes,
  formatHourWindow,
  formatIdle,
  isValidMirror,
  MIRROR_PRESETS,
  relativeTime,
  systemUpdateApi,
  type UpdateChannel,
  type UpdateSettings,
  type UpdateStatus,
} from "~/lib/api/system-update"

const statusKey = ["system", "update", "status"] as const

// 通道→主色描述符。Tailwind 不允许动态拼接 class，所以集中显式列出。
const CHANNEL_COLORS: Record<
  UpdateChannel,
  {
    accent: string // 强调字色（headline）
    glow: string // ring + soft glow 阴影
    gradient: string // 顶部 hero 背景渐变
    dot: string // 状态小圆点
    chip: string // 小徽标 bg
    chipText: string // 小徽标字色
    border: string // 卡片描边（弱）
  }
> = {
  stable: {
    accent: "text-emerald-600 dark:text-emerald-400",
    glow: "ring-emerald-500/25 shadow-[0_0_0_8px_rgba(16,185,129,0.05)]",
    gradient:
      "from-emerald-500/10 via-emerald-500/[0.04] to-transparent",
    dot: "bg-emerald-500",
    chip: "bg-emerald-500/12 dark:bg-emerald-400/15",
    chipText: "text-emerald-700 dark:text-emerald-300",
    border: "ring-emerald-500/15",
  },
  beta: {
    accent: "text-amber-600 dark:text-amber-400",
    glow: "ring-amber-500/30 shadow-[0_0_0_8px_rgba(245,158,11,0.06)]",
    gradient: "from-amber-500/12 via-amber-500/[0.05] to-transparent",
    dot: "bg-amber-500",
    chip: "bg-amber-500/15 dark:bg-amber-400/15",
    chipText: "text-amber-700 dark:text-amber-300",
    border: "ring-amber-500/20",
  },
  nightly: {
    accent: "text-violet-600 dark:text-violet-400",
    glow: "ring-violet-500/30 shadow-[0_0_0_8px_rgba(139,92,246,0.06)]",
    gradient: "from-violet-500/12 via-violet-500/[0.05] to-transparent",
    dot: "bg-violet-500",
    chip: "bg-violet-500/15 dark:bg-violet-400/15",
    chipText: "text-violet-700 dark:text-violet-300",
    border: "ring-violet-500/20",
  },
}

const CHANNEL_ICONS: Record<UpdateChannel, React.ReactNode> = {
  stable: <ShieldCheckIcon className="size-4" />,
  beta: <BeakerIcon className="size-4" />,
  nightly: <MoonIcon className="size-4" />,
}

// 把任意输入收敛成已知通道，避免后端老数据 / 字段缺失时下面的 CHANNEL_* 查表
// 拿到 undefined 然后 `.cls / .gradient` 这类访问直接抛 TypeError。
function normalizeChannel(c: unknown): UpdateChannel {
  return c === "beta" || c === "nightly" ? c : "stable"
}

// spring 预设：版本号 / 状态切换 / 徽标
const SPRING = { type: "spring" as const, stiffness: 380, damping: 28 }

export default function SystemUpdatePage() {
  const qc = useQueryClient()
  const statusQ = useQuery({
    queryKey: statusKey,
    queryFn: systemUpdateApi.status,
    refetchInterval: 60_000,
  })

  if (statusQ.isPending) return <SkeletonShell />
  if (statusQ.isError || !statusQ.data) {
    return (
      <div className="p-6 text-sm text-destructive">
        无法加载更新状态：
        {statusQ.error instanceof Error ? statusQ.error.message : ""}
      </div>
    )
  }
  return <Editor status={statusQ.data} qc={qc} />
}

function SkeletonShell() {
  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-6 p-6">
      <Skeleton className="h-9 w-64" />
      <Skeleton className="h-12 w-full rounded-xl" />
      <Skeleton className="h-52 w-full rounded-2xl" />
      <Skeleton className="h-72 w-full rounded-2xl" />
      <Skeleton className="h-40 w-full rounded-2xl" />
    </div>
  )
}

function Editor({
  status,
  qc,
}: {
  status: UpdateStatus
  qc: ReturnType<typeof useQueryClient>
}) {
  // 更新策略（含下载镜像地址）只有超管能改（NV-11）；其他人只看状态、检查与应用更新。
  const { isSuperAdmin } = useAuth()
  const [settings, setSettings] = React.useState<UpdateSettings>(status.settings)
  const initSettingsRef = React.useRef(status.settings)
  React.useEffect(() => {
    if (
      JSON.stringify(initSettingsRef.current) ===
      JSON.stringify(status.settings)
    )
      return
    initSettingsRef.current = status.settings
    setSettings(status.settings)
  }, [status.settings])
  const settingsDirty =
    JSON.stringify(settings) !== JSON.stringify(initSettingsRef.current)

  const [applyTaskId, setApplyTaskId] = React.useState<number | null>(null)
  const [restarting, setRestarting] = React.useState(false)
  // 任务进度到 100% 后启动 15s 倒计时，到 0 刷新页面。
  // 用 ref 控制 setInterval 句柄，避免组件 unmount 后还在 setState。
  const RESTART_COUNTDOWN = 15
  const [countdown, setCountdown] = React.useState(RESTART_COUNTDOWN)

  const checkMut = useMutation({
    mutationFn: systemUpdateApi.check,
    onSuccess: (data) => {
      qc.setQueryData(statusKey, data.status)
      if (data.check_error) {
        toast.error(`检查失败：${data.check_error}`)
      } else if (data.status.has_update) {
        toast.success(`发现新版本 ${data.status.latest?.tag}`)
      } else {
        toast.success("已是最新版本")
      }
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "检查失败"),
  })

  const applyMut = useMutation({
    mutationFn: systemUpdateApi.apply,
    onSuccess: (data) => {
      setApplyTaskId(data.task_id)
      toast.info("已开始下载更新")
    },
    onError: (e) =>
      toast.error(e instanceof Error ? e.message : "无法启动更新"),
  })

  const saveSettingsMut = useMutation({
    mutationFn: systemUpdateApi.putSettings,
    onSuccess: (saved) => {
      initSettingsRef.current = saved
      setSettings(saved)
      qc.invalidateQueries({ queryKey: statusKey })
      toast.success("策略已保存")
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "保存失败"),
  })

  const hasUpdate = status.has_update && !status.disabled
  const checkError = status.check_error
  // 当前订阅通道用于整页 accent；最新版本卡用 release.channel
  // 规范化避免老数据 / 后端字段为空时下游崩溃
  const accentChannel = normalizeChannel(settings.channel)

  const onTaskTerminal = React.useCallback((t: { status: string }) => {
    if (t.status === "success") {
      setRestarting(true)
      setCountdown(RESTART_COUNTDOWN)
    } else {
      setApplyTaskId(null)
    }
  }, [])

  // 倒计时：restarting 翻 true 后每秒减 1；到 0 刷新页面。
  // 单一 effect 管理 interval 句柄，确保切换/卸载时干净 clearInterval。
  React.useEffect(() => {
    if (!restarting) return
    const timer = window.setInterval(() => {
      setCountdown((n) => {
        if (n <= 1) {
          window.clearInterval(timer)
          window.location.reload()
          return 0
        }
        return n - 1
      })
    }, 1000)
    return () => window.clearInterval(timer)
  }, [restarting])

  return (
    <div className="relative mx-auto flex max-w-5xl flex-col gap-5 p-6 pb-28">
      {/* === 标题 + 顶部 ribbon === */}
      <motion.header
        initial={{ opacity: 0, y: 8 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.28, ease: [0.2, 0.8, 0.2, 1] }}
        className="flex flex-col gap-1"
      >
        <h1 className="flex items-center gap-2.5 text-2xl font-semibold tracking-tight">
          <CloudDownloadIcon
            className={cn("size-6", CHANNEL_COLORS[accentChannel].accent)}
          />
          系统更新
        </h1>
        <p className="text-sm text-muted-foreground">
          检测 GitHub release、按通道分发，一键完成下载、校验与原地热替换。
          {status.disabled && (
            <span className="ml-1 text-amber-600 dark:text-amber-400">
              当前为开发版本，更新功能仅在 CI 构建的二进制中启用。
            </span>
          )}
        </p>
      </motion.header>

      <StatusRibbon
        status={status}
        accentChannel={accentChannel}
        applyState={status.auto_apply_state}
      />

      {/* === Hero 版本对比 === */}
      <motion.div
        initial={{ opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.32, delay: 0.04, ease: [0.2, 0.8, 0.2, 1] }}
      >
        <HeroPanel
          status={status}
          hasUpdate={hasUpdate}
          accentChannel={accentChannel}
        />
      </motion.div>

      {/* === Changelog === */}
      <AnimatePresence mode="wait">
        {status.latest && (
          <motion.div
            key={status.latest.tag}
            initial={{ opacity: 0, y: 12 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -6 }}
            transition={{ duration: 0.34, delay: 0.08, ease: [0.2, 0.8, 0.2, 1] }}
          >
            <ChangelogPanel
              tag={status.latest.tag}
              channel={normalizeChannel(status.latest.channel)}
              body={status.latest.body}
              htmlURL={status.latest.html_url}
              publishedAt={status.latest.published_at}
              assetName={status.latest.asset_name}
              assetSize={status.latest.asset_size}
              currentVersion={status.current_version}
            />
          </motion.div>
        )}
      </AnimatePresence>

      {/* === 通道选择 === */}
      <motion.div
        initial={{ opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.36, delay: 0.12, ease: [0.2, 0.8, 0.2, 1] }}
      >
        <ChannelCard
          value={settings.channel}
          onChange={(c) => setSettings({ ...settings, channel: c })}
          token={settings.github_token}
          onTokenChange={(v) => setSettings({ ...settings, github_token: v })}
          repo={status.repo}
        />
      </motion.div>

      {/* === 国内下载加速（GitHub 镜像源） === */}
      <motion.div
        initial={{ opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.38, delay: 0.16, ease: [0.2, 0.8, 0.2, 1] }}
      >
        <AccelCard settings={settings} onChange={setSettings} />
      </motion.div>

      {/* === 策略 + 自动应用 === */}
      <motion.div
        initial={{ opacity: 0, y: 12 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.4, delay: 0.2, ease: [0.2, 0.8, 0.2, 1] }}
      >
        {!isSuperAdmin ? (
          <p className="mb-2 text-xs text-muted-foreground">
            更新策略与国内下载加速只有超级管理员可以修改。
          </p>
        ) : null}
        <div
          className={cn(!isSuperAdmin && "pointer-events-none opacity-60")}
          aria-disabled={!isSuperAdmin}
        >
          <PolicyCard
            settings={settings}
            onChange={setSettings}
            idleSeconds={status.idle_seconds}
            serverHour={status.server_hour}
            autoApplyState={status.auto_apply_state}
          />
        </div>
      </motion.div>

      {/* === Sticky 动作条 === */}
      <ActionBar
        hasUpdate={hasUpdate}
        accentChannel={accentChannel}
        lastCheckedAt={status.last_checked_at}
        checkError={checkError}
        checking={checkMut.isPending}
        applying={applyMut.isPending || applyTaskId !== null}
        dirty={settingsDirty && isSuperAdmin}
        saving={saveSettingsMut.isPending}
        disabled={status.disabled}
        onCheck={() => checkMut.mutate()}
        onApply={() => applyMut.mutate()}
        onSave={() => saveSettingsMut.mutate(settings)}
        onReset={() => setSettings(initSettingsRef.current)}
      />

      {/* === 更新进度浮层 === */}
      {applyTaskId !== null && (
        <div className="pointer-events-auto fixed right-6 bottom-6 z-50 w-[380px]">
          <TaskProgress
            taskId={applyTaskId}
            title={restarting ? "重启中…" : "正在应用更新"}
            floating
            valueLabel={restarting ? `${countdown}s` : undefined}
            autoCloseSuccessMs={0}
            onTerminal={onTaskTerminal}
            onClose={() => setApplyTaskId(null)}
          />
          {restarting && (
            <div className="mt-2 flex items-center justify-center gap-2 rounded-xl border bg-background/90 p-3 text-xs text-muted-foreground shadow-md backdrop-blur">
              <span>已请求重启 · </span>
              <span
                className="font-mono tabular-nums text-foreground"
                style={{ fontFeatureSettings: '"tnum"' }}
              >
                {countdown}s
              </span>
              <span>后自动刷新</span>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

// =========================================================================
// 顶部状态 ribbon — 通道 / 上次检查 / 自动应用 三段式
// =========================================================================
function StatusRibbon({
  status,
  accentChannel,
  applyState,
}: {
  status: UpdateStatus
  accentChannel: UpdateChannel
  applyState: UpdateStatus["auto_apply_state"]
}) {
  const meta = CHANNEL_META[accentChannel]
  const colors = CHANNEL_COLORS[accentChannel]
  const autoApplyOn = status.settings.auto_apply_enabled
  const autoLabel =
    !autoApplyOn
      ? "未启用"
      : applyState === "matched"
        ? "条件命中"
        : applyState === "waiting"
          ? "待机中"
          : "未启用"

  return (
    <motion.div
      initial={{ opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.3, delay: 0.02 }}
      className="flex flex-wrap items-center gap-x-6 gap-y-2 rounded-xl bg-foreground/[0.03] px-4 py-2.5 text-xs"
      style={{ fontFeatureSettings: '"tnum"' }}
    >
      <RibbonItem
        label="订阅通道"
        value={
          <span
            className={cn(
              // 用 h-5 替代 py-0.5：固定盒高，与纯文字 item 完全对齐到同一中线
              "inline-flex h-5 items-center gap-1.5 rounded-full px-2 text-[11px] font-medium leading-none",
              colors.chip,
              colors.chipText,
            )}
          >
            <span className={cn("size-1.5 rounded-full", colors.dot)} />
            {meta.label}
          </span>
        }
      />
      <RibbonItem
        label="上次检查"
        value={
          status.check_error ? (
            <span className="text-destructive">检查失败</span>
          ) : (
            relativeTime(status.last_checked_at)
          )
        }
      />
      <RibbonItem
        label="自动应用"
        value={
          <span
            className={cn(
              "inline-flex items-center gap-1.5 font-medium",
              autoApplyOn
                ? applyState === "matched"
                  ? "text-amber-600 dark:text-amber-400"
                  : "text-sky-600 dark:text-sky-400"
                : "text-muted-foreground",
            )}
          >
            <span
              className={cn(
                "size-1.5 rounded-full",
                !autoApplyOn
                  ? "bg-foreground/30"
                  : applyState === "matched"
                    ? "bg-amber-500 animate-pulse"
                    : "bg-sky-500",
              )}
            />
            {autoLabel}
          </span>
        }
      />
      <RibbonItem
        label="服务端"
        value={`${String(status.server_hour).padStart(2, "0")}:xx`}
      />
      <RibbonItem label="空闲" value={formatIdle(status.idle_seconds)} />
      <RibbonItem
        label="平台"
        value={<span className="font-mono">{status.platform}</span>}
      />
    </motion.div>
  )
}

function RibbonItem({
  label,
  value,
}: {
  label: string
  value: React.ReactNode
}) {
  // h-5 + leading-none：所有 item 盒高一致；items-center 把内部 label/value 拉到几何中线，
  // 解决 chip (px-2) 比纯文字盒高高一截导致整行视觉偏移的问题。
  return (
    <div className="flex h-5 items-center gap-1.5 leading-none">
      <span className="text-muted-foreground/80">{label}</span>
      <span className="inline-flex items-center font-medium text-foreground">
        {value}
      </span>
    </div>
  )
}

// =========================================================================
// Hero 版本对比卡
// =========================================================================
function HeroPanel({
  status,
  hasUpdate,
  accentChannel,
}: {
  status: UpdateStatus
  hasUpdate: boolean
  accentChannel: UpdateChannel
}) {
  const latestChannel = normalizeChannel(status.latest?.channel ?? accentChannel)
  const colors = CHANNEL_COLORS[latestChannel]

  return (
    <Card className="group relative overflow-hidden rounded-2xl border-0 p-0 shadow-none">
      {/* 通道色背景渐变层 */}
      <div
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-0 bg-gradient-to-br",
          colors.gradient,
        )}
      />

      <div className="relative grid grid-cols-[1fr_auto_1fr] items-center gap-6 p-7">
        {/* 当前版本 */}
        <VersionColumn
          align="left"
          label="当前版本"
          tag={status.current_version}
          subtitle={
            <>
              <span className="inline-flex items-center gap-1 font-mono">
                <GitCommitHorizontalIcon className="size-3.5" />
                {status.current_commit}
              </span>
              <Dot />
              <span>{status.build_date}</span>
            </>
          }
        />

        {/* 中间分隔：箭头 + 状态文案（仅 hover 时显示） */}
        <div className="flex flex-col items-center justify-center gap-2 text-muted-foreground">
          <motion.div
            animate={{ x: hasUpdate ? [0, 4, 0] : 0 }}
            transition={
              hasUpdate
                ? { duration: 1.6, repeat: Infinity, ease: "easeInOut" }
                : undefined
            }
            className="flex size-9 items-center justify-center rounded-full bg-background/70 transition-colors duration-300 backdrop-blur"
          >
            <ArrowRightIcon
              className={cn(
                "size-4 transition-colors duration-300",
                hasUpdate ? colors.accent : "text-foreground/40",
              )}
            />
          </motion.div>
          <span
            className={cn(
              "text-[10px] font-medium uppercase tracking-widest transition-colors duration-300",
              hasUpdate ? colors.accent : "text-foreground/35",
            )}
          >
            {hasUpdate ? "可升级" : "对齐"}
          </span>
        </div>

        {/* 最新版本 */}
        <VersionColumn
          align="right"
          label="最新版本"
          tag={status.latest?.tag ?? "—"}
          subtitle={
            status.check_error ? (
              <span className="text-destructive">检查失败</span>
            ) : status.latest ? (
              <>
                <PackageIcon className="size-3.5" />
                <span className="font-mono">{status.platform}</span>
                <Dot />
                <span>{formatBytes(status.latest.asset_size)}</span>
              </>
            ) : (
              <span className="opacity-60">点击右下角"检查更新"</span>
            )
          }
          badge={
            <span className="flex items-center gap-1.5">
              {status.latest && (
                <ChannelChip channel={status.latest.channel} />
              )}
              {status.check_error ? (
                <Badge variant="destructive" className="gap-1">
                  <CircleAlertIcon className="size-3" />
                  失败
                </Badge>
              ) : hasUpdate ? (
                <motion.span
                  initial={{ scale: 0.9 }}
                  animate={{ scale: 1 }}
                  transition={SPRING}
                  className={cn(
                    "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium",
                    colors.chip,
                    colors.chipText,
                  )}
                >
                  <SparklesIcon className="size-3" />
                  可更新
                </motion.span>
              ) : status.latest ? (
                <span className="inline-flex items-center gap-1 rounded-full bg-foreground/[0.06] px-2 py-0.5 text-[11px] font-medium text-foreground/70">
                  <CheckCircle2Icon className="size-3 text-emerald-500" />
                  已是最新
                </span>
              ) : null}
            </span>
          }
        />
      </div>

      {/* 底栏：仓库链接 */}
      {status.repo && (
        <div className="relative bg-background/40 px-7 py-2.5 text-xs text-muted-foreground backdrop-blur">
          <a
            href={`https://github.com/${status.repo}`}
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 font-mono hover:text-foreground"
          >
            <RadioIcon className="size-3" />
            {status.repo}
            <ExternalLinkIcon className="size-3 opacity-70" />
          </a>
        </div>
      )}
    </Card>
  )
}

function VersionColumn({
  label,
  tag,
  subtitle,
  badge,
  align,
}: {
  label: string
  tag: string
  subtitle: React.ReactNode
  badge?: React.ReactNode
  align: "left" | "right"
}) {
  return (
    <div
      className={cn(
        "flex flex-col gap-2",
        align === "right" && "items-end text-right",
      )}
    >
      <div className="flex items-center gap-2">
        <span className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted-foreground/80">
          {label}
        </span>
        {badge}
      </div>
      <AnimatePresence mode="wait">
        <motion.div
          key={tag}
          initial={{ opacity: 0, y: 6, scale: 0.94 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          exit={{ opacity: 0, y: -6, scale: 0.94 }}
          transition={SPRING}
          className="font-semibold tracking-tight text-3xl"
          style={{ fontFeatureSettings: '"tnum","ss01"' }}
        >
          {tag}
        </motion.div>
      </AnimatePresence>
      <div className="flex items-center gap-1.5 text-[12px] text-muted-foreground tabular-nums">
        {subtitle}
      </div>
    </div>
  )
}

function Dot() {
  return <span className="opacity-40">·</span>
}

function ChannelChip({ channel }: { channel: UpdateChannel }) {
  const ch = normalizeChannel(channel)
  const meta = CHANNEL_META[ch]
  const colors = CHANNEL_COLORS[ch]
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-[10px] font-medium",
        colors.chip,
        colors.chipText,
      )}
    >
      {CHANNEL_ICONS[channel]}
      {meta.label}
    </span>
  )
}

// =========================================================================
// Changelog 卡
// =========================================================================
function ChangelogPanel({
  tag,
  channel,
  body,
  htmlURL,
  publishedAt,
  assetName,
  assetSize,
  currentVersion,
}: {
  tag: string
  channel: UpdateChannel
  body: string
  htmlURL: string
  publishedAt: string
  assetName: string
  assetSize: number
  currentVersion: string
}) {
  return (
    <Card className="overflow-hidden rounded-2xl border-0 p-0 shadow-none">
      <header className="flex items-start justify-between gap-3 p-5">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-[15px] font-semibold tracking-tight">
              本次更新
            </h2>
            <span
              className="font-mono text-[13px] text-muted-foreground tabular-nums"
              style={{ fontFeatureSettings: '"tnum"' }}
            >
              {currentVersion}
              <span className="mx-1 opacity-50">→</span>
              {tag}
            </span>
            <ChannelChip channel={channel} />
          </div>
          <p
            className="mt-1 text-xs text-muted-foreground tabular-nums"
            style={{ fontFeatureSettings: '"tnum"' }}
          >
            发布于 {new Date(publishedAt).toLocaleString("zh-CN")}
            <Dot />
            {assetName} （{formatBytes(assetSize)}）
          </p>
        </div>
        <Button asChild size="sm" variant="outline" className="shrink-0">
          <a href={htmlURL} target="_blank" rel="noreferrer">
            <ExternalLinkIcon className="size-3.5" />
            GitHub
          </a>
        </Button>
      </header>
      <div className="max-h-[460px] overflow-y-auto p-6">
        <ReleaseNotes body={body} />
      </div>
    </Card>
  )
}

// =========================================================================
// 通道选择卡
// =========================================================================
function ChannelCard({
  value,
  onChange,
  token,
  onTokenChange,
  repo,
}: {
  value: UpdateChannel
  onChange: (c: UpdateChannel) => void
  token: string
  onTokenChange: (v: string) => void
  repo: string
}) {
  return (
    <Card className="rounded-2xl border-0 p-5 shadow-none">
      <header className="mb-3 flex items-center justify-between">
        <h2 className="text-[15px] font-semibold tracking-tight">发布通道</h2>
        <span className="text-[11px] text-muted-foreground">
          高通道包含低通道
        </span>
      </header>
      <div className="grid grid-cols-1 gap-2 md:grid-cols-3">
        {(["stable", "beta", "nightly"] as UpdateChannel[]).map((c) => (
          <ChannelTile
            key={c}
            channel={c}
            active={value === c}
            onClick={() => onChange(c)}
          />
        ))}
      </div>

      {/* GitHub Token — 仅私有仓库需要 */}
      <div className="mt-5 rounded-xl bg-foreground/[0.03] p-4">
        <div className="flex items-center justify-between gap-2">
          <FieldLabel className="flex items-center gap-1.5">
            <ShieldCheckIcon className="size-3.5 text-muted-foreground" />
            GitHub Personal Access Token
            <span className="ml-1 text-[10px] font-normal text-muted-foreground">
              仅私有仓库需要
            </span>
          </FieldLabel>
        </div>
        <FieldDescription className="!mt-1">
          {repo ? (
            <>
              当前仓库 <span className="font-mono">{repo}</span> 若为私有，必须配置
              classic PAT（最小权限：<span className="font-mono">repo</span>）。
            </>
          ) : (
            <>未知仓库坐标，无法检查更新。</>
          )}
          {" "}
          为了安全，保存后再次打开本页 token 输入框始终为空：留空 = 保留旧值，输入
          <span className="font-mono"> - </span>（单个减号）= 清空已保存的 token。
        </FieldDescription>
        <Input
          type="password"
          placeholder="ghp_xxxxxxxxxxxxxxxxxxxx"
          autoComplete="new-password"
          className="mt-2 font-mono text-xs"
          value={token}
          onChange={(e) => onTokenChange(e.target.value)}
        />
      </div>
    </Card>
  )
}

function ChannelTile({
  channel,
  active,
  onClick,
}: {
  channel: UpdateChannel
  active: boolean
  onClick: () => void
}) {
  const meta = CHANNEL_META[channel]
  const colors = CHANNEL_COLORS[channel]
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        "group relative flex items-start gap-3 overflow-hidden rounded-xl p-4 text-left transition-all duration-200",
        "hover:-translate-y-0.5 active:scale-[0.99] active:translate-y-0",
        active
          ? "bg-background shadow-sm"
          : "bg-foreground/[0.03] hover:bg-foreground/[0.06]",
      )}
    >
      {/* 激活态背景渐变 */}
      {active && (
        <motion.div
          layoutId="channel-tile-bg"
          aria-hidden
          className={cn(
            "absolute inset-0 bg-gradient-to-br opacity-100",
            colors.gradient,
          )}
          transition={SPRING}
        />
      )}
      <div
        className={cn(
          "relative flex size-9 shrink-0 items-center justify-center rounded-lg transition-colors duration-200",
          active
            ? cn(colors.chip, colors.chipText)
            : "bg-foreground/[0.06] text-foreground/60 group-hover:bg-foreground/10",
        )}
      >
        {CHANNEL_ICONS[channel]}
      </div>
      <div className="relative min-w-0 flex-1">
        <div className="flex items-center gap-1.5">
          <span
            className={cn(
              "text-sm font-semibold transition-colors duration-200",
              active ? colors.accent : "text-foreground",
            )}
          >
            {meta.label}
          </span>
          {active && (
            <motion.span
              layoutId="channel-tile-dot"
              className={cn("size-1.5 rounded-full", colors.dot)}
              transition={SPRING}
            />
          )}
        </div>
        <p className="mt-0.5 text-[11.5px] leading-relaxed text-muted-foreground">
          {meta.description}
        </p>
      </div>
    </button>
  )
}

// =========================================================================
// 国内下载加速卡（GitHub 镜像源）
// =========================================================================
function AccelCard({
  settings,
  onChange,
}: {
  settings: UpdateSettings
  onChange: (s: UpdateSettings) => void
}) {
  const enabled = settings.github_mirror_enabled
  const mirror = settings.github_mirror

  const presetUrls = React.useMemo(() => MIRROR_PRESETS.map((p) => p.url), [])
  const matchedPreset = presetUrls.includes(mirror)
  // 用户点「自定义」但还没输入（mirror 为空）时，用本地标记维持自定义态；
  // 一旦输入了非预设值，mirror !== "" 自身即可维持，无需依赖该标记。
  const [customIntent, setCustomIntent] = React.useState(false)
  const customActive =
    enabled && !matchedPreset && (customIntent || mirror !== "")
  const validMirror = isValidMirror(mirror)

  const testMut = useMutation({
    mutationFn: () => systemUpdateApi.mirrorTest(mirror),
    onSuccess: (r) => {
      if (r.ok) toast.success(`镜像可用 · 约 ${r.latency_ms}ms`)
      else toast.error(`镜像不可用：${r.error || "未知错误"}`)
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "测速失败"),
  })
  const result = testMut.data

  const selectPreset = (url: string) => {
    setCustomIntent(false)
    testMut.reset()
    onChange({ ...settings, github_mirror: url })
  }
  const selectCustom = () => {
    setCustomIntent(true)
    testMut.reset()
    onChange({ ...settings, github_mirror: "" })
  }

  return (
    <Card className="rounded-2xl border-0 p-5 shadow-none">
      <header className="flex items-start justify-between gap-3">
        <div className="flex flex-1 items-start gap-3">
          <div className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-lg bg-sky-500/12 text-sky-600 dark:bg-sky-400/15 dark:text-sky-300">
            <ZapIcon className="size-4" />
          </div>
          <div className="flex min-w-0 flex-col gap-1">
            <span className="flex items-center gap-2 text-[15px] font-semibold tracking-tight">
              国内下载加速
              <span className="rounded-full bg-sky-500/12 px-2 py-0.5 text-[10px] font-medium text-sky-700 dark:bg-sky-400/15 dark:text-sky-300">
                GitHub 镜像源
              </span>
            </span>
            <FieldDescription className="!mt-0">
              开启后，更新包与校验文件将通过 GitHub 镜像 / 代理源下载，显著改善国内网络下的速度与成功率。
              仅作用于公开仓库下载；私有仓库（已配置 Token）仍走鉴权直连，校验照常执行。
            </FieldDescription>
          </div>
        </div>
        <Switch
          checked={enabled}
          onCheckedChange={(v) =>
            onChange({
              ...settings,
              github_mirror_enabled: v,
              github_mirror:
                v && !settings.github_mirror
                  ? MIRROR_PRESETS[0].url
                  : settings.github_mirror,
            })
          }
          className="mt-1"
        />
      </header>

      <AnimatePresence initial={false}>
        {enabled && (
          <motion.div
            key="mirror-body"
            initial={{ opacity: 0, height: 0, marginTop: 0 }}
            animate={{ opacity: 1, height: "auto", marginTop: 20 }}
            exit={{ opacity: 0, height: 0, marginTop: 0 }}
            transition={{ duration: 0.28, ease: [0.2, 0.8, 0.2, 1] }}
            className="overflow-hidden"
          >
            <div className="rounded-xl bg-foreground/[0.03] p-4">
              <div className="mb-2.5 flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                <span className="text-xs font-medium text-muted-foreground">
                  选择镜像源
                </span>
                <span className="text-[11px] text-muted-foreground/80">
                  公益源可用性随时间变化，建议测速后选用
                </span>
              </div>

              <motion.div
                className="grid grid-cols-2 gap-2 sm:grid-cols-3"
                variants={{
                  hidden: {},
                  show: { transition: { staggerChildren: 0.05 } },
                }}
                initial="hidden"
                animate="show"
              >
                {MIRROR_PRESETS.map((p) => (
                  <MirrorTile
                    key={p.url}
                    label={p.label}
                    sub={p.note}
                    host={p.url.replace(/^https?:\/\//, "")}
                    active={!customActive && mirror === p.url}
                    onClick={() => selectPreset(p.url)}
                  />
                ))}
                <MirrorTile
                  label="自定义"
                  sub="手动输入代理前缀"
                  active={customActive}
                  custom
                  onClick={selectCustom}
                />
              </motion.div>

              <AnimatePresence initial={false}>
                {customActive && (
                  <motion.div
                    key="custom-input"
                    initial={{ opacity: 0, height: 0, marginTop: 0 }}
                    animate={{ opacity: 1, height: "auto", marginTop: 12 }}
                    exit={{ opacity: 0, height: 0, marginTop: 0 }}
                    transition={{ duration: 0.22, ease: [0.2, 0.8, 0.2, 1] }}
                    className="overflow-hidden"
                  >
                    <Input
                      placeholder="https://你的代理域名"
                      autoComplete="off"
                      spellCheck={false}
                      className="font-mono text-xs"
                      value={mirror}
                      onChange={(e) => {
                        testMut.reset()
                        onChange({ ...settings, github_mirror: e.target.value })
                      }}
                    />
                    {mirror !== "" && !validMirror && (
                      <p className="mt-1.5 text-[11px] text-destructive">
                        需以 http:// 或 https:// 开头，例如 https://gh-proxy.com
                      </p>
                    )}
                  </motion.div>
                )}
              </AnimatePresence>

              {/* 测速 + 结果 */}
              <div className="mt-4 flex flex-wrap items-center gap-3">
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!validMirror || testMut.isPending}
                  onClick={() => testMut.mutate()}
                  className="transition-[opacity,transform,box-shadow] duration-200 hover:shadow-sm active:scale-[0.98]"
                >
                  {testMut.isPending ? (
                    <Loader2Icon className="size-4 animate-spin" />
                  ) : (
                    <GaugeIcon className="size-4" />
                  )}
                  测速
                </Button>

                <AnimatePresence mode="wait" initial={false}>
                  {testMut.isPending ? (
                    <motion.span
                      key="testing"
                      initial={{ opacity: 0, y: 4 }}
                      animate={{ opacity: 1, y: 0 }}
                      exit={{ opacity: 0, y: -4 }}
                      transition={{ duration: 0.18 }}
                      className="text-xs text-muted-foreground"
                    >
                      正在连接镜像…
                    </motion.span>
                  ) : result && result.ok ? (
                    <motion.span
                      key={`ok-${result.latency_ms}`}
                      initial={{ opacity: 0, scale: 0.92, y: 4 }}
                      animate={{ opacity: 1, scale: 1, y: 0 }}
                      exit={{ opacity: 0, y: -4 }}
                      transition={SPRING}
                      className="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2.5 py-1 text-[11px] font-medium text-emerald-700 dark:bg-emerald-400/15 dark:text-emerald-300"
                    >
                      <CheckCircle2Icon className="size-3.5" />
                      可用 · <LatencyValue value={result.latency_ms} />
                      <span className="opacity-80">ms</span>
                    </motion.span>
                  ) : result && !result.ok ? (
                    <motion.span
                      key="err"
                      initial={{ opacity: 0, y: 4 }}
                      animate={{ opacity: 1, y: 0 }}
                      exit={{ opacity: 0, y: -4 }}
                      transition={{ duration: 0.18 }}
                      className="inline-flex items-center gap-1.5 rounded-full bg-destructive/10 px-2.5 py-1 text-[11px] font-medium text-destructive"
                    >
                      <CircleAlertIcon className="size-3.5" />
                      不可用 · 换一个源试试
                    </motion.span>
                  ) : null}
                </AnimatePresence>
              </div>

              <p className="mt-3 text-[11px] leading-relaxed text-muted-foreground/90">
                加速仅改写下载地址（更新包 + SHA256SUMS）；「检查更新」仍直连 GitHub。
                镜像能看到你下载的内容，请使用可信来源——下载后会用官方 SHA256 严格校验，
                任何篡改都会被拒绝。
              </p>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </Card>
  )
}

function MirrorTile({
  label,
  sub,
  host,
  active,
  custom,
  onClick,
}: {
  label: string
  sub: string
  host?: string
  active: boolean
  custom?: boolean
  onClick: () => void
}) {
  return (
    <motion.button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      variants={{
        hidden: { opacity: 0, y: 8 },
        show: { opacity: 1, y: 0 },
      }}
      transition={{ duration: 0.28, ease: [0.2, 0.8, 0.2, 1] }}
      className={cn(
        "group relative flex flex-col gap-0.5 overflow-hidden rounded-xl px-3 py-2.5 text-left transition-[background-color,box-shadow] duration-200",
        "active:scale-[0.98]",
        active
          ? "bg-background shadow-sm"
          : "bg-foreground/[0.04] hover:bg-foreground/[0.07]",
      )}
    >
      {active && (
        <motion.div
          layoutId="mirror-tile-bg"
          aria-hidden
          className="absolute inset-0 bg-gradient-to-br from-sky-500/12 via-sky-500/[0.05] to-transparent"
          transition={SPRING}
        />
      )}
      <div className="relative flex items-center gap-1.5">
        <span
          className={cn(
            "text-[13px] font-semibold transition-colors duration-200",
            active ? "text-sky-600 dark:text-sky-400" : "text-foreground",
          )}
        >
          {label}
        </span>
        {active && (
          <motion.span
            layoutId="mirror-tile-dot"
            className="size-1.5 rounded-full bg-sky-500"
            transition={SPRING}
          />
        )}
      </div>
      <span className="relative truncate text-[11px] text-muted-foreground">
        {custom ? sub : host}
      </span>
    </motion.button>
  )
}

// 测速延迟数字：用 GSAP 做 0 → value 的 count-up（项目既有 gsap.context + matchMedia
// 约定，见 lib/use-scroll-reveal.ts）；用户要求「减少动态」时直接显示终值。
function LatencyValue({ value }: { value: number }) {
  const ref = React.useRef<HTMLSpanElement>(null)
  React.useEffect(() => {
    const el = ref.current
    if (!el) return
    const ctx = gsap.context(() => {
      gsap.matchMedia().add("(prefers-reduced-motion: no-preference)", () => {
        el.textContent = "0"
        const obj = { v: 0 }
        gsap.to(obj, {
          v: value,
          duration: 0.6,
          ease: "power2.out",
          onUpdate: () => {
            el.textContent = String(Math.round(obj.v))
          },
        })
      })
    }, el)
    return () => ctx.revert()
  }, [value])
  return (
    <span
      ref={ref}
      className="tabular-nums"
      style={{ fontFeatureSettings: '"tnum"' }}
    >
      {value}
    </span>
  )
}

// =========================================================================
// 策略卡（检查 + 自动应用嵌套）
// =========================================================================
function PolicyCard({
  settings,
  onChange,
  idleSeconds,
  serverHour,
  autoApplyState,
}: {
  settings: UpdateSettings
  onChange: (s: UpdateSettings) => void
  idleSeconds: number
  serverHour: number
  autoApplyState: UpdateStatus["auto_apply_state"]
}) {
  const autoCheckOn = settings.auto_check_enabled
  const autoApplyOn = settings.auto_apply_enabled
  return (
    <Card className="rounded-2xl border-0 p-5 shadow-none">
      <header className="mb-3 flex items-center justify-between">
        <h2 className="text-[15px] font-semibold tracking-tight">检查与应用</h2>
      </header>

      <FieldGroup>
        <Field>
          <label className="flex items-start gap-3">
            <Checkbox
              checked={autoCheckOn}
              onCheckedChange={(v) =>
                onChange({ ...settings, auto_check_enabled: !!v })
              }
              className="mt-0.5"
            />
            <div className="flex-1">
              <FieldLabel className="cursor-pointer">自动周期检查</FieldLabel>
              <FieldDescription>
                后台 daemon 按下方间隔静默拉 GitHub release；不触发下载与重启。
              </FieldDescription>
            </div>
          </label>
        </Field>
        <Field>
          <FieldLabel>检查间隔（小时）</FieldLabel>
          <Input
            type="number"
            min={1}
            max={168}
            disabled={!autoCheckOn}
            className="max-w-[140px] tabular-nums"
            value={settings.check_interval_hours}
            onChange={(e) =>
              onChange({
                ...settings,
                check_interval_hours: Math.max(
                  1,
                  Math.min(168, Number(e.target.value) || 6),
                ),
              })
            }
          />
          <FieldDescription>1 ~ 168（一周封顶）；默认 6。</FieldDescription>
        </Field>
      </FieldGroup>

      {/* 嵌套：自动应用更新 */}
      <AnimatePresence initial={false}>
        {autoCheckOn && (
          <motion.div
            key="auto-apply-wrap"
            initial={{ opacity: 0, height: 0, marginTop: 0 }}
            animate={{ opacity: 1, height: "auto", marginTop: 20 }}
            exit={{ opacity: 0, height: 0, marginTop: 0 }}
            transition={{ duration: 0.28, ease: [0.2, 0.8, 0.2, 1] }}
            className="overflow-hidden"
          >
            <div className="rounded-xl bg-white p-5 shadow-sm dark:bg-foreground/[0.04] dark:shadow-none">
              <header className="flex items-start justify-between gap-3">
                <label className="flex flex-1 items-start gap-3">
                  <Checkbox
                    checked={autoApplyOn}
                    onCheckedChange={(v) =>
                      onChange({ ...settings, auto_apply_enabled: !!v })
                    }
                    className="mt-0.5"
                  />
                  <div className="flex flex-col gap-1.5">
                    <FieldLabel className="flex cursor-pointer items-center gap-2">
                      <WandSparklesIcon className="size-4 text-amber-500" />
                      自动应用更新
                    </FieldLabel>
                    <FieldDescription className="!mt-0">
                      满足下方任一条件时无人值守完成下载 → 校验 → 替换 → 重启；
                      失败后 1 小时内不再重试。
                    </FieldDescription>
                  </div>
                </label>
                <AutoApplyPill state={autoApplyOn ? autoApplyState : "off"} />
              </header>

              <AnimatePresence initial={false}>
                {autoApplyOn && (
                  <motion.div
                    key="conditions"
                    initial={{ opacity: 0, height: 0 }}
                    animate={{ opacity: 1, height: "auto" }}
                    exit={{ opacity: 0, height: 0 }}
                    transition={{ duration: 0.24, ease: [0.2, 0.8, 0.2, 1] }}
                    className="overflow-hidden"
                  >
                    <div className="mt-4 space-y-3 pt-4">
                      <ConditionNight
                        settings={settings}
                        onChange={onChange}
                        serverHour={serverHour}
                      />
                      <ConditionIdle
                        settings={settings}
                        onChange={onChange}
                        idleSeconds={idleSeconds}
                      />
                      {!settings.auto_apply_night_enabled &&
                        !settings.auto_apply_idle_enabled && (
                          <div className="rounded-lg bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
                            ⚠ 至少启用一个触发条件，否则自动应用永远不会触发。
                          </div>
                        )}
                    </div>
                  </motion.div>
                )}
              </AnimatePresence>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </Card>
  )
}

function AutoApplyPill({
  state,
}: {
  state: UpdateStatus["auto_apply_state"]
}) {
  const map: Record<
    UpdateStatus["auto_apply_state"],
    { text: string; cls: string; dot: string }
  > = {
    off: {
      text: "未启用",
      cls: "bg-foreground/5 text-muted-foreground",
      dot: "bg-foreground/30",
    },
    waiting: {
      text: "等待条件",
      cls: "bg-sky-500/10 text-sky-700 dark:text-sky-300",
      dot: "bg-sky-500",
    },
    matched: {
      text: "条件命中",
      cls: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
      dot: "bg-amber-500 animate-pulse",
    },
  }
  // 兜底：后端字段缺失或值未在枚举内时（dev 库 / 老数据）回退到 off，
  // 避免运行时崩溃。TS 已经保证类型，这里只是运行时防御。
  const it = map[state] ?? map.off
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-medium tabular-nums transition-colors",
        it.cls,
      )}
    >
      <span className={cn("size-1.5 rounded-full", it.dot)} />
      {it.text}
    </span>
  )
}

function ConditionNight({
  settings,
  onChange,
  serverHour,
}: {
  settings: UpdateSettings
  onChange: (s: UpdateSettings) => void
  serverHour: number
}) {
  const on = settings.auto_apply_night_enabled
  const start = settings.auto_apply_night_start_hour
  const end = settings.auto_apply_night_end_hour
  const inWindow = on && hourInWindow(serverHour, start, end)

  return (
    <div className="flex items-start gap-3">
      <Checkbox
        checked={on}
        onCheckedChange={(v) =>
          onChange({ ...settings, auto_apply_night_enabled: !!v })
        }
        className="mt-1"
      />
      <div className="flex-1">
        <div className="flex items-center justify-between gap-2">
          <FieldLabel className="flex cursor-pointer items-center gap-2">
            <MoonStarIcon className="size-4 text-indigo-500" />
            凌晨低流量时段
          </FieldLabel>
          <motion.span
            animate={{ opacity: 1 }}
            className={cn(
              "text-[11px] tabular-nums transition-colors duration-300",
              inWindow
                ? "text-amber-600 dark:text-amber-400"
                : "text-muted-foreground",
            )}
            style={{ fontFeatureSettings: '"tnum"' }}
          >
            服务端 {String(serverHour).padStart(2, "0")}:xx
            {inWindow && " · 在窗内"}
          </motion.span>
        </div>
        <FieldDescription>
          仅在 {formatHourWindow(start, end)} 内触发；终点小于起点视为跨午夜。
        </FieldDescription>
        <div className="mt-2 flex items-center gap-2 text-xs">
          <HourInput
            value={start}
            disabled={!on}
            onChange={(v) =>
              onChange({ ...settings, auto_apply_night_start_hour: v })
            }
            label="起"
          />
          <span className="text-muted-foreground">→</span>
          <HourInput
            value={end}
            disabled={!on}
            onChange={(v) =>
              onChange({ ...settings, auto_apply_night_end_hour: v })
            }
            label="止"
          />
        </div>
      </div>
    </div>
  )
}

function ConditionIdle({
  settings,
  onChange,
  idleSeconds,
}: {
  settings: UpdateSettings
  onChange: (s: UpdateSettings) => void
  idleSeconds: number
}) {
  const on = settings.auto_apply_idle_enabled
  const minutes = settings.auto_apply_idle_minutes
  const threshold = minutes * 60
  const matched = on && idleSeconds >= threshold
  const progress = on
    ? Math.min(100, Math.round((idleSeconds / threshold) * 100))
    : 0

  return (
    <div className="flex items-start gap-3">
      <Checkbox
        checked={on}
        onCheckedChange={(v) =>
          onChange({ ...settings, auto_apply_idle_enabled: !!v })
        }
        className="mt-1"
      />
      <div className="flex-1">
        <div className="flex items-center justify-between gap-2">
          <FieldLabel className="flex cursor-pointer items-center gap-2">
            <UsersIcon className="size-4 text-emerald-500" />
            持续无访客
          </FieldLabel>
          <span
            className={cn(
              "text-[11px] tabular-nums transition-colors duration-300",
              matched
                ? "text-amber-600 dark:text-amber-400"
                : "text-muted-foreground",
            )}
            style={{ fontFeatureSettings: '"tnum"' }}
          >
            空闲 {formatIdle(idleSeconds)}
            {matched && " · 已达阈值"}
          </span>
        </div>
        <FieldDescription>
          连续 N 分钟内没有任何业务 API 请求时触发；流式 SSE / 健康检查不计入。
          下方进度条显示当前空闲时长占阈值的百分比，达 100% 时立即触发自动应用。
        </FieldDescription>
        <div className="mt-2 flex items-center gap-3 text-xs">
          <div className="flex items-center gap-1.5">
            <span className="text-muted-foreground">阈值</span>
            <Input
              type="number"
              min={5}
              max={240}
              disabled={!on}
              className="h-8 w-[88px] tabular-nums"
              value={minutes}
              onChange={(e) =>
                onChange({
                  ...settings,
                  auto_apply_idle_minutes: Math.max(
                    5,
                    Math.min(240, Number(e.target.value) || 30),
                  ),
                })
              }
            />
            <span className="text-muted-foreground">分钟</span>
          </div>
          {on && (
            <div className="flex flex-1 items-center gap-2">
              <div className="relative h-1.5 flex-1 overflow-hidden rounded-full bg-foreground/10">
                <motion.div
                  className={cn(
                    "absolute inset-y-0 left-0 rounded-full",
                    matched ? "bg-amber-500" : "bg-emerald-500/70",
                  )}
                  animate={{ width: `${progress}%` }}
                  transition={{ duration: 0.5, ease: [0.2, 0.8, 0.2, 1] }}
                />
                {matched && (
                  <motion.div
                    aria-hidden
                    className="absolute inset-0 rounded-full bg-[repeating-linear-gradient(45deg,rgba(255,255,255,0.25)_0,rgba(255,255,255,0.25)_6px,transparent_6px,transparent_12px)] bg-[length:24px_24px]"
                    animate={{ backgroundPositionX: ["0px", "24px"] }}
                    transition={{
                      duration: 1.2,
                      repeat: Infinity,
                      ease: "linear",
                    }}
                  />
                )}
              </div>
              <span
                className="w-9 text-right text-[11px] tabular-nums text-muted-foreground"
                style={{ fontFeatureSettings: '"tnum"' }}
              >
                {progress}%
              </span>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

function HourInput({
  value,
  onChange,
  disabled,
  label,
}: {
  value: number
  onChange: (v: number) => void
  disabled?: boolean
  label: string
}) {
  return (
    <label className="inline-flex items-center gap-1">
      <span className="text-muted-foreground">{label}</span>
      <Input
        type="number"
        min={0}
        max={23}
        disabled={disabled}
        className="h-8 w-[72px] tabular-nums"
        value={value}
        onChange={(e) => {
          const n = Number(e.target.value)
          if (!Number.isFinite(n)) return
          onChange(Math.max(0, Math.min(23, Math.floor(n))))
        }}
      />
      <span className="text-muted-foreground">时</span>
    </label>
  )
}

function hourInWindow(hour: number, start: number, end: number): boolean {
  if (start === end) return false
  if (start < end) return hour >= start && hour < end
  return hour >= start || hour < end
}

// =========================================================================
// Sticky 动作条
// =========================================================================
function ActionBar({
  hasUpdate,
  accentChannel,
  lastCheckedAt,
  checkError,
  checking,
  applying,
  dirty,
  saving,
  disabled,
  onCheck,
  onApply,
  onSave,
  onReset,
}: {
  hasUpdate: boolean
  accentChannel: UpdateChannel
  lastCheckedAt: string
  checkError?: string
  checking: boolean
  applying: boolean
  dirty: boolean
  saving: boolean
  disabled: boolean
  onCheck: () => void
  onApply: () => void
  onSave: () => void
  onReset: () => void
}) {
  const colors = CHANNEL_COLORS[accentChannel]
  return (
    <motion.div
      layout
      transition={SPRING}
      className={cn(
        "sticky bottom-3 z-10 flex flex-wrap items-center justify-between gap-3 overflow-hidden rounded-2xl bg-background/85 p-3 backdrop-blur",
        "shadow-[0_8px_24px_-12px_rgba(0,0,0,0.18)] dark:shadow-[0_8px_24px_-12px_rgba(0,0,0,0.6)]",
      )}
    >
      {/* 通道色背景层（仅 has-update 时显现） */}
      <AnimatePresence>
        {hasUpdate && (
          <motion.div
            key="action-bg"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.3 }}
            aria-hidden
            className={cn(
              "pointer-events-none absolute inset-0 bg-gradient-to-r",
              colors.gradient,
            )}
          />
        )}
      </AnimatePresence>

      <div className="relative flex items-center gap-3 pl-2">
        <div className="flex flex-col leading-tight">
          <span className="text-[10px] uppercase tracking-wider text-muted-foreground/70">
            上次检查
          </span>
          <span
            className={cn(
              "text-xs tabular-nums",
              checkError ? "text-destructive" : "text-foreground",
            )}
            style={{ fontFeatureSettings: '"tnum"' }}
          >
            {checkError ? "失败 · 请重试" : relativeTime(lastCheckedAt)}
          </span>
        </div>
        {dirty && (
          <motion.div
            initial={{ opacity: 0, x: -4 }}
            animate={{ opacity: 1, x: 0 }}
            transition={SPRING}
            className="flex items-center gap-2 pl-3"
          >
            <Badge variant="secondary" className="text-[10px]">
              未保存
            </Badge>
            <Button
              size="sm"
              variant="ghost"
              disabled={saving}
              onClick={onReset}
            >
              还原
            </Button>
            <Button size="sm" disabled={saving} onClick={onSave}>
              {saving ? (
                <Loader2Icon className="size-4 animate-spin" />
              ) : (
                <SaveIcon className="size-4" />
              )}
              保存
            </Button>
          </motion.div>
        )}
      </div>

      <div className="relative flex items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          disabled={checking || disabled}
          onClick={onCheck}
          className="transition-[opacity,transform,box-shadow] duration-200 hover:shadow-sm active:scale-[0.98]"
        >
          {checking ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : (
            <RefreshCwIcon className="size-4" />
          )}
          检查更新
        </Button>
        <ApplyButton
          hasUpdate={hasUpdate}
          applying={applying}
          disabled={disabled}
          onApply={onApply}
          accentChannel={accentChannel}
        />
      </div>
    </motion.div>
  )
}

function ApplyButton({
  hasUpdate,
  applying,
  disabled,
  onApply,
  accentChannel,
}: {
  hasUpdate: boolean
  applying: boolean
  disabled: boolean
  onApply: () => void
  accentChannel: UpdateChannel
}) {
  const colors = CHANNEL_COLORS[accentChannel]
  const isPrimary = hasUpdate && !applying
  return (
    <motion.button
      type="button"
      onClick={onApply}
      disabled={!hasUpdate || applying || disabled}
      whileHover={isPrimary ? { scale: 1.02 } : undefined}
      whileTap={isPrimary ? { scale: 0.98 } : undefined}
      className={cn(
        "relative inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-all duration-200",
        "disabled:cursor-not-allowed disabled:opacity-50",
        isPrimary
          ? cn(
              "text-white shadow-md",
              accentChannel === "stable" && "bg-emerald-600 hover:bg-emerald-600 hover:shadow-lg",
              accentChannel === "beta" && "bg-amber-600 hover:bg-amber-600 hover:shadow-lg",
              accentChannel === "nightly" && "bg-violet-600 hover:bg-violet-600 hover:shadow-lg",
            )
          : "bg-foreground/10 text-foreground/60",
      )}
    >
      <AnimatePresence mode="wait" initial={false}>
        {applying ? (
          <motion.span
            key="applying"
            initial={{ opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -4 }}
            transition={{ duration: 0.18 }}
            className="flex items-center gap-1.5"
          >
            <Loader2Icon className="size-4 animate-spin" />
            更新中
          </motion.span>
        ) : hasUpdate ? (
          <motion.span
            key="ready"
            initial={{ opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -4 }}
            transition={{ duration: 0.18 }}
            className="flex items-center gap-1.5"
          >
            <SparklesIcon className="size-4" />
            立即更新
          </motion.span>
        ) : (
          <motion.span
            key="idle"
            initial={{ opacity: 0, y: 4 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -4 }}
            transition={{ duration: 0.18 }}
            className="flex items-center gap-1.5"
          >
            <CheckCircle2Icon className="size-4" />
            已最新
          </motion.span>
        )}
      </AnimatePresence>
      {/* 内部高光（仅 primary 状态） */}
      {isPrimary && (
        <motion.span
          aria-hidden
          className="pointer-events-none absolute inset-0 rounded-md bg-gradient-to-b from-white/15 to-transparent"
          initial={{ opacity: 0.4 }}
          animate={{ opacity: [0.4, 0.7, 0.4] }}
          transition={{ duration: 2.4, repeat: Infinity, ease: "easeInOut" }}
        />
      )}
    </motion.button>
  )
}
