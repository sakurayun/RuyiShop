import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { AnimatePresence, motion } from "motion/react"
import { gsap } from "gsap"
import {
  ActivityIcon,
  AlertTriangleIcon,
  CheckCircle2Icon,
  ChevronDownIcon,
  EyeIcon,
  EyeOffIcon,
  GaugeIcon,
  GlobeIcon,
  KeyRoundIcon,
  Loader2Icon,
  PlugZapIcon,
  RadioTowerIcon,
  RotateCcwIcon,
  SaveIcon,
  ScrollTextIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  SplitIcon,
  XCircleIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Skeleton } from "~/components/ui/skeleton"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import { Switch } from "~/components/animate-ui/components/base/switch"
import {
  systemSettingApi,
  TELEMETRY_TOKEN_MASK,
  type SignalResult,
  type SignalTarget,
  type TelemetryConfig,
  type TelemetryStatus,
} from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

// ─────────────────────────────────────────────────────────────────────────
// 信号元数据：图标 + 中文名 + 内网/公网典型用法文案。集中一处，三处复用。
// ─────────────────────────────────────────────────────────────────────────
const SIGNAL_META: Record<
  "traces" | "metrics" | "logs",
  { label: string; icon: React.ReactNode; hint: string }
> = {
  traces: {
    label: "链路 Traces",
    icon: <SplitIcon className="size-4" />,
    hint: "分布式调用链；建议走公网 HTTPS 直连 SigNoz。",
  },
  metrics: {
    label: "指标 Metrics",
    icon: <GaugeIcon className="size-4" />,
    hint: "运行时与业务指标；采样量小，随公共端点即可。",
  },
  logs: {
    label: "日志 Logs",
    icon: <ScrollTextIcon className="size-4" />,
    hint: "结构化日志；量大时可单独走内网 gRPC 降低出网成本。",
  },
}

const SIGNAL_TARGET_KEY = {
  traces: "traces_target",
  metrics: "metrics_target",
  logs: "logs_target",
} as const

const EASE = [0.2, 0.8, 0.2, 1] as const

export default function SystemTelemetryPage() {
  // 能改导出地址的人就能读到采集的数据：遥测设置只有超管能看、能改（NV-05）。
  return (
    <SuperAdminGate>
      <TelemetryLoader />
    </SuperAdminGate>
  )
}

function TelemetryLoader() {
  const q = useQuery({
    queryKey: queryKeys.settings.telemetry(),
    queryFn: systemSettingApi.getTelemetry,
  })

  if (q.isPending) return <SkeletonShell />
  if (q.isError || !q.data) {
    return (
      <div className="p-6 text-sm text-destructive">
        无法加载遥测设置：
        {q.error instanceof Error ? q.error.message : ""}
      </div>
    )
  }
  return <Editor initialConfig={q.data.config} status={q.data.status} />
}

function SkeletonShell() {
  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-5 p-6">
      <Skeleton className="h-8 w-56" />
      <Skeleton className="h-16 w-full rounded-2xl" />
      <Skeleton className="h-40 w-full rounded-2xl" />
      <Skeleton className="h-52 w-full rounded-2xl" />
      <Skeleton className="h-40 w-full rounded-2xl" />
    </div>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// Editor
// ═════════════════════════════════════════════════════════════════════════
function Editor({
  initialConfig,
  status,
}: {
  initialConfig: TelemetryConfig
  status: TelemetryStatus
}) {
  const qc = useQueryClient()
  const [cfg, setCfg] = React.useState<TelemetryConfig>(initialConfig)
  const initRef = React.useRef(initialConfig)
  const [liveStatus, setLiveStatus] = React.useState<TelemetryStatus>(status)

  // 服务端返回新的 initial 时（保存成功后 invalidate 回填）同步基线。
  React.useEffect(() => {
    if (JSON.stringify(initRef.current) === JSON.stringify(initialConfig))
      return
    initRef.current = initialConfig
    setCfg(initialConfig)
  }, [initialConfig])
  React.useEffect(() => setLiveStatus(status), [status])

  const dirty = JSON.stringify(cfg) !== JSON.stringify(initRef.current)

  // 测试结果：signal → SignalResult。null 表示尚未测试 / 已被改动作废。
  const [testResults, setTestResults] = React.useState<Record<
    string,
    SignalResult
  > | null>(null)

  const patch = React.useCallback((p: Partial<TelemetryConfig>) => {
    setCfg((s) => ({ ...s, ...p }))
    setTestResults(null) // 任何改动都让旧测试结果作废
  }, [])

  const patchTarget = React.useCallback(
    (key: (typeof SIGNAL_TARGET_KEY)[keyof typeof SIGNAL_TARGET_KEY], p: Partial<SignalTarget>) => {
      setCfg((s) => ({ ...s, [key]: { ...s[key], ...p } }))
      setTestResults(null)
    },
    [],
  )

  const saveMut = useMutation({
    mutationFn: (next: TelemetryConfig) => systemSettingApi.putTelemetry(next),
    onSuccess: (data) => {
      initRef.current = data.config
      setCfg(data.config)
      setLiveStatus(data.status)
      setTestResults(null)
      if (data.apply_error) {
        toast.warning(`已保存，但热重载未生效：${data.apply_error}`)
      } else {
        toast.success("已保存并热重载生效")
      }
      qc.invalidateQueries({ queryKey: queryKeys.settings.telemetry() })
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "保存失败"),
  })

  const testMut = useMutation({
    mutationFn: (next: TelemetryConfig) => systemSettingApi.testTelemetry(next),
    onSuccess: (data) => {
      const map: Record<string, SignalResult> = {}
      for (const r of data.results) map[r.signal] = r
      setTestResults(map)
      const failed = data.results.filter((r) => !r.ok)
      if (failed.length === 0) {
        toast.success("全部信号连通")
      } else {
        toast.error(`${failed.length} 个信号连接失败`)
      }
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "测试失败"),
  })

  // GSAP 分区 stagger 入场：进入时各 .tele-section 顺次淡入上移。
  // 用 gsap.context + matchMedia，reduced-motion 下直接落定值（不注册补间）。
  const rootRef = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    const el = rootRef.current
    if (!el) return
    const ctx = gsap.context(() => {
      gsap.matchMedia().add("(prefers-reduced-motion: no-preference)", () => {
        gsap.from(".tele-section", {
          opacity: 0,
          y: 14,
          duration: 0.5,
          ease: "power2.out",
          stagger: 0.07,
          clearProps: "opacity,transform",
        })
      })
    }, el)
    return () => ctx.revert()
  }, [])

  return (
    <div
      ref={rootRef}
      className="mx-auto flex max-w-4xl flex-col gap-5 p-6 pb-28 [font-feature-settings:'tnum'] antialiased"
    >
      {/* ── 头部 + 实时状态 ── */}
      <header className="tele-section flex flex-col gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="flex items-center gap-2.5 text-2xl font-semibold tracking-tight text-balance">
            <RadioTowerIcon className="size-6 text-primary" />
            遥测设置
          </h1>
          <p className="max-w-2xl text-sm text-pretty text-muted-foreground">
            将服务端 OpenTelemetry 数据（链路 / 指标 / 日志）通过 OTLP 上报到
            SigNoz。支持公共采集端点与按信号分流，浏览器 RUM 经后端同源反代转发。
          </p>
        </div>
        <StatusRibbon status={liveStatus} />
      </header>

      {/* ── 基础 ── */}
      <SectionCard
        icon={<ShieldCheckIcon className="size-4 text-foreground/70" />}
        title="基础"
        desc="服务标识与总开关"
      >
        <FieldGroup>
          <div className="grid grid-cols-1 gap-5 sm:grid-cols-[1fr_auto] sm:items-start">
            <Field>
              <FieldLabel>服务名 service_name</FieldLabel>
              <Input
                value={cfg.service_name}
                onChange={(e) => patch({ service_name: e.target.value })}
                placeholder="pointshop-api"
                className="font-mono"
                spellCheck={false}
              />
              <FieldDescription>
                SigNoz 中区分服务的标识，建议使用稳定的短横线命名。
              </FieldDescription>
            </Field>
            <SwitchRow
              label="启用遥测"
              desc={cfg.enabled ? "正在上报" : "已停用"}
              checked={cfg.enabled}
              onChange={(v) => patch({ enabled: v })}
            />
          </div>
        </FieldGroup>
      </SectionCard>

      {/* ── 采集端点（公共） ── */}
      <SectionCard
        icon={<PlugZapIcon className="size-4 text-foreground/70" />}
        title="采集端点"
        badge="公共"
        desc="未被单信号覆盖时，全部信号默认走这里"
      >
        <EndpointFields
          endpoint={cfg.endpoint}
          protocol={cfg.protocol}
          insecure={cfg.insecure}
          token={cfg.token}
          endpointPlaceholder="otlp.example.com:443"
          onEndpoint={(v) => patch({ endpoint: v })}
          onProtocol={(v) => patch({ protocol: v })}
          onInsecure={(v) => patch({ insecure: v })}
          onToken={(v) => patch({ token: v })}
        />
      </SectionCard>

      {/* ── 信号与采样 ── */}
      <SectionCard
        icon={<ActivityIcon className="size-4 text-foreground/70" />}
        title="信号与采样"
        desc="选择要上报的信号类型与链路采样比例"
      >
        <div className="flex flex-col gap-5">
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
            <SignalToggle
              meta={SIGNAL_META.traces}
              checked={cfg.traces}
              onChange={(v) => patch({ traces: v })}
            />
            <SignalToggle
              meta={SIGNAL_META.metrics}
              checked={cfg.metrics}
              onChange={(v) => patch({ metrics: v })}
            />
            <SignalToggle
              meta={SIGNAL_META.logs}
              checked={cfg.logs}
              onChange={(v) => patch({ logs: v })}
            />
          </div>
          <SampleRatioField
            value={cfg.sample_ratio}
            onChange={(v) => patch({ sample_ratio: v })}
          />
        </div>
      </SectionCard>

      {/* ── 高级·按信号覆盖（可折叠） ── */}
      <div className="tele-section">
        <AdvancedOverrides cfg={cfg} onPatchTarget={patchTarget} />
      </div>

      {/* ── 请求内容记录 ── */}
      <SectionCard
        icon={<ScrollTextIcon className="size-4 text-foreground/70" />}
        title="请求内容记录"
        desc="把请求 / 响应正文附加到 span，便于问题定位"
      >
        <div className="flex flex-col gap-4">
          <SwitchRow
            label="记录请求内容"
            desc={cfg.capture_bodies ? "已开启正文捕获" : "仅记录元数据"}
            checked={cfg.capture_bodies}
            onChange={(v) => patch({ capture_bodies: v })}
            full
          />
          <AnimatePresence initial={false}>
            {cfg.capture_bodies && (
              <motion.div
                key="capture-body"
                initial={{ opacity: 0, height: 0 }}
                animate={{ opacity: 1, height: "auto" }}
                exit={{ opacity: 0, height: 0 }}
                transition={{ duration: 0.28, ease: EASE }}
                className="overflow-hidden"
              >
                <div className="flex flex-col gap-3 rounded-2xl bg-foreground/[0.03] p-4">
                  <Field className="max-w-xs">
                    <FieldLabel>单条正文上限 capture_max_bytes</FieldLabel>
                    <div className="flex items-center gap-2">
                      <Input
                        type="number"
                        min={0}
                        step={1024}
                        value={cfg.capture_max_bytes}
                        onChange={(e) =>
                          patch({
                            capture_max_bytes: Math.max(
                              0,
                              Math.floor(Number(e.target.value) || 0),
                            ),
                          })
                        }
                        className="tabular-nums font-mono"
                      />
                      <span className="shrink-0 text-xs text-muted-foreground">
                        bytes
                      </span>
                    </div>
                    <FieldDescription>
                      超过则截断，约合{" "}
                      <span className="tabular-nums">
                        {(cfg.capture_max_bytes / 1024).toFixed(1)}
                      </span>{" "}
                      KB。
                    </FieldDescription>
                  </Field>
                  <p className="flex items-start gap-2 text-[12px] leading-relaxed text-muted-foreground">
                    <ShieldCheckIcon className="mt-0.5 size-3.5 shrink-0 text-emerald-500" />
                    <span>
                      <span className="font-mono text-foreground/80">
                        Authorization
                      </span>
                      {" / "}
                      <span className="font-mono text-foreground/80">Cookie</span>
                      {" / "}
                      <span className="font-mono text-foreground/80">
                        password
                      </span>
                      {" / "}
                      <span className="font-mono text-foreground/80">token</span>{" "}
                      等敏感字段在上报前自动脱敏，超长正文按上限截断。
                    </span>
                  </p>
                </div>
              </motion.div>
            )}
          </AnimatePresence>
        </div>
      </SectionCard>

      {/* ── 浏览器 RUM ── */}
      <SectionCard
        icon={<GlobeIcon className="size-4 text-foreground/70" />}
        title="浏览器 RUM"
        desc="前端真实用户监控的采集地址"
      >
        <Field>
          <FieldLabel>采集器地址 browser_collector_http</FieldLabel>
          <Input
            value={cfg.browser_collector_http}
            onChange={(e) => patch({ browser_collector_http: e.target.value })}
            placeholder="https://rum.example.com"
            className="font-mono"
            spellCheck={false}
          />
          <FieldDescription>
            浏览器经后端同源{" "}
            <span className="font-mono text-foreground/80">/otel</span>{" "}
            反代转发到此地址，无需暴露跨域采集端点，也不会泄露 Token。
          </FieldDescription>
        </Field>
      </SectionCard>

      {/* ── Sticky 动作条 ── */}
      <ActionBar
        dirty={dirty}
        saving={saveMut.isPending}
        testing={testMut.isPending}
        results={testResults}
        onTest={() => testMut.mutate(cfg)}
        onReset={() => {
          setCfg(initRef.current)
          setTestResults(null)
        }}
        onSave={() => saveMut.mutate(cfg)}
      />
    </div>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 实时状态 ribbon
// ═════════════════════════════════════════════════════════════════════════
function StatusRibbon({ status }: { status: TelemetryStatus }) {
  return (
    <div className="flex flex-col gap-2 rounded-2xl bg-foreground/[0.03] px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-xs">
        <div className="flex items-center gap-1.5">
          <span
            className={cn(
              "size-1.5 rounded-full",
              status.enabled ? "bg-emerald-500" : "bg-foreground/30",
            )}
          />
          <span className="font-medium text-foreground">
            {status.enabled ? "运行中" : "已停用"}
          </span>
        </div>
        {status.service_name ? (
          <div className="flex items-center gap-1.5">
            <span className="text-muted-foreground/80">服务</span>
            <span className="font-mono text-foreground">
              {status.service_name}
            </span>
          </div>
        ) : null}
        {status.effective.map((sig) => (
          <span
            key={sig.signal}
            className="inline-flex h-5 items-center gap-1.5 rounded-full bg-foreground/[0.06] px-2 text-[11px] leading-none text-foreground/80"
          >
            <span className="font-medium capitalize">{sig.signal}</span>
            <span className="font-mono text-muted-foreground">
              {sig.endpoint || "—"}
            </span>
            <span className="rounded bg-foreground/10 px-1 py-px text-[9px] uppercase tracking-wide text-muted-foreground">
              {sig.protocol}
            </span>
          </span>
        ))}
      </div>
      <AnimatePresence initial={false}>
        {status.last_error ? (
          <motion.div
            initial={{ opacity: 0, height: 0 }}
            animate={{ opacity: 1, height: "auto" }}
            exit={{ opacity: 0, height: 0 }}
            transition={{ duration: 0.24, ease: EASE }}
            className="overflow-hidden"
          >
            <p className="flex items-start gap-1.5 pt-1 text-[12px] leading-relaxed text-destructive">
              <AlertTriangleIcon className="mt-0.5 size-3.5 shrink-0" />
              <span className="break-all">{status.last_error}</span>
            </p>
          </motion.div>
        ) : null}
      </AnimatePresence>
    </div>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 通用分区卡壳
// ═════════════════════════════════════════════════════════════════════════
function SectionCard({
  icon,
  title,
  badge,
  desc,
  children,
}: {
  icon: React.ReactNode
  title: string
  badge?: string
  desc?: string
  children: React.ReactNode
}) {
  return (
    <Card className="tele-section rounded-2xl border-0 p-5 shadow-none">
      <header className="mb-4 flex items-center gap-2">
        {icon}
        <h2 className="text-[15px] font-semibold tracking-tight">{title}</h2>
        {badge ? (
          <Badge
            variant="secondary"
            className="h-5 px-1.5 text-[10px] font-medium"
          >
            {badge}
          </Badge>
        ) : null}
        {desc ? (
          <span className="ml-auto hidden text-[11px] text-muted-foreground sm:block">
            {desc}
          </span>
        ) : null}
      </header>
      {children}
    </Card>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 公共 / 单信号共用的端点四件套：endpoint + protocol + insecure + token
// ═════════════════════════════════════════════════════════════════════════
function EndpointFields({
  endpoint,
  protocol,
  insecure,
  token,
  endpointPlaceholder,
  onEndpoint,
  onProtocol,
  onInsecure,
  onToken,
}: {
  endpoint: string
  protocol: "grpc" | "http"
  insecure: boolean
  token: string
  endpointPlaceholder: string
  onEndpoint: (v: string) => void
  onProtocol: (v: "grpc" | "http") => void
  onInsecure: (v: boolean) => void
  onToken: (v: string) => void
}) {
  return (
    <FieldGroup>
      <div className="grid grid-cols-1 gap-5 sm:grid-cols-[1fr_140px]">
        <Field>
          <FieldLabel>Endpoint（host:port，无 scheme）</FieldLabel>
          <Input
            value={endpoint}
            onChange={(e) => onEndpoint(e.target.value)}
            placeholder={endpointPlaceholder}
            className="font-mono"
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <Field>
          <FieldLabel>协议 protocol</FieldLabel>
          <Select
            value={protocol}
            onValueChange={(v) => onProtocol(v === "http" ? "http" : "grpc")}
          >
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="grpc">gRPC</SelectItem>
              <SelectItem value="http">HTTP</SelectItem>
            </SelectContent>
          </Select>
        </Field>
      </div>
      <div className="grid grid-cols-1 gap-5 sm:grid-cols-[1fr_auto] sm:items-start">
        <SecretTokenField value={token} onChange={onToken} />
        <SwitchRow
          label="不校验 TLS"
          desc={insecure ? "明文 / 跳过证书" : "启用 TLS 校验"}
          checked={insecure}
          onChange={onInsecure}
        />
      </div>
    </FieldGroup>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// SecretTokenField —— token 打码 UX。
//
// 打码语义（对齐后端）：
//   - value === TELEMETRY_TOKEN_MASK  → 后端已存有 token，被打码回显。
//     UI：输入框留空 + 显示「已设置」Badge，内部记住「保持」。
//   - 用户输入新值            → onChange(新值)，回传即新值。
//   - 用户点「清除」          → onChange("")，回传空串，后端据此清空。
//   - 用户已输入后清空但没点清除 → 视为想改，回传当前草稿（可能是空 → 走「清除」入口更明确）。
//
// 组件内部只维护是否处于「保持已设置值」状态；父组件持有的 value 即最终待提交值，
// 因此 dirty 检测 / 保存直接用 config 的 token 字段即可，无额外 stitching。
// ═════════════════════════════════════════════════════════════════════════
function SecretTokenField({
  value,
  onChange,
  label = "Token",
}: {
  value: string
  onChange: (v: string) => void
  label?: string
}) {
  const isMasked = value === TELEMETRY_TOKEN_MASK
  const [reveal, setReveal] = React.useState(false)

  // 输入框显示值：处于打码「保持」态时留空；否则回显真实草稿。
  const shown = isMasked ? "" : value

  return (
    <Field>
      <div className="flex items-center gap-2">
        <FieldLabel className="flex items-center gap-1.5">
          <KeyRoundIcon className="size-3.5 text-muted-foreground" />
          {label}
        </FieldLabel>
        <AnimatePresence initial={false}>
          {isMasked ? (
            <motion.span
              key="set"
              initial={{ opacity: 0, scale: 0.9 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.9 }}
              transition={{ type: "spring", duration: 0.3, bounce: 0 }}
            >
              <Badge
                variant="secondary"
                className="h-5 gap-1 px-1.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400"
              >
                <CheckCircle2Icon className="size-3" />
                已设置
              </Badge>
            </motion.span>
          ) : null}
        </AnimatePresence>
      </div>
      <div className="flex items-center gap-2">
        <div className="relative flex-1">
          <Input
            type={reveal ? "text" : "password"}
            value={shown}
            autoComplete="new-password"
            spellCheck={false}
            placeholder={isMasked ? "留空则保持不变" : "粘贴 access token"}
            onChange={(e) => onChange(e.target.value)}
            className="pr-10 font-mono text-xs"
          />
          <button
            type="button"
            aria-label={reveal ? "隐藏" : "显示"}
            onClick={() => setReveal((r) => !r)}
            className="absolute top-1/2 right-1 grid size-8 -translate-y-1/2 place-items-center rounded-full text-muted-foreground transition-[background-color,color,scale] duration-150 hover:bg-muted hover:text-foreground active:scale-[0.96]"
          >
            {/* 图标 cross-fade：两图标同槽叠放，blur+scale 切换（icon-swap 语义） */}
            <span className="relative grid">
              <EyeIcon
                className={cn(
                  "col-start-1 row-start-1 size-4 transition-[opacity,filter,scale] duration-200",
                  reveal
                    ? "scale-100 opacity-100 blur-0"
                    : "scale-[0.25] opacity-0 blur-[2px]",
                )}
              />
              <EyeOffIcon
                className={cn(
                  "col-start-1 row-start-1 size-4 transition-[opacity,filter,scale] duration-200",
                  reveal
                    ? "scale-[0.25] opacity-0 blur-[2px]"
                    : "scale-100 opacity-100 blur-0",
                )}
              />
            </span>
          </button>
        </div>
        <AnimatePresence initial={false}>
          {isMasked ? (
            <motion.div
              key="clear"
              initial={{ opacity: 0, width: 0 }}
              animate={{ opacity: 1, width: "auto" }}
              exit={{ opacity: 0, width: 0 }}
              transition={{ duration: 0.2, ease: EASE }}
              className="overflow-hidden"
            >
              <Button
                type="button"
                size="sm"
                variant="ghost"
                className="shrink-0 text-destructive hover:bg-destructive/10 hover:text-destructive"
                onClick={() => onChange("")}
              >
                清除
              </Button>
            </motion.div>
          ) : null}
        </AnimatePresence>
      </div>
      <FieldDescription>
        {isMasked
          ? "已保存 token 出于安全不回显。留空保持不变，输入新值覆盖，点「清除」删除。"
          : "SigNoz Ingestion Key，作为 OTLP 请求头随上报发送。"}
      </FieldDescription>
    </Field>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 通用开关行（label + desc + Switch），带 40x40 命中区
// ═════════════════════════════════════════════════════════════════════════
function SwitchRow({
  label,
  desc,
  checked,
  onChange,
  full,
}: {
  label: string
  desc?: string
  checked: boolean
  onChange: (v: boolean) => void
  full?: boolean
}) {
  return (
    <label
      className={cn(
        "flex cursor-pointer select-none items-center justify-between gap-3 rounded-xl bg-foreground/[0.03] px-3.5 py-2.5 transition-colors duration-150 hover:bg-foreground/[0.06]",
        full ? "w-full" : "min-w-[190px]",
      )}
    >
      <span className="flex flex-col gap-0.5">
        <span className="text-sm font-medium leading-none">{label}</span>
        {desc ? (
          <span className="text-[11px] leading-tight text-muted-foreground">
            {desc}
          </span>
        ) : null}
      </span>
      <span className="grid size-10 shrink-0 place-items-center">
        <Switch checked={checked} onCheckedChange={onChange} />
      </span>
    </label>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 信号 toggle 磁贴（大一点、带图标）
// ═════════════════════════════════════════════════════════════════════════
function SignalToggle({
  meta,
  checked,
  onChange,
}: {
  meta: { label: string; icon: React.ReactNode; hint: string }
  checked: boolean
  onChange: (v: boolean) => void
}) {
  return (
    <label
      className={cn(
        "group flex cursor-pointer select-none flex-col gap-2 rounded-2xl p-3.5 ring-1 transition-[background-color,box-shadow] duration-200",
        checked
          ? "bg-primary/[0.06] ring-primary/25"
          : "bg-foreground/[0.03] ring-transparent hover:bg-foreground/[0.06]",
      )}
    >
      <div className="flex items-center justify-between gap-2">
        <span
          className={cn(
            "flex items-center gap-2 text-sm font-medium transition-colors duration-200",
            checked ? "text-foreground" : "text-foreground/70",
          )}
        >
          <span
            className={cn(
              "grid size-7 place-items-center rounded-lg transition-colors duration-200",
              checked
                ? "bg-primary/12 text-primary"
                : "bg-foreground/[0.06] text-foreground/50",
            )}
          >
            {meta.icon}
          </span>
          {meta.label}
        </span>
        <span className="grid size-10 shrink-0 place-items-center">
          <Switch checked={checked} onCheckedChange={onChange} />
        </span>
      </div>
      <p className="text-[11px] leading-snug text-pretty text-muted-foreground">
        {meta.hint}
      </p>
    </label>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 采样比例：原生 range（项目无 Slider 组件），tabular 数字回显
// ═════════════════════════════════════════════════════════════════════════
function SampleRatioField({
  value,
  onChange,
}: {
  value: number
  onChange: (v: number) => void
}) {
  const pct = Math.round(value * 100)
  return (
    <Field>
      <div className="flex items-center justify-between gap-3">
        <FieldLabel>链路采样比例 sample_ratio</FieldLabel>
        <span
          className="font-mono text-xs tabular-nums text-foreground"
          style={{ fontFeatureSettings: '"tnum"' }}
        >
          {value.toFixed(2)}
          <span className="ml-1 text-muted-foreground">· {pct}%</span>
        </span>
      </div>
      <input
        type="range"
        min={0}
        max={1}
        step={0.01}
        value={value}
        aria-label="链路采样比例"
        onChange={(e) => {
          const n = Number(e.target.value)
          onChange(Math.max(0, Math.min(1, Number.isFinite(n) ? n : 0)))
        }}
        className="h-2 w-full cursor-pointer appearance-none rounded-full bg-muted py-3 accent-primary"
      />
      <FieldDescription>
        0 = 不采链路，1 = 全采。高流量下建议 0.05 ~ 0.2 控制成本；指标与日志不受此影响。
      </FieldDescription>
    </Field>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// 高级·按信号覆盖（可折叠）
// ═════════════════════════════════════════════════════════════════════════
function AdvancedOverrides({
  cfg,
  onPatchTarget,
}: {
  cfg: TelemetryConfig
  onPatchTarget: (
    key: (typeof SIGNAL_TARGET_KEY)[keyof typeof SIGNAL_TARGET_KEY],
    p: Partial<SignalTarget>,
  ) => void
}) {
  const activeCount = [
    cfg.traces_target,
    cfg.metrics_target,
    cfg.logs_target,
  ].filter((t) => t.override).length
  const [open, setOpen] = React.useState(activeCount > 0)

  return (
    <Card className="overflow-hidden rounded-2xl border-0 p-0 shadow-none">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        className="flex w-full items-center gap-2 p-5 text-left transition-colors duration-150 hover:bg-foreground/[0.02]"
      >
        <SlidersHorizontalIcon className="size-4 text-foreground/70" />
        <h2 className="text-[15px] font-semibold tracking-tight">
          高级 · 按信号覆盖
        </h2>
        <AnimatePresence initial={false}>
          {activeCount > 0 ? (
            <motion.span
              key="cnt"
              initial={{ opacity: 0, scale: 0.9 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.9 }}
              transition={{ type: "spring", duration: 0.3, bounce: 0 }}
            >
              <Badge
                variant="secondary"
                className="h-5 px-1.5 text-[10px] tabular-nums"
              >
                {activeCount} 项覆盖
              </Badge>
            </motion.span>
          ) : null}
        </AnimatePresence>
        <span className="ml-auto flex items-center gap-2 text-[11px] text-muted-foreground">
          <span className="hidden sm:inline">
            例如：日志走内网 gRPC，链路走公网 HTTPS
          </span>
          <ChevronDownIcon
            className={cn(
              "size-4 transition-transform duration-200",
              open && "rotate-180",
            )}
          />
        </span>
      </button>

      <AnimatePresence initial={false}>
        {open ? (
          <motion.div
            key="body"
            initial={{ opacity: 0, height: 0 }}
            animate={{ opacity: 1, height: "auto" }}
            exit={{ opacity: 0, height: 0 }}
            transition={{ duration: 0.3, ease: EASE }}
            className="overflow-hidden"
          >
            <div className="flex flex-col gap-3 px-5 pb-5">
              {(["traces", "metrics", "logs"] as const).map((sig) => (
                <OverrideBlock
                  key={sig}
                  meta={SIGNAL_META[sig]}
                  target={cfg[SIGNAL_TARGET_KEY[sig]]}
                  fallbackEndpoint={cfg.endpoint || "otlp.example.com:443"}
                  onPatch={(p) => onPatchTarget(SIGNAL_TARGET_KEY[sig], p)}
                />
              ))}
            </div>
          </motion.div>
        ) : null}
      </AnimatePresence>
    </Card>
  )
}

function OverrideBlock({
  meta,
  target,
  fallbackEndpoint,
  onPatch,
}: {
  meta: { label: string; icon: React.ReactNode; hint: string }
  target: SignalTarget
  fallbackEndpoint: string
  onPatch: (p: Partial<SignalTarget>) => void
}) {
  return (
    <div
      className={cn(
        "rounded-2xl p-4 ring-1 transition-[background-color,box-shadow] duration-200",
        target.override
          ? "bg-foreground/[0.03] ring-primary/20"
          : "bg-foreground/[0.02] ring-transparent",
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <span className="flex items-center gap-2 text-sm font-medium">
            <span className="grid size-7 place-items-center rounded-lg bg-foreground/[0.06] text-foreground/60">
              {meta.icon}
            </span>
            {meta.label}
          </span>
          <span className="text-[11px] leading-snug text-muted-foreground">
            {target.override ? meta.hint : `未覆盖 · 走公共端点 ${fallbackEndpoint}`}
          </span>
        </div>
        <span className="grid size-10 shrink-0 place-items-center">
          <Switch
            checked={target.override}
            onCheckedChange={(v) => onPatch({ override: v })}
          />
        </span>
      </div>

      <AnimatePresence initial={false}>
        {target.override ? (
          <motion.div
            key="fields"
            initial={{ opacity: 0, height: 0 }}
            animate={{ opacity: 1, height: "auto" }}
            exit={{ opacity: 0, height: 0 }}
            transition={{ duration: 0.26, ease: EASE }}
            className="overflow-hidden"
          >
            <div className="mt-4 border-t border-foreground/5 pt-4">
              <EndpointFields
                endpoint={target.endpoint}
                protocol={target.protocol}
                insecure={target.insecure}
                token={target.token}
                endpointPlaceholder={fallbackEndpoint}
                onEndpoint={(v) => onPatch({ endpoint: v })}
                onProtocol={(v) => onPatch({ protocol: v })}
                onInsecure={(v) => onPatch({ insecure: v })}
                onToken={(v) => onPatch({ token: v })}
              />
            </div>
          </motion.div>
        ) : null}
      </AnimatePresence>
    </div>
  )
}

// ═════════════════════════════════════════════════════════════════════════
// Sticky 动作条
// ═════════════════════════════════════════════════════════════════════════
function ActionBar({
  dirty,
  saving,
  testing,
  results,
  onTest,
  onReset,
  onSave,
}: {
  dirty: boolean
  saving: boolean
  testing: boolean
  results: Record<string, SignalResult> | null
  onTest: () => void
  onReset: () => void
  onSave: () => void
}) {
  return (
    <motion.div
      layout
      transition={{ type: "spring", stiffness: 380, damping: 30 }}
      className={cn(
        "sticky bottom-3 z-10 flex flex-wrap items-center justify-between gap-3 rounded-2xl bg-background/85 p-3 backdrop-blur",
        "shadow-[0_8px_24px_-12px_rgba(0,0,0,0.18)] dark:shadow-[0_8px_24px_-12px_rgba(0,0,0,0.6)]",
      )}
    >
      <div className="flex min-h-8 flex-1 flex-wrap items-center gap-2 pl-1">
        <AnimatePresence mode="popLayout" initial={false}>
          {testing ? (
            <motion.span
              key="testing"
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -4 }}
              transition={{ duration: 0.18 }}
              className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"
            >
              <Loader2Icon className="size-3.5 animate-spin" />
              正在测试连接…
            </motion.span>
          ) : results ? (
            Object.values(results).map((r) => (
              <ResultChip key={r.signal} result={r} />
            ))
          ) : (
            <motion.span
              key="hint"
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -4 }}
              transition={{ duration: 0.18 }}
              className="text-xs text-muted-foreground"
            >
              {dirty ? "有未保存的更改" : "配置已同步"}
            </motion.span>
          )}
        </AnimatePresence>
      </div>

      <div className="flex items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          disabled={testing}
          onClick={onTest}
          className="transition-[opacity,box-shadow,scale] duration-200 hover:shadow-sm active:scale-[0.96]"
        >
          {testing ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : (
            <PlugZapIcon className="size-4" />
          )}
          测试连接
        </Button>
        <Button
          variant="ghost"
          size="sm"
          disabled={!dirty || saving}
          onClick={onReset}
          className="transition-transform duration-150 active:scale-[0.96]"
        >
          <RotateCcwIcon className="size-4" />
          重置
        </Button>
        <Button
          size="sm"
          disabled={!dirty || saving}
          onClick={onSave}
          className="transition-[opacity,box-shadow,scale] duration-200 hover:shadow-sm active:scale-[0.96]"
        >
          {saving ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : (
            <SaveIcon className="size-4" />
          )}
          {saving ? "保存中…" : "保存并应用"}
        </Button>
      </div>
    </motion.div>
  )
}

function ResultChip({ result }: { result: SignalResult }) {
  const ok = result.ok
  return (
    <motion.span
      layout
      initial={{ opacity: 0, scale: 0.92, y: 4 }}
      animate={{ opacity: 1, scale: 1, y: 0 }}
      exit={{ opacity: 0, scale: 0.92, y: -4 }}
      transition={{ type: "spring", duration: 0.3, bounce: 0 }}
      title={result.error || (ok ? "连接成功" : "连接失败")}
      className={cn(
        "inline-flex h-6 cursor-default items-center gap-1.5 rounded-full px-2.5 text-[11px] font-medium",
        ok
          ? "bg-emerald-500/12 text-emerald-700 dark:text-emerald-300"
          : "bg-destructive/10 text-destructive",
      )}
    >
      {ok ? (
        <CheckCircle2Icon className="size-3.5" />
      ) : (
        <XCircleIcon className="size-3.5" />
      )}
      <span className="capitalize">{result.signal}</span>
      <span className="tabular-nums opacity-80">{result.latency_ms}ms</span>
    </motion.span>
  )
}
