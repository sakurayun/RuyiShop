import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { AnimatePresence, motion } from "motion/react"
import {
  ArrowLeftIcon,
  CheckIcon,
  LayoutTemplateIcon,
  SearchIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Badge } from "~/components/ui/badge"
import { Skeleton } from "~/components/ui/skeleton"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "~/components/ui/dialog"
import {
  questionnaireTemplateApi,
  rowToField,
  type FormField,
  type QuestionnaireTemplateListItem,
} from "~/lib/api/form-schema"
import { fieldTypeMeta } from "./questionnaire-builder"
import { cn } from "~/lib/utils"

export function TemplateImportDialog({
  onImport,
}: {
  onImport: (fields: FormField[]) => void
}) {
  const [open, setOpen] = React.useState(false)
  const [picked, setPicked] = React.useState<QuestionnaireTemplateListItem | null>(
    null,
  )

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        setOpen(o)
        if (!o) setPicked(null)
      }}
    >
      <DialogTrigger asChild>
        <Button size="sm" variant="outline">
          <LayoutTemplateIcon className="size-3.5" /> 从模板导入
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-3xl gap-0 overflow-hidden p-0">
        <DialogHeader className="border-b px-5 py-4">
          <DialogTitle className="flex items-center gap-2">
            <LayoutTemplateIcon className="size-4 text-muted-foreground" />
            {picked ? picked.title : "从问卷模板导入"}
          </DialogTitle>
          <DialogDescription>
            {picked
              ? "勾选需要导入的题目，导入后可继续编辑。"
              : "选择一个模板，把它的题目一键加入当前问卷。"}
          </DialogDescription>
        </DialogHeader>

        {picked ? (
          <TemplatePicker
            template={picked}
            onBack={() => setPicked(null)}
            onImport={(fields) => {
              onImport(fields)
              setOpen(false)
              setPicked(null)
              toast.success(`已导入 ${fields.length} 道题`)
            }}
          />
        ) : (
          <TemplateGallery onPick={setPicked} />
        )}
      </DialogContent>
    </Dialog>
  )
}

function TemplateGallery({
  onPick,
}: {
  onPick: (t: QuestionnaireTemplateListItem) => void
}) {
  const [q, setQ] = React.useState("")
  const [category, setCategory] = React.useState<string | null>(null)
  const query = useQuery({
    queryKey: ["questionnaire-templates", "list"],
    queryFn: () => questionnaireTemplateApi.list({ size: 200 }),
  })

  const items = query.data?.items ?? []
  const categories = React.useMemo(
    () => Array.from(new Set(items.map((t) => t.category).filter(Boolean))),
    [items],
  )
  const filtered = items.filter(
    (t) =>
      (!category || t.category === category) &&
      (!q ||
        t.title.toLowerCase().includes(q.toLowerCase()) ||
        (t.description ?? "").toLowerCase().includes(q.toLowerCase())),
  )

  return (
    <div className="flex flex-col">
      {/* 搜索 + 分类筛选 */}
      <div className="flex flex-col gap-2.5 px-5 py-3">
        <div className="relative">
          <SearchIcon className="absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="搜索模板…"
            className="h-9 pl-8 text-sm"
          />
        </div>
        {categories.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            <Chip active={category === null} onClick={() => setCategory(null)}>
              全部
            </Chip>
            {categories.map((c) => (
              <Chip
                key={c}
                active={category === c}
                onClick={() => setCategory(c)}
              >
                {c}
              </Chip>
            ))}
          </div>
        )}
      </div>

      <div className="max-h-[52vh] overflow-y-auto px-5 pb-5">
        {query.isPending ? (
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-xl" />
            ))}
          </div>
        ) : filtered.length === 0 ? (
          <div className="flex flex-col items-center gap-2 py-12 text-center text-sm text-muted-foreground">
            <LayoutTemplateIcon className="size-6 opacity-40" />
            <span>{items.length === 0 ? "还没有问卷模板" : "没有匹配的模板"}</span>
            <span className="text-[11px]">
              可在「问卷模板」页创建，或在此问卷编辑好后「存为模板」。
            </span>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <AnimatePresence initial={false}>
              {filtered.map((t, i) => (
                <motion.button
                  key={t.id}
                  type="button"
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
                  onClick={() => onPick(t)}
                  className="glass-soft group flex flex-col gap-1.5 rounded-xl border border-border/60 p-3.5 text-left shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-[box-shadow,transform,border-color] hover:border-foreground/20 hover:shadow-[0_6px_20px_-8px_rgba(0,0,0,0.25)] active:scale-[0.99]"
                >
                  <div className="flex items-start justify-between gap-2">
                    <span className="line-clamp-1 text-sm font-medium tracking-tight text-balance">
                      {t.title}
                    </span>
                    <Badge
                      variant="secondary"
                      className="shrink-0 text-[10px] tabular-nums"
                    >
                      {t.field_count} 题
                    </Badge>
                  </div>
                  {t.description && (
                    <span className="line-clamp-2 text-[11px] text-muted-foreground text-pretty">
                      {t.description}
                    </span>
                  )}
                  <div className="mt-auto flex items-center gap-1.5 pt-1">
                    {t.category && (
                      <Badge variant="outline" className="text-[10px]">
                        {t.category}
                      </Badge>
                    )}
                    <span className="ml-auto text-[10px] text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100">
                      选择 →
                    </span>
                  </div>
                </motion.button>
              ))}
            </AnimatePresence>
          </div>
        )}
      </div>
    </div>
  )
}

function TemplatePicker({
  template,
  onBack,
  onImport,
}: {
  template: QuestionnaireTemplateListItem
  onBack: () => void
  onImport: (fields: FormField[]) => void
}) {
  const query = useQuery({
    queryKey: ["questionnaire-templates", "detail", template.id],
    queryFn: () => questionnaireTemplateApi.get(template.id),
  })
  const fields = React.useMemo(
    () => (query.data?.fields ?? []).map(rowToField),
    [query.data],
  )
  const [selected, setSelected] = React.useState<Set<number>>(new Set())

  // 模板详情加载完成（或切换模板）时默认全选。
  React.useEffect(() => {
    setSelected(new Set(fields.map((_, i) => i)))
  }, [query.data])

  const toggle = (i: number) =>
    setSelected((s) => {
      const next = new Set(s)
      next.has(i) ? next.delete(i) : next.add(i)
      return next
    })
  const allOn = fields.length > 0 && selected.size === fields.length

  return (
    <div className="flex flex-col">
      <div className="flex items-center justify-between px-5 py-2.5">
        <Button size="sm" variant="ghost" onClick={onBack} className="-ml-2">
          <ArrowLeftIcon className="size-3.5" /> 返回
        </Button>
        <button
          type="button"
          onClick={() =>
            setSelected(allOn ? new Set() : new Set(fields.map((_, i) => i)))
          }
          className="text-[11px] text-muted-foreground hover:text-foreground"
        >
          {allOn ? "全不选" : "全选"}
        </button>
      </div>

      <div className="max-h-[46vh] overflow-y-auto px-5">
        {query.isPending ? (
          <div className="flex flex-col gap-2 pb-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full rounded-lg" />
            ))}
          </div>
        ) : (
          <ul className="flex flex-col gap-1.5 pb-4">
            {fields.map((f, i) => {
              const meta = fieldTypeMeta(f.type)
              const Icon = meta.icon
              const on = selected.has(i)
              return (
                <li key={i}>
                  <button
                    type="button"
                    onClick={() => toggle(i)}
                    className={cn(
                      "flex w-full items-center gap-2.5 rounded-lg border px-3 py-2 text-left transition-colors active:scale-[0.99]",
                      on
                        ? "border-foreground/25 bg-foreground/[0.03]"
                        : "border-border/60 hover:bg-muted/40",
                    )}
                  >
                    <span
                      className={cn(
                        "flex size-4 shrink-0 items-center justify-center rounded border transition-colors",
                        on
                          ? "border-foreground bg-foreground text-background"
                          : "border-border",
                      )}
                    >
                      {on && <CheckIcon className="size-3" />}
                    </span>
                    <Icon className="size-3.5 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 flex-1 truncate text-sm">
                      {f.label || (f.type === "divider" ? "分割线" : "未命名题目")}
                    </span>
                    <span className="shrink-0 text-[10px] text-muted-foreground">
                      {meta.label}
                    </span>
                    {f.is_required && (
                      <span className="shrink-0 text-[10px] text-rose-600">必填</span>
                    )}
                  </button>
                </li>
              )
            })}
          </ul>
        )}
      </div>

      <div className="flex items-center justify-end gap-2 border-t px-5 py-3">
        <span className="mr-auto text-[11px] tabular-nums text-muted-foreground">
          已选 {selected.size} / {fields.length}
        </span>
        <Button
          size="sm"
          disabled={selected.size === 0}
          onClick={() => onImport(fields.filter((_, i) => selected.has(i)))}
        >
          导入 {selected.size} 道题
        </Button>
      </div>
    </div>
  )
}

function Chip({
  children,
  active,
  onClick,
}: {
  children: React.ReactNode
  active: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "rounded-full border px-2.5 py-1 text-[11px] transition-colors active:scale-[0.97]",
        active
          ? "border-foreground bg-foreground text-background"
          : "border-border/70 text-muted-foreground hover:border-foreground/30 hover:text-foreground",
      )}
    >
      {children}
    </button>
  )
}
