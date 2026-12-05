import assert from "node:assert/strict"
import test from "node:test"
import { orderProgressSteps, orderPurchaseStep, orderRefundStep } from "./order-progress.ts"

const order = { source: "bili_workshop", status: "completed", product_type: "virtual", placed_at: "2026-10-15T01:00:00Z", paid_at: "2026-10-15T01:00:01Z" }
for (const source of ["workshop", "shop"]) {
  test(`${source}: purchase precedes redemption and retains distinct times`, () => {
    const purchased_at = "2026-10-01T00:00:00Z"
    const created_at = "2026-10-15T01:00:02Z"
    const steps = orderProgressSteps({ ...order, ops: { channel: `redeem_${source}`, redemption: { source, purchased_at, created_at } } })
    assert.deepEqual(steps.map(s => s.label), [source === "shop" ? "小店购买" : "工坊购买", "下单", "兑换", "交付", "完成"])
    assert.equal(steps[0].time, purchased_at)
    assert.equal(steps[2].time, created_at)
    assert.equal(steps.findIndex(s => !s.done), -1)
  })
}
test("legacy missing or invalid purchase time does not imply pending purchase", () => {
  for (const purchased_at of [undefined, null, "invalid"]) {
    const step = orderPurchaseStep({ ...order, ops: { channel: "redeem_shop", redemption: { source: "shop", purchased_at } } })
    assert.equal(step.label, "小店购买")
    assert.equal(step.done, true)
    assert.equal(step.time, undefined)
    assert.equal(step.missingTime, "购买时间未获取")
  }
})
test("physical redemption retains shipping and receipt steps", () => {
  assert.deepEqual(orderProgressSteps({ ...order, product_type: "physical" }).map(s => s.label), ["工坊购买", "下单", "兑换", "发货", "签收", "完成"])
})
test("ordinary pending payment remains unchanged", () => {
  const normal = { ...order, source: "", status: "pending_pay", paid_at: null }
  assert.equal(orderPurchaseStep(normal), null)
  const steps = orderProgressSteps(normal)
  assert.deepEqual(steps.map(s => s.label), ["下单", "付款", "交付", "完成"])
  assert.equal(steps.findIndex(s => !s.done), 1)
})
test("closed redemption retains purchase metadata", () => {
  const step = orderPurchaseStep({ ...order, status: "closed", ops: { redemption: { source: "shop", purchased_at: "2026-10-01T00:00:00Z" } } })
  assert.equal(step.label, "小店购买")
  assert.equal(step.time, "2026-10-01T00:00:00Z")
})

for (const source of ["workshop", "shop"]) {
  test(`${source}: actual refund time is distinct from detection and close time`, () => {
    const refunded_at = "2026-10-15T02:00:00Z"
    const closed_at = "2026-10-15T03:00:00Z"
    const refunded = { ...order, status: "closed", closed_at, ops: { redemption: { source, refunded_at, revoked_at: closed_at } } }
    const steps = orderProgressSteps(refunded)
    assert.deepEqual(steps.slice(-2).map(s => s.label), ["B站退款完成", "商城关单"])
    assert.equal(orderRefundStep(refunded).time, refunded_at)
    assert.equal(steps.at(-1).time, closed_at)
  })
}

test("refund finishing after closure follows closure on timeline", () => {
  const steps = orderProgressSteps({ ...order, status: "closed", closed_at: "2026-10-15T02:00:00Z", ops: { redemption: { refunded_at: "2026-10-15T03:00:00Z" } } })
  assert.deepEqual(steps.slice(-2).map(s => s.label), ["商城关单", "B站退款完成"])
})

test("missing actual time never falls back to revocation, check or close time", () => {
  for (const refunded_at of [undefined, null, "invalid"]) {
    const refunded = { ...order, status: "closed", closed_at: order.paid_at, ops: { redemption: { refunded_at, revoked_at: order.paid_at, refund_checked_at: order.paid_at } } }
    assert.deepEqual(orderRefundStep(refunded), { label: "B站退款", done: false, time: undefined, missingTime: "完成时间未获取" })
    assert.equal(orderProgressSteps(refunded).at(-1).time, undefined)
  }
})

test("ordinary closure does not imply a Bilibili refund", () => {
  assert.equal(orderRefundStep({ ...order, status: "closed", closed_at: order.paid_at }), null)
})

test("manually restored order keeps its active fulfillment progress", () => {
  const restored = { ...order, status: "pending_accept", ops: { redemption: { revoked_at: order.paid_at, refunded_at: order.paid_at } } }
  assert.equal(orderProgressSteps(restored).at(-1).label, "完成")
  assert.equal(orderProgressSteps(restored).at(-1).done, false)
  assert.equal(orderRefundStep(restored).time, order.paid_at)
})
