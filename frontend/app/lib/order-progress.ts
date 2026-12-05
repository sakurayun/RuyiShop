import type { OrderDetail } from "./api/mall"

export type OrderProgressStep = { label: string; done: boolean; time?: string | null; missingTime?: string }

/** 售后触发撤权不等于资金已退完，不能用巡检或关单时间填充。 */
export function orderRefundStep(order: OrderDetail): OrderProgressStep | null {
  const redemption = order.ops?.redemption
  if (!redemption?.refunded_at && !redemption?.revoked_at) return null
  const time = redemption.refunded_at
  const completed = !!time && Number.isFinite(Date.parse(time))
  return {
    label: completed ? "B站退款完成" : "B站退款",
    done: completed,
    time: completed ? time : undefined,
    missingTime: "完成时间未获取",
  }
}

/** 购买已发生但时间可能缺失，不能把该节点标成等待付款。 */
export function orderPurchaseStep(order: OrderDetail): OrderProgressStep | null {
  const redemption = order.ops?.redemption
  const channel = order.ops?.channel
  if (!redemption && order.source !== "bili_workshop" && channel !== "redeem_shop" && channel !== "redeem_workshop") return null
  const shop = redemption?.source ? redemption.source === "shop" : channel === "redeem_shop"
  const time = redemption?.purchased_at
  return {
    label: shop ? "小店购买" : "工坊购买",
    done: true,
    time: time && Number.isFinite(Date.parse(time)) ? time : undefined,
    missingTime: "购买时间未获取",
  }
}

/** 保留商城下单、兑换及交付节点，在其之前补上B站实际购买。 */
export function orderProgressSteps(order: OrderDetail): OrderProgressStep[] {
  const purchase = orderPurchaseStep(order)
  const completed = order.status === "completed"
  const ship = order.shipment
  const paid = !!order.paid_at || !["pending_ops", "quoted", "pending_pay"].includes(order.status)
  const start: OrderProgressStep[] = [
    ...(purchase ? [purchase] : []),
    { label: "下单", done: true, time: order.placed_at },
    { label: purchase ? "兑换" : "付款", done: paid, time: purchase ? order.ops?.redemption?.created_at ?? order.paid_at : order.paid_at },
  ]
  const refund = orderRefundStep(order)
  if (order.status === "closed" && refund) {
    const closed: OrderProgressStep = { label: "商城关单", done: true, time: order.closed_at }
    // 商城可能在售后处理中先关单，按真实时间排列两种独立事件。
    const refundFirst = refund.time && order.closed_at && Date.parse(refund.time) <= Date.parse(order.closed_at)
    return [...start, ...(refundFirst ? [refund, closed] : [closed, refund])]
  }
  return [
    ...start,
    ...(order.product_type === "physical"
      ? [
          { label: "发货", done: !!ship || completed, time: ship?.dispatched_at ?? ship?.created_at },
          { label: "签收", done: ship?.status === "delivered" || completed, time: ship?.status === "delivered" ? ship.completed_at : undefined },
        ]
      : [{ label: "交付", done: order.status === "pending_accept" || completed }]),
    { label: "完成", done: completed },
  ]
}
