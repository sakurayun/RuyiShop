import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ClockIcon, Loader2Icon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { ApiError } from "~/lib/api"
import {
  addressChangeApi,
  type AddressChangeRequest,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

type Props = {
  orderCode: string
  /** 审批通过后回调（用于刷新订单详情） */
  onApproved?: () => void
}

export function AddressChangeReviewPanel({ orderCode, onApproved }: Props) {
  const qc = useQueryClient()
  const listQ = useQuery<AddressChangeRequest[]>({
    queryKey: queryKeys.addressChanges.adminByOrder(orderCode),
    queryFn: () => addressChangeApi.adminList(orderCode),
  })
  const pending = (listQ.data ?? []).find((r) => r.status === "pending")
  const [note, setNote] = React.useState("")

  React.useEffect(() => {
    setNote("")
  }, [pending?.id])

  const approveMu = useMutation({
    mutationFn: () =>
      addressChangeApi.approve(orderCode, pending!.id, note.trim()),
    onSuccess: () => {
      qc.invalidateQueries({
        queryKey: queryKeys.addressChanges.adminByOrder(orderCode),
      })
      qc.invalidateQueries({ queryKey: queryKeys.orders.detail(orderCode) })
      toast.success("已通过，订单地址已更新")
      onApproved?.()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })

  const rejectMu = useMutation({
    mutationFn: () =>
      addressChangeApi.reject(orderCode, pending!.id, note.trim()),
    onSuccess: () => {
      qc.invalidateQueries({
        queryKey: queryKeys.addressChanges.adminByOrder(orderCode),
      })
      toast.success("已驳回")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })

  if (!pending) return null

  const diffNew = (oldV: string, newV: string) => {
    const same = (oldV ?? "") === (newV ?? "")
    return (
      <span
        className={cn(
          !same &&
            "rounded bg-amber-100 px-1 text-amber-950 dark:bg-amber-400/20 dark:text-amber-100",
        )}
      >
        {newV || "—"}
      </span>
    )
  }
  const diffOld = (oldV: string, newV: string) => {
    const same = (oldV ?? "") === (newV ?? "")
    return (
      <span
        className={cn(
          !same &&
            "text-muted-foreground/70 line-through decoration-foreground/30",
        )}
      >
        {oldV || "—"}
      </span>
    )
  }

  return (
    <Card className="border-amber-300/70 bg-amber-50/50 shadow-sm dark:border-amber-500/30 dark:bg-amber-500/5">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-amber-300/40 px-4 dark:border-amber-500/20 py-2.5 text-sm">
        <ClockIcon className="size-4 shrink-0 text-amber-700 dark:text-amber-300" aria-hidden />
        <span className="font-medium">待审批：用户申请修改收货地址</span>
        <span className="w-full text-xs opacity-70 sm:ml-auto sm:w-auto">
          {new Date(pending.created_at).toLocaleString()}
        </span>
      </div>
      <div className="grid gap-3 px-4 py-3 md:grid-cols-2">
        <div>
          <div className="text-[11px] uppercase tracking-wide text-muted-foreground">
            原地址
          </div>
          <div className="mt-1 text-sm">
            {diffOld(pending.old_recipient_name, pending.new_recipient_name)}{" "}
            {diffOld(pending.old_phone, pending.new_phone)}
          </div>
          <div className="text-xs text-muted-foreground">
            {diffOld(pending.old_province, pending.new_province)}
            {diffOld(pending.old_city, pending.new_city)}
            {diffOld(pending.old_district, pending.new_district)}
            {diffOld(pending.old_street, pending.new_street)}
            {diffOld(pending.old_detail, pending.new_detail)}
          </div>
        </div>
        <div>
          <div className="text-[11px] uppercase tracking-wide text-amber-700">
            新地址
          </div>
          <div className="mt-1 text-sm">
            {diffNew(pending.old_recipient_name, pending.new_recipient_name)}{" "}
            {diffNew(pending.old_phone, pending.new_phone)}
          </div>
          <div className="text-xs text-muted-foreground">
            {diffNew(pending.old_province, pending.new_province)}
            {diffNew(pending.old_city, pending.new_city)}
            {diffNew(pending.old_district, pending.new_district)}
            {diffNew(pending.old_street, pending.new_street)}
            {diffNew(pending.old_detail, pending.new_detail)}
          </div>
        </div>
      </div>
      <div className="border-t border-amber-300/40 px-4 py-3">
        <div className="text-xs text-muted-foreground">用户原因</div>
        <p className="mt-1 text-sm">{pending.reason || "—"}</p>
      </div>
      <div className="border-t border-amber-300/40 px-4 py-3">
        <label htmlFor="addr-review-note" className="text-xs text-muted-foreground">
          审批备注（可选）
        </label>
        <textarea
          id="addr-review-note"
          value={note}
          onChange={(e) => setNote(e.target.value)}
          rows={2}
          maxLength={500}
          placeholder="可补充给用户的说明，例如：库存已锁，请确认新地址在配送范围"
          className="mt-1 w-full resize-none rounded-lg border bg-background p-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <div className="mt-2 flex justify-end gap-2">
          <Button
            type="button"
            variant="outline"
            onClick={() => rejectMu.mutate()}
            disabled={rejectMu.isPending || approveMu.isPending}
          >
            {rejectMu.isPending && <Loader2Icon className="animate-spin" />}
            驳回申请
          </Button>
          <Button
            type="button"
            onClick={() => approveMu.mutate()}
            disabled={approveMu.isPending || rejectMu.isPending}
          >
            {approveMu.isPending && <Loader2Icon className="animate-spin" />}
            通过审批
          </Button>
        </div>
      </div>
    </Card>
  )
}

/** 给外部使用的轻量 hook：当存在待审批申请时 disable 发货按钮 */
export function useHasPendingAddressChange(orderCode: string) {
  const q = useQuery<AddressChangeRequest[]>({
    queryKey: queryKeys.addressChanges.adminByOrder(orderCode),
    queryFn: () => addressChangeApi.adminList(orderCode),
  })
  return (q.data ?? []).some((r) => r.status === "pending")
}
