import * as React from "react"
import { AnimatePresence, motion } from "motion/react"
import {
  AlignLeftIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  CalendarIcon,
  CheckSquareIcon,
  ChevronRightIcon,
  CircleDotIcon,
  ClockIcon,
  FileTextIcon,
  FilesIcon,
  HashIcon,
  ImageIcon,
  LinkIcon,
  ListIcon,
  MailIcon,
  MinusIcon,
  PaperclipIcon,
  PhoneIcon,
  PlusIcon,
  SlidersHorizontalIcon,
  StarIcon,
  Trash2Icon,
  TypeIcon,
  type LucideIcon,
} from "lucide-react"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Badge } from "~/components/ui/badge"
import { Card } from "~/components/ui/card"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "~/components/ui/popover"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { RichTextEditor } from "~/components/rich-text-editor"
import {
  isDisplayOnly,
  usesOptions,
  type FormField,
  type FormFieldConfig,
  type FormFieldOption,
  type FormFieldType,
} from "~/lib/api/form-schema"
import { cn } from "~/lib/utils"

// 问卷富文本图片 / 附件走独立文件场景（水印、可见性后台独立配置）。
const QN_IMAGE_SCENE = "questionnaire-image"
const QN_ATTACH_SCENE = "questionnaire-attachment"

type FieldTypeMeta = {
  value: FormFieldType
  label: string
  hint: string
  icon: LucideIcon
}

export const FIELD_TYPE_GROUPS: { group: string; items: FieldTypeMeta[] }[] = [
  {
    group: "文本输入",
    items: [
      { value: "text", label: "单行文本", hint: "短文本", icon: TypeIcon },
      { value: "textarea", label: "多行文本", hint: "长文本", icon: AlignLeftIcon },
      { value: "number", label: "数字", hint: "范围/步进", icon: HashIcon },
      { value: "email", label: "邮箱", hint: "格式校验", icon: MailIcon },
      { value: "phone", label: "手机号", hint: "格式校验", icon: PhoneIcon },
      { value: "url", label: "链接", hint: "http/https", icon: LinkIcon },
    ],
  },
  {
    group: "选择",
    items: [
      { value: "radio", label: "单选", hint: "选项", icon: CircleDotIcon },
      { value: "checkbox", label: "多选", hint: "选项", icon: CheckSquareIcon },
      { value: "select", label: "下拉选择", hint: "选项", icon: ListIcon },
    ],
  },
  {
    group: "高级输入",
    items: [
      { value: "date", label: "日期", hint: "年月日", icon: CalendarIcon },
      { value: "datetime", label: "日期时间", hint: "含时分", icon: ClockIcon },
      { value: "rating", label: "星级评分", hint: "打分", icon: StarIcon },
      { value: "slider", label: "滑块", hint: "区间取值", icon: SlidersHorizontalIcon },
    ],
  },
  {
    group: "文件",
    items: [
      { value: "file", label: "单文件", hint: "上传一个", icon: PaperclipIcon },
      { value: "multifile", label: "多文件", hint: "上传多个", icon: FilesIcon },
    ],
  },
  {
    group: "展示排版",
    items: [
      { value: "section", label: "富文本说明", hint: "图文/附件", icon: FileTextIcon },
      { value: "divider", label: "分割线", hint: "视觉分隔", icon: MinusIcon },
    ],
  },
]

const FIELD_TYPE_META: Record<string, FieldTypeMeta> = Object.fromEntries(
  FIELD_TYPE_GROUPS.flatMap((g) => g.items).map((m) => [m.value, m]),
)

export function fieldTypeMeta(t: FormFieldType): FieldTypeMeta {
  return (
    FIELD_TYPE_META[t] ?? {
      value: t,
      label: t,
      hint: "",
      icon: TypeIcon,
    }
  )
}

export function genCode(): string {
  return "f_" + Math.random().toString(36).slice(2, 8)
}

export function emptyField(type: FormFieldType, sortOrder: number): FormField {
  const f: FormField = {
    code: genCode(),
    label: "",
    type,
    is_required: false,
    sort_order: sortOrder,
    options: [],
    config: {},
  }
  if (usesOptions(type)) {
    f.options = [
      { value: "opt_1", label: "选项 1" },
      { value: "opt_2", label: "选项 2" },
    ]
  }
  if (type === "rating") f.config = { ratingMax: 5, ratingIcon: "star" }
  if (type === "slider") f.config = { min: 0, max: 100, step: 1 }
  if (type === "divider") f.label = "分割线"
  return f
}

/** 从模板导入时：为字段生成新 code、清除主键、重排序。 */
export function withFreshCodes(fields: FormField[], startSort: number): FormField[] {
  return fields.map((f, i) => ({
    ...f,
    id: undefined,
    schema_id: undefined,
    code: genCode(),
    sort_order: startSort + i,
  }))
}

// ============ 主构建器 ============

export function QuestionnaireBuilder({
  fields,
  onChange,
  className,
}: {
  fields: FormField[]
  onChange: (next: FormField[]) => void
  className?: string
}) {
  const update = (i: number, patch: Partial<FormField>) =>
    onChange(fields.map((f, idx) => (idx === i ? { ...f, ...patch } : f)))

  const remove = (i: number) =>
    onChange(
      fields.filter((_, idx) => idx !== i).map((f, idx) => ({ ...f, sort_order: idx + 1 })),
    )

  const move = (i: number, dir: -1 | 1) => {
    const next = [...fields]
    const j = i + dir
    if (j < 0 || j >= next.length) return
    ;[next[i], next[j]] = [next[j]!, next[i]!]
    onChange(next.map((f, idx) => ({ ...f, sort_order: idx + 1 })))
  }

  const add = (type: FormFieldType) =>
    onChange([...fields, emptyField(type, fields.length + 1)])

  return (
    <div className={cn("flex flex-col gap-2", className)}>
      <AnimatePresence initial={false}>
        {fields.map((f, i) => (
          <motion.div
            key={f.code}
            layout
            initial={{ opacity: 0, y: -6 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: 6 }}
            transition={{ type: "spring", duration: 0.3, bounce: 0 }}
          >
            <FieldCard
              field={f}
              indexLabel={i + 1}
              isFirst={i === 0}
              isLast={i === fields.length - 1}
              onChange={(patch) => update(i, patch)}
              onRemove={() => remove(i)}
              onUp={() => move(i, -1)}
              onDown={() => move(i, 1)}
            />
          </motion.div>
        ))}
      </AnimatePresence>

      <AddFieldButton onAdd={add} empty={fields.length === 0} />
    </div>
  )
}

function AddFieldButton({
  onAdd,
  empty,
}: {
  onAdd: (t: FormFieldType) => void
  empty: boolean
}) {
  const [open, setOpen] = React.useState(false)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          size="sm"
          variant={empty ? "default" : "outline"}
          className={cn("w-fit", empty && "mx-auto")}
        >
          <PlusIcon /> 添加题目
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-[320px] p-2">
        <div className="flex max-h-[380px] flex-col gap-2 overflow-y-auto">
          {FIELD_TYPE_GROUPS.map((g) => (
            <div key={g.group}>
              <div className="px-1 pb-1 text-[10px] font-medium uppercase tracking-wider text-muted-foreground">
                {g.group}
              </div>
              <div className="grid grid-cols-2 gap-1">
                {g.items.map((it) => {
                  const Icon = it.icon
                  return (
                    <button
                      key={it.value}
                      type="button"
                      onClick={() => {
                        onAdd(it.value)
                        setOpen(false)
                      }}
                      className="flex items-center gap-2 rounded-lg border border-transparent px-2 py-1.5 text-left transition-colors hover:border-border hover:bg-muted/50 active:scale-[0.98]"
                    >
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-muted text-foreground/70 [&_svg]:size-3.5">
                        <Icon />
                      </span>
                      <span className="flex min-w-0 flex-col">
                        <span className="truncate text-xs font-medium tracking-tight">
                          {it.label}
                        </span>
                        <span className="truncate text-[10px] text-muted-foreground">
                          {it.hint}
                        </span>
                      </span>
                    </button>
                  )
                })}
              </div>
            </div>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  )
}

function FieldCard({
  field,
  indexLabel,
  isFirst,
  isLast,
  onChange,
  onRemove,
  onUp,
  onDown,
}: {
  field: FormField
  indexLabel: number
  isFirst: boolean
  isLast: boolean
  onChange: (patch: Partial<FormField>) => void
  onRemove: () => void
  onUp: () => void
  onDown: () => void
}) {
  const meta = fieldTypeMeta(field.type)
  const Icon = meta.icon
  const display = isDisplayOnly(field.type)
  const optionType = usesOptions(field.type)
  const [advancedOpen, setAdvancedOpen] = React.useState(false)

  return (
    <Card className="px-3 py-2.5 ring-1 ring-black/[0.04]">
      {/* 头部 */}
      <div className="flex items-center gap-2">
        <span className="flex size-5 items-center justify-center rounded bg-muted text-[10px] tabular-nums text-muted-foreground">
          {indexLabel}
        </span>
        <Badge
          variant="outline"
          className="h-5 gap-1 px-1.5 text-[10px] [&_svg]:size-3"
        >
          <Icon />
          {meta.label}
        </Badge>
        {!display && (
          <label className="ml-1 inline-flex select-none items-center gap-1.5 text-[11px] text-muted-foreground hover:text-foreground">
            <Switch
              checked={field.is_required}
              onCheckedChange={(v) => onChange({ is_required: !!v })}
            />
            {field.is_required ? (
              <span className="text-rose-600">必填</span>
            ) : (
              <span>可选</span>
            )}
          </label>
        )}
        <div className="ml-auto flex items-center gap-0.5">
          <IconBtn label="上移" onClick={onUp} disabled={isFirst}>
            <ArrowUpIcon className="size-3.5" />
          </IconBtn>
          <IconBtn label="下移" onClick={onDown} disabled={isLast}>
            <ArrowDownIcon className="size-3.5" />
          </IconBtn>
          <IconBtn
            label="删除"
            onClick={onRemove}
            className="text-rose-600 hover:bg-rose-50 hover:text-rose-700"
          >
            <Trash2Icon className="size-3.5" />
          </IconBtn>
        </div>
      </div>

      {/* 分割线：无更多配置 */}
      {field.type === "divider" && (
        <p className="mt-2 text-[11px] text-muted-foreground">
          在填写页展示为一条视觉分隔线。
        </p>
      )}

      {/* 富文本说明块 */}
      {field.type === "section" && (
        <div className="mt-2 flex flex-col gap-2">
          <Input
            value={field.label}
            onChange={(e) => onChange({ label: e.target.value })}
            placeholder="小标题（可选）"
            className="h-8 text-sm"
          />
          <RichTextEditor
            value={field.help_rich ?? ""}
            onChange={(html) => onChange({ help_rich: html })}
            placeholder="说明正文：可插入图片、附件（附件可逐个设为可下载/仅预览）…"
            imageScene={QN_IMAGE_SCENE}
            attachmentScene={QN_ATTACH_SCENE}
            minRows={4}
          />
        </div>
      )}

      {/* 收集型题目 */}
      {!display && (
        <>
          <div className="mt-2 grid grid-cols-[1fr_150px] gap-2">
            <Input
              value={field.label}
              onChange={(e) => onChange({ label: e.target.value })}
              placeholder="题目标签，例如：收货人姓名"
              className="h-8 text-sm"
            />
            <TypeSelect
              value={field.type}
              onChange={(v) =>
                onChange({
                  type: v,
                  options: usesOptions(v) ? field.options ?? [] : [],
                })
              }
            />
          </div>

          {optionType && (
            <OptionsEditor
              options={field.options ?? []}
              onChange={(opts) => onChange({ options: opts })}
            />
          )}

          <ConfigEditor field={field} onChange={onChange} />

          {/* 高级：占位/提示/富文本备注 */}
          <button
            type="button"
            onClick={() => setAdvancedOpen((v) => !v)}
            className="mt-2 inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
          >
            <ChevronRightIcon
              className={cn(
                "size-3 transition-transform duration-150",
                advancedOpen && "rotate-90",
              )}
            />
            高级 / 备注
          </button>
          {advancedOpen && (
            <div className="mt-2 flex flex-col gap-2 rounded-md bg-muted/30 px-2.5 py-2">
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <Input
                  value={field.placeholder ?? ""}
                  onChange={(e) => onChange({ placeholder: e.target.value })}
                  placeholder="占位提示（输入框内浅色文字）"
                  className="h-8 text-xs"
                />
                <Input
                  value={field.help_text ?? ""}
                  onChange={(e) => onChange({ help_text: e.target.value })}
                  placeholder="简短提示（纯文本，label 下方）"
                  className="h-8 text-xs"
                />
              </div>
              <div className="flex flex-col gap-1">
                <span className="text-[11px] text-muted-foreground">
                  富文本备注（可插入图片、附件）
                </span>
                <RichTextEditor
                  value={field.help_rich ?? ""}
                  onChange={(html) => onChange({ help_rich: html })}
                  placeholder="补充说明、示例图、参考附件…"
                  imageScene={QN_IMAGE_SCENE}
                  attachmentScene={QN_ATTACH_SCENE}
                  minRows={3}
                />
              </div>
            </div>
          )}
        </>
      )}
    </Card>
  )
}

function TypeSelect({
  value,
  onChange,
}: {
  value: FormFieldType
  onChange: (v: FormFieldType) => void
}) {
  const meta = fieldTypeMeta(value)
  const Icon = meta.icon
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          className="inline-flex h-8 items-center gap-1.5 rounded-md border bg-transparent px-2.5 text-sm transition-colors hover:bg-muted/50 [&_svg]:size-3.5"
        >
          <Icon className="text-muted-foreground" />
          <span className="truncate">{meta.label}</span>
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[300px] p-2">
        <div className="flex max-h-[360px] flex-col gap-2 overflow-y-auto">
          {FIELD_TYPE_GROUPS.map((g) => (
            <div key={g.group}>
              <div className="px-1 pb-1 text-[10px] font-medium uppercase tracking-wider text-muted-foreground">
                {g.group}
              </div>
              <div className="grid grid-cols-2 gap-1">
                {g.items.map((it) => {
                  const ItIcon = it.icon
                  const active = it.value === value
                  return (
                    <button
                      key={it.value}
                      type="button"
                      onClick={() => onChange(it.value)}
                      className={cn(
                        "flex items-center gap-1.5 rounded-md px-2 py-1.5 text-left text-xs transition-colors hover:bg-muted/60 active:scale-[0.98] [&_svg]:size-3.5",
                        active && "bg-foreground text-background hover:bg-foreground",
                      )}
                    >
                      <ItIcon />
                      <span className="truncate">{it.label}</span>
                    </button>
                  )
                })}
              </div>
            </div>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  )
}

// ============ 题型专属配置 ============

function ConfigEditor({
  field,
  onChange,
}: {
  field: FormField
  onChange: (patch: Partial<FormField>) => void
}) {
  const cfg = field.config ?? {}
  const setCfg = (patch: Partial<FormFieldConfig>) =>
    onChange({ config: { ...cfg, ...patch } })

  const numInput = (
    key: keyof FormFieldConfig,
    ph: string,
    extra?: Record<string, unknown>,
  ) => (
    <Input
      type="number"
      value={cfg[key] === undefined ? "" : (cfg[key] as number)}
      onChange={(e) =>
        setCfg({ [key]: e.target.value === "" ? undefined : Number(e.target.value) } as Partial<FormFieldConfig>)
      }
      placeholder={ph}
      className="h-8 text-xs tabular-nums"
      {...extra}
    />
  )

  switch (field.type) {
    case "number":
      return (
        <ConfigRow>
          {numInput("min", "最小值")}
          {numInput("max", "最大值")}
          {numInput("step", "步进")}
          {numInput("precision", "小数位", { min: 0 })}
        </ConfigRow>
      )
    case "slider":
      return (
        <ConfigRow>
          {numInput("min", "最小值")}
          {numInput("max", "最大值")}
          {numInput("step", "步进")}
          <Input
            value={cfg.sliderUnit ?? ""}
            onChange={(e) => setCfg({ sliderUnit: e.target.value })}
            placeholder="单位（如 %）"
            className="h-8 text-xs"
          />
        </ConfigRow>
      )
    case "rating":
      return (
        <ConfigRow>
          {numInput("ratingMax", "满分（默认 5）", { min: 1, max: 10 })}
          <div className="col-span-2 flex items-center gap-1">
            {(["star", "heart"] as const).map((ic) => (
              <button
                key={ic}
                type="button"
                onClick={() => setCfg({ ratingIcon: ic })}
                className={cn(
                  "inline-flex h-8 flex-1 items-center justify-center gap-1 rounded-md border text-xs transition-colors active:scale-[0.97] [&_svg]:size-3.5",
                  (cfg.ratingIcon ?? "star") === ic
                    ? "border-foreground bg-foreground/[0.05]"
                    : "hover:bg-muted/50",
                )}
              >
                {ic === "star" ? <StarIcon /> : <HeartLikeIcon />}
                {ic === "star" ? "星星" : "爱心"}
              </button>
            ))}
          </div>
        </ConfigRow>
      )
    case "multifile":
      return (
        <ConfigRow>
          {numInput("multiMax", "最多文件数（0=不限）", { min: 0 })}
          <Input
            value={field.accept_mime ?? ""}
            onChange={(e) => onChange({ accept_mime: e.target.value })}
            placeholder="允许 MIME（image/*,application/pdf）"
            className="col-span-2 h-8 text-xs"
          />
          <Input
            type="number"
            min={0}
            value={field.max_size_kb ?? 0}
            onChange={(e) => onChange({ max_size_kb: Number(e.target.value || 0) })}
            placeholder="单文件 KB（0=默认）"
            className="h-8 text-xs tabular-nums"
          />
        </ConfigRow>
      )
    case "file":
      return (
        <ConfigRow>
          <Input
            value={field.accept_mime ?? ""}
            onChange={(e) => onChange({ accept_mime: e.target.value })}
            placeholder="允许 MIME（image/*,application/pdf）"
            className="col-span-2 h-8 text-xs"
          />
          <Input
            type="number"
            min={0}
            value={field.max_size_kb ?? 0}
            onChange={(e) => onChange({ max_size_kb: Number(e.target.value || 0) })}
            placeholder="最大 KB（0=默认）"
            className="col-span-2 h-8 text-xs tabular-nums"
          />
        </ConfigRow>
      )
    case "text":
    case "textarea":
      return (
        <ConfigRow>
          <Input
            type="number"
            min={0}
            value={field.max_len ?? 0}
            onChange={(e) => onChange({ max_len: Number(e.target.value || 0) })}
            placeholder="最大长度（0=不限）"
            className="col-span-2 h-8 text-xs tabular-nums"
          />
        </ConfigRow>
      )
    default:
      return null
  }
}

function ConfigRow({ children }: { children: React.ReactNode }) {
  return (
    <div className="mt-2 grid grid-cols-2 gap-2 rounded-md bg-muted/20 px-2.5 py-2 sm:grid-cols-4">
      {children}
    </div>
  )
}

function HeartLikeIcon(props: React.SVGProps<SVGSVGElement>) {
  // 复用 lucide 风格的爱心（避免额外 import 名冲突）
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      {...props}
    >
      <path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z" />
    </svg>
  )
}

// ============ 选项编辑（含富文本） ============

function OptionsEditor({
  options,
  onChange,
}: {
  options: FormFieldOption[]
  onChange: (next: FormFieldOption[]) => void
}) {
  const [showValues, setShowValues] = React.useState(() =>
    options.some((o) => o.value !== o.label),
  )
  const [richOpen, setRichOpen] = React.useState<Record<number, boolean>>({})

  const update = (i: number, patch: Partial<FormFieldOption>) =>
    onChange(options.map((o, idx) => (idx === i ? { ...o, ...patch } : o)))
  const remove = (i: number) =>
    onChange(options.filter((_, idx) => idx !== i))
  const move = (i: number, dir: -1 | 1) => {
    const next = [...options]
    const j = i + dir
    if (j < 0 || j >= next.length) return
    ;[next[i], next[j]] = [next[j]!, next[i]!]
    onChange(next)
  }
  const add = () => {
    let n = options.length + 1
    const taken = new Set(options.map((o) => o.value))
    while (taken.has(`opt_${n}`)) n++
    onChange([...options, { value: `opt_${n}`, label: `选项 ${n}` }])
  }

  return (
    <div className="mt-2 rounded-md border bg-muted/20 px-2.5 py-2">
      <div className="mb-2 flex items-center justify-between text-[11px] text-muted-foreground">
        <span>选项</span>
        <div className="flex items-center gap-2 tabular-nums">
          <span>共 {options.length} 个</span>
          <button
            type="button"
            onClick={() => {
              const next = !showValues
              setShowValues(next)
              if (!next) {
                onChange(options.map((o) => ({ ...o, value: o.label || o.value })))
              }
            }}
            className="hover:text-foreground"
          >
            {showValues ? "隐藏 value" : "自定义 value"}
          </button>
        </div>
      </div>

      {options.length === 0 ? (
        <div className="rounded-md border border-dashed bg-background/60 px-3 py-3 text-center text-[11px] text-muted-foreground">
          暂无选项，点击下方"添加选项"开始
        </div>
      ) : (
        <ul className="flex flex-col gap-1.5">
          {options.map((o, i) => {
            const richOn = !!richOpen[i] || !!o.label_rich
            return (
              <li key={i} className="flex flex-col gap-1.5">
                <div className="flex items-center gap-1.5">
                  <span className="flex size-5 shrink-0 items-center justify-center rounded bg-background text-[10px] tabular-nums text-muted-foreground">
                    {i + 1}
                  </span>
                  <Input
                    value={o.label}
                    onChange={(e) => {
                      const wasFollowing = o.value === o.label
                      const nextLabel = e.target.value
                      update(i, {
                        label: nextLabel,
                        value: wasFollowing ? nextLabel : o.value,
                      })
                    }}
                    placeholder="选项文案（用户看到的）"
                    className="h-8 text-xs"
                  />
                  {showValues && (
                    <Input
                      value={o.value}
                      onChange={(e) => update(i, { value: e.target.value })}
                      placeholder="value（提交值）"
                      className="h-8 max-w-[150px] font-mono text-xs"
                    />
                  )}
                  <IconBtn
                    label={richOn ? "收起图文" : "添加图文"}
                    onClick={() =>
                      setRichOpen((m) => ({ ...m, [i]: !richOn }))
                    }
                    className={cn(
                      richOn && "text-primary",
                    )}
                  >
                    <ImageIcon className="size-3.5" />
                  </IconBtn>
                  <IconBtn label="上移" onClick={() => move(i, -1)} disabled={i === 0}>
                    <ArrowUpIcon className="size-3.5" />
                  </IconBtn>
                  <IconBtn
                    label="下移"
                    onClick={() => move(i, 1)}
                    disabled={i === options.length - 1}
                  >
                    <ArrowDownIcon className="size-3.5" />
                  </IconBtn>
                  <IconBtn
                    label="删除"
                    onClick={() => remove(i)}
                    className="text-rose-600 hover:bg-rose-50 hover:text-rose-700"
                  >
                    <Trash2Icon className="size-3.5" />
                  </IconBtn>
                </div>
                {richOn && (
                  <div className="ml-6">
                    <RichTextEditor
                      value={o.label_rich ?? ""}
                      onChange={(html) => update(i, { label_rich: html })}
                      placeholder="选项富文本（可插图片）；留空则用上面的纯文本"
                      imageScene={QN_IMAGE_SCENE}
                      attachmentScene={QN_ATTACH_SCENE}
                      minRows={2}
                    />
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}

      <div className="mt-2">
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={add}
          className="h-7 text-xs"
        >
          <PlusIcon className="size-3.5" />
          添加选项
        </Button>
      </div>
    </div>
  )
}

function IconBtn({
  children,
  label,
  onClick,
  disabled,
  className,
}: {
  children: React.ReactNode
  label: string
  onClick: () => void
  disabled?: boolean
  className?: string
}) {
  return (
    <Button
      type="button"
      size="icon-sm"
      variant="ghost"
      onClick={onClick}
      disabled={disabled}
      title={label}
      aria-label={label}
      className={className}
    >
      {children}
    </Button>
  )
}
