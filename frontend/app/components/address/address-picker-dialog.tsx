import * as React from "react"
import { Dialog as DialogPrimitive } from "radix-ui"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ArrowLeftIcon,
  CheckCircle2Icon,
  MapPinIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  StarIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Badge } from "~/components/ui/badge"
import { Skeleton } from "~/components/ui/skeleton"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { RadioGroup, RadioGroupItem } from "~/components/ui/radio-group"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  addressApi,
  addressLabelApi,
  type UserAddress,
  type UserAddressLabel,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

import { AddressForm } from "./address-form"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  selectedId?: number
  onConfirm: (a: UserAddress) => void
  title?: string
  /** 标题下的小字说明（仅 list 视图） */
  subtitle?: React.ReactNode
  confirmText?: string
  /** 在标签筛选条上方插入一段提示/对比卡（仅 list 视图） */
  topBanner?: React.ReactNode
  /** 在底部追加自定义内容（如修改原因输入框）；仅 list 视图渲染。 */
  footerExtra?: React.ReactNode
  /** 当 footerExtra 阻止确认时传 true */
  confirmDisabled?: boolean
}

export function AddressPickerDialog({
  open,
  onOpenChange,
  selectedId,
  onConfirm,
  title = "选择收货地址",
  subtitle,
  confirmText = "使用此地址",
  topBanner,
  footerExtra,
  confirmDisabled,
}: Props) {
  const qc = useQueryClient()
  const ask = useConfirm()

  const listQuery = useQuery<UserAddress[]>({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
    enabled: open,
  })
  const labelsQuery = useQuery<UserAddressLabel[]>({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
    enabled: open,
  })
  const labels = labelsQuery.data ?? []
  const labelById = React.useMemo(() => {
    const m = new Map<number, UserAddressLabel>()
    for (const l of labels) m.set(l.id, l)
    return m
  }, [labels])

  const [chosen, setChosen] = React.useState<number | null>(selectedId ?? null)
  const [labelFilter, setLabelFilter] = React.useState<number | "all">("all")
  const [view, setView] = React.useState<"list" | "form">("list")
  const [editing, setEditing] = React.useState<UserAddress | null>(null)

  // 关闭时一次性 reset
  React.useEffect(() => {
    if (!open) {
      setView("list")
      setEditing(null)
      setLabelFilter("all")
    }
  }, [open])

  // 默认选中：上次选中 → 默认地址 → 第一条
  React.useEffect(() => {
    if (!open) return
    const list = listQuery.data
    if (!list || list.length === 0) return
    if (chosen && list.some((a) => a.id === chosen)) return
    if (selectedId && list.some((a) => a.id === selectedId)) {
      setChosen(selectedId)
      return
    }
    const def = list.find((a) => a.is_default) ?? list[0]
    setChosen(def.id)
  }, [open, listQuery.data, selectedId, chosen])

  const setDefaultMu = useMutation({
    mutationFn: (id: number) => addressApi.setDefault(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已设为默认")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })
  const removeMu = useMutation({
    mutationFn: (id: number) => addressApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })

  const filtered = React.useMemo(() => {
    const list = listQuery.data ?? []
    if (labelFilter === "all") return list
    return list.filter((a) => a.label_id === labelFilter)
  }, [listQuery.data, labelFilter])

  const handleConfirm = () => {
    const a = (listQuery.data ?? []).find((x) => x.id === chosen)
    if (!a) {
      toast.error("请选择一个地址")
      return
    }
    onConfirm(a)
  }

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[2px] data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0" />
        <DialogPrimitive.Content
          className={cn(
            "fixed top-1/2 left-1/2 z-50 flex w-[min(calc(100%-2rem),640px)] max-h-[85dvh] -translate-x-1/2 -translate-y-1/2 flex-col",
            "rounded-2xl border bg-background shadow-[0_8px_32px_-12px_rgba(0,0,0,0.3),0_2px_8px_-3px_rgba(0,0,0,0.05)]",
            "data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 duration-200",
          )}
        >
          <header className="flex items-start justify-between gap-2 border-b px-5 py-3">
            <div className="flex min-w-0 flex-1 items-center gap-2">
              {view === "form" && (
                <Button
                  variant="ghost"
                  size="icon"
                  className="size-9 shrink-0"
                  onClick={() => setView("list")}
                  aria-label="返回地址列表"
                >
                  <ArrowLeftIcon />
                </Button>
              )}
              <div className="min-w-0">
                <DialogPrimitive.Title className="text-base font-medium leading-tight">
                  {view === "list" ? title : editing ? "编辑地址" : "新增地址"}
                </DialogPrimitive.Title>
                {view === "list" && subtitle && (
                  <DialogPrimitive.Description className="mt-0.5 text-xs text-muted-foreground">
                    {subtitle}
                  </DialogPrimitive.Description>
                )}
              </div>
            </div>
            <DialogPrimitive.Close asChild>
              <Button
                variant="ghost"
                size="icon"
                className="size-9 shrink-0"
                aria-label="关闭"
              >
                <XIcon />
              </Button>
            </DialogPrimitive.Close>
          </header>

          {view === "list" ? (
            <>
              {/* 顶部 Banner（当前地址 / 流程提示等） */}
              {topBanner && (
                <div className="border-b px-5 py-3">{topBanner}</div>
              )}
              {/* 标签筛选 */}
              {labels.length > 0 && (
                <div className="flex items-center gap-1.5 overflow-x-auto border-b px-5 py-2">
                  <Button
                    size="sm"
                    variant={labelFilter === "all" ? "default" : "ghost"}
                    className="h-9 shrink-0 rounded-full px-3.5"
                    onClick={() => setLabelFilter("all")}
                  >
                    全部
                  </Button>
                  {labels.map((l) => (
                    <Button
                      key={l.id}
                      size="sm"
                      variant={labelFilter === l.id ? "default" : "ghost"}
                      className="h-9 shrink-0 rounded-full px-3.5"
                      onClick={() => setLabelFilter(l.id)}
                    >
                      <span
                        className="mr-1 size-2 rounded-full ring-1 ring-inset ring-black/10"
                        style={{ backgroundColor: l.color }}
                        aria-hidden
                      />
                      {l.name}
                    </Button>
                  ))}
                </div>
              )}

              <div className="flex-1 overflow-y-auto px-5 py-3">
                {listQuery.isLoading ? (
                  <div className="flex flex-col gap-2" aria-busy="true">
                    <Skeleton className="h-20 w-full rounded-xl" />
                    <Skeleton className="h-20 w-full rounded-xl" />
                  </div>
                ) : filtered.length === 0 ? (
                  <div className="flex flex-col items-center justify-center gap-3 py-12 text-center">
                    <MapPinIcon
                      className="size-8 opacity-40"
                      aria-hidden
                    />
                    <p className="text-sm text-muted-foreground">
                      {labelFilter === "all"
                        ? "还没有收货地址，添加一个吧"
                        : "此标签下还没有地址"}
                    </p>
                    {labelFilter === "all" && (
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setEditing(null)
                          setView("form")
                        }}
                      >
                        <PlusIcon /> 添加地址
                      </Button>
                    )}
                  </div>
                ) : (
                  <RadioGroup
                    value={chosen != null ? String(chosen) : ""}
                    onValueChange={(v) => setChosen(Number(v))}
                    aria-label="收货地址列表"
                    className="flex flex-col gap-2"
                  >
                    {filtered.map((a, i) => {
                      const lbl = a.label_id ? labelById.get(a.label_id) : null
                      const isSel = chosen === a.id
                      return (
                        <label
                          key={a.id}
                          htmlFor={`addr-${a.id}`}
                          style={{
                            animation:
                              "addr-row-in 240ms cubic-bezier(0.2,0,0,1) both",
                            animationDelay: `${Math.min(i, 8) * 30}ms`,
                          }}
                          className={cn(
                            "flex cursor-pointer items-start gap-3 rounded-xl p-4 transition-colors",
                            isSel
                              ? "bg-primary/10"
                              : "bg-muted/40 hover:bg-muted/60",
                          )}
                        >
                          <RadioGroupItem
                            id={`addr-${a.id}`}
                            value={String(a.id)}
                            className="mt-0.5"
                          />
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-2 text-sm">
                              <span className="font-medium">
                                {a.recipient_name}
                              </span>
                              <span className="tabular-nums text-muted-foreground">
                                {a.phone}
                              </span>
                              {a.is_default && (
                                <Badge
                                  variant="secondary"
                                  className="border-transparent bg-emerald-50 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300"
                                >
                                  默认
                                </Badge>
                              )}
                              {lbl && (
                                <span className="inline-flex items-center gap-1 rounded-full bg-muted px-2 py-0.5 text-[11px]">
                                  <span
                                    className="size-2 rounded-full"
                                    style={{ backgroundColor: lbl.color }}
                                    aria-hidden
                                  />
                                  {lbl.name}
                                </span>
                              )}
                            </div>
                            <p className="mt-1 text-sm text-muted-foreground">
                              {a.province} {a.city} {a.district} {a.street}
                              {a.detail}
                            </p>
                          </div>
                          <AddressRowMenu
                            isDefault={a.is_default}
                            onEdit={() => {
                              setEditing(a)
                              setView("form")
                            }}
                            onSetDefault={() => setDefaultMu.mutate(a.id)}
                            onDelete={async () => {
                              const ok = await ask({
                                title: `删除该地址？`,
                                description: `${a.recipient_name} ${a.phone}`,
                                tone: "destructive",
                              })
                              if (ok) removeMu.mutate(a.id)
                            }}
                          />
                        </label>
                      )
                    })}
                  </RadioGroup>
                )}

                <button
                  type="button"
                  onClick={() => {
                    setEditing(null)
                    setView("form")
                  }}
                  className="mt-3 flex w-full items-center justify-center gap-2 rounded-xl border border-dashed py-3 text-sm text-muted-foreground transition-colors hover:border-foreground/30 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                >
                  <PlusIcon className="size-4" /> 添加新地址
                </button>
              </div>

              {footerExtra}

              <footer className="flex items-center justify-end gap-2 border-t px-5 py-3">
                <Button
                  variant="outline"
                  onClick={() => onOpenChange(false)}
                >
                  取消
                </Button>
                <Button
                  onClick={handleConfirm}
                  disabled={!chosen || confirmDisabled}
                >
                  {confirmText}
                </Button>
              </footer>
              <style>{`
                @keyframes addr-row-in {
                  from { opacity: 0; transform: translateY(4px); }
                  to { opacity: 1; transform: translateY(0); }
                }
              `}</style>
            </>
          ) : (
            <div className="flex-1 overflow-y-auto px-5 py-4">
              <AddressForm
                initial={editing}
                onCancel={() => setView("list")}
                onSaved={(row) => {
                  setChosen(row.id)
                  setView("list")
                }}
              />
            </div>
          )}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}

function AddressRowMenu({
  isDefault,
  onEdit,
  onSetDefault,
  onDelete,
}: {
  isDefault: boolean
  onEdit: () => void
  onSetDefault: () => void
  onDelete: () => void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="size-9 shrink-0"
          aria-label="更多操作"
          onClick={(e) => e.stopPropagation()}
          onKeyDown={(e) => e.stopPropagation()}
        >
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        onClick={(e) => e.stopPropagation()}
      >
        <DropdownMenuItem onSelect={onEdit}>
          <PencilIcon /> 编辑
        </DropdownMenuItem>
        {!isDefault && (
          <DropdownMenuItem onSelect={onSetDefault}>
            <StarIcon /> 设为默认
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          onSelect={onDelete}
          variant="destructive"
        >
          <Trash2Icon /> 删除
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
