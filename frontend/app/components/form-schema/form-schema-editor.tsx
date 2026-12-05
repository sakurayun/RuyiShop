import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Trash2Icon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Field, FieldGroup, FieldLabel, FieldDescription } from "~/components/ui/field"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { RichTextEditor } from "~/components/rich-text-editor"
import { QuestionnaireBuilder, withFreshCodes } from "./questionnaire-builder"
import { TemplateImportDialog } from "./template-import-dialog"
import { SaveAsTemplateDialog } from "./save-as-template-dialog"
import {
  formSchemaApi,
  rowToField,
  type FormField,
  type FormSchemaInput,
  type FormSchemaView,
} from "~/lib/api/form-schema"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

type Props = {
  productID: number
  // 二选一
  sku?: { id: number; code: string }
  addon?: { addonID: number; optionID: number; label: string }
  className?: string
}

export function FormSchemaEditor({ productID, sku, addon, className }: Props) {
  const qc = useQueryClient()

  const queryKey = sku
    ? queryKeys.forms.sku(productID, sku.id)
    : addon
      ? queryKeys.forms.addon(productID, addon.addonID, addon.optionID)
      : ["forms", "noop"]

  const fetchFn = sku
    ? () => formSchemaApi.getSku(productID, sku.id)
    : addon
      ? () => formSchemaApi.getAddon(productID, addon.addonID, addon.optionID)
      : () => Promise.resolve(null)

  const query = useQuery({ queryKey, queryFn: fetchFn })

  // local state
  const [title, setTitle] = React.useState("")
  const [descriptionRich, setDescriptionRich] = React.useState("")
  const [isRequired, setIsRequired] = React.useState(true)
  const [fields, setFields] = React.useState<FormField[]>([])
  const [hasSchema, setHasSchema] = React.useState(false)

  const initFromView = React.useCallback((v: FormSchemaView | null) => {
    if (!v) {
      setHasSchema(false)
      setTitle("")
      setDescriptionRich("")
      setIsRequired(true)
      setFields([])
      return
    }
    setHasSchema(true)
    setTitle(v.title ?? "")
    setDescriptionRich(v.description_rich || v.description || "")
    setIsRequired(v.is_required ?? true)
    setFields((v.fields ?? []).map(rowToField))
  }, [])

  React.useEffect(() => {
    initFromView(query.data ?? null)
  }, [query.data, initFromView])

  const saveMut = useMutation({
    mutationFn: (input: FormSchemaInput) =>
      sku
        ? formSchemaApi.putSku(productID, sku.id, input)
        : formSchemaApi.putAddon(
            productID,
            addon!.addonID,
            addon!.optionID,
            input,
          ),
    onSuccess: () => {
      toast.success("已保存表单")
      qc.invalidateQueries({ queryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "保存失败"),
  })

  const deleteMut = useMutation({
    mutationFn: () =>
      sku
        ? formSchemaApi.deleteSku(productID, sku.id)
        : formSchemaApi.deleteAddon(productID, addon!.addonID, addon!.optionID),
    onSuccess: () => {
      toast.success("已删除表单")
      qc.invalidateQueries({ queryKey })
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : "删除失败"),
  })

  const importFields = (imported: FormField[]) =>
    setFields((arr) => [...arr, ...withFreshCodes(imported, arr.length + 1)])

  const onSave = () => {
    const safeTitle = (title ?? "").trim()
    if (!safeTitle) {
      toast.error("请填写表单标题")
      return
    }
    for (const f of fields) {
      if (f.type === "section" || f.type === "divider") continue
      const safeLabel = (f.label ?? "").trim()
      if (!safeLabel) {
        toast.error("有题目未填写标签")
        return
      }
      if (
        (f.type === "radio" || f.type === "checkbox" || f.type === "select") &&
        (f.options?.length ?? 0) === 0
      ) {
        toast.error(`题目 ${safeLabel || f.code} 需要配置选项`)
        return
      }
    }
    saveMut.mutate({
      title: safeTitle,
      description: "",
      description_rich: descriptionRich ?? "",
      is_required: isRequired,
      is_enabled: true,
      sort_order: 1,
      fields: fields.map((f, idx) => ({ ...f, sort_order: idx + 1 })),
      attachments: [],
    })
  }

  if (query.isPending) {
    return (
      <div className={cn("flex flex-col gap-2 p-4", className)}>
        <Skeleton className="h-6 w-40" />
        <Skeleton className="h-32 w-full" />
      </div>
    )
  }

  const allChildrenRequired = fields.length > 0 && fields.every((f) => f.is_required)

  return (
    <div className={cn("flex flex-col gap-4 px-4 py-4", className)}>
      <Card className="p-4">
        <FieldGroup>
          <Field>
            <FieldLabel>表单标题</FieldLabel>
            <Input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="如：发货前需要您提供的信息"
            />
          </Field>
          <Field>
            <FieldLabel>表单说明（可选，支持富文本）</FieldLabel>
            <RichTextEditor
              value={descriptionRich}
              onChange={setDescriptionRich}
              placeholder="向用户解释这份表单的用途；可插入图片、附件…"
              imageScene="questionnaire-image"
              attachmentScene="questionnaire-attachment"
              minRows={3}
            />
          </Field>
          <Field>
            <FieldLabel>整张表单</FieldLabel>
            <RequiredToggle
              value={isRequired}
              onChange={setIsRequired}
              requiredLabel="必填"
              optionalLabel="可选"
              requiredDesc="完成前阻塞订单履约"
              optionalDesc="不填也能继续，仅作信息收集"
            />
            <FieldDescription>
              即便整张表单为可选，仍可单独把某些题目设为必填。
            </FieldDescription>
          </Field>
          {isRequired && (
            <label className="flex items-start justify-between gap-3 rounded-lg bg-muted/40 px-3.5 py-2.5">
              <div className="flex flex-col gap-0.5">
                <span className="text-sm font-medium tracking-tight">
                  全部子题目必填
                </span>
                <span className="text-[11px] text-muted-foreground">
                  打开后所有题目都强制必填（展示型题目除外）
                </span>
              </div>
              <Switch
                checked={allChildrenRequired}
                onCheckedChange={(v) => {
                  setFields((arr) => arr.map((f) => ({ ...f, is_required: !!v })))
                }}
              />
            </label>
          )}
        </FieldGroup>
      </Card>

      {/* 工具条：从模板导入 / 存为模板 */}
      <div className="flex flex-wrap items-center gap-2">
        <TemplateImportDialog onImport={importFields} />
        <SaveAsTemplateDialog
          fields={fields}
          defaultTitle={title}
          descriptionRich={descriptionRich}
        />
        {fields.length > 0 && (
          <span className="ml-auto text-[11px] tabular-nums text-muted-foreground">
            共 {fields.length} 道题
          </span>
        )}
      </div>

      <QuestionnaireBuilder fields={fields} onChange={setFields} />

      <div className="flex items-center justify-end gap-2 border-t pt-3">
        {hasSchema && (
          <Button
            variant="ghost"
            onClick={() => {
              if (confirm("删除整张表单？已下单的订单不会受影响。")) {
                deleteMut.mutate()
              }
            }}
            disabled={deleteMut.isPending}
          >
            <Trash2Icon className="size-3.5" />
            删除整张表单
          </Button>
        )}
        <Button onClick={onSave} disabled={saveMut.isPending}>
          {saveMut.isPending ? "保存中…" : "保存表单"}
        </Button>
      </div>
    </div>
  )
}

// RequiredToggle 必填/可选 分段控件，比 Checkbox 更显眼，避免漏看。
function RequiredToggle({
  value,
  onChange,
  requiredLabel = "必填",
  optionalLabel = "可选",
  requiredDesc,
  optionalDesc,
  disabled,
}: {
  value: boolean
  onChange: (v: boolean) => void
  requiredLabel?: string
  optionalLabel?: string
  requiredDesc?: string
  optionalDesc?: string
  disabled?: boolean
}) {
  const opts: { v: boolean; label: string; desc?: string }[] = [
    { v: true, label: requiredLabel, desc: requiredDesc },
    { v: false, label: optionalLabel, desc: optionalDesc },
  ]
  return (
    <div role="radiogroup" className="grid grid-cols-2 gap-2">
      {opts.map((o) => {
        const active = o.v === value
        return (
          <button
            key={String(o.v)}
            type="button"
            role="radio"
            aria-checked={active}
            disabled={disabled}
            onClick={() => !disabled && onChange(o.v)}
            className={cn(
              "group relative flex flex-col items-start gap-0.5 rounded-xl border px-3.5 py-2.5 text-left transition-all duration-150",
              active
                ? o.v
                  ? "border-rose-500/60 bg-rose-50/60 text-rose-900 dark:bg-rose-500/10 dark:text-rose-100"
                  : "border-foreground bg-foreground/[0.04]"
                : "border-border/70 hover:border-foreground/30 hover:bg-muted/40",
              disabled && "cursor-not-allowed opacity-60 hover:border-border/70 hover:bg-transparent",
            )}
          >
            <span className="flex items-center gap-1.5 text-sm font-medium tracking-tight">
              {o.v && active && (
                <span className="text-rose-600" aria-hidden>
                  *
                </span>
              )}
              {o.label}
            </span>
            {o.desc && (
              <span className="text-[11px] text-muted-foreground">{o.desc}</span>
            )}
          </button>
        )
      })}
    </div>
  )
}
