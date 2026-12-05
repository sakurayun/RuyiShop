import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { SaveIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Field, FieldGroup, FieldLabel } from "~/components/ui/field"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "~/components/ui/dialog"
import {
  questionnaireTemplateApi,
  type FormField,
} from "~/lib/api/form-schema"

// 把当前问卷的题目存为一个可复用的问卷模板。
export function SaveAsTemplateDialog({
  fields,
  defaultTitle,
  descriptionRich,
}: {
  fields: FormField[]
  defaultTitle?: string
  descriptionRich?: string
}) {
  const qc = useQueryClient()
  const [open, setOpen] = React.useState(false)
  const [title, setTitle] = React.useState("")
  const [category, setCategory] = React.useState("")

  React.useEffect(() => {
    if (open) {
      setTitle(defaultTitle?.trim() || "")
      setCategory("")
    }
  }, [open, defaultTitle])

  const collectable = fields.filter((f) => f.type !== "divider")

  const mut = useMutation({
    mutationFn: () =>
      questionnaireTemplateApi.create({
        title: title.trim(),
        description: "",
        description_rich: descriptionRich ?? "",
        category: category.trim() || "general",
        is_enabled: true,
        fields: fields.map((f, i) => ({ ...f, id: undefined, schema_id: undefined, sort_order: i + 1 })),
      }),
    onSuccess: () => {
      toast.success("已存为问卷模板")
      qc.invalidateQueries({ queryKey: ["questionnaire-templates"] })
      setOpen(false)
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "保存模板失败"),
  })

  const disabled = fields.length === 0

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" variant="outline" disabled={disabled} title={disabled ? "先添加题目" : undefined}>
          <SaveIcon className="size-3.5" /> 存为模板
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>存为问卷模板</DialogTitle>
          <DialogDescription>
            把当前 {collectable.length} 道题保存为可复用模板，之后可在任意商品问卷中「从模板导入」。
          </DialogDescription>
        </DialogHeader>
        <FieldGroup>
          <Field>
            <FieldLabel>模板名称</FieldLabel>
            <Input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="如：实体商品·收货信息标准问卷"
              autoFocus
            />
          </Field>
          <Field>
            <FieldLabel>分类（可选）</FieldLabel>
            <Input
              value={category}
              onChange={(e) => setCategory(e.target.value)}
              placeholder="如：收货信息 / 定制需求 / 售后"
            />
          </Field>
        </FieldGroup>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="ghost" size="sm">
              取消
            </Button>
          </DialogClose>
          <Button
            size="sm"
            disabled={!title.trim() || mut.isPending}
            onClick={() => mut.mutate()}
          >
            {mut.isPending ? "保存中…" : "保存模板"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
