import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CheckCircle2Icon, PackageIcon } from "lucide-react"
import { toast } from "sonner"

import { ApiError } from "~/lib/api"
import {
  addressChangeApi,
  type UserAddress,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"

import { AddressPickerDialog } from "./address-picker-dialog"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  orderCode: string
}

/** 用于"未关联地址"的实体订单首次补录。无审批，提交即生效。 */
export function AddressFillDialog({ open, onOpenChange, orderCode }: Props) {
  const qc = useQueryClient()
  const submitMu = useMutation({
    mutationFn: (id: number) => addressChangeApi.setInitial(orderCode, id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.orders.detail(orderCode) })
      qc.invalidateQueries({ queryKey: queryKeys.orders.all })
      toast.success("收货地址已保存，订单可正常发货")
      onOpenChange(false)
    },
    onError: (e) => {
      toast.error(e instanceof ApiError ? e.message : "提交失败")
    },
  })

  const onConfirm = (a: UserAddress) => {
    submitMu.mutate(a.id)
  }

  return (
    <AddressPickerDialog
      open={open}
      onOpenChange={onOpenChange}
      onConfirm={onConfirm}
      title="补录收货地址"
      subtitle="保存后立即生效，无需商家审批"
      confirmText={submitMu.isPending ? "保存中…" : "保存地址"}
      confirmDisabled={submitMu.isPending}
      topBanner={
        <div className="flex flex-col gap-2.5">
          {/* 流程提示：emerald 系，与改址的 amber 形成对比 */}
          <div className="flex items-start gap-2 rounded-lg bg-emerald-50/70 px-3 py-2 text-xs text-emerald-950 ring-1 ring-inset ring-emerald-600/20 dark:bg-emerald-500/10 dark:text-emerald-100">
            <CheckCircle2Icon
              className="mt-0.5 size-3.5 shrink-0 text-emerald-700 dark:text-emerald-300"
              aria-hidden
            />
            <p className="leading-relaxed">
              保存后<strong className="font-semibold">立即生效</strong>
              ，订单将进入正常发货流程。订单发货后将无法再修改地址。
            </p>
          </div>

          {/* 订单信息行 */}
          <div className="flex items-center gap-2 rounded-lg border bg-muted/30 px-3 py-2">
            <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-sky-50 text-sky-700 ring-1 ring-inset ring-sky-600/20 dark:bg-sky-500/10 dark:text-sky-300">
              <PackageIcon className="size-3.5" aria-hidden />
            </span>
            <div className="min-w-0 flex-1">
              <div className="text-[11px] uppercase tracking-wide text-muted-foreground">
                正在为订单补录地址
              </div>
              <div className="truncate font-mono text-sm tabular-nums text-foreground">
                {orderCode}
              </div>
            </div>
          </div>
        </div>
      }
    />
  )
}
