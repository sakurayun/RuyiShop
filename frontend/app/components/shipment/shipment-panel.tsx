import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckCircle2Icon,
  PackageIcon,
  RefreshCwIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Skeleton } from "~/components/ui/skeleton"
import { cn } from "~/lib/utils"
import { ApiError } from "~/lib/api"
import {
  parseShipmentEvents,
  type Shipment,
  type ShipmentStatusValue,
} from "~/lib/api/mall"
import { logisticsApi, SHIPMENT_PHONE_REQUIRED_CODE } from "~/lib/api/logistics"
import { queryKeys } from "~/lib/query-keys"
import { VirtualGiftPanel } from "~/components/virtual-gift/virtual-gift-panel"

import { CarrierBadge } from "./carrier-badge"
import { ShipmentTimeline } from "./shipment-timeline"
import { ShipmentStatusBadge } from "./shipment-status-badge"
import { PhoneTailPrompt } from "./phone-tail-prompt"

type Props = {
  orderCode: string
  productType?: "virtual" | "physical"
  initial?: Shipment | null
  /** "user"=用户侧（受冷却）；"admin"=管理员侧（强制刷新） */
  mode?: "user" | "admin"
  cooldownSeconds?: number
  clientDelivery?: boolean
}

export function ShipmentPanel({
  orderCode,
  productType,
  initial,
  mode = "user",
  cooldownSeconds = 60,
  clientDelivery,
}: Props) {
  const qc = useQueryClient()
  const shipQuery = useQuery({
    queryKey: queryKeys.shipments.byOrder(orderCode),
    queryFn: () => logisticsApi.get(orderCode),
    initialData: initial ?? undefined,
    enabled: productType !== "virtual",
    retry: false,
  })

  // 收件人手机尾号补填弹窗（顺丰等快递查询缺手机号时触发）
  const [phonePromptOpen, setPhonePromptOpen] = React.useState(false)
  const [phoneError, setPhoneError] = React.useState<string | null>(null)

  const refreshMut = useMutation({
    // phoneTail：可选；用户在弹窗 / 抽屉补填后重试时带上。
    mutationFn: (phoneTail?: string) =>
      mode === "admin"
        ? logisticsApi.adminRefresh(orderCode, phoneTail)
        : logisticsApi.userRefresh(orderCode, phoneTail),
    onSuccess: (data) => {
      qc.setQueryData(queryKeys.shipments.byOrder(orderCode), data)
      qc.invalidateQueries({ queryKey: queryKeys.orders.detail(orderCode) })
      setPhonePromptOpen(false)
      setPhoneError(null)
      toast.success("物流已刷新")
      // 用户侧：开始本地冷却计时
      if (mode === "user") triggerCooldown()
    },
    onError: (err: unknown, phoneTail) => {
      // 后端要求补填收件人手机号后四位 → 打开补填弹窗 / 底部抽屉。
      if (
        err instanceof ApiError &&
        err.code === SHIPMENT_PHONE_REQUIRED_CODE
      ) {
        // phoneTail 有值 = 用户刚填的尾号仍查不到，提示重填；为空 = 首次自动刷新失败，静默打开。
        setPhoneError(
          phoneTail ? "这个尾号查不到物流，请核对后重新输入" : null,
        )
        setPhonePromptOpen(true)
        return
      }
      if (err instanceof ApiError && err.status === 429) {
        toast.error("刷新太频繁，请稍后再试")
        triggerCooldown()
        return
      }
      toast.error(
        err instanceof Error ? err.message : "刷新失败，请稍后重试",
      )
    },
  })

  // 本地冷却倒计时（仅 user 模式）
  const [cooldownLeft, setCooldownLeft] = React.useState(0)
  const triggerCooldown = React.useCallback(() => {
    setCooldownLeft(cooldownSeconds)
  }, [cooldownSeconds])
  React.useEffect(() => {
    if (cooldownLeft <= 0) return
    const t = window.setTimeout(() => setCooldownLeft((n) => n - 1), 1000)
    return () => window.clearTimeout(t)
  }, [cooldownLeft])

  // === 虚拟商品：礼物盒（hero + 可下载素材） ===
  if (productType === "virtual") {
    return (
      <VirtualGiftPanel
        orderCode={orderCode}
        clientDelivery={clientDelivery}
      />
    )
  }

  // === 加载中 ===
  if (shipQuery.isPending) {
    return (
      <Card className="flex flex-col gap-3 p-5">
        <Skeleton className="h-5 w-24" />
        <Skeleton className="h-12 w-full rounded-xl" />
        <div className="space-y-2 pt-2">
          <Skeleton className="h-3 w-32" />
          <Skeleton className="h-3 w-3/4" />
          <Skeleton className="h-3 w-2/3" />
        </div>
      </Card>
    )
  }

  // === 实体商品但还未发货 ===
  if (shipQuery.isError || !shipQuery.data) {
    return (
      <Card
        className={cn(
          "relative overflow-hidden p-6 text-center",
          "bg-gradient-to-br from-muted/40 to-background",
        )}
      >
        <div className="mx-auto mb-3 flex size-12 items-center justify-center rounded-2xl bg-background/80 ring-1 ring-inset ring-foreground/10">
          <PackageIcon className="size-5 text-muted-foreground" />
        </div>
        <div className="text-sm font-medium">商家正在打包您的礼物</div>
        <div className="mt-1 text-xs text-muted-foreground">
          发货后将在此处显示物流轨迹
        </div>
      </Card>
    )
  }

  const ship = shipQuery.data
  const events = parseShipmentEvents(ship)
  const refreshedLabel = ship.refreshed_at
    ? formatRelative(ship.refreshed_at)
    : "尚未拉取远端"

  const disabled = refreshMut.isPending || (mode === "user" && cooldownLeft > 0)

  const delivered = ship.status === "delivered"
  const deliveredAt = ship.completed_at ?? ship.last_event_time

  return (
    <div className="flex flex-col gap-3">
      {delivered && (
        <div
          className={cn(
            "flex items-center gap-3 rounded-xl bg-emerald-500/10 px-4 py-3 text-emerald-900 dark:text-emerald-100",
            "motion-safe:animate-in motion-safe:fade-in motion-safe:zoom-in-95 duration-300",
          )}
        >
          <CheckCircle2Icon className="size-5 shrink-0" />
          <div className="min-w-0 flex-1">
            <div className="text-sm font-semibold tracking-tight">
              已签收
            </div>
            {deliveredAt && (
              <div className="text-xs text-emerald-900/70 dark:text-emerald-200/70 tabular-nums">
                签收于 {new Date(deliveredAt).toLocaleString()}
              </div>
            )}
          </div>
        </div>
      )}

      <Card className="flex flex-col gap-4 p-5">
      {/* 头部：状态 + 刷新 */}
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-center gap-2">
          <ShipmentStatusBadge
            status={ship.status as ShipmentStatusValue}
          />
          <span className="text-xs text-muted-foreground tabular-nums">
            {refreshedLabel}
          </span>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={disabled}
          onClick={() => refreshMut.mutate(undefined)}
          className="h-8"
        >
          <RefreshCwIcon
            className={cn(
              "size-3.5 transition-transform duration-700",
              refreshMut.isPending && "animate-spin",
            )}
          />
          <span className="tabular-nums">
            {refreshMut.isPending
              ? "刷新中…"
              : mode === "user" && cooldownLeft > 0
              ? `${cooldownLeft}s 后可刷新`
              : "刷新物流"}
          </span>
        </Button>
      </div>

      {/* 快递公司 + 单号 */}
      <CarrierBadge
        logo={ship.logo}
        carrierName={ship.carrier_name}
        carrierCode={ship.carrier_code}
        trackingNumber={ship.tracking_number}
      />

      {/* 远端错误提示（如 ret_code != 0） */}
      {ship.remote_ret_code != null &&
        ship.remote_ret_code !== 0 &&
        ship.remote_msg && (
          <div className="rounded-lg border border-amber-300/50 bg-amber-50/60 px-3 py-2 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
            来自快递接口的提示：{ship.remote_msg}
          </div>
        )}

      {/* 轨迹 */}
      <ShipmentTimeline
        events={events}
        status={ship.status as ShipmentStatusValue}
      />
      </Card>

      {/* 顺丰等快递查询缺手机号时：补填收件人手机后四位 */}
      <PhoneTailPrompt
        open={phonePromptOpen}
        onOpenChange={(o) => {
          setPhonePromptOpen(o)
          if (!o) setPhoneError(null)
        }}
        onSubmit={(tail) => refreshMut.mutate(tail)}
        submitting={refreshMut.isPending}
        errorText={phoneError}
        carrierName={ship.carrier_name}
      />
    </div>
  )
}

function formatRelative(iso: string): string {
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return iso
  const diffMs = Date.now() - t
  const min = Math.floor(diffMs / 60000)
  if (min < 1) return "刚刚更新"
  if (min < 60) return `${min} 分钟前更新`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr} 小时前更新`
  const day = Math.floor(hr / 24)
  if (day < 30) return `${day} 天前更新`
  return new Date(iso).toLocaleString()
}
