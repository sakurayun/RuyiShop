import * as React from "react"
import { Dialog as DialogPrimitive } from "radix-ui"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Loader2Icon, PencilIcon, PlusIcon, Trash2Icon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { ApiError } from "~/lib/api"
import {
  ADDRESS_LABEL_PRESET_COLORS,
  addressLabelApi,
  type LabelInput,
  type UserAddressLabel,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"
import { cn } from "~/lib/utils"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function AddressLabelManager({ open, onOpenChange }: Props) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const labelsQuery = useQuery<UserAddressLabel[]>({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
    enabled: open,
  })

  const [name, setName] = React.useState("")
  const [color, setColor] = React.useState<string>(ADDRESS_LABEL_PRESET_COLORS[0])
  const [editingId, setEditingId] = React.useState<number | null>(null)

  const reset = () => {
    setName("")
    setColor(ADDRESS_LABEL_PRESET_COLORS[0])
    setEditingId(null)
  }

  const createMu = useMutation({
    mutationFn: (input: LabelInput) => addressLabelApi.create(input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.labels() })
      toast.success("已添加")
      reset()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })
  const updateMu = useMutation({
    mutationFn: (p: { id: number; input: LabelInput }) =>
      addressLabelApi.update(p.id, p.input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.labels() })
      toast.success("已更新")
      reset()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })
  const deleteMu = useMutation({
    mutationFn: (id: number) => addressLabelApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.labels() })
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })

  const submit = () => {
    const trimmed = name.trim()
    if (!trimmed) {
      toast.error("请输入标签名")
      return
    }
    if (editingId) {
      updateMu.mutate({ id: editingId, input: { name: trimmed, color } })
    } else {
      createMu.mutate({ name: trimmed, color })
    }
  }

  const startEdit = (l: UserAddressLabel) => {
    setEditingId(l.id)
    setName(l.name)
    setColor(l.color)
  }

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0" />
        <DialogPrimitive.Content
          className={cn(
            "fixed top-1/2 left-1/2 z-50 w-[min(calc(100%-2rem),440px)] -translate-x-1/2 -translate-y-1/2",
            "rounded-2xl border bg-background p-5 shadow-[0_8px_32px_-12px_rgba(0,0,0,0.3),0_2px_8px_-3px_rgba(0,0,0,0.05)]",
            "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 duration-150",
          )}
        >
          <div className="flex items-center justify-between">
            <DialogPrimitive.Title className="text-base font-medium">
              管理地址标签
            </DialogPrimitive.Title>
            <DialogPrimitive.Close asChild>
              <Button variant="ghost" size="icon" aria-label="关闭">
                <XIcon />
              </Button>
            </DialogPrimitive.Close>
          </div>

          <ul className="mt-3 flex max-h-56 flex-col gap-1 overflow-auto pr-1">
            {(labelsQuery.data ?? []).map((l) => (
              <li
                key={l.id}
                className="group flex items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-muted/40"
              >
                <span
                  className="size-2.5 shrink-0 rounded-full ring-1 ring-inset ring-black/10"
                  style={{ backgroundColor: l.color }}
                />
                <span className="flex-1 truncate text-sm">{l.name}</span>
                <Button
                  size="icon"
                  variant="ghost"
                  className="size-7 opacity-0 transition group-hover:opacity-100"
                  onClick={() => startEdit(l)}
                  aria-label={`编辑 ${l.name}`}
                >
                  <PencilIcon className="size-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  className="size-7 opacity-0 transition group-hover:opacity-100 text-rose-600"
                  onClick={async () => {
                    const ok = await ask({
                      title: `删除标签 "${l.name}"？`,
                      description: "已使用此标签的地址会变成未打标。",
                      tone: "destructive",
                    })
                    if (ok) deleteMu.mutate(l.id)
                  }}
                  aria-label={`删除 ${l.name}`}
                >
                  <Trash2Icon className="size-3.5" />
                </Button>
              </li>
            ))}
            {(labelsQuery.data ?? []).length === 0 && (
              <li className="px-2 py-3 text-center text-xs text-muted-foreground">
                还没有标签，下面新建一个
              </li>
            )}
          </ul>

          <div className="mt-3 rounded-xl bg-muted/40 p-3">
            <div className="text-xs font-medium text-muted-foreground">
              {editingId ? "编辑标签" : "新建标签"}
            </div>
            <div className="mt-2 flex items-center gap-2">
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="标签名（如：家、公司）"
                maxLength={20}
                className="flex-1"
              />
              <span
                className="size-7 rounded-full ring-1 ring-inset ring-black/10"
                style={{ backgroundColor: color }}
                aria-label="预览颜色"
              />
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-1.5">
              {ADDRESS_LABEL_PRESET_COLORS.map((c) => (
                <button
                  key={c}
                  type="button"
                  onClick={() => setColor(c)}
                  className={cn(
                    "size-6 rounded-full ring-1 ring-inset ring-black/10 transition",
                    color === c && "ring-2 ring-offset-2 ring-foreground/40",
                  )}
                  style={{ backgroundColor: c }}
                  aria-label={`选择 ${c}`}
                />
              ))}
              <input
                type="color"
                value={color}
                onChange={(e) => setColor(e.target.value)}
                className="size-6 cursor-pointer rounded-full border"
                aria-label="自定义颜色"
              />
            </div>
            <div className="mt-3 flex justify-end gap-2">
              {editingId && (
                <Button type="button" variant="ghost" size="sm" onClick={reset}>
                  取消
                </Button>
              )}
              <Button
                type="button"
                size="sm"
                onClick={submit}
                disabled={createMu.isPending || updateMu.isPending}
              >
                {(createMu.isPending || updateMu.isPending) && (
                  <Loader2Icon className="animate-spin" />
                )}
                {!createMu.isPending && !updateMu.isPending && <PlusIcon />}
                {editingId ? "保存" : "添加"}
              </Button>
            </div>
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
