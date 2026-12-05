import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ArrowRightIcon, InfoIcon, MapPinIcon } from "lucide-react"
import { toast } from "sonner"

import { ApiError } from "~/lib/api"
import {
  addressChangeApi,
  type AddressChangeInput,
  type UserAddress,
} from "~/lib/api/address"
import { orderApi, type OrderAddressSnapshot } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"

import { AddressPickerDialog } from "./address-picker-dialog"

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  orderCode: string
  /** 订单当前已绑定的收货地址（用于在弹窗顶部展示对比卡） */
  currentAddress?: OrderAddressSnapshot | null
  /**
   * approval（默认）：提交改址申请，需商家审批。
   * gift：礼物订单专属，直接覆盖收货地址、无需审批、可多次。
   */
  mode?: "approval" | "gift"
}

const REASON_MAX = 500
const REASON_MIN = 4

export function AddressChangeDialog({
  open,
  onOpenChange,
  orderCode,
  currentAddress,
  mode = "approval",
}: Props) {
  const qc = useQueryClient()
  const isGift = mode === "gift"
  const [reason, setReason] = React.useState("")
  const [reasonTouched, setReasonTouched] = React.useState(false)

  React.useEffect(() => {
    if (!open) {
      setReason("")
      setReasonTouched(false)
    }
  }, [open])

  const submitMu = useMutation<unknown, unknown, AddressChangeInput>({
    mutationFn: (input: AddressChangeInput) =>
      isGift
        ? orderApi.giftSetAddress(orderCode, {
            new_recipient_name: input.new_recipient_name,
            new_phone: input.new_phone,
            new_province: input.new_province,
            new_city: input.new_city,
            new_district: input.new_district,
            new_street: input.new_street,
            new_detail: input.new_detail,
          })
        : addressChangeApi.create(orderCode, input),
    onSuccess: () => {
      qc.invalidateQueries({
        queryKey: queryKeys.addressChanges.byOrder(orderCode),
      })
      qc.invalidateQueries({ queryKey: queryKeys.orders.detail(orderCode) })
      toast.success(isGift ? "收货地址已更新" : "已提交，请等待商家审批")
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "提交失败"),
  })

  const reasonTrim = reason.trim()
  const reasonError =
    reasonTouched && reasonTrim.length < REASON_MIN
      ? `请至少填写 ${REASON_MIN} 个字`
      : null
  const reasonOK = reasonTrim.length >= REASON_MIN

  const onConfirm = (a: UserAddress) => {
    if (!isGift) {
      setReasonTouched(true)
      if (!reasonOK) {
        toast.error("请填写修改原因")
        return
      }
    }
    submitMu.mutate({
      new_recipient_name: a.recipient_name,
      new_phone: a.phone,
      new_province: a.province,
      new_city: a.city,
      new_district: a.district,
      new_street: a.street,
      new_detail: a.detail,
      source_address_id: a.id,
      reason: isGift ? "" : reasonTrim,
    })
  }

  return (
    <AddressPickerDialog
      open={open}
      onOpenChange={onOpenChange}
      onConfirm={onConfirm}
      title="修改收货地址"
      subtitle={
        isGift ? "礼物订单可直接修改，保存后立即生效" : "提交后由商家审批，发货前生效"
      }
      confirmText={
        submitMu.isPending
          ? isGift
            ? "保存中…"
            : "提交中…"
          : isGift
            ? "保存修改"
            : "提交申请"
      }
      confirmDisabled={(!isGift && !reasonOK) || submitMu.isPending}
      topBanner={
        <div className="flex flex-col gap-3">
          {/* 流程提示 */}
          <div className="flex items-start gap-2 rounded-lg bg-amber-50/70 px-3 py-2 text-xs text-amber-950 ring-1 ring-inset ring-amber-600/20 dark:bg-amber-500/10 dark:text-amber-100">
            <InfoIcon
              className="mt-0.5 size-3.5 shrink-0 text-amber-700 dark:text-amber-300"
              aria-hidden
            />
            <p className="leading-relaxed">
              {isGift ? (
                <>
                  这是一份礼物订单，
                  <strong className="font-semibold">修改后立即生效、无需审批</strong>
                  ，截止时间前可多次修改；订单发货后将无法再修改。
                </>
              ) : (
                <>
                  修改收货地址
                  <strong className="font-semibold">需要商家审批</strong>
                  通过后才会生效，订单发货后将无法再修改。
                </>
              )}
            </p>
          </div>

          {/* 当前地址对比卡 */}
          {currentAddress && (
            <div className="rounded-lg border bg-muted/30 px-3 py-2.5">
              <div className="mb-1.5 flex items-center gap-1.5 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
                <MapPinIcon className="size-3.5" aria-hidden />
                当前地址
                <ArrowRightIcon
                  className="ml-1 size-3.5 text-muted-foreground/60"
                  aria-hidden
                />
                <span className="text-foreground/70 normal-case tracking-normal">
                  请在下方选择新地址
                </span>
              </div>
              <div className="flex flex-wrap items-baseline gap-2 text-sm">
                <span className="font-medium">
                  {currentAddress.recipient_name}
                </span>
                <span className="tabular-nums text-muted-foreground">
                  {currentAddress.phone}
                </span>
              </div>
              <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                {currentAddress.province}
                {currentAddress.city}
                {currentAddress.district}
                {currentAddress.street}
                {currentAddress.detail}
              </p>
            </div>
          )}
        </div>
      }
      footerExtra={
        isGift ? undefined : (
        <div className="border-t bg-muted/20 px-5 py-3">
          <div className="flex items-center justify-between">
            <label
              htmlFor="addr-change-reason"
              className="text-xs font-medium text-foreground"
            >
              修改原因
              <span className="ml-0.5 text-rose-600" aria-hidden>
                *
              </span>
            </label>
            <span
              className={
                "text-[11px] tabular-nums " +
                (reason.length > REASON_MAX * 0.9
                  ? "text-amber-700"
                  : "text-muted-foreground")
              }
            >
              {reason.length}/{REASON_MAX}
            </span>
          </div>
          <textarea
            id="addr-change-reason"
            value={reason}
            onChange={(e) => setReason(e.target.value.slice(0, REASON_MAX))}
            onBlur={() => setReasonTouched(true)}
            rows={2}
            aria-required="true"
            aria-invalid={!!reasonError}
            aria-describedby={
              reasonError ? "addr-change-reason-error" : "addr-change-reason-hint"
            }
            placeholder="例如：临时换到公司收货 / 原地址输错门牌号"
            className={
              "mt-1 w-full resize-none rounded-lg border bg-background p-2 text-sm outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50 " +
              (reasonError
                ? "border-rose-400 focus-visible:ring-rose-500/30"
                : "")
            }
          />
          {reasonError ? (
            <p
              id="addr-change-reason-error"
              role="alert"
              className="mt-1 text-[11px] text-rose-600"
            >
              {reasonError}
            </p>
          ) : (
            <p
              id="addr-change-reason-hint"
              className="mt-1 text-[11px] text-muted-foreground"
            >
              说明清楚有助于商家更快审批
            </p>
          )}
        </div>
        )
      }
    />
  )
}
