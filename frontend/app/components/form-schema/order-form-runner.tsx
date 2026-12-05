import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckCircle2Icon,
  CircleDashedIcon,
  DownloadIcon,
  FileTextIcon,
  SparklesIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Card } from "~/components/ui/card"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Field, FieldGroup, FieldLabel, FieldDescription } from "~/components/ui/field"
import { Skeleton } from "~/components/ui/skeleton"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { RadioGroup, Radio } from "~/components/animate-ui/components/base/radio"
import { FileUploaderUrl, resolveFileUrl } from "~/components/upload/file-uploader-url"
import { RichTextView } from "~/components/rich-text-editor"
import {
  RatingInput,
  MultiFileInput,
  SliderInput,
  OptionLabel,
} from "./field-widgets"
import { cn } from "~/lib/utils"
import { ApiError } from "~/lib/api"
import {
  orderFormsApi,
  parseSnapshot,
  parseResponse,
  type OrderFormEntry,
  type ParsedSnapshotField,
} from "~/lib/api/order-forms"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  orderCode: string
  className?: string
}

export function OrderFormsRunner({ orderCode, className }: Props) {
  const qc = useQueryClient()
  const query = useQuery({
    queryKey: queryKeys.forms.orderEntries(orderCode),
    queryFn: () => orderFormsApi.list(orderCode),
  })
  const [activeID, setActiveID] = React.useState<number | null>(null)

  const items = query.data?.items ?? []
  const summary = query.data?.summary ?? null

  // 默认选第一个未完成的；若都完成则选第一个
  React.useEffect(() => {
    if (items.length === 0) {
      setActiveID(null)
      return
    }
    if (activeID && items.some((e) => e.id === activeID)) return
    const next = items.find((e) => e.status === "pending")
    setActiveID((next ?? items[0])!.id)
  }, [items, activeID])

  if (query.isPending) {
    return (
      <div className={className}>
        <Skeleton className="h-72 w-full rounded-2xl" />
      </div>
    )
  }
  if (query.isError) {
    return (
      <Card className="p-6 text-sm text-destructive">加载表单失败</Card>
    )
  }
  if (items.length === 0) {
    return (
      <Card className="flex items-center gap-3 p-4">
        <SparklesIcon className="size-4 text-emerald-600" />
        <span className="text-sm text-muted-foreground">
          本订单不需要填写表单
        </span>
      </Card>
    )
  }

  const allDone = summary && summary.total_required > 0 && summary.submitted_required >= summary.total_required
  const active = items.find((e) => e.id === activeID) ?? items[0]!

  return (
    <div className={cn("flex flex-col gap-4", className)}>
      {allDone && (
        <Card
          className={cn(
            "flex items-center gap-3 px-4 py-3.5",
            "bg-gradient-to-br from-emerald-50/80 to-emerald-50/30 dark:from-emerald-500/5 dark:to-emerald-500/0",
            "border-emerald-200/60 dark:border-emerald-500/20",
            "motion-safe:animate-in motion-safe:fade-in motion-safe:zoom-in-95 duration-300",
          )}
        >
          <CheckCircle2Icon className="size-5 shrink-0 text-emerald-600" />
          <div className="text-sm">
            <span className="font-semibold text-emerald-900 dark:text-emerald-100">
              全部表单已完成
            </span>
            <span className="ml-2 text-emerald-900/70 dark:text-emerald-100/70">
              · 订单已进入下一步
            </span>
          </div>
        </Card>
      )}

      {!allDone && (
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[260px_1fr]">
        {/* 左侧：表单步骤 */}
        <Card className="p-2">
          <ul className="flex flex-col gap-1">
            {items.map((entry) => (
              <li key={entry.id}>
                <button
                  type="button"
                  onClick={() => setActiveID(entry.id)}
                  className={cn(
                    "w-full rounded-lg px-3 py-2 text-left transition-colors",
                    activeID === entry.id
                      ? "bg-foreground text-background"
                      : "hover:bg-muted",
                  )}
                >
                  <div className="flex items-center gap-2">
                    {entry.status === "submitted" ? (
                      <CheckCircle2Icon className="size-3.5 shrink-0 text-emerald-500" />
                    ) : (
                      <CircleDashedIcon
                        className={cn(
                          "size-3.5 shrink-0",
                          activeID === entry.id
                            ? "text-background/80"
                            : "text-muted-foreground",
                        )}
                      />
                    )}
                    <span className="flex-1 truncate text-sm font-medium">
                      {entry.title}
                    </span>
                  </div>
                  <div
                    className={cn(
                      "ml-5 mt-0.5 truncate text-[11px]",
                      activeID === entry.id
                        ? "text-background/70"
                        : "text-muted-foreground",
                    )}
                  >
                    {entry.subject_label || (entry.subject_type === "sku" ? "SKU 表单" : "增项表单")}
                  </div>
                </button>
              </li>
            ))}
          </ul>
        </Card>

        {/* 右侧：当前表单 */}
        <EntryRunner
          key={active.id}
          orderCode={orderCode}
          entry={active}
          onSubmitted={(justFilled) => {
            qc.invalidateQueries({
              queryKey: queryKeys.forms.orderEntries(orderCode),
            })
            qc.invalidateQueries({
              queryKey: queryKeys.orders.detail(orderCode),
            })
            // 自动跳到下一个未填
            const list = items.map((it) =>
              it.id === active.id ? { ...it, status: "submitted" as const } : it,
            )
            const next = list.find((e) => e.status === "pending")
            if (next) setActiveID(next.id)
            if (justFilled) {
              toast.success("全部表单已完成")
            }
          }}
        />
      </div>
      )}
    </div>
  )
}

function EntryRunner({
  orderCode,
  entry,
  onSubmitted,
}: {
  orderCode: string
  entry: OrderFormEntry
  onSubmitted: (justFilled: boolean) => void
}) {
  const snap = React.useMemo(() => parseSnapshot(entry.schema_snapshot), [entry.schema_snapshot])
  const initial = React.useMemo(() => parseResponse(entry.response), [entry.response])
  const [values, setValues] = React.useState<Record<string, unknown>>(initial)

  React.useEffect(() => {
    setValues(initial)
  }, [initial, entry.id])

  const submitMut = useMutation({
    mutationFn: () => orderFormsApi.submit(orderCode, entry.id, values),
    onSuccess: (rep) => {
      toast.success("已提交")
      onSubmitted(rep.just_filled)
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "提交失败")
    },
  })

  const isSubmitted = entry.status === "submitted"

  return (
    <Card className="flex flex-col gap-4 p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-center gap-2">
          <FileTextIcon className="size-4 text-muted-foreground" />
          <span className="font-semibold tracking-tight">{entry.title}</span>
          <Badge variant="outline" className="text-[10px]">
            {entry.subject_type === "sku" ? "SKU" : "增项"}
          </Badge>
          {entry.is_required ? (
            <Badge className="bg-rose-600 text-[10px] text-white hover:bg-rose-600/90">
              必填
            </Badge>
          ) : (
            <Badge variant="outline" className="text-[10px]">
              可选
            </Badge>
          )}
          {isSubmitted && (
            <Badge className="bg-emerald-600 text-[10px] text-white hover:bg-emerald-600/90">
              已提交
            </Badge>
          )}
        </div>
      </div>

      {snap.description_rich ? (
        <RichTextView
          html={snap.description_rich}
          className="text-sm text-muted-foreground"
        />
      ) : snap.description ? (
        <p className="text-sm text-muted-foreground text-pretty">{snap.description}</p>
      ) : null}

      {(snap.attachments ?? []).length > 0 && (
        <div className="flex flex-wrap gap-2">
          {snap.attachments!.map((a) => (
            <a
              key={a.id}
              href={resolveFileUrl(a.url) ?? a.url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1.5 rounded-md border bg-background px-2.5 py-1 text-xs hover:bg-muted"
            >
              <DownloadIcon className="size-3" />
              {a.name}
            </a>
          ))}
        </div>
      )}

      <FieldGroup>
        {snap.fields.map((f, idx) => (
          <FieldRow
            key={f.code}
            field={f}
            value={values[f.code]}
            onChange={(v) => setValues((s) => ({ ...s, [f.code]: v }))}
            disabled={isSubmitted}
            stagger={idx}
            orderCode={orderCode}
            entryID={entry.id}
          />
        ))}
      </FieldGroup>

      <div className="flex items-center justify-end gap-2 border-t pt-3">
        {!isSubmitted && (
          <>
            {!entry.is_required && (
              <Button
                variant="ghost"
                onClick={() => onSubmitted(false)}
                disabled={submitMut.isPending}
                title="本份为可选表单，可暂不填写"
              >
                跳过本份
              </Button>
            )}
            <Button onClick={() => submitMut.mutate()} disabled={submitMut.isPending}>
              {submitMut.isPending ? "提交中…" : "提交本份表单"}
            </Button>
          </>
        )}
      </div>
    </Card>
  )
}

function FieldRow({
  field,
  value,
  onChange,
  disabled,
  stagger,
  orderCode,
  entryID,
}: {
  field: ParsedSnapshotField
  value: unknown
  onChange: (v: unknown) => void
  disabled?: boolean
  stagger: number
  orderCode: string
  entryID: number
}) {
  const wrapCls =
    "motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-top-1 duration-300"
  const wrapStyle = {
    animationDelay: `${Math.min(stagger * 30, 240)}ms`,
    animationFillMode: "both" as const,
  }

  // 分割线：纯展示
  if (field.type === "divider") {
    return (
      <div className={wrapCls} style={wrapStyle}>
        <hr className="border-border/70" />
      </div>
    )
  }

  // 富文本说明块：纯展示（可选小标题 + 富文本正文）
  if (field.type === "section") {
    return (
      <div className={cn(wrapCls, "flex flex-col gap-1.5")} style={wrapStyle}>
        {field.label && (
          <h4 className="text-sm font-semibold tracking-tight text-balance">
            {field.label}
          </h4>
        )}
        {field.help_rich ? (
          <RichTextView html={field.help_rich} className="text-sm" />
        ) : field.help_text ? (
          <p className="text-sm text-muted-foreground text-pretty">
            {field.help_text}
          </p>
        ) : null}
      </div>
    )
  }

  return (
    <div className={wrapCls} style={wrapStyle}>
      <Field>
        <FieldLabel>
          {field.label}
          {field.is_required && <span className="ml-1 text-rose-600">*</span>}
        </FieldLabel>
        {field.help_text && (
          <FieldDescription>{field.help_text}</FieldDescription>
        )}
        {field.help_rich && (
          <RichTextView html={field.help_rich} className="text-sm text-muted-foreground" />
        )}
        <FieldInner
          field={field}
          value={value}
          onChange={onChange}
          disabled={disabled}
          orderCode={orderCode}
          entryID={entryID}
        />
      </Field>
    </div>
  )
}

function FieldInner({
  field,
  value,
  onChange,
  disabled,
  orderCode,
  entryID,
}: {
  field: ParsedSnapshotField
  value: unknown
  onChange: (v: unknown) => void
  disabled?: boolean
  orderCode: string
  entryID: number
}) {
  const cfg = field.config ?? {}
  switch (field.type) {
    case "text":
      return (
        <Input
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          placeholder={field.placeholder}
          maxLength={field.max_len || undefined}
          disabled={disabled}
        />
      )
    case "email":
      return (
        <Input
          type="email"
          inputMode="email"
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          placeholder={field.placeholder || "you@example.com"}
          disabled={disabled}
        />
      )
    case "phone":
      return (
        <Input
          type="tel"
          inputMode="tel"
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          placeholder={field.placeholder || "手机号 / 电话"}
          disabled={disabled}
        />
      )
    case "url":
      return (
        <Input
          type="url"
          inputMode="url"
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          placeholder={field.placeholder || "https://…"}
          disabled={disabled}
        />
      )
    case "number":
      return (
        <Input
          type="number"
          value={value === undefined || value === null ? "" : (value as number)}
          min={cfg.min}
          max={cfg.max}
          step={cfg.step || undefined}
          onChange={(e) =>
            onChange(e.target.value === "" ? "" : Number(e.target.value))
          }
          placeholder={field.placeholder}
          disabled={disabled}
          className="tabular-nums"
        />
      )
    case "date":
      return (
        <Input
          type="date"
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          disabled={disabled}
          className="tabular-nums"
        />
      )
    case "datetime":
      return (
        <Input
          type="datetime-local"
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          disabled={disabled}
          className="tabular-nums"
        />
      )
    case "rating":
      return (
        <RatingInput
          value={typeof value === "number" ? value : 0}
          onChange={onChange}
          max={cfg.ratingMax || 5}
          icon={cfg.ratingIcon || "star"}
          disabled={disabled}
        />
      )
    case "slider":
      return (
        <SliderInput
          value={typeof value === "number" ? value : ""}
          onChange={onChange}
          min={cfg.min ?? 0}
          max={cfg.max ?? 100}
          step={cfg.step ?? 1}
          unit={cfg.sliderUnit}
          disabled={disabled}
        />
      )
    case "select": {
      const options = field.options ?? []
      return (
        <Select
          value={(value as string) ?? ""}
          onValueChange={(v) => onChange(v)}
          disabled={disabled}
        >
          <SelectTrigger>
            <SelectValue placeholder={field.placeholder || "请选择…"} />
          </SelectTrigger>
          <SelectContent>
            {options.map((o) => (
              <SelectItem key={o.value} value={o.value}>
                {o.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )
    }
    case "multifile": {
      const arr = Array.isArray(value) ? (value as string[]) : []
      return (
        <MultiFileInput
          value={arr}
          onChange={onChange}
          scene="mall"
          maxCount={cfg.multiMax || undefined}
          ownerType={`mall.order.form.${orderCode}.${entryID}.${field.code}`}
          disabled={disabled}
        />
      )
    }
    case "textarea":
      return (
        <textarea
          value={(value as string) ?? ""}
          onChange={(e) => onChange(e.target.value)}
          placeholder={field.placeholder}
          maxLength={field.max_len || undefined}
          disabled={disabled}
          className="min-h-[100px] w-full resize-y rounded-md border bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        />
      )
    case "radio": {
      const options = field.options ?? []
      const v = (value as string) ?? ""
      return (
        <RadioGroup
          value={v}
          onValueChange={(next) => onChange(next ?? "")}
          className="grid grid-cols-1 gap-2 sm:grid-cols-2"
        >
          {options.map((o) => {
            const active = v === o.value
            return (
              <label
                key={o.value}
                className={cn(
                  "flex cursor-pointer items-start gap-2.5 rounded-xl border px-3 py-2.5 text-left text-sm transition-all duration-150",
                  active
                    ? "border-foreground bg-foreground/[0.04]"
                    : "border-border/70 hover:border-foreground/30 hover:bg-muted/40",
                  disabled && "cursor-not-allowed opacity-60",
                )}
              >
                <Radio value={o.value} disabled={disabled} className="mt-0.5" />
                <span className="flex-1">
                  <OptionLabel option={o} />
                </span>
              </label>
            )
          })}
        </RadioGroup>
      )
    }
    case "checkbox": {
      const options = field.options ?? []
      const arr = Array.isArray(value) ? (value as string[]) : []
      const toggle = (val: string, on: boolean) => {
        if (on && !arr.includes(val)) onChange([...arr, val])
        else if (!on) onChange(arr.filter((x) => x !== val))
      }
      return (
        <div className="flex flex-col gap-1.5">
          {options.map((o) => {
            const checked = arr.includes(o.value)
            return (
              <label
                key={o.value}
                className={cn(
                  "flex cursor-pointer items-center gap-2.5 rounded-md border bg-background px-3 py-2 text-sm transition-colors",
                  checked && "border-foreground bg-foreground/[0.03]",
                  disabled && "cursor-not-allowed opacity-60",
                )}
              >
                <Checkbox
                  checked={checked}
                  onCheckedChange={(v) => toggle(o.value, !!v)}
                  disabled={disabled}
                  size="sm"
                />
                <OptionLabel option={o} />
              </label>
            )
          })}
        </div>
      )
    }
    case "file": {
      const v = (value as string) ?? ""
      return (
        <FileUploaderUrl
          scene="mall"
          value={v}
          onChange={onChange}
          mode="any"
          ownerType={`mall.order.form.${orderCode}.${entryID}.${field.code}`}
          disabled={disabled}
        />
      )
    }
    default:
      return null
  }
}
