import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "react-router"
import { PackagePlusIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "~/components/ui/popover"
import { RadioGroup, RadioGroupItem } from "~/components/ui/radio-group"
import { Skeleton } from "~/components/ui/skeleton"
import { giftBatchApi, type RecipientInput } from "~/lib/api/gift-batch"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"

const NEW_TASK = "__new__"

// ImportToTaskButton —— B 站回馈三个页面共用的「导入到派单任务」按钮。
// 把勾选的中奖人映射成 RecipientInput 传入，弹出 Popover 选择 / 新建派单任务后导入。
export function ImportToTaskButton({
  recipients,
  disabled,
  onDone,
  size = "default",
}: {
  recipients: RecipientInput[]
  disabled?: boolean
  onDone?: () => void
  /** 触发按钮尺寸，与同一工具栏内其它按钮保持一致 */
  size?: "default" | "sm"
}) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { currentMerchantId } = useShop()
  const [open, setOpen] = React.useState(false)
  const [choice, setChoice] = React.useState<string>(NEW_TASK)
  const [newName, setNewName] = React.useState("")

  React.useEffect(() => {
    if (open) {
      setChoice(NEW_TASK)
      setNewName("")
    }
  }, [open])

  const tasksQuery = useQuery({
    queryKey: queryKeys.giftBatches.list({ picker: 1, merchant_id: currentMerchantId }),
    queryFn: () =>
      giftBatchApi.listTasks({
        page: 1,
        size: 50,
        merchant_id: currentMerchantId ?? undefined,
      }),
    enabled: open && !!currentMerchantId,
  })
  const tasks = tasksQuery.data?.items ?? []

  const importMut = useMutation({
    mutationFn: async () => {
      let taskID: number
      let taskName: string
      if (choice === NEW_TASK) {
        const name = newName.trim()
        if (!name) throw new Error("请填写任务名称")
        if (!currentMerchantId) throw new Error("请先选择店铺")
        const task = await giftBatchApi.createTask({
          name,
          merchant_id: currentMerchantId,
          allow_address_change: true,
        })
        taskID = task.id
        taskName = task.name
      } else {
        taskID = Number(choice)
        taskName = tasks.find((t) => t.id === taskID)?.name ?? "派单任务"
      }
      const rep = await giftBatchApi.importRecipients(taskID, recipients)
      return { taskID, taskName, rep }
    },
    onSuccess: ({ taskID, taskName, rep }) => {
      toast.success(
        `已导入「${taskName}」：新增 ${rep.imported} 人` +
          (rep.created_users ? ` · 建号 ${rep.created_users}` : "") +
          (rep.skipped ? ` · 跳过 ${rep.skipped}` : ""),
        {
          action: {
            label: "打开任务",
            onClick: () => navigate(`/owner/mall/gift-batches/${taskID}`),
          },
          duration: 8000,
        },
      )
      qc.invalidateQueries({ queryKey: queryKeys.giftBatches.all })
      setOpen(false)
      onDone?.()
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "导入失败"),
  })

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button size={size} disabled={disabled || recipients.length === 0}>
          <PackagePlusIcon />
          导入到派单任务
          {recipients.length > 0 ? ` (${recipients.length})` : ""}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80 p-0">
        <div className="border-b px-3 py-2.5">
          <p className="text-sm font-medium text-pretty">
            导入 {recipients.length} 位中奖人到派单任务
          </p>
          <p className="text-[11px] text-muted-foreground">
            选择已有任务，或新建一个
          </p>
        </div>

        <div className="max-h-72 overflow-y-auto p-2">
          {tasksQuery.isPending ? (
            <div className="flex flex-col gap-1.5">
              {Array.from({ length: 3 }).map((_, i) => (
                <Skeleton key={i} className="h-9 w-full rounded-lg" />
              ))}
            </div>
          ) : (
            <RadioGroup
              value={choice}
              onValueChange={setChoice}
              className="gap-1.5"
            >
              <label
                className={
                  "flex cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-2 text-sm transition-[color,background-color,border-color,transform] duration-150 active:scale-[0.98] " +
                  (choice === NEW_TASK
                    ? "border-primary/40 bg-primary/[0.04]"
                    : "border-border hover:bg-muted/40")
                }
              >
                <RadioGroupItem value={NEW_TASK} />
                <PlusIcon className="size-4 text-muted-foreground" />
                <span className="font-medium">新建任务</span>
              </label>
              {choice === NEW_TASK && (
                <Input
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="输入任务名称"
                  autoFocus
                  className="h-8 text-sm"
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && newName.trim()) {
                      e.preventDefault()
                      importMut.mutate()
                    }
                  }}
                />
              )}

              {tasks.map((t) => (
                <label
                  key={t.id}
                  className={
                    "flex cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-2 text-sm transition-[color,background-color,border-color,transform] duration-150 active:scale-[0.98] " +
                    (choice === String(t.id)
                      ? "border-primary/40 bg-primary/[0.04]"
                      : "border-border hover:bg-muted/40")
                  }
                >
                  <RadioGroupItem value={String(t.id)} />
                  <span className="min-w-0 flex-1 truncate">{t.name}</span>
                  {t.status === "published" ? (
                    <Badge className="h-4 border-emerald-500/30 bg-emerald-50 px-1.5 text-[10px] text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300">
                      已发布
                    </Badge>
                  ) : (
                    <Badge variant="secondary" className="h-4 px-1.5 text-[10px]">
                      草稿
                    </Badge>
                  )}
                </label>
              ))}
            </RadioGroup>
          )}
        </div>

        <div className="border-t p-2">
          <Button
            className="w-full"
            disabled={
              importMut.isPending ||
              (choice === NEW_TASK && !newName.trim())
            }
            onClick={() => importMut.mutate()}
          >
            {importMut.isPending ? "导入中…" : "确认导入"}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  )
}
