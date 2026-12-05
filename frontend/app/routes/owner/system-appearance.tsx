import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ArrowDownIcon,
  ArrowUpIcon,
  ImageIcon,
  ImagesIcon,
  LayersIcon,
  PaletteIcon,
  PlayIcon,
  PlusIcon,
  RotateCcwIcon,
  SaveIcon,
  SparklesIcon,
  StoreIcon,
  TimerIcon,
  Trash2Icon,
  UserIcon,
} from "lucide-react"
import { toast } from "sonner"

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
import { Tabs, TabsList, TabsTrigger, TabsContent } from "~/components/ui/tabs"
import { FileUploaderUrl } from "~/components/upload/file-uploader-url"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"

import {
  APPEARANCE_DEFAULT,
  systemSettingApi,
  type AppearanceSettings,
} from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

const HEX_RE = /^#[0-9a-fA-F]{6}$/

function ColorField({
  label,
  hint,
  value,
  onChange,
}: {
  label: string
  hint?: string
  value: string
  onChange: (next: string) => void
}) {
  const valid = HEX_RE.test(value)
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      <div className="flex items-center gap-2">
        <Input
          type="color"
          value={valid ? value : "#000000"}
          onChange={(e) => onChange(e.target.value)}
          className="h-9 w-14 cursor-pointer p-1"
          aria-label={`${label}（取色器）`}
        />
        <Input
          value={value}
          onChange={(e) => onChange(e.target.value.trim())}
          className="font-mono uppercase"
          placeholder="#RRGGBB"
          aria-invalid={!valid}
        />
      </div>
      {hint ? <FieldDescription>{hint}</FieldDescription> : null}
      {!valid ? (
        <FieldDescription className="text-destructive">
          请输入合法的 6 位 16 进制色值，如 #e10e14。
        </FieldDescription>
      ) : null}
    </Field>
  )
}

function HeroPreview({ cfg }: { cfg: AppearanceSettings }) {
  const urls = React.useMemo(() => {
    if (cfg.hero.mode !== "image") return [] as string[]
    const list = (cfg.hero.image_urls?.length
      ? cfg.hero.image_urls
      : cfg.hero.image_url
        ? [cfg.hero.image_url]
        : []) as string[]
    return list.map((u) => resolveFileUrl(u) || "").filter(Boolean) as string[]
  }, [cfg.hero.mode, cfg.hero.image_url, cfg.hero.image_urls])

  const interval = Math.max(1500, cfg.hero.carousel_interval_ms || 6000)
  const transition = Math.max(100, cfg.hero.carousel_transition_ms || 1200)
  const [active, setActive] = React.useState(0)
  const [aIdx, setAIdx] = React.useState(0)
  const [bIdx, setBIdx] = React.useState(0)
  React.useEffect(() => {
    setActive(0)
    setAIdx(0)
    setBIdx(urls.length > 1 ? 1 : 0)
  }, [urls.join("|")])
  React.useEffect(() => {
    if (urls.length < 2) return
    const id = setInterval(() => {
      setActive((prev) => {
        const next = prev === 0 ? 1 : 0
        const nextIdx = (Math.max(aIdx, bIdx) + 1) % urls.length
        if (next === 0) setAIdx(nextIdx)
        else setBIdx(nextIdx)
        return next
      })
    }, interval)
    return () => clearInterval(id)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [urls.join("|"), interval])

  const layerStyle = (idx: number, isActive: boolean): React.CSSProperties => ({
    backgroundImage: `url("${urls[idx]}")`,
    backgroundSize: "cover",
    backgroundPosition: "center",
    opacity: isActive ? 1 : 0,
    transition: `opacity ${transition}ms cubic-bezier(0.22,1,0.36,1)`,
  })

  return (
    <div
      className="relative overflow-hidden rounded-2xl px-6 py-8"
      style={{
        backgroundImage: `linear-gradient(135deg, ${cfg.hero.gradient_from}, ${cfg.hero.gradient_via}, ${cfg.hero.gradient_to})`,
        backgroundSize: "cover",
        backgroundPosition: "center",
      }}
    >
      {urls.length > 0 ? (
        <>
          <div
            aria-hidden
            className="pointer-events-none absolute inset-0"
            style={layerStyle(aIdx, active === 0)}
          />
          <div
            aria-hidden
            className="pointer-events-none absolute inset-0"
            style={layerStyle(bIdx, active === 1)}
          />
        </>
      ) : null}
      <div
        aria-hidden
        className="pointer-events-none absolute -right-12 -top-12 size-44 rounded-full blur-2xl"
        style={{
          backgroundColor: `color-mix(in oklab, ${cfg.hero.blob_a} 15%, transparent)`,
        }}
      />
      <div
        aria-hidden
        className="pointer-events-none absolute -bottom-16 -left-10 size-44 rounded-full blur-2xl"
        style={{
          backgroundColor: `color-mix(in oklab, ${cfg.hero.blob_b} 12%, transparent)`,
        }}
      />
      <div className="relative flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <span
            className="inline-flex w-fit items-center gap-1.5 rounded-full bg-background/70 px-2.5 py-1 text-[11px] font-medium backdrop-blur-sm"
            style={{ color: cfg.primary }}
          >
            <SparklesIcon className="size-3" aria-hidden />
            全局背景预览
          </span>
          {urls.length > 1 ? (
            <span className="inline-flex items-center gap-1 rounded-full bg-background/60 px-2 py-0.5 text-[10px] font-medium tabular-nums text-foreground/80 backdrop-blur-sm">
              <PlayIcon className="size-2.5" aria-hidden />
              {(active === 0 ? aIdx : bIdx) + 1} / {urls.length}
            </span>
          ) : null}
        </div>
        <h2 className="max-w-md text-2xl font-semibold tracking-tight text-foreground">
          欢迎来到 <span style={{ color: cfg.primary }}>PointShop</span>
        </h2>
        <p className="max-w-md text-xs text-muted-foreground">
          实时预览：调整任意配置即时反映效果。保存后访问首页 / 即可看到最终成品。
        </p>
        <div>
          <span
            className="inline-flex h-9 items-center gap-1.5 rounded-full px-4 text-xs font-medium text-white shadow-md"
            style={{
              backgroundColor: cfg.primary,
              boxShadow: `0 6px 18px -8px color-mix(in oklab, ${cfg.primary} 60%, transparent)`,
            }}
          >
            进入商城
          </span>
        </div>
      </div>
    </div>
  )
}

export default function SystemAppearancePage() {
  const cfgQuery = useQuery({
    queryKey: queryKeys.settings.appearance(),
    queryFn: systemSettingApi.getAppearance,
  })

  if (cfgQuery.isPending) {
    return (
      <div className="mx-auto flex max-w-3xl flex-col gap-4 p-6">
        <Skeleton className="h-7 w-56" />
        <Skeleton className="h-40 w-full rounded-2xl" />
        <Skeleton className="h-72 w-full rounded-2xl" />
      </div>
    )
  }
  if (!cfgQuery.data) {
    return <div className="p-6 text-sm text-destructive">加载失败</div>
  }
  return <Editor initial={cfgQuery.data} />
}

function Editor({ initial }: { initial: AppearanceSettings }) {
  const qc = useQueryClient()
  const [cfg, setCfg] = React.useState<AppearanceSettings>(initial)
  React.useEffect(() => setCfg(initial), [initial])

  const allHexValid =
    HEX_RE.test(cfg.primary) &&
    HEX_RE.test(cfg.primary_hover) &&
    HEX_RE.test(cfg.hero.gradient_from) &&
    HEX_RE.test(cfg.hero.gradient_via) &&
    HEX_RE.test(cfg.hero.gradient_to) &&
    HEX_RE.test(cfg.hero.blob_a) &&
    HEX_RE.test(cfg.hero.blob_b)

  const dirty = JSON.stringify(cfg) !== JSON.stringify(initial)

  const saveMut = useMutation({
    mutationFn: (next: AppearanceSettings) =>
      systemSettingApi.putAppearance(next),
    onSuccess: () => {
      toast.success("已保存，前台外观将在数秒内自动刷新")
      qc.invalidateQueries({ queryKey: queryKeys.settings.appearance() })
      qc.invalidateQueries({ queryKey: queryKeys.settings.publicAppearance() })
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  const onReset = () => {
    setCfg(APPEARANCE_DEFAULT)
  }

  const setHero = (patch: Partial<AppearanceSettings["hero"]>) =>
    setCfg((s) => ({ ...s, hero: { ...s.hero, ...patch } }))

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-6">
      <style>{`
        @keyframes bg-image-row-in {
          from { opacity: 0; transform: translateY(4px); }
          to   { opacity: 1; transform: translateY(0); }
        }
        .bg-image-row { animation: bg-image-row-in 260ms cubic-bezier(0.22,1,0.36,1) both; }
        @media (prefers-reduced-motion: reduce) {
          .bg-image-row { animation: none !important; }
        }
      `}</style>
      <header>
        <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight">
          <PaletteIcon className="size-5 text-primary" />
          外观设置
        </h1>
        <p className="mt-1 text-sm text-muted-foreground">
          配置首页 Hero 的渐变 / 背景图、装饰光斑颜色，以及全站可消费的主品牌色。修改保存后访客访问的首页将平滑过渡到新外观。
        </p>
      </header>

      <Card className="p-6">
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-sm font-semibold tracking-tight">实时预览</h2>
          <span className="text-[11px] text-muted-foreground">
            预览根据当前未保存的设置实时渲染
          </span>
        </div>
        <HeroPreview cfg={cfg} />
      </Card>

      <Card className="p-6">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold tracking-tight">
          品牌主色
          <span className="text-[11px] font-normal text-muted-foreground">
            首页 Hero 文字 / CTA 按钮 / 直播中徽章 / "逛商城"卡片
          </span>
        </h2>
        <FieldGroup>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <ColorField
              label="主色"
              hint="按钮、强调文字、徽章"
              value={cfg.primary}
              onChange={(v) => setCfg((s) => ({ ...s, primary: v }))}
            />
            <ColorField
              label="主色（悬停 / 加深）"
              hint="按钮 hover 态、加深辅助态"
              value={cfg.primary_hover}
              onChange={(v) => setCfg((s) => ({ ...s, primary_hover: v }))}
            />
          </div>
        </FieldGroup>
      </Card>

      <Card className="p-6">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold tracking-tight">
          Hero 背景
          <span className="text-[11px] font-normal text-muted-foreground">
            纯色 / 渐变 或上传一张铺满的图片
          </span>
        </h2>
        <Tabs
          value={cfg.hero.mode}
          onValueChange={(v) =>
            setHero({ mode: v === "image" ? "image" : "gradient" })
          }
        >
          <TabsList>
            <TabsTrigger value="gradient">
              <PaletteIcon className="size-3.5" />
              渐变 / 纯色
            </TabsTrigger>
            <TabsTrigger value="image">
              <ImageIcon className="size-3.5" />
              背景图
            </TabsTrigger>
          </TabsList>
          <TabsContent value="gradient" className="pt-4">
            <FieldGroup>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                <ColorField
                  label="起始色"
                  value={cfg.hero.gradient_from}
                  onChange={(v) => setHero({ gradient_from: v })}
                />
                <ColorField
                  label="中间色"
                  hint="想要纯色时，三个值填同一个"
                  value={cfg.hero.gradient_via}
                  onChange={(v) => setHero({ gradient_via: v })}
                />
                <ColorField
                  label="结束色"
                  value={cfg.hero.gradient_to}
                  onChange={(v) => setHero({ gradient_to: v })}
                />
              </div>
            </FieldGroup>
          </TabsContent>
          <TabsContent value="image" className="pt-4">
            <FieldGroup>
              <BackgroundImageList
                urls={cfg.hero.image_urls ?? []}
                onChange={(next) =>
                  setHero({
                    image_urls: next,
                    image_url: next[0] ?? "",
                  })
                }
              />
              <CarouselTimingFields
                interval={cfg.hero.carousel_interval_ms || 6000}
                transition={cfg.hero.carousel_transition_ms || 1200}
                disabled={(cfg.hero.image_urls ?? []).length < 2}
                onChange={(patch) => setHero(patch)}
              />
            </FieldGroup>
          </TabsContent>
        </Tabs>
      </Card>

      <GlassCard
        cfg={cfg}
        onChange={(g) => setCfg((s) => ({ ...s, glass: g }))}
      />

      <Card className="p-6">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold tracking-tight">
          <UserIcon className="size-4 text-foreground/70" />
          身份信息
          <span className="text-[11px] font-normal text-muted-foreground">
            前台介绍页 / 登录页品牌名
          </span>
        </h2>
        <FieldGroup>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Field className="sm:col-span-2">
              <FieldLabel>站长名称</FieldLabel>
              <Input
                value={cfg.profile?.anchor_name ?? ""}
                onChange={(e) =>
                  setCfg((s) => ({
                    ...s,
                    profile: {
                      ...(s.profile ?? { bili_uid: "", room_id: "", fans_group_url: "", anchor_name: "" }),
                      anchor_name: e.target.value,
                    },
                  }))
                }
                placeholder="例如：霂淞 Musoon"
              />
              <FieldDescription>
                前台介绍页 Navbar 左侧显示的站长名称，留空时不显示。
              </FieldDescription>
            </Field>
          </div>
        </FieldGroup>
      </Card>

      {/* 商城商品陈列方式：分类分段 vs 全部瀑布流 */}
      <Card className="p-6">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold tracking-tight">
          <StoreIcon className="size-4 text-foreground/70" />
          商城布局
          <span className="text-[11px] font-normal text-muted-foreground">
            /mall 大厅页商品的陈列方式
          </span>
        </h2>
        <MallLayoutPicker
          value={cfg.mall?.layout ?? "by-category"}
          onChange={(v) =>
            setCfg((s) => ({ ...s, mall: { ...(s.mall ?? { layout: "by-category" }), layout: v } }))
          }
        />
      </Card>

      <Card className="p-6">
        <h2 className="mb-4 flex items-center gap-2 text-sm font-semibold tracking-tight">
          装饰光斑
          <span className="text-[11px] font-normal text-muted-foreground">
            Hero 区右上 / 左下两个虚化光晕
          </span>
        </h2>
        <FieldGroup>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <ColorField
              label="光斑 A（右上）"
              value={cfg.hero.blob_a}
              onChange={(v) => setHero({ blob_a: v })}
            />
            <ColorField
              label="光斑 B（左下）"
              value={cfg.hero.blob_b}
              onChange={(v) => setHero({ blob_b: v })}
            />
          </div>
        </FieldGroup>
      </Card>

      <div className="sticky bottom-2 z-10 flex items-center justify-between gap-2 rounded-2xl border bg-background/85 p-3 shadow-lg backdrop-blur">
        <Button type="button" variant="ghost" onClick={onReset}>
          <RotateCcwIcon className="size-4" />
          恢复默认（红色）
        </Button>
        <div className="flex items-center gap-2">
          {!allHexValid ? (
            <span className="text-xs text-destructive">
              存在非法色值，请先修正
            </span>
          ) : !dirty ? (
            <span className="text-xs text-muted-foreground">无未保存的更改</span>
          ) : null}
          <Button
            type="button"
            disabled={!dirty || !allHexValid || saveMut.isPending}
            onClick={() => saveMut.mutate(cfg)}
          >
            <SaveIcon className="size-4" />
            {saveMut.isPending ? "保存中…" : "保存"}
          </Button>
        </div>
      </div>
    </div>
  )
}

// ────────────────────────────────────────────────────────────────────────
// 毛玻璃外观（开关 + 强度 + 表面不透明度 + 饱和度 + 实时预览）
// ────────────────────────────────────────────────────────────────────────

function GlassCard({
  cfg,
  onChange,
}: {
  cfg: AppearanceSettings
  onChange: (next: AppearanceSettings["glass"]) => void
}) {
  const g = cfg.glass
  const set = (patch: Partial<AppearanceSettings["glass"]>) =>
    onChange({ ...g, ...patch })
  const disabled = !g.enabled
  return (
    <Card className="p-6">
      <div className="mb-3 flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-sm font-semibold tracking-tight">
            <LayersIcon className="size-4 text-foreground/70" />
            毛玻璃外观
          </h2>
          <p className="mt-1 max-w-2xl text-xs text-muted-foreground">
            开启后所有"玻璃面"（公共圆角面板、抽屉 / 弹层）共用一套 backdrop-blur 强度与底色不透明度；
            关闭则全部退化为实色，零回归。
          </p>
        </div>
        <label className="inline-flex cursor-pointer select-none items-center gap-2 rounded-full bg-muted/40 px-3 py-1.5 text-xs">
          <input
            type="checkbox"
            checked={g.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
            className="size-4 accent-[var(--brand-primary)]"
          />
          <span className="font-medium">{g.enabled ? "已启用" : "已关闭"}</span>
        </label>
      </div>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(280px,360px)]">
        <FieldGroup>
          <SliderField
            label="模糊强度"
            unit="px"
            value={g.blur}
            min={0}
            max={40}
            step={1}
            disabled={disabled}
            hint="推荐 6 ~ 18；过高会增加 GPU 合成成本，请谨慎。"
            onChange={(v) => set({ blur: v })}
          />
          <SliderField
            label="表面不透明度"
            unit="%"
            value={Math.round(g.opacity * 100)}
            min={30}
            max={100}
            step={1}
            disabled={disabled}
            hint="数值越低越透；建议 50 ~ 80 之间，过低会让正文不可读。"
            onChange={(v) => set({ opacity: Math.max(0.3, Math.min(1, v / 100)) })}
          />
          <SliderField
            label="饱和度"
            unit="%"
            value={g.saturate}
            min={100}
            max={200}
            step={5}
            disabled={disabled}
            hint="高级项：越高，玻璃后面的色彩越鲜活；100% 等同关闭。"
            onChange={(v) => set({ saturate: v })}
          />
        </FieldGroup>

        <GlassPreview cfg={cfg} />
      </div>
    </Card>
  )
}

function SliderField({
  label,
  unit,
  value,
  min,
  max,
  step,
  disabled,
  hint,
  onChange,
}: {
  label: string
  unit: string
  value: number
  min: number
  max: number
  step: number
  disabled?: boolean
  hint?: string
  onChange: (v: number) => void
}) {
  return (
    <Field>
      <div className="flex items-center justify-between gap-3">
        <FieldLabel>{label}</FieldLabel>
        <span
          className={
            "tabular-nums font-mono text-xs " +
            (disabled ? "text-muted-foreground/60" : "text-foreground")
          }
        >
          {value}
          {unit}
        </span>
      </div>
      <input
        type="range"
        min={min}
        max={max}
        step={step}
        value={value}
        disabled={disabled}
        onChange={(e) => onChange(Number(e.target.value) || 0)}
        aria-label={label}
        // 触控高度 ~44px：通过 py-3 让 hit area 达标，同时保留细 track 视觉
        className={
          "h-2 w-full cursor-pointer appearance-none rounded-full bg-muted accent-[var(--brand-primary)] py-3 transition-opacity " +
          (disabled ? "opacity-50 cursor-not-allowed" : "opacity-100")
        }
      />
      {hint ? <FieldDescription>{hint}</FieldDescription> : null}
    </Field>
  )
}

function GlassPreview({ cfg }: { cfg: AppearanceSettings }) {
  const heroBg =
    cfg.hero.mode === "image" && cfg.hero.image_url
      ? `url("${resolveFileUrl(cfg.hero.image_url)}")`
      : `linear-gradient(135deg, ${cfg.hero.gradient_from}, ${cfg.hero.gradient_via}, ${cfg.hero.gradient_to})`
  // 直接以本地 cfg 在 inline style 上消费 var，不依赖全局 <html>，
  // 这样后台拖滑杆即可预览，不影响真实站点
  const glassStyle: React.CSSProperties = {
    backdropFilter: cfg.glass.enabled
      ? `blur(${cfg.glass.blur}px) saturate(${cfg.glass.saturate}%)`
      : "none",
    WebkitBackdropFilter: cfg.glass.enabled
      ? `blur(${cfg.glass.blur}px) saturate(${cfg.glass.saturate}%)`
      : "none",
    backgroundColor: cfg.glass.enabled
      ? `color-mix(in srgb, var(--background) ${(cfg.glass.opacity * 100).toFixed(0)}%, transparent)`
      : "var(--background)",
    transition:
      "backdrop-filter 280ms cubic-bezier(0.22,1,0.36,1)," +
      "-webkit-backdrop-filter 280ms cubic-bezier(0.22,1,0.36,1)," +
      "background-color 280ms cubic-bezier(0.22,1,0.36,1)",
  }
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <span className="flex items-center gap-1.5 text-xs font-medium text-foreground/80">
          <SparklesIcon className="size-3.5" />
          实时预览
        </span>
        <span className="text-[11px] text-muted-foreground">
          拖动滑杆即时反映
        </span>
      </div>
      <div
        className="relative aspect-[12/7] overflow-hidden rounded-2xl ring-1 ring-border"
        style={{
          backgroundImage: heroBg,
          backgroundSize: "cover",
          backgroundPosition: "center",
        }}
      >
        {/* 装饰圆斑，给毛玻璃透出更明显的色彩层次 */}
        <div
          aria-hidden
          className="pointer-events-none absolute -right-10 -top-10 size-40 rounded-full blur-2xl"
          style={{
            backgroundColor: `color-mix(in oklab, ${cfg.hero.blob_a} 35%, transparent)`,
          }}
        />
        <div
          aria-hidden
          className="pointer-events-none absolute -bottom-12 -left-8 size-44 rounded-full blur-2xl"
          style={{
            backgroundColor: `color-mix(in oklab, ${cfg.hero.blob_b} 30%, transparent)`,
          }}
        />
        {/* 玻璃卡片样张 */}
        <div
          className="absolute left-4 top-4 right-4 rounded-xl px-4 py-3 shadow-lg ring-1 ring-black/5"
          style={glassStyle}
        >
          <div className="text-xs font-medium text-foreground">公共面板</div>
          <div className="mt-0.5 text-[11px] text-muted-foreground">
            blur {cfg.glass.blur}px · 不透明 {Math.round(cfg.glass.opacity * 100)}%
          </div>
        </div>
        <div
          className="absolute bottom-4 right-4 w-40 rounded-xl px-3 py-2 shadow-lg ring-1 ring-black/5"
          style={glassStyle}
        >
          <div className="text-[11px] font-medium text-foreground">弹层 / 抽屉</div>
        </div>
      </div>
    </div>
  )
}

// ────────────────────────────────────────────────────────────────────────
// 全局背景图集：上传 + 排序 + 删除（顺序即轮播顺序）
// 设计要点（make-interfaces-feel-better / transitions-dev）：
//   - 每张图自带 Stagger 入场（按 index 计算 delay），删除时 height 与 opacity 联动收起
//   - 缩略图 hover 微抬升 + 轻投影；按钮 hit area ≥ 36×36
//   - 上下移动按钮在两端时变灰禁用，避免无效点击
// ────────────────────────────────────────────────────────────────────────

function BackgroundImageList({
  urls,
  onChange,
}: {
  urls: string[]
  onChange: (next: string[]) => void
}) {
  const move = (idx: number, dir: -1 | 1) => {
    const j = idx + dir
    if (j < 0 || j >= urls.length) return
    const next = urls.slice()
    ;[next[idx], next[j]] = [next[j], next[idx]]
    onChange(next)
  }
  const remove = (idx: number) => {
    onChange(urls.filter((_, i) => i !== idx))
  }
  const append = (url: string) => {
    if (!url) return
    onChange([...urls, url])
  }

  return (
    <Field>
      <div className="flex items-center justify-between gap-2">
        <FieldLabel className="flex items-center gap-1.5">
          <ImagesIcon className="size-3.5" />
          全局背景图集
        </FieldLabel>
        <span className="text-[11px] tabular-nums text-muted-foreground">
          {urls.length} 张
        </span>
      </div>
      <FieldDescription>
        顺序即轮播顺序。可上传多张，前台首页与商城/用户页将共用同一份背景并按下方时长自动轮播。
        建议尺寸 1600×900 或更宽，单张 ≤ 5MB；不传则继续使用渐变 fallback。
      </FieldDescription>

      {/* 已有图列表：缩略图 + 顺序徽章 + 上下移 / 删除 */}
      {urls.length > 0 ? (
        <ul className="flex flex-col gap-2">
          {urls.map((url, idx) => (
            <BackgroundImageRow
              key={`${url}-${idx}`}
              url={url}
              idx={idx}
              total={urls.length}
              onUp={() => move(idx, -1)}
              onDown={() => move(idx, 1)}
              onRemove={() => remove(idx)}
            />
          ))}
        </ul>
      ) : (
        <div className="rounded-2xl border border-dashed bg-muted/30 px-4 py-6 text-center text-xs text-muted-foreground">
          还没有图片。在下方上传第一张吧。
        </div>
      )}

      {/* 添加新图：复用 FileUploaderUrl，上传完成后自动 append + reset */}
      <AppendImageUploader onPicked={append} />
    </Field>
  )
}

function BackgroundImageRow({
  url,
  idx,
  total,
  onUp,
  onDown,
  onRemove,
}: {
  url: string
  idx: number
  total: number
  onUp: () => void
  onDown: () => void
  onRemove: () => void
}) {
  const resolved = resolveFileUrl(url) || url
  const atTop = idx === 0
  const atBottom = idx === total - 1
  return (
    <li
      className="bg-image-row group flex items-center gap-3 rounded-2xl border bg-background/60 p-2 pr-3 transition-[box-shadow,transform] duration-200 hover:-translate-y-0.5 hover:shadow-[0_6px_18px_-12px_rgba(0,0,0,0.18)]"
      style={{ animationDelay: `${Math.min(idx, 12) * 35}ms` }}
    >
      <div className="relative size-16 shrink-0 overflow-hidden rounded-xl bg-muted ring-1 ring-border">
        <img
          src={resolved}
          alt=""
          loading="lazy"
          decoding="async"
          className="size-full object-cover"
        />
        <span className="absolute left-1 top-1 inline-flex h-5 min-w-[20px] items-center justify-center rounded-full bg-background/85 px-1.5 text-[10px] font-semibold tabular-nums text-foreground shadow-sm">
          {idx + 1}
        </span>
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate font-mono text-[11px] text-muted-foreground">
          {url}
        </span>
        <span className="text-[11px] text-muted-foreground/70">
          {atTop ? "首图（首屏即时显示）" : `第 ${idx + 1} 张`}
        </span>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <button
          type="button"
          onClick={onUp}
          disabled={atTop}
          aria-label="上移"
          className="inline-flex size-9 items-center justify-center rounded-full text-foreground transition-[background-color,scale] duration-150 hover:bg-muted/80 active:scale-[0.96] disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
        >
          <ArrowUpIcon className="size-4" />
        </button>
        <button
          type="button"
          onClick={onDown}
          disabled={atBottom}
          aria-label="下移"
          className="inline-flex size-9 items-center justify-center rounded-full text-foreground transition-[background-color,scale] duration-150 hover:bg-muted/80 active:scale-[0.96] disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
        >
          <ArrowDownIcon className="size-4" />
        </button>
        <button
          type="button"
          onClick={onRemove}
          aria-label="删除该背景图"
          className="inline-flex size-9 items-center justify-center rounded-full text-destructive transition-[background-color,scale] duration-150 hover:bg-destructive/10 active:scale-[0.96]"
        >
          <Trash2Icon className="size-4" />
        </button>
      </div>
    </li>
  )
}

// 上传完一张就自动 append 进图集，然后 reset 自身让 uploader 进入"等待下一次上传"状态。
// 用 key 强制 unmount/remount 来重置 FileUploaderUrl 内部状态，简单可靠。
function AppendImageUploader({ onPicked }: { onPicked: (url: string) => void }) {
  const [k, setK] = React.useState(0)
  return (
    <div className="flex flex-col gap-2 rounded-2xl border border-dashed bg-muted/20 p-3">
      <span className="flex items-center gap-1.5 text-[11px] font-medium text-foreground/70">
        <PlusIcon className="size-3.5" />
        添加新背景图
      </span>
      <FileUploaderUrl
        key={k}
        scene="appearance"
        mode="image"
        value=""
        onChange={(url) => {
          if (url) {
            onPicked(url)
            setK((x) => x + 1)
          }
        }}
      />
    </div>
  )
}

function CarouselTimingFields({
  interval,
  transition,
  disabled,
  onChange,
}: {
  interval: number
  transition: number
  disabled?: boolean
  onChange: (patch: Partial<AppearanceSettings["hero"]>) => void
}) {
  return (
    <div className="rounded-2xl border bg-muted/20 p-4">
      <div className="mb-2 flex items-center gap-1.5 text-[11px] font-medium text-foreground/70">
        <TimerIcon className="size-3.5" />
        轮播节奏
        {disabled ? (
          <span className="ml-1 rounded-full bg-muted px-2 py-0.5 text-[10px] font-normal text-muted-foreground">
            不足 2 张时不会轮播
          </span>
        ) : null}
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <SliderField
          label="停留时长"
          unit="s"
          value={Math.round(interval / 1000)}
          min={2}
          max={30}
          step={1}
          disabled={disabled}
          hint="单张图保持显示的秒数，建议 4 ~ 10 秒。"
          onChange={(v) =>
            onChange({ carousel_interval_ms: Math.max(1500, v * 1000) })
          }
        />
        <SliderField
          label="交叉淡入淡出"
          unit="ms"
          value={transition}
          min={200}
          max={3000}
          step={50}
          disabled={disabled}
          hint="两张图切换时的过渡毫秒数；过短显得突兀，过长则看不清。"
          onChange={(v) => onChange({ carousel_transition_ms: v })}
        />
      </div>
    </div>
  )
}

/**
 * MallLayoutPicker —— 商城布局二选一分段控件 + ASCII 缩略预览。
 *
 * 设计：左右两块同尺寸卡，每块自带极小化的"线框预览"——
 *   - 分类分段：标题条 + 等高方格阵列，隐喻"分组的 grid"
 *   - 瀑布流  ：高低不一的 3 列方格，隐喻"自由排列"
 * 选中态由 `aria-checked` 驱动：实色边框 + ring + 内部 indicator dot；
 * transitions-dev 风格的 200ms 渐入；按下时 active:scale-[0.98] 触感。
 */
function MallLayoutPicker({
  value,
  onChange,
}: {
  value: "by-category" | "waterfall"
  onChange: (v: "by-category" | "waterfall") => void
}) {
  const opts: Array<{
    v: "by-category" | "waterfall"
    title: string
    desc: string
    preview: React.ReactNode
  }> = [
    {
      v: "by-category",
      title: "按分类分段",
      desc: "每个分类一个标题 + 等距网格（当前默认）",
      preview: (
        <div className="grid h-full w-full grid-rows-[auto_1fr] gap-1.5">
          <div className="flex items-center justify-between px-1">
            <div className="h-1.5 w-12 rounded-full bg-foreground/30" />
            <div className="h-1 w-6 rounded-full bg-foreground/15" />
          </div>
          <div className="grid grid-cols-3 gap-1">
            {Array.from({ length: 6 }).map((_, i) => (
              <div key={i} className="rounded-sm bg-foreground/10" />
            ))}
          </div>
        </div>
      ),
    },
    {
      v: "waterfall",
      title: "瀑布流",
      desc: "全部商品打通，封面宽度固定、高度按原图等比缩放",
      preview: (
        <div className="grid h-full w-full grid-cols-3 gap-1">
          <div className="flex flex-col gap-1">
            <div className="h-6 rounded-sm bg-foreground/15" />
            <div className="h-3 rounded-sm bg-foreground/10" />
            <div className="h-4 rounded-sm bg-foreground/10" />
          </div>
          <div className="flex flex-col gap-1">
            <div className="h-3 rounded-sm bg-foreground/15" />
            <div className="h-5 rounded-sm bg-foreground/10" />
            <div className="h-4 rounded-sm bg-foreground/10" />
          </div>
          <div className="flex flex-col gap-1">
            <div className="h-4 rounded-sm bg-foreground/15" />
            <div className="h-3 rounded-sm bg-foreground/10" />
            <div className="h-5 rounded-sm bg-foreground/10" />
          </div>
        </div>
      ),
    },
  ]
  return (
    <div role="radiogroup" aria-label="商城布局" className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      {opts.map((opt) => {
        const checked = value === opt.v
        return (
          <button
            type="button"
            key={opt.v}
            role="radio"
            aria-checked={checked}
            onClick={() => onChange(opt.v)}
            className={cn(
              "group relative flex flex-col gap-3 overflow-hidden rounded-2xl p-3 text-left",
              "transition-[background-color,box-shadow,scale] duration-200 active:scale-[0.98]",
              checked
                ? "bg-primary/[0.08] ring-2 ring-primary"
                : "bg-muted/40 ring-1 ring-foreground/5 hover:bg-muted",
            )}
          >
            {/* 缩略预览区 */}
            <div className="aspect-[3/2] w-full rounded-lg bg-background p-2">
              {opt.preview}
            </div>
            <div className="flex items-baseline justify-between gap-2 px-1">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5 text-sm font-medium">
                  {opt.title}
                  {checked && (
                    <span className="relative inline-flex size-1.5">
                      <span className="absolute inset-0 animate-ping rounded-full bg-primary opacity-60" />
                      <span className="relative inline-block size-1.5 rounded-full bg-primary" />
                    </span>
                  )}
                </div>
                <p className="mt-0.5 text-[11px] text-pretty text-muted-foreground">
                  {opt.desc}
                </p>
              </div>
            </div>
          </button>
        )
      })}
    </div>
  )
}
