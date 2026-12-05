import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { TruckIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Field, FieldGroup, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { cn } from "~/lib/utils"

import {
  COMMON_CARRIERS,
  logisticsApi,
  type DispatchInput,
} from "~/lib/api/logistics"
import { queryKeys } from "~/lib/query-keys"

type Props = {
  orderCode: string
  /** "dispatch"=首次发货；"update"=修改单号 */
  mode?: "dispatch" | "update"
  defaults?: Partial<DispatchInput>
  onDone?: () => void
  className?: string
}

export function DispatchForm({
  orderCode,
  mode = "dispatch",
  defaults,
  onDone,
  className,
}: Props) {
  const qc = useQueryClient()
  const [state, setState] = React.useState<DispatchInput>({
    carrier_code: defaults?.carrier_code ?? "auto",
    carrier_name: defaults?.carrier_name ?? "",
    tracking_number: defaults?.tracking_number ?? "",
    sender_phone: defaults?.sender_phone ?? "",
    receiver_phone: defaults?.receiver_phone ?? "",
    note: defaults?.note ?? "",
  })

  const submitMut = useMutation({
    mutationFn: (input: DispatchInput) =>
      mode === "dispatch"
        ? logisticsApi.adminDispatch(orderCode, input)
        : logisticsApi.adminUpdate(orderCode, input),
    onSuccess: (data) => {
      qc.setQueryData(queryKeys.shipments.byOrder(orderCode), data)
      qc.invalidateQueries({ queryKey: queryKeys.orders.detail(orderCode) })
      toast.success(mode === "dispatch" ? "发货成功，已开始追踪物流" : "已更新单号")
      onDone?.()
    },
    onError: (err: unknown) => {
      toast.error(err instanceof Error ? err.message : "提交失败")
    },
  })

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    if (!state.tracking_number?.trim()) {
      toast.error("请填写运单号")
      return
    }
    submitMut.mutate({
      ...state,
      tracking_number: state.tracking_number.trim(),
      carrier_code: state.carrier_code || "auto",
    })
  }

  return (
    <form onSubmit={onSubmit} className={cn("flex flex-col gap-4", className)}>
      <FieldGroup>
        <Field>
          <FieldLabel>快递公司</FieldLabel>
          <Select
            value={state.carrier_code}
            onValueChange={(v) =>
              setState((s) => ({ ...s, carrier_code: v }))
            }
          >
            <SelectTrigger>
              <SelectValue placeholder="选择快递公司" />
            </SelectTrigger>
            <SelectContent>
              {COMMON_CARRIERS.map((c) => (
                <SelectItem key={c.code} value={c.code}>
                  {c.label}
                  <span className="ml-2 font-mono text-xs text-muted-foreground">
                    {c.code}
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>

        <Field>
          <FieldLabel>运单号</FieldLabel>
          <Input
            value={state.tracking_number}
            onChange={(e) =>
              setState((s) => ({ ...s, tracking_number: e.target.value }))
            }
            placeholder="如 YT6493188734653"
            className="font-mono tabular-nums"
            autoFocus
          />
        </Field>

        <div className="grid grid-cols-2 gap-3">
          <Field>
            <FieldLabel>收件人电话（可选）</FieldLabel>
            <Input
              value={state.receiver_phone}
              onChange={(e) =>
                setState((s) => ({ ...s, receiver_phone: e.target.value }))
              }
              placeholder="部分快递公司必需"
            />
          </Field>
          <Field>
            <FieldLabel>寄件人电话（可选）</FieldLabel>
            <Input
              value={state.sender_phone}
              onChange={(e) =>
                setState((s) => ({ ...s, sender_phone: e.target.value }))
              }
            />
          </Field>
        </div>

        <Field>
          <FieldLabel>备注（可选）</FieldLabel>
          <Input
            value={state.note}
            onChange={(e) =>
              setState((s) => ({ ...s, note: e.target.value }))
            }
            placeholder="例如：已附礼物卡片"
          />
        </Field>
      </FieldGroup>

      <Button
        type="submit"
        disabled={submitMut.isPending || !state.tracking_number.trim()}
        className="self-start"
      >
        <TruckIcon className="size-4" />
        {submitMut.isPending
          ? "提交中…"
          : mode === "dispatch"
          ? "确认发货"
          : "保存单号"}
      </Button>
    </form>
  )
}
