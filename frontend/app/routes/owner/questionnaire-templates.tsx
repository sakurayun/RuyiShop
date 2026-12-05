import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { AnimatePresence, motion } from "motion/react"
import {
  ArrowLeftIcon,
  ClipboardListIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Badge } from "~/components/ui/badge"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { Field, FieldGroup, FieldLabel } from "~/components/ui/field"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { RichTextEditor } from "~/components/rich-text-editor"
import { useConfirm } from "~/components/confirm-dialog"
import {
  QuestionnaireBuilder,
} from "~/components/form-schema/questionnaire-builder"
import { ApiError } from "~/lib/api"
import {
  questionnaireTemplateApi,
  rowToField,
  type FormField,
  type QuestionnaireTemplateListItem,
} from "~/lib/api/form-schema"

type Mode = { kind: "list" } | { kind: "edit"; id?: number }

export default function QuestionnaireTemplatesPage() {
  const [mode, setMode] = React.useState<Mode>({ kind: "list" })

  return (
    <div className="flex flex-col gap-6 p-6">
      {mode.kind === "list" ? (
        <TemplateList
          onNew={() => setMode({ kind: "edit" })}
          onEdit={(id) => setMode({ kind: "edit", id })}
        />
      ) : (
        <TemplateEditor
          id={mode.id}
          onBack={() => setMode({ kind: "list" })}
        />
      )}
    </div>
  )
}

function TemplateList({
  onNew,
  onEdit,
}: {
  onNew: () => void
  onEdit: (id: number) => void
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const query = useQuery({
    queryKey: ["questionnaire-templates", "list"],
    queryFn: () => questionnaireTemplateApi.list({ size: 200 }),
  })
  const items = query.data?.items ?? []

  const removeMut = useMutation({
    mutationFn: (id: number) => questionnaireTemplateApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["questionnaire-templates"] })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <>
      <header className="flex items-start justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            问卷模板
          </h1>
          <p className="text-sm text-muted-foreground">
            预制常见问题，编辑商品问卷时一键导入 · 共{" "}
            <span className="tabular-nums">{items.length}</span> 个
          </p>
        </div>
        <Button onClick={onNew}>
          <PlusIcon className="size-4" /> 新建模板
        </Button>
      </header>

      {query.isPending ? (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 6 }).map((_, i) => (
            <Skeleton key={i} className="h-28 w-full rounded-xl" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <Card className="flex flex-col items-center gap-2 p-12 text-center text-sm text-muted-foreground">
          <ClipboardListIcon className="size-7 opacity-40" />
          <span>还没有问卷模板</span>
          <span className="text-[11px]">
            点右上角「新建模板」，把常用题目预制成可复用模板。
          </span>
          <Button size="sm" className="mt-2" onClick={onNew}>
            <PlusIcon className="size-4" /> 新建模板
          </Button>
        </Card>
      ) : (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <AnimatePresence initial={false}>
            {items.map((t, i) => (
              <motion.div
                key={t.id}
                layout
                initial={{ opacity: 0, y: 8 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: 6 }}
                transition={{
                  type: "spring",
                  duration: 0.3,
                  bounce: 0,
                  delay: Math.min(i * 0.035, 0.25),
                }}
              >
                <TemplateCard
                  t={t}
                  onEdit={() => onEdit(t.id)}
                  onDelete={async () => {
                    const ok = await ask({
                      title: `删除模板「${t.title}」？`,
                      description: "已导入到商品问卷的题目不受影响。",
                      tone: "destructive",
                    })
                    if (ok) removeMut.mutate(t.id)
                  }}
                />
              </motion.div>
            ))}
          </AnimatePresence>
        </div>
      )}
    </>
  )
}

function TemplateCard({
  t,
  onEdit,
  onDelete,
}: {
  t: QuestionnaireTemplateListItem
  onEdit: () => void
  onDelete: () => void
}) {
  return (
    <Card className="glass-soft group flex h-full flex-col gap-2 border-border/60 p-4 shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-[box-shadow,border-color] hover:border-foreground/15 hover:shadow-[0_8px_24px_-10px_rgba(0,0,0,0.25)]">
      <div className="flex items-start justify-between gap-2">
        <span className="line-clamp-1 font-medium tracking-tight text-balance">
          {t.title}
        </span>
        <Badge variant="secondary" className="shrink-0 text-[10px] tabular-nums">
          {t.field_count} 题
        </Badge>
      </div>
      {t.description && (
        <p className="line-clamp-2 text-[11px] text-muted-foreground text-pretty">
          {t.description}
        </p>
      )}
      <div className="mt-auto flex items-center gap-1.5 pt-1">
        {t.category && (
          <Badge variant="outline" className="text-[10px]">
            {t.category}
          </Badge>
        )}
        {!t.is_enabled && (
          <Badge variant="secondary" className="text-[10px]">
            停用
          </Badge>
        )}
        <div className="ml-auto flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100">
          <Button size="icon-sm" variant="ghost" onClick={onEdit} aria-label="编辑">
            <PencilIcon className="size-3.5" />
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            onClick={onDelete}
            aria-label="删除"
            className="text-rose-600 hover:bg-rose-50 hover:text-rose-700"
          >
            <Trash2Icon className="size-3.5" />
          </Button>
        </div>
      </div>
    </Card>
  )
}

function TemplateEditor({
  id,
  onBack,
}: {
  id?: number
  onBack: () => void
}) {
  const qc = useQueryClient()
  const detail = useQuery({
    queryKey: ["questionnaire-templates", "detail", id],
    queryFn: () => questionnaireTemplateApi.get(id!),
    enabled: !!id,
  })

  const [title, setTitle] = React.useState("")
  const [category, setCategory] = React.useState("")
  const [enabled, setEnabled] = React.useState(true)
  const [descriptionRich, setDescriptionRich] = React.useState("")
  const [fields, setFields] = React.useState<FormField[]>([])
  const [ready, setReady] = React.useState(!id)

  React.useEffect(() => {
    if (!id) return
    const v = detail.data
    if (!v) return
    setTitle(v.title ?? "")
    setCategory(v.category ?? "")
    setEnabled(v.is_enabled ?? true)
    setDescriptionRich(v.description_rich || v.description || "")
    setFields((v.fields ?? []).map(rowToField))
    setReady(true)
  }, [id, detail.data])

  const saveMut = useMutation({
    mutationFn: () => {
      const payload = {
        title: title.trim(),
        description: "",
        description_rich: descriptionRich,
        category: category.trim() || "general",
        is_enabled: enabled,
        fields: fields.map((f, i) => ({
          ...f,
          id: undefined,
          schema_id: undefined,
          sort_order: i + 1,
        })),
      }
      return id
        ? questionnaireTemplateApi.update(id, payload)
        : questionnaireTemplateApi.create(payload)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["questionnaire-templates"] })
      toast.success(id ? "已保存模板" : "已创建模板")
      onBack()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  const onSave = () => {
    if (!title.trim()) {
      toast.error("请填写模板名称")
      return
    }
    for (const f of fields) {
      if (f.type === "section" || f.type === "divider") continue
      if (!(f.label ?? "").trim()) {
        toast.error("有题目未填写标签")
        return
      }
      if (
        (f.type === "radio" || f.type === "checkbox" || f.type === "select") &&
        (f.options?.length ?? 0) === 0
      ) {
        toast.error(`题目 ${f.label || f.code} 需要配置选项`)
        return
      }
    }
    saveMut.mutate()
  }

  if (id && !ready) {
    return (
      <div className="flex flex-col gap-3">
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-40 w-full" />
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-4">
      <header className="flex items-center gap-2">
        <Button size="sm" variant="ghost" onClick={onBack} className="-ml-2">
          <ArrowLeftIcon className="size-4" /> 返回
        </Button>
        <h1 className="text-xl font-semibold tracking-tight">
          {id ? "编辑问卷模板" : "新建问卷模板"}
        </h1>
      </header>

      <Card className="p-4">
        <FieldGroup>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_200px]">
            <Field>
              <FieldLabel>模板名称</FieldLabel>
              <Input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="如：实体商品·收货信息标准问卷"
              />
            </Field>
            <Field>
              <FieldLabel>分类</FieldLabel>
              <Input
                value={category}
                onChange={(e) => setCategory(e.target.value)}
                placeholder="如：收货信息"
              />
            </Field>
          </div>
          <Field>
            <FieldLabel>模板说明（可选，支持富文本）</FieldLabel>
            <RichTextEditor
              value={descriptionRich}
              onChange={setDescriptionRich}
              placeholder="说明这套模板的用途、适用场景…"
              imageScene="questionnaire-image"
              attachmentScene="questionnaire-attachment"
              minRows={3}
            />
          </Field>
          <label className="flex items-center justify-between gap-3 rounded-lg bg-muted/40 px-3.5 py-2.5">
            <span className="text-sm font-medium tracking-tight">启用</span>
            <Switch checked={enabled} onCheckedChange={(v) => setEnabled(!!v)} />
          </label>
        </FieldGroup>
      </Card>

      <div className="flex items-center gap-2">
        <span className="text-sm font-medium tracking-tight">模板题目</span>
        {fields.length > 0 && (
          <span className="text-[11px] tabular-nums text-muted-foreground">
            共 {fields.length} 道
          </span>
        )}
      </div>

      <QuestionnaireBuilder fields={fields} onChange={setFields} />

      <div className="flex items-center justify-end gap-2 border-t pt-3">
        <Button variant="ghost" onClick={onBack}>
          取消
        </Button>
        <Button onClick={onSave} disabled={saveMut.isPending}>
          {saveMut.isPending ? "保存中…" : id ? "保存模板" : "创建模板"}
        </Button>
      </div>
    </div>
  )
}
