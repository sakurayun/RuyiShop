import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckCircle2Icon,
  CircleMinusIcon,
  CircleXIcon,
  ClockIcon,
  Loader2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { ApiError } from "~/lib/api"
import {
  addressChangeApi,
  type AddressChangeRequest,
  type AddressChangeStatus,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

const STATUS_STYLE: Record<AddressChangeStatus, string> = {
  pending:
    "bg-amber-50 text-amber-950 ring-1 ring-inset ring-amber-600/25 dark:bg-amber-500/10 dark:text-amber-100",
  approved:
    "bg-emerald-50 text-emerald-950 ring-1 ring-inset ring-emerald-600/25 dark:bg-emerald-500/10 dark:text-emerald-100",
  rejected:
    "bg-rose-50 text-rose-950 ring-1 ring-inset ring-rose-600/25 dark:bg-rose-500/10 dark:text-rose-100",
  canceled:
    "bg-muted text-foreground ring-1 ring-inset ring-foreground/10",
}

const STATUS_LABEL: Record<AddressChangeStatus, string> = {
  pending: "等待商家审批",
  approved: "改址申请已通过",
  rejected: "改址申请已驳回",
  canceled: "已撤回申请",
}

function StatusIcon({ status }: { status: AddressChangeStatus }) {
  switch (status) {
    case "pending":
      return <ClockIcon className="size-4" />
    case "approved":
      return <CheckCircle2Icon className="size-4" />
    case "rejected":
      return <CircleXIcon className="size-4" />
    default:
      return <CircleMinusIcon className="size-4" />
  }
}

type Props = {
  orderCode: string
  /** 是否为商家视角 */
  asAdmin?: boolean
  /** 用户视角下显示"申请修改"按钮的回调（商家视角忽略） */
  onRequestChange?: () => void
  /**
   * 外层白卡壳样式：传入时把横幅套进该 div（shop 详情页统一卡片风格用）。
   * 不传则直接渲染内容（mall 详情页用法）。横幅无内容时整体返回 null，
   * 不会留下空壳——所以壳必须由组件自己渲染，调用方不要再手动套 div。
   */
  frameClassName?: string
}

export function AddressChangeBanner({
  orderCode,
  asAdmin,
  onRequestChange,
  frameClassName,
}: Props) {
  const qc = useQueryClient()
  const queryFn = asAdmin
    ? () => addressChangeApi.adminList(orderCode)
    : () => addressChangeApi.myList(orderCode)
  const queryKey = asAdmin
    ? queryKeys.addressChanges.adminByOrder(orderCode)
    : queryKeys.addressChanges.byOrder(orderCode)

  const listQ = useQuery<AddressChangeRequest[]>({
    queryKey,
    queryFn,
  })
  const list = listQ.data ?? []
  const latest = list[0]

  const cancelMu = useMutation({
    mutationFn: (id: number) => addressChangeApi.cancel(orderCode, id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey })
      toast.success("已撤回")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "失败"),
  })

  if (listQ.isLoading) return null

  // 有内容才套白卡壳；无内容时下面的分支直接 return null，外壳也一并不渲染。
  const withFrame = (node: React.ReactNode) =>
    frameClassName ? <div className={frameClassName}>{node}</div> : node

  // 用户视角：无任何申请记录时，仅在调用方需要展示"申请修改"按钮时显示一个提示行
  if (!latest && !asAdmin && onRequestChange) {
    return withFrame(
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-muted/40 px-4 py-2.5 text-sm">
        <span className="text-muted-foreground">
          如需修改收货地址，可向商家发起申请
        </span>
        <Button size="sm" variant="outline" className="h-9" onClick={onRequestChange}>
          修改地址
        </Button>
      </div>,
    )
  }
  if (!latest) return null

  return withFrame(
    <div
      className={cn(
        "rounded-xl px-4 py-3 transition-colors duration-200",
        STATUS_STYLE[latest.status],
      )}
      role="status"
      aria-live="polite"
    >
      <div className="flex flex-wrap items-start gap-3">
        <span className="mt-0.5 shrink-0">
          <StatusIcon status={latest.status} />
        </span>
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium">
            {STATUS_LABEL[latest.status]}
            <span className="ml-2 text-xs opacity-80">
              提交于 {new Date(latest.created_at).toLocaleString()}
            </span>
          </div>
          <div className="mt-1 text-xs">
            <span className="opacity-70">原因：</span>
            <span className="opacity-95">{latest.reason || "—"}</span>
          </div>
          {latest.review_note && (
            <div className="mt-0.5 text-xs">
              <span className="opacity-70">
                {latest.status === "approved" ? "通过备注" : "驳回理由"}：
              </span>
              <span className="opacity-95">{latest.review_note}</span>
            </div>
          )}
          {latest.status === "approved" && (
            <div className="mt-1.5 rounded-lg bg-white/60 px-2 py-1 text-xs dark:bg-white/5">
              新地址：{latest.new_recipient_name} {latest.new_phone}{" "}
              {latest.new_province}
              {latest.new_city}
              {latest.new_district}
              {latest.new_detail}
            </div>
          )}
        </div>
        {!asAdmin && latest.status === "pending" && (
          <Button
            size="sm"
            variant="outline"
            className="h-9 shrink-0 bg-white/80 dark:bg-white/5"
            onClick={() => cancelMu.mutate(latest.id)}
            disabled={cancelMu.isPending}
          >
            {cancelMu.isPending && <Loader2Icon className="animate-spin" />}
            撤回申请
          </Button>
        )}
        {!asAdmin &&
          (latest.status === "rejected" ||
            latest.status === "canceled") &&
          onRequestChange && (
            <Button
              size="sm"
              variant="outline"
              className="h-9 shrink-0 bg-white/80 dark:bg-white/5"
              onClick={onRequestChange}
            >
              重新申请
            </Button>
          )}
      </div>
    </div>,
  )
}
