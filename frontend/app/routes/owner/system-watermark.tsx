import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { gsap } from "gsap"
import {
  AlertCircleIcon,
  ArrowLeftRightIcon,
  CheckCircle2Icon,
  CrosshairIcon,
  DropletIcon,
  EyeIcon,
  EyeOffIcon,
  ImageIcon,
  KeyRoundIcon,
  PaletteIcon,
  RefreshCwIcon,
  SaveIcon,
  ShieldCheckIcon,
  StampIcon,
  TypeIcon,
  UploadIcon,
  WavesIcon,
  ZapIcon,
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
import { Skeleton } from "~/components/ui/skeleton"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { cn } from "~/lib/utils"

import {
  DEFAULT_FIXED_CONFIG,
  DEFAULT_VISIBLE_CONFIG,
  watermarkApi,
  type FixedConfig,
  type VisibleConfig,
  type WatermarkConfig,
  type WatermarkHit,
  type WatermarkKey,
} from "~/lib/api/watermark"

const cfgQueryKey = ["system", "settings", "watermark"] as const
const keysQueryKey = ["system", "watermark", "keys"] as const

const DEFAULT_CFG: WatermarkConfig = {
  enabled: false,
  cache_enabled: true,
  cache_ttl_seconds: 60,
  jpeg_quality: 92,
  tile_grid: "2x2",
  visible: DEFAULT_VISIBLE_CONFIG,
  fixed: DEFAULT_FIXED_CONFIG,
}

// 分块重复嵌入栅格档位。
//
// 嵌入侧自动智能降级：若所选 grid 在当前图片尺寸下每个 tile 短边 < 256px，
// 后端会自动退到能工作的最大档（不报错），所以管理员可以激进选 8×8，
// 小图会被自动退到合适档位。
const TILE_GRID_OPTIONS = [
  { value: "1x1", label: "1×1（不分块，最快）" },
  { value: "2x2", label: "2×2（4 块，推荐 · 适合 ≥ 512px 图）" },
  { value: "3x3", label: "3×3（9 块 · 适合 ≥ 768px 图）" },
  { value: "4x4", label: "4×4（16 块，强冗余 · 适合 ≥ 1024px 图）" },
  { value: "5x5", label: "5×5（25 块 · 适合 ≥ 1280px 图）" },
  { value: "6x6", label: "6×6（36 块 · 适合 ≥ 1536px 图）" },
  { value: "7x7", label: "7×7（49 块 · 适合 ≥ 1792px 图）" },
  { value: "8x8", label: "8×8（64 块，最强 · 适合 ≥ 2048px 图，剪裁 1.5% 区域仍可识别）" },
]

export default function SystemWatermarkPage() {
  const cfgQuery = useQuery({
    queryKey: cfgQueryKey,
    queryFn: watermarkApi.getConfig,
  })

  if (cfgQuery.isPending) {
    return (
      <div className="mx-auto flex max-w-4xl flex-col gap-4 p-6">
        <Skeleton className="h-7 w-56" />
        <Skeleton className="h-72 w-full rounded-2xl" />
        <Skeleton className="h-64 w-full rounded-2xl" />
      </div>
    )
  }
  if (cfgQuery.isError || !cfgQuery.data) {
    return (
      <div className="p-6 text-sm text-destructive">
        无法加载频域水印配置：
        {cfgQuery.error instanceof Error ? cfgQuery.error.message : ""}
      </div>
    )
  }

  const data = cfgQuery.data
  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight">
            <ShieldCheckIcon className="size-5 text-emerald-600" />
            频域盲水印
          </h1>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">
            开启后，所有"启用水印"的文件场景下的图片访问都会在响应级实时嵌入一段不可见水印（DCT/SVD
            频域），载荷为审计 ID，可在被盗后通过校验工具反查访问者的用户名 / B 站 UID / 时间 / 业务上下文。
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {data.has_active ? (
            <>
              <Badge variant="outline" className="border-sky-400/40 bg-sky-50 text-sky-700 dark:bg-sky-950/30 dark:text-sky-300">
                嵌入库 {providerLabel(data.active_provider)}
              </Badge>
              <Badge variant="outline" className="border-emerald-400/40 bg-emerald-50 text-emerald-700 dark:bg-emerald-950/30 dark:text-emerald-300">
                指纹 {data.active_fingerprint}
              </Badge>
            </>
          ) : (
            <Badge variant="outline" className="border-amber-400/40 bg-amber-50 text-amber-700">
              尚未生成密钥
            </Badge>
          )}
        </div>
      </header>

      <ConfigCard initial={data.config} />
      <VisibleConfigCard initial={data.config} />
      <FixedWatermarkCard initial={data.config} />
      <ProviderSwitchCard
        activeProvider={data.active_provider}
        availableProviders={data.available_providers}
      />
      <KeysCard />
      <VerifyCard />
      <VerifyAlignedCard alignAvailable={data.align_available} />

      <Card className="flex items-start gap-3 rounded-2xl bg-amber-50/50 p-4 text-sm text-amber-900 ring-1 ring-amber-300/30 dark:bg-amber-950/30 dark:text-amber-100">
        <AlertCircleIcon className="size-4 shrink-0 translate-y-0.5" />
        <div className="space-y-1">
          <div className="font-medium">说明</div>
          <ul className="list-disc space-y-1 pl-5 text-xs leading-relaxed">
            <li>水印仅对 image/png 与 image/jpeg 生效，且需对应 file_scene 勾选「启用水印」。</li>
            <li>原始图片不会被改写，水印只在 HTTP 响应阶段生成、返回完丢弃；可缓存若干秒（默认 60s）。</li>
            <li>密钥仅以指纹形式展示。轮换需要再次输入超管登录密码；旧密钥会被保留以便用历史密钥解码被盗图。</li>
            <li>极小图（短边小于约 256px）可能因频域容量不足无法嵌入，系统将自动透传原图。</li>
          </ul>
        </div>
      </Card>
    </div>
  )
}

// 把后端 provider id 翻译成更友好的标签。未知 id 兜底原值。
function providerLabel(name: string | null | undefined): string {
  switch (name) {
    case "yyyoichi":
      return "yyyoichi/watermark_zero (SVD + Golay)"
    case "allanpk716":
      return "allanpk716/blind-watermark-go (DCT + MT19937)"
    case "fft-mag":
      return "fft-mag (自研 FFT 幅度谱 + RS 纠错 · 抗剪裁 / 平移)"
    case "fft-sync":
      return "fft-sync (FFT + 同步标记 + 5× 冗余 · 抗剪裁 / 平移 / 小角度旋转 / 轻度拍摄)"
    case "":
    case undefined:
    case null:
      return "—"
    default:
      return String(name)
  }
}

function ProviderSwitchCard({
  activeProvider,
  availableProviders,
}: {
  activeProvider: string
  availableProviders: string[]
}) {
  const qc = useQueryClient()
  const candidates = (availableProviders ?? []).filter((p) => p !== activeProvider)
  const [target, setTarget] = React.useState<string>(candidates[0] ?? "")
  const [pwd, setPwd] = React.useState("")
  const [showPwd, setShowPwd] = React.useState(false)
  const [open, setOpen] = React.useState(false)

  // 候选列表变化（首次 mount / 切换后）时同步 target
  React.useEffect(() => {
    if (candidates.length > 0 && !candidates.includes(target)) {
      setTarget(candidates[0])
    }
  }, [candidates, target])

  const switchMut = useMutation({
    mutationFn: ({ password, provider }: { password: string; provider: string }) =>
      watermarkApi.switchProvider(password, provider),
    onSuccess: (k) => {
      toast.success(`已切换至 ${providerLabel(k.provider)}；新指纹 ${k.fingerprint}`)
      setPwd("")
      setOpen(false)
      qc.invalidateQueries({ queryKey: cfgQueryKey })
      qc.invalidateQueries({ queryKey: keysQueryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "切换失败"),
  })

  return (
    <Card className="p-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
            <ArrowLeftRightIcon className="size-4 text-foreground/70" />
            切换嵌入库
          </h2>
          <p className="mt-1 text-xs text-muted-foreground">
            切换库会立即用新库生成一条新密钥并设为活跃；旧库的历史密钥保留，被盗图校验时仍可解码旧水印图。
          </p>
        </div>
        {activeProvider && (
          <Badge variant="secondary" className="font-mono text-[11px]">
            当前 {activeProvider}
          </Badge>
        )}
      </div>

      {candidates.length === 0 ? (
        <div className="mt-4 rounded-xl bg-muted/30 px-4 py-3 text-sm text-muted-foreground">
          系统中只注册了一个 provider，无可切换目标。
        </div>
      ) : !open ? (
        <div className="mt-4 flex flex-wrap items-center gap-2">
          <span className="text-sm text-muted-foreground">目标库</span>
          <div className="min-w-[18rem]">
            <Select value={target} onValueChange={setTarget}>
              <SelectTrigger>
                <SelectValue placeholder="选择目标 provider" />
              </SelectTrigger>
              <SelectContent>
                {candidates.map((p) => (
                  <SelectItem key={p} value={p}>
                    {providerLabel(p)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <Button
            type="button"
            variant="destructive"
            disabled={!target}
            onClick={() => setOpen(true)}
          >
            <ArrowLeftRightIcon className="size-3.5" />
            切换并轮换密钥
          </Button>
        </div>
      ) : (
        <div className="mt-4 flex flex-col gap-3 rounded-xl bg-amber-50/50 p-3 ring-1 ring-amber-300/30 dark:bg-amber-950/30">
          <div className="text-sm">
            将从 <code className="font-mono">{activeProvider || "—"}</code> 切换到{" "}
            <code className="font-mono">{target}</code>，并立即生成新密钥；此后只有新库可解码新嵌入的图，旧水印图仍由历史密钥校验。
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative">
              <Input
                autoFocus
                type={showPwd ? "text" : "password"}
                value={pwd}
                onChange={(e) => setPwd(e.target.value)}
                placeholder="超管登录密码"
                className="w-64 pr-9 font-mono"
              />
              <button
                type="button"
                onClick={() => setShowPwd((v) => !v)}
                className="absolute inset-y-0 right-2 inline-flex items-center text-muted-foreground hover:text-foreground"
                aria-label={showPwd ? "隐藏密码" : "显示密码"}
              >
                {showPwd ? <EyeOffIcon className="size-4" /> : <EyeIcon className="size-4" />}
              </button>
            </div>
            <Button
              type="button"
              variant="destructive"
              disabled={!pwd || switchMut.isPending}
              onClick={() => switchMut.mutate({ password: pwd, provider: target })}
            >
              {switchMut.isPending ? "切换中…" : "确认切换"}
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setOpen(false)
                setPwd("")
              }}
            >
              取消
            </Button>
          </div>
        </div>
      )}
    </Card>
  )
}

function ConfigCard({ initial }: { initial: WatermarkConfig }) {
  const qc = useQueryClient()
  const [cfg, setCfg] = React.useState<WatermarkConfig>({
    ...DEFAULT_CFG,
    ...initial,
  })

  const saveMut = useMutation({
    mutationFn: (next: WatermarkConfig) => watermarkApi.putConfig(next),
    onSuccess: () => {
      toast.success("已保存频域水印配置")
      qc.invalidateQueries({ queryKey: cfgQueryKey })
      qc.invalidateQueries({ queryKey: keysQueryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  const dirty = JSON.stringify(cfg) !== JSON.stringify(initial)

  return (
    <Card className="p-6">
      <form
        onSubmit={(e) => {
          e.preventDefault()
          saveMut.mutate(cfg)
        }}
      >
        <FieldGroup>
          <Field orientation="horizontal">
            <Checkbox
              id="wm-enabled"
              checked={cfg.enabled}
              onCheckedChange={(v) => setCfg((s) => ({ ...s, enabled: v === true }))}
            />
            <FieldLabel htmlFor="wm-enabled">启用频域盲水印</FieldLabel>
            <FieldDescription>
              首次启用时若数据库中没有活跃密钥，将自动随机生成一条。
            </FieldDescription>
          </Field>

          <Field orientation="horizontal">
            <Checkbox
              id="wm-cache"
              checked={cfg.cache_enabled}
              onCheckedChange={(v) => setCfg((s) => ({ ...s, cache_enabled: v === true }))}
            />
            <FieldLabel htmlFor="wm-cache">启用进程内短缓存</FieldLabel>
            <FieldDescription>
              同一用户、同一图片、同一密钥下，TTL 内的重复请求复用已嵌入的产物，减轻 CPU 压力（不写盘）。
            </FieldDescription>
          </Field>

          <Field>
            <FieldLabel>缓存 TTL（秒）</FieldLabel>
            <Input
              type="number"
              min={10}
              max={3600}
              value={cfg.cache_ttl_seconds}
              onChange={(e) => setCfg((s) => ({ ...s, cache_ttl_seconds: Number(e.target.value) || 0 }))}
              className="max-w-[12rem] font-mono"
            />
            <FieldDescription>建议 30 ~ 120 秒。</FieldDescription>
          </Field>

          <Field>
            <FieldLabel>JPEG 输出质量</FieldLabel>
            <Input
              type="number"
              min={70}
              max={100}
              value={cfg.jpeg_quality}
              onChange={(e) => setCfg((s) => ({ ...s, jpeg_quality: Number(e.target.value) || 0 }))}
              className="max-w-[12rem] font-mono"
            />
            <FieldDescription>
              低于 80 会显著影响水印鲁棒性；推荐 90 ~ 95。
            </FieldDescription>
          </Field>

          <Field>
            <FieldLabel>分块重复嵌入栅格</FieldLabel>
            <div className="max-w-[20rem]">
              <Select
                value={cfg.tile_grid || "2x2"}
                onValueChange={(v) => setCfg((s) => ({ ...s, tile_grid: v }))}
              >
                <SelectTrigger>
                  <SelectValue placeholder="2x2" />
                </SelectTrigger>
                <SelectContent>
                  {TILE_GRID_OPTIONS.map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <FieldDescription>
              把图按 N×M 切成独立小图，每块各嵌相同 audit_id；命中任意一块即可解出。
              提取时配合多尺度（0.5×/0.75×/1×/1.5×/2×）扫描，扛住裁剪 / 缩放 / 截图。
              栅格越密 → 单块越小 → 用户保留越少面积也能识别（8×8 时保留 1.5% 区域即可）；
              代价是嵌入耗时按块数线性增长。
              <br />
              <span className="text-emerald-700 dark:text-emerald-300">
                <strong>智能降级</strong>：若图片实际尺寸不够（任意 tile 短边 &lt; 256px），
                嵌入时会自动退到能工作的最大档，不报错也不丢水印。所以可以激进选 8×8，
                小图会被自动按需降到 4×4 或更粗。
              </span>
              <br />
              <span className="text-amber-700 dark:text-amber-300">
                改栅格不会影响已有 key（旧密钥保持原嵌入方式）；下次"轮换密钥"后才生效。
                8×8 嵌入耗时约是 1×1 的 64 倍；常规图推荐 2×2 或 4×4。
              </span>
            </FieldDescription>
          </Field>
        </FieldGroup>

        <div className="mt-6 flex items-center justify-end gap-2">
          <Button type="submit" disabled={saveMut.isPending || !dirty}>
            <SaveIcon className="size-3.5" />
            {saveMut.isPending ? "保存中…" : "保存"}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function VisibleConfigCard({ initial }: { initial: WatermarkConfig }) {
  const qc = useQueryClient()
  const initialVisible = React.useMemo<VisibleConfig>(
    () => ({ ...DEFAULT_VISIBLE_CONFIG, ...(initial.visible ?? {}) }),
    [initial],
  )
  const [vc, setVc] = React.useState<VisibleConfig>(initialVisible)
  React.useEffect(() => setVc(initialVisible), [initialVisible])

  const dirty = JSON.stringify(vc) !== JSON.stringify(initialVisible)

  const saveMut = useMutation({
    mutationFn: (next: VisibleConfig) =>
      watermarkApi.putConfig({ ...initial, visible: next }),
    onSuccess: () => {
      toast.success("已保存明水印配置")
      qc.invalidateQueries({ queryKey: cfgQueryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  // 预览：每次 vc 变化、debounce 400ms 后请求一次
  const [previewURL, setPreviewURL] = React.useState<string | null>(null)
  const [previewErr, setPreviewErr] = React.useState<string | null>(null)
  const [previewing, setPreviewing] = React.useState(false)

  const requestPreview = React.useCallback(async (cfg: VisibleConfig) => {
    setPreviewing(true)
    setPreviewErr(null)
    try {
      const blob = await watermarkApi.visiblePreview({
        config: { ...cfg, enabled: true }, // 预览时强制视为启用
        width: 720,
        height: 420,
      })
      const url = URL.createObjectURL(blob)
      setPreviewURL((old) => {
        if (old) URL.revokeObjectURL(old)
        return url
      })
    } catch (err) {
      setPreviewErr(err instanceof Error ? err.message : "预览失败")
    } finally {
      setPreviewing(false)
    }
  }, [])

  React.useEffect(() => {
    const t = window.setTimeout(() => {
      void requestPreview(vc)
    }, 400)
    return () => window.clearTimeout(t)
  }, [vc, requestPreview])

  // 卸载时回收最后一个 blob URL
  React.useEffect(() => {
    return () => {
      if (previewURL) URL.revokeObjectURL(previewURL)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
            <StampIcon className="size-4 text-foreground/70" />
            可见明水印
          </h2>
          <p className="mt-1 max-w-2xl text-xs text-muted-foreground">
            在响应级实时把"用户名 + uid + 时间"以斜向平铺方式叠到图片上，肉眼可见、产物只在内存里走一次性 HTTP，不落盘。
            匿名访问会退化成 <code className="font-mono text-[11px]">guest@&lt;ip 后两段&gt;</code>。
            生效闸门复用频域水印的 <span className="font-medium">总开关 + 场景 watermark_enabled</span>。
          </p>
        </div>
      </div>

      <form
        onSubmit={(e) => {
          e.preventDefault()
          saveMut.mutate(vc)
        }}
      >
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(280px,360px)]">
          <FieldGroup>
            <Field orientation="horizontal">
              <Checkbox
                id="vwm-enabled"
                checked={vc.enabled}
                onCheckedChange={(v) => setVc((s) => ({ ...s, enabled: v === true }))}
              />
              <FieldLabel htmlFor="vwm-enabled">启用明水印</FieldLabel>
              <FieldDescription>
                与频域盲水印解耦：只开此项时也会进入"解码 → 渲染 → 编码"链路。
              </FieldDescription>
            </Field>

            <Field>
              <FieldLabel>字体文件路径</FieldLabel>
              <Input
                value={vc.font_path}
                onChange={(e) => setVc((s) => ({ ...s, font_path: e.target.value }))}
                placeholder="留空使用兜底候选；如 ./assets/fonts/wm.ttf 或 C:/Windows/Fonts/msyh.ttc"
                className="font-mono text-xs"
              />
              <FieldDescription>
                绝对/相对路径均可。为空时按 OS 兜底搜索：思源黑体 / Noto CJK / 微软雅黑 / SimHei / 苹方。
                找不到任何字体时本卡的预览将报错，运行时下载链路也会自动跳过明水印（不影响图片返回）。
              </FieldDescription>
            </Field>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <Field>
                <FieldLabel>字号（px）</FieldLabel>
                <Input
                  type="number"
                  min={0}
                  max={256}
                  value={vc.font_size}
                  onChange={(e) =>
                    setVc((s) => ({ ...s, font_size: Number(e.target.value) || 0 }))
                  }
                  className="font-mono"
                />
                <FieldDescription>0 = 按图片短边自适应（推荐）。</FieldDescription>
              </Field>
              <Field>
                <FieldLabel>不透明度（%）</FieldLabel>
                <Input
                  type="number"
                  min={5}
                  max={100}
                  value={vc.opacity}
                  onChange={(e) =>
                    setVc((s) => ({ ...s, opacity: clampInt(Number(e.target.value), 5, 100, 28) }))
                  }
                  className="font-mono"
                />
                <FieldDescription>建议 20 ~ 40。</FieldDescription>
              </Field>
              <Field>
                <FieldLabel>角度（°）</FieldLabel>
                <Input
                  type="number"
                  min={-90}
                  max={90}
                  value={vc.angle}
                  onChange={(e) =>
                    setVc((s) => ({ ...s, angle: clampInt(Number(e.target.value), -90, 90, -30) }))
                  }
                  className="font-mono"
                />
                <FieldDescription>负值左斜，正值右斜。</FieldDescription>
              </Field>
            </div>

            <Field>
              <FieldLabel>文本模板</FieldLabel>
              <Input
                value={vc.template}
                onChange={(e) => setVc((s) => ({ ...s, template: e.target.value }))}
                placeholder="{username} #{uid}\n{time}"
                className="font-mono"
              />
              <FieldDescription>
                支持占位符：
                <code className="mx-1 font-mono">{"{username}"}</code>
                <code className="mx-1 font-mono">{"{uid}"}</code>
                <code className="mx-1 font-mono">{"{time}"}</code>
                <code className="mx-1 font-mono">{"{ip}"}</code>
                ；多行用 <code className="font-mono">\n</code>。
              </FieldDescription>
            </Field>
          </FieldGroup>

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="flex items-center gap-1.5 text-xs font-medium text-foreground/80">
                <ImageIcon className="size-3.5" />
                实时预览
              </span>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => requestPreview(vc)}
                disabled={previewing}
              >
                <RefreshCwIcon className="size-3" />
                重新生成
              </Button>
            </div>
            <div className="relative aspect-[12/7] overflow-hidden rounded-xl ring-1 ring-border bg-muted/30">
              {previewURL ? (
                <img
                  src={previewURL}
                  alt="明水印预览"
                  className="h-full w-full object-cover"
                />
              ) : (
                <div className="flex h-full items-center justify-center text-xs text-muted-foreground">
                  {previewing ? "生成中…" : "暂无预览"}
                </div>
              )}
              {previewing && previewURL && (
                <div className="absolute inset-x-0 top-0 h-0.5 animate-pulse bg-foreground/40" />
              )}
            </div>
            {previewErr && (
              <div className="rounded-lg bg-destructive/10 px-3 py-2 text-[11px] text-destructive">
                {previewErr}
              </div>
            )}
            <p className="text-[11px] leading-relaxed text-muted-foreground">
              预览以当前后台账号的 username/uid 渲染在 720×420 渐变图上，
              使用与下载链路完全相同的字体加载器与 <code className="font-mono">visible.Render</code>，
              所见即所得。
            </p>
          </div>
        </div>

        <div className="mt-6 flex items-center justify-end gap-2">
          <Button type="submit" disabled={saveMut.isPending || !dirty}>
            <SaveIcon className="size-3.5" />
            {saveMut.isPending ? "保存中…" : "保存明水印配置"}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function clampInt(v: number, min: number, max: number, fallback: number): number {
  if (!Number.isFinite(v)) return fallback
  if (v < min) return min
  if (v > max) return max
  return Math.round(v)
}

// ============================== 固定文字水印 ==============================

const FIXED_FONT_OPTIONS = [
  { value: "embed:misans", label: "MiSans VF（内嵌 · 与前台一致）" },
  { value: "embed:douyin", label: "Douyin Sans Bold（内嵌 · 粗黑）" },
  { value: "__custom__", label: "自定义路径…" },
]

// hex6 把任意输入规整为 6 位 #RRGGBB（供 <input type=color> 与色块使用）。
function hex6(v: string): string {
  const raw = (v || "").trim().replace(/^#/, "")
  if (raw.length === 3) {
    return ("#" + raw.split("").map((c) => c + c).join("")).toUpperCase()
  }
  if (raw.length >= 6) return ("#" + raw.slice(0, 6)).toUpperCase()
  return "#FFFFFF"
}

function FixedWatermarkCard({ initial }: { initial: WatermarkConfig }) {
  const qc = useQueryClient()
  const initialFixed = React.useMemo<FixedConfig>(
    () => ({
      ...DEFAULT_FIXED_CONFIG,
      ...(initial.fixed ?? {}),
      shadow: { ...DEFAULT_FIXED_CONFIG.shadow, ...(initial.fixed?.shadow ?? {}) },
      distortion: {
        ...DEFAULT_FIXED_CONFIG.distortion,
        ...(initial.fixed?.distortion ?? {}),
      },
    }),
    [initial],
  )
  const [fc, setFc] = React.useState<FixedConfig>(initialFixed)
  React.useEffect(() => setFc(initialFixed), [initialFixed])

  const dirty = JSON.stringify(fc) !== JSON.stringify(initialFixed)

  const isEmbed =
    fc.font_path === "embed:misans" || fc.font_path === "embed:douyin"
  const fontSelectValue = isEmbed ? fc.font_path : "__custom__"

  const saveMut = useMutation({
    mutationFn: (next: FixedConfig) =>
      watermarkApi.putConfig({ ...initial, fixed: next }),
    onSuccess: () => {
      toast.success("已保存固定文字水印配置")
      qc.invalidateQueries({ queryKey: cfgQueryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  // 实时预览：每次 fc 变化、debounce 400ms 后请求一次（与明水印卡同构）。
  const [previewURL, setPreviewURL] = React.useState<string | null>(null)
  const [previewErr, setPreviewErr] = React.useState<string | null>(null)
  const [previewing, setPreviewing] = React.useState(false)

  const requestPreview = React.useCallback(async (cfg: FixedConfig) => {
    setPreviewing(true)
    setPreviewErr(null)
    try {
      const blob = await watermarkApi.fixedPreview({
        config: { ...cfg, enabled: true }, // 预览时强制视为启用
        width: 720,
        height: 420,
      })
      const url = URL.createObjectURL(blob)
      setPreviewURL((old) => {
        if (old) URL.revokeObjectURL(old)
        return url
      })
    } catch (err) {
      setPreviewErr(err instanceof Error ? err.message : "预览失败")
    } finally {
      setPreviewing(false)
    }
  }, [])

  React.useEffect(() => {
    const t = window.setTimeout(() => void requestPreview(fc), 400)
    return () => window.clearTimeout(t)
  }, [fc, requestPreview])

  React.useEffect(() => {
    return () => {
      if (previewURL) URL.revokeObjectURL(previewURL)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // GSAP 微交互：每次预览图刷新时做一次克制的「淡入 + 轻微缩放 + 去模糊」。
  // 仅客户端、scope 限定在预览容器、卸载/重渲染时 ctx.revert() 清理（gsap-react 规范）。
  const previewWrapRef = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    if (!previewURL || !previewWrapRef.current) return
    const ctx = gsap.context(() => {
      gsap.fromTo(
        "[data-fixed-preview-img]",
        { opacity: 0.5, scale: 1.014, filter: "blur(3px)" },
        { opacity: 1, scale: 1, filter: "blur(0px)", duration: 0.45, ease: "power2.out" },
      )
    }, previewWrapRef)
    return () => ctx.revert()
  }, [previewURL])

  const patch = (p: Partial<FixedConfig>) => setFc((s) => ({ ...s, ...p }))
  const patchShadow = (p: Partial<FixedConfig["shadow"]>) =>
    setFc((s) => ({ ...s, shadow: { ...s.shadow, ...p } }))
  const patchDistort = (p: Partial<FixedConfig["distortion"]>) =>
    setFc((s) => ({ ...s, distortion: { ...s.distortion, ...p } }))

  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
            <StampIcon className="size-4 text-teal-600 dark:text-teal-400" />
            固定文字水印
          </h2>
          <p className="mt-1 max-w-2xl text-balance text-xs text-muted-foreground">
            把一段<span className="font-medium">固定文字</span>斜向平铺到图片上——
            因为与访问者无关，产物对所有用户字节一致。公开场景下只启用本层时，
            下载链路会输出 <code className="font-mono text-[11px]">public, max-age</code> + 强{" "}
            <code className="font-mono text-[11px]">ETag</code>，
            <span className="font-medium text-teal-700 dark:text-teal-300">让 CDN 有效缓存、支持 304，显著节省带宽</span>。
            生效需在「文件场景」勾选「固定文字水印」。
          </p>
        </div>
        <Badge
          variant="outline"
          className="border-teal-400/40 bg-teal-50 text-teal-700 dark:bg-teal-950/30 dark:text-teal-300"
        >
          CDN 友好
        </Badge>
      </div>

      <form
        onSubmit={(e) => {
          e.preventDefault()
          saveMut.mutate(fc)
        }}
      >
        <Field orientation="horizontal" className="mb-4">
          <Checkbox
            id="fwm-enabled"
            checked={fc.enabled}
            onCheckedChange={(v) => patch({ enabled: v === true })}
          />
          <FieldLabel htmlFor="fwm-enabled">启用固定文字水印</FieldLabel>
          <FieldDescription>
            与明水印 / 暗水印解耦；可单独开。仅本层开启时产物可缓存。
          </FieldDescription>
        </Field>

        <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(300px,380px)]">
          <div className="flex flex-col gap-5">
            {/* 文本 & 字体 */}
            <FixedSection icon={<TypeIcon className="size-3.5" />} title="文本与字体">
              <Field>
                <FieldLabel htmlFor="fwm-text">固定文字</FieldLabel>
                <textarea
                  id="fwm-text"
                  value={fc.text}
                  onChange={(e) => patch({ text: e.target.value })}
                  rows={2}
                  placeholder="© 你的品牌 · 保留所有权利"
                  className="flex min-h-16 w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 font-mono text-sm shadow-xs transition-[color,box-shadow] outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50"
                />
                <FieldDescription>多行直接换行；不解析占位符（确保人人一致）。</FieldDescription>
              </Field>
              <Field>
                <FieldLabel>字体</FieldLabel>
                <Select
                  value={fontSelectValue}
                  onValueChange={(v) =>
                    patch({ font_path: v === "__custom__" ? "" : v })
                  }
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {FIXED_FONT_OPTIONS.map((o) => (
                      <SelectItem key={o.value} value={o.value}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {!isEmbed && (
                  <Input
                    value={fc.font_path}
                    onChange={(e) => patch({ font_path: e.target.value })}
                    placeholder="如 ./assets/fonts/wm.ttf 或 C:/Windows/Fonts/msyh.ttc"
                    className="mt-2 font-mono text-xs"
                  />
                )}
              </Field>
            </FixedSection>

            {/* 排版 */}
            <FixedSection icon={<StampIcon className="size-3.5" />} title="排版">
              <div className="grid grid-cols-1 gap-x-5 gap-y-4 sm:grid-cols-2">
                <FixedRangeField
                  label="字号"
                  value={fc.font_size}
                  min={0}
                  max={120}
                  suffix={fc.font_size === 0 ? "" : "px"}
                  display={fc.font_size === 0 ? "自适应" : undefined}
                  onChange={(v) => patch({ font_size: v })}
                  hint="0 = 按图片短边自适应"
                />
                <FixedRangeField
                  label="不透明度"
                  value={fc.opacity}
                  min={5}
                  max={100}
                  suffix="%"
                  onChange={(v) => patch({ opacity: v })}
                />
                <FixedRangeField
                  label="角度"
                  value={fc.angle}
                  min={-90}
                  max={90}
                  suffix="°"
                  onChange={(v) => patch({ angle: v })}
                  hint="负值左斜，正值右斜"
                />
                <FixedRangeField
                  label="横向间距"
                  value={fc.spacing_x}
                  min={0}
                  max={400}
                  suffix="px"
                  display={fc.spacing_x === 0 ? "自适应" : undefined}
                  onChange={(v) => patch({ spacing_x: v })}
                />
                <FixedRangeField
                  label="纵向间距"
                  value={fc.spacing_y}
                  min={0}
                  max={400}
                  suffix="px"
                  display={fc.spacing_y === 0 ? "自适应" : undefined}
                  onChange={(v) => patch({ spacing_y: v })}
                />
              </div>
            </FixedSection>

            {/* 颜色 & 描边 */}
            <FixedSection icon={<PaletteIcon className="size-3.5" />} title="颜色与描边">
              <div className="grid grid-cols-1 gap-x-5 gap-y-4 sm:grid-cols-2">
                <FixedColorField
                  label="文字颜色"
                  value={fc.color}
                  onChange={(v) => patch({ color: v })}
                />
                <FixedColorField
                  label="描边颜色"
                  value={fc.stroke_color}
                  onChange={(v) => patch({ stroke_color: v })}
                />
                <FixedRangeField
                  label="描边宽度"
                  value={fc.stroke_width}
                  min={0}
                  max={8}
                  suffix="px"
                  display={fc.stroke_width === 0 ? "无描边" : undefined}
                  onChange={(v) => patch({ stroke_width: v })}
                />
              </div>
            </FixedSection>

            {/* 阴影 */}
            <FixedSection
              icon={<DropletIcon className="size-3.5" />}
              title="阴影"
              toggle={
                <Checkbox
                  id="fwm-shadow"
                  checked={fc.shadow.enabled}
                  onCheckedChange={(v) => patchShadow({ enabled: v === true })}
                />
              }
            >
              <FixedReveal open={fc.shadow.enabled}>
                <div className="grid grid-cols-1 gap-x-5 gap-y-4 sm:grid-cols-2">
                  <FixedRangeField
                    label="横向偏移"
                    value={fc.shadow.dx}
                    min={-20}
                    max={20}
                    suffix="px"
                    onChange={(v) => patchShadow({ dx: v })}
                  />
                  <FixedRangeField
                    label="纵向偏移"
                    value={fc.shadow.dy}
                    min={-20}
                    max={20}
                    suffix="px"
                    onChange={(v) => patchShadow({ dy: v })}
                  />
                  <FixedRangeField
                    label="模糊半径"
                    value={fc.shadow.blur}
                    min={0}
                    max={64}
                    suffix="px"
                    onChange={(v) => patchShadow({ blur: v })}
                  />
                  <FixedRangeField
                    label="阴影不透明度"
                    value={fc.shadow.opacity}
                    min={0}
                    max={100}
                    suffix="%"
                    onChange={(v) => patchShadow({ opacity: v })}
                  />
                  <FixedColorField
                    label="阴影颜色"
                    value={fc.shadow.color}
                    onChange={(v) => patchShadow({ color: v })}
                  />
                </div>
              </FixedReveal>
            </FixedSection>

            {/* 扭曲 */}
            <FixedSection
              icon={<WavesIcon className="size-3.5" />}
              title="扭曲"
              toggle={
                <Checkbox
                  id="fwm-distort"
                  checked={fc.distortion.enabled}
                  onCheckedChange={(v) => patchDistort({ enabled: v === true })}
                />
              }
            >
              <FixedReveal open={fc.distortion.enabled}>
                <div className="grid grid-cols-1 gap-x-5 gap-y-4 sm:grid-cols-2">
                  <FixedRangeField
                    label="幅度"
                    value={fc.distortion.amplitude}
                    min={0}
                    max={40}
                    suffix="px"
                    onChange={(v) => patchDistort({ amplitude: v })}
                    hint="正弦位移强度"
                  />
                  <FixedRangeField
                    label="波长"
                    value={fc.distortion.wavelength}
                    min={8}
                    max={200}
                    suffix="px"
                    onChange={(v) => patchDistort({ wavelength: v })}
                    hint="越小波纹越密"
                  />
                </div>
              </FixedReveal>
            </FixedSection>
          </div>

          {/* 预览 */}
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="flex items-center gap-1.5 text-xs font-medium text-foreground/80">
                <ImageIcon className="size-3.5" />
                实时预览
              </span>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => requestPreview(fc)}
                disabled={previewing}
                className="active:scale-[0.96] transition-transform"
              >
                <RefreshCwIcon className={cn("size-3", previewing && "animate-spin")} />
                重新生成
              </Button>
            </div>
            <div
              ref={previewWrapRef}
              className="relative aspect-[12/7] overflow-hidden rounded-xl bg-muted/30 outline outline-1 -outline-offset-1 outline-black/10 dark:outline-white/10"
            >
              {previewURL ? (
                <img
                  data-fixed-preview-img
                  src={previewURL}
                  alt="固定文字水印预览"
                  className="h-full w-full object-cover"
                />
              ) : (
                <div className="flex h-full items-center justify-center text-xs text-muted-foreground">
                  {previewing ? "生成中…" : "暂无预览"}
                </div>
              )}
              {previewing && previewURL && (
                <div className="absolute inset-x-0 top-0 h-0.5 animate-pulse bg-teal-500/60" />
              )}
            </div>
            {previewErr && (
              <div className="rounded-lg bg-destructive/10 px-3 py-2 text-[11px] text-destructive">
                {previewErr}
              </div>
            )}
            <div className="flex items-start gap-2 rounded-lg bg-teal-500/5 px-3 py-2.5 text-[11px] leading-relaxed text-teal-800 ring-1 ring-teal-400/25 dark:text-teal-200">
              <ZapIcon className="size-3.5 shrink-0 translate-y-0.5" />
              <span>
                所见即所得：使用与下载链路完全相同的
                <code className="mx-1 font-mono">visible.Render</code>。
                因文字固定、与用户无关，同一张图只需渲染并缓存一次即可服务所有访客。
              </span>
            </div>
          </div>
        </div>

        <div className="mt-6 flex items-center justify-end gap-2">
          <Button
            type="submit"
            disabled={saveMut.isPending || !dirty}
            className="active:scale-[0.96] transition-transform"
          >
            <SaveIcon className="size-3.5" />
            {saveMut.isPending ? "保存中…" : "保存固定水印配置"}
          </Button>
        </div>
      </form>
    </Card>
  )
}

// FixedSection 小节容器：标题 + 可选右侧开关 + 内容；同心圆角、细分隔。
function FixedSection({
  icon,
  title,
  toggle,
  children,
}: {
  icon: React.ReactNode
  title: string
  toggle?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <div className="rounded-xl border bg-card/40 p-4">
      <div className="flex items-center justify-between">
        <span className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wide text-foreground/70">
          {icon}
          {title}
        </span>
        {toggle}
      </div>
      <div className="mt-3">{children}</div>
    </div>
  )
}

// FixedReveal 渐进披露容器（card-resize 风格的 grid-rows 高度过渡，尊重 reduced-motion）。
function FixedReveal({
  open,
  children,
}: {
  open: boolean
  children: React.ReactNode
}) {
  return (
    <div
      className={cn(
        "grid transition-[grid-template-rows,opacity] duration-300 ease-out motion-reduce:transition-none",
        open ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
      )}
    >
      <div className="min-h-0 overflow-hidden">{children}</div>
    </div>
  )
}

// FixedRangeField 带 tabular-nums 数值回显的滑块；teal accent 呼应固定层身份。
function FixedRangeField({
  label,
  value,
  min,
  max,
  step = 1,
  suffix = "",
  display,
  hint,
  onChange,
}: {
  label: string
  value: number
  min: number
  max: number
  step?: number
  suffix?: string
  display?: string
  hint?: string
  onChange: (v: number) => void
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-foreground/80">{label}</span>
        <span className="font-mono text-xs tabular-nums text-foreground">
          {display ?? `${value}${suffix}`}
        </span>
      </div>
      <input
        type="range"
        min={min}
        max={max}
        step={step}
        value={value}
        onChange={(e) => onChange(Number(e.target.value))}
        className="h-1.5 w-full cursor-pointer appearance-none rounded-full bg-muted accent-teal-500 outline-none"
        aria-label={label}
      />
      {hint && <span className="text-[10px] text-muted-foreground">{hint}</span>}
    </div>
  )
}

// FixedColorField 色块 + hex 文本双向编辑；色块带图片级低透明描边轮廓。
function FixedColorField({
  label,
  value,
  onChange,
}: {
  label: string
  value: string
  onChange: (v: string) => void
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-xs font-medium text-foreground/80">{label}</span>
      <div className="flex items-center gap-2">
        <span
          className="relative size-9 shrink-0 overflow-hidden rounded-lg outline outline-1 -outline-offset-1 outline-black/10 dark:outline-white/10"
          style={{ background: hex6(value) }}
        >
          <input
            type="color"
            value={hex6(value)}
            onChange={(e) => onChange(e.target.value.toUpperCase())}
            className="absolute inset-0 size-full cursor-pointer opacity-0"
            aria-label={label}
          />
        </span>
        <Input
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder="#FFFFFF"
          className="font-mono text-xs uppercase"
        />
      </div>
    </div>
  )
}

function KeysCard() {
  const qc = useQueryClient()
  const keysQuery = useQuery({
    queryKey: keysQueryKey,
    queryFn: watermarkApi.listKeys,
  })

  const [pwd, setPwd] = React.useState("")
  const [showPwd, setShowPwd] = React.useState(false)
  const [open, setOpen] = React.useState(false)

  const rotateMut = useMutation({
    mutationFn: (password: string) => watermarkApi.rotateKey(password),
    onSuccess: (k) => {
      toast.success(`已轮换；新指纹 ${k.fingerprint}`)
      setPwd("")
      setOpen(false)
      qc.invalidateQueries({ queryKey: keysQueryKey })
      qc.invalidateQueries({ queryKey: cfgQueryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "轮换失败"),
  })

  const items = keysQuery.data?.items ?? []

  return (
    <Card className="p-6">
      <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
            <KeyRoundIcon className="size-4 text-foreground/70" />
            历史密钥（共 {items.length} 条）
          </h2>
          <p className="mt-1 text-xs text-muted-foreground">
            密钥明文不会出现在任何接口；仅展示 sha256 指纹前 16 位。
          </p>
        </div>
        {!open ? (
          <Button type="button" variant="outline" onClick={() => setOpen(true)}>
            <RefreshCwIcon className="size-3.5" />
            轮换密钥
          </Button>
        ) : (
          <div className="flex w-full items-center gap-2 sm:w-auto">
            <div className="relative">
              <Input
                autoFocus
                type={showPwd ? "text" : "password"}
                value={pwd}
                onChange={(e) => setPwd(e.target.value)}
                placeholder="超管登录密码"
                className="w-64 pr-9 font-mono"
              />
              <button
                type="button"
                onClick={() => setShowPwd((v) => !v)}
                className="absolute inset-y-0 right-2 inline-flex items-center text-muted-foreground hover:text-foreground"
                aria-label={showPwd ? "隐藏密码" : "显示密码"}
              >
                {showPwd ? <EyeOffIcon className="size-4" /> : <EyeIcon className="size-4" />}
              </button>
            </div>
            <Button
              type="button"
              variant="destructive"
              disabled={!pwd || rotateMut.isPending}
              onClick={() => rotateMut.mutate(pwd)}
            >
              {rotateMut.isPending ? "轮换中…" : "确认轮换"}
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setOpen(false)
                setPwd("")
              }}
            >
              取消
            </Button>
          </div>
        )}
      </div>

      <div className="overflow-x-auto rounded-xl">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-12">ID</TableHead>
              <TableHead>指纹</TableHead>
              <TableHead>库</TableHead>
              <TableHead className="w-20">栅格</TableHead>
              <TableHead className="w-24">状态</TableHead>
              <TableHead>创建时间</TableHead>
              <TableHead>退役时间</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {keysQuery.isPending ? (
              <TableRow>
                <TableCell colSpan={6} className="text-muted-foreground">
                  加载中…
                </TableCell>
              </TableRow>
            ) : items.length === 0 ? (
              <TableRow>
                <TableCell colSpan={7} className="text-muted-foreground">
                  尚未生成任何密钥。开启总开关后将自动生成第一条。
                </TableCell>
              </TableRow>
            ) : (
              items.map((k) => <KeyRow key={k.id} k={k} />)
            )}
          </TableBody>
        </Table>
      </div>
    </Card>
  )
}

function KeyRow({ k }: { k: WatermarkKey }) {
  return (
    <TableRow>
      <TableCell className="tabular-nums text-muted-foreground">{k.id}</TableCell>
      <TableCell className="font-mono text-xs">{k.fingerprint}</TableCell>
      <TableCell className="text-xs">
        <Badge variant="outline" className="font-mono">
          {k.provider || "—"}
        </Badge>
      </TableCell>
      <TableCell className="text-xs">
        <Badge variant="outline" className="font-mono">
          {(k.tile_n || 1)}×{(k.tile_m || 1)}
        </Badge>
      </TableCell>
      <TableCell>
        {k.active ? (
          <Badge className="bg-emerald-600 text-white">活跃</Badge>
        ) : (
          <Badge variant="secondary">已退役</Badge>
        )}
      </TableCell>
      <TableCell className="text-xs text-muted-foreground tabular-nums">
        {formatTime(k.created_at)}
      </TableCell>
      <TableCell className="text-xs text-muted-foreground tabular-nums">
        {k.retired_at ? formatTime(k.retired_at) : "—"}
      </TableCell>
    </TableRow>
  )
}

function VerifyCard() {
  const [hits, setHits] = React.useState<WatermarkHit[] | null>(null)
  const [matched, setMatched] = React.useState<boolean | null>(null)
  const inputRef = React.useRef<HTMLInputElement>(null)

  const verifyMut = useMutation({
    mutationFn: (file: File) => watermarkApi.verifyImage(file),
    onSuccess: (resp) => {
      setHits(resp.hits)
      setMatched(resp.matched)
      if (!resp.matched) toast.message("未在图中检出本系统签发的水印")
      else toast.success(`检出 ${resp.hits.length} 条审计记录`)
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "校验失败"),
  })

  const onPick = (f?: File | null) => {
    if (!f) return
    setHits(null)
    setMatched(null)
    verifyMut.mutate(f)
  }

  return (
    <Card className="p-6">
      <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
        <UploadIcon className="size-4 text-foreground/70" />
        被盗图校验
      </h2>
      <p className="mt-1 text-xs text-muted-foreground">
        上传一张疑似带水印的图片，系统会遍历所有历史密钥尝试解码。命中时返回当时的访问者 / 时间 / 业务上下文。
      </p>

      <label
        htmlFor="wm-verify-file"
        className="mt-4 flex cursor-pointer flex-col items-center justify-center gap-2 rounded-2xl bg-muted/30 px-6 py-10 text-sm text-muted-foreground transition-colors hover:bg-muted/50"
      >
        <UploadIcon className="size-5" />
        <span>{verifyMut.isPending ? "解码中…" : "点击或拖入图片"}</span>
        <span className="text-[11px]">支持 JPG / PNG，单张 ≤ 25MB</span>
        <input
          ref={inputRef}
          id="wm-verify-file"
          type="file"
          accept="image/png,image/jpeg"
          className="hidden"
          onChange={(e) => onPick(e.target.files?.[0])}
        />
      </label>

      {matched != null && (
        <div className="mt-4 flex flex-col gap-3">
          {matched ? (
            hits?.map((h) => <HitCard key={h.audit_id} hit={h} />)
          ) : (
            <div className="flex items-center gap-2 rounded-xl bg-muted/30 px-4 py-3 text-sm text-muted-foreground">
              <AlertCircleIcon className="size-4" />
              未检出本系统签发的水印；可能是非本站图片，或图片经过严重二次加工（裁剪、强压缩）。
            </div>
          )}
        </div>
      )}
    </Card>
  )
}

function VerifyAlignedCard({ alignAvailable }: { alignAvailable: boolean }) {
  const [hits, setHits] = React.useState<WatermarkHit[] | null>(null)
  const [matched, setMatched] = React.useState<boolean | null>(null)
  const [warning, setWarning] = React.useState<string | null>(null)
  const [originalFileId, setOriginalFileId] = React.useState<string>("")
  const [pickedFile, setPickedFile] = React.useState<File | null>(null)

  const verifyMut = useMutation({
    mutationFn: ({ file, origID }: { file: File; origID: number }) =>
      watermarkApi.verifyAligned(file, origID),
    onSuccess: (resp) => {
      setHits(resp.hits)
      setMatched(resp.matched)
      setWarning(resp.warning ?? null)
      if (!resp.matched) {
        toast.message(resp.warning ? `未命中：${resp.warning}` : "对齐后仍未检出水印")
      } else {
        toast.success(`对齐校验命中 ${resp.hits.length} 条`)
      }
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "对齐校验失败"),
  })

  const submit = () => {
    const id = Number(originalFileId)
    if (!pickedFile) {
      toast.error("请先选择被盗图")
      return
    }
    if (!Number.isFinite(id) || id <= 0) {
      toast.error("请填写合法的原图 file_id")
      return
    }
    setHits(null)
    setMatched(null)
    setWarning(null)
    verifyMut.mutate({ file: pickedFile, origID: id })
  }

  return (
    <Card className="p-6">
      <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight">
        <CrosshairIcon className="size-4 text-foreground/70" />
        对齐校验（截图 / 缩略图后仍可解）
      </h2>
      <p className="mt-1 text-xs text-muted-foreground">
        若直接解码未命中，可在这里上传被盗图并指定原图的 file_id，服务端会用 ORB
        特征匹配 + RANSAC 单应矩阵把被盗图反向校正回原图坐标系，然后再尝试解码。
        通常能恢复"截图、缩放、轻微裁剪"导致的失效。
      </p>

      {!alignAvailable ? (
        <div className="mt-4 flex items-start gap-2 rounded-xl bg-amber-50/40 px-4 py-3 text-xs text-amber-900 ring-1 ring-amber-300/30 dark:bg-amber-950/30 dark:text-amber-100">
          <AlertCircleIcon className="size-4 shrink-0 translate-y-0.5" />
          <div>
            服务端未启用 OpenCV 对齐能力。需带 <code className="font-mono">-tags gocv</code>{" "}
            重新编译后端，并在主机安装 OpenCV（参考 <code className="font-mono">gocv.io</code>{" "}
            的安装指引）。本面板暂时不可用。
          </div>
        </div>
      ) : (
        <>
          <div className="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-[16rem_1fr]">
            <div className="flex flex-col gap-1.5">
              <label
                htmlFor="wm-align-orig-id"
                className="text-xs font-medium text-foreground/80"
              >
                原图 file_id
              </label>
              <Input
                id="wm-align-orig-id"
                type="number"
                min={1}
                value={originalFileId}
                onChange={(e) => setOriginalFileId(e.target.value)}
                placeholder="例如 123"
                className="font-mono"
              />
              <span className="text-[11px] text-muted-foreground">
                可在"商品管理"或"文件"页拷贝目标图的 file_id。
              </span>
            </div>

            <div className="flex flex-col gap-1.5">
              <label
                htmlFor="wm-align-stolen"
                className="text-xs font-medium text-foreground/80"
              >
                被盗图（截图 / 缩略图）
              </label>
              <label
                htmlFor="wm-align-stolen"
                className="flex cursor-pointer items-center justify-center gap-2 rounded-xl bg-muted/30 px-4 py-4 text-sm text-muted-foreground transition-colors hover:bg-muted/50"
              >
                <UploadIcon className="size-4" />
                {pickedFile ? pickedFile.name : "点击选择图片"}
              </label>
              <input
                id="wm-align-stolen"
                type="file"
                accept="image/png,image/jpeg"
                className="hidden"
                onChange={(e) => setPickedFile(e.target.files?.[0] ?? null)}
              />
            </div>
          </div>

          <div className="mt-4 flex items-center justify-end">
            <Button
              type="button"
              onClick={submit}
              disabled={!pickedFile || !originalFileId || verifyMut.isPending}
            >
              <CrosshairIcon className="size-3.5" />
              {verifyMut.isPending ? "对齐校验中…" : "开始对齐校验"}
            </Button>
          </div>

          {matched != null && (
            <div className="mt-4 flex flex-col gap-3">
              {matched ? (
                hits?.map((h) => <HitCard key={h.audit_id} hit={h} />)
              ) : (
                <div className="flex items-center gap-2 rounded-xl bg-muted/30 px-4 py-3 text-sm text-muted-foreground">
                  <AlertCircleIcon className="size-4" />
                  对齐后仍未命中。{warning ? `原因：${warning}` : "可能特征点不足、原图选错、或被盗图过度变换。"}
                </div>
              )}
            </div>
          )}
        </>
      )}
    </Card>
  )
}

function HitCard({ hit }: { hit: WatermarkHit }) {
  const extra = hit.extra ?? {}
  return (
    <div className="rounded-xl bg-emerald-50 p-4 text-sm ring-1 ring-emerald-300/40 dark:bg-emerald-950/30">
      <div className="mb-2 flex flex-wrap items-center gap-2 font-medium text-emerald-800 dark:text-emerald-200">
        <CheckCircle2Icon className="size-4" />
        <span>命中（密钥 #{hit.key_id} · audit_id {hit.audit_id}）</span>
        {hit.provider && (
          <Badge variant="outline" className="font-mono">
            {hit.provider}
          </Badge>
        )}
      </div>
      <dl className="grid grid-cols-1 gap-2 text-xs sm:grid-cols-2">
        <KV k="访问者">{hit.username || "（匿名）"}</KV>
        <KV k="B 站 UID">{hit.bili_uid || "—"}</KV>
        <KV k="文件 ID">{hit.file_id}</KV>
        <KV k="文件场景">{hit.scene_code}</KV>
        <KV k="访问 IP">{hit.access_ip || "—"}</KV>
        <KV k="时间">{formatTime(hit.at)}</KV>
        <KV k="UA" className="sm:col-span-2">{hit.user_agent || "—"}</KV>
        {Object.keys(extra).length > 0 && (
          <KV k="业务上下文" className="sm:col-span-2">
            <code className="font-mono text-[11px]">{JSON.stringify(extra)}</code>
          </KV>
        )}
      </dl>
    </div>
  )
}

function KV({
  k,
  children,
  className,
}: {
  k: string
  children: React.ReactNode
  className?: string
}) {
  return (
    <div className={className}>
      <dt className="text-[11px] uppercase tracking-wide text-muted-foreground">{k}</dt>
      <dd className="break-words font-medium text-foreground">{children}</dd>
    </div>
  )
}

function formatTime(s: string): string {
  if (!s) return "—"
  try {
    const d = new Date(s)
    return d.toLocaleString("zh-CN", { hour12: false })
  } catch {
    return s
  }
}
