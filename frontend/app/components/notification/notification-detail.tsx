import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "react-router"
import {
  CircleDotIcon,
  ExternalLinkIcon,
  Loader2Icon,
  PackageIcon,
  RefreshCwIcon,
  TruckIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Badge } from "~/components/ui/badge"
import { RichTextView } from "~/components/rich-text-editor"
import { ApiError } from "~/lib/api"
import {
  orderApi,
  parseShipmentEvents,
  type OrderDetail,
  type Shipment,
} from "~/lib/api/mall"
import {
  COMMON_CARRIERS,
  logisticsApi,
  SHIPMENT_STATUS_LABEL,
} from "~/lib/api/logistics"
import { cn } from "~/lib/utils"
import type { Notification } from "~/lib/api/notifications"

// ============================================================================
// 通知展示共享组件：商城前台「消息中心」与后台「通知铃铛」共用同一套卡片 + 详情，
// 确保两端视觉与交互一致。
//
// 详情 NotificationDetailView：把通知正文里的 {订单号} / {快递公司} / {运单号}
// 转成可点击徽章，点击后在详情下方就地展开订单 + 物流时间线，不离开当前弹窗。
// ============================================================================

/**
 * 通知链接只允许站内路径：单个 "/" 开头、不含反斜杠和控制字符，按当前 origin 解析后仍同源，
 * 返回可交给 router 的 path + search + hash；其他值（站外地址、脚本协议等）返回 null，按钮不显示。
 * 服务端写入时已按同样规则校验，这里兜底历史数据。
 */
export function notificationLinkPath(
  raw: string | null | undefined,
): string | null {
  if (!raw || typeof window === "undefined") return null
  if (raw[0] !== "/" || raw.startsWith("//") || raw.includes("\\")) return null
  // eslint-disable-next-line no-control-regex
  if (/[\u0000- \u007f]/.test(raw)) return null
  let u: URL
  try {
    u = new URL(raw, window.location.origin)
  } catch {
    return null
  }
  if (u.origin !== window.location.origin) return null
  return u.pathname + u.search + u.hash
}

/** 把富文本 HTML 去标签转纯文本，供列表预览（line-clamp）使用。 */
export function htmlToText(html: string): string {
  if (!html) return ""
  if (typeof window === "undefined")
    return html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim()
  const div = document.createElement("div")
  div.innerHTML = html
  return (div.textContent || div.innerText || "").trim()
}

// renderDescWithBoldBraces 把列表预览中的 {占位符} 段渲染为加粗：
// 与详情里的徽章语义同源，但列表里空间小、不需可点击，所以仅加粗强调即可。
export function renderDescWithBoldBraces(desc: string): React.ReactNode {
  if (!desc) return null
  const parts: React.ReactNode[] = []
  const re = /\{([^{}\n]{1,60})\}/g
  let cursor = 0
  let m: RegExpExecArray | null
  let i = 0
  while ((m = re.exec(desc))) {
    if (m.index > cursor) parts.push(desc.slice(cursor, m.index))
    parts.push(
      <strong key={i++} className="font-semibold text-foreground">
        {carrierLabel(m[1])}
      </strong>,
    )
    cursor = m.index + m[0].length
  }
  if (cursor === 0) return desc // 没命中则返回原始字符串，避免不必要的数组开销
  if (cursor < desc.length) parts.push(desc.slice(cursor))
  return parts
}

// 已知的快递公司名（中/英），与 logistics.ts 中的 COMMON_CARRIERS 保持一致；
// 顺便加上不带「速运 / 速递」后缀的短称，覆盖人写文案的多样性。
const KNOWN_CARRIERS = new Set<string>([
  "顺丰速运", "圆通速递", "中通快递", "申通快递", "韵达快递",
  "邮政国内", "EMS", "京东物流", "德邦快递", "天天快递", "百世快递", "极兔速递",
  "顺丰", "圆通", "中通", "申通", "韵达", "京东", "德邦", "极兔", "菜鸟", "邮政",
])

// 订单号正则：项目内订单 code 形如 OYYYYMMDDhhmmssXXXXXX（前缀 O + 大写字母数字 15~40）。
const ORDER_CODE_RE = /^O[A-Z0-9]{15,40}$/

// 物流公司英文代号 → 中文展示名：通知正文里出现的 {auto} 等英文代号据此显示为中文。
const CARRIER_CODE_LABELS: Record<string, string> = {
  ...Object.fromEntries(COMMON_CARRIERS.map((c) => [c.code, c.label])),
  auto: "自动", // 覆盖 COMMON_CARRIERS 里的"自动识别"
}

// carrierLabel 把物流代号转成中文展示名；不是已知代号则原样返回。
function carrierLabel(value: string): string {
  return CARRIER_CODE_LABELS[value.trim().toLowerCase()] ?? value
}

// 找出 html 中第一个订单号（可在 {} 内或裸文本）；命中后所有徽章点击都打开这个订单。
function findFirstOrderCode(html: string): string | null {
  if (!html) return null
  const m = /\{?(O[A-Z0-9]{15,40})\}?/.exec(html)
  return m ? m[1] : null
}

// 把通知正文转成"带徽章"的 html：扫描每个文本节点里的 {xxx} 片段，
// 命中订单号 / 快递公司 / 运单号 → 替换为 <button data-chip="...">。
function enrichNotificationHtml(html: string): string {
  if (!html || typeof document === "undefined") return html
  const tpl = document.createElement("template")
  tpl.innerHTML = html
  const walker = document.createTreeWalker(tpl.content, NodeFilter.SHOW_TEXT)
  const tasks: Array<{ node: Text; frag: DocumentFragment }> = []
  let node: Node | null
  while ((node = walker.nextNode())) {
    const text = node.nodeValue ?? ""
    if (text.indexOf("{") < 0) continue
    const frag = document.createDocumentFragment()
    let cursor = 0
    const re = /\{([^{}\n]{1,60})\}/g
    let m: RegExpExecArray | null
    let hit = false
    while ((m = re.exec(text))) {
      const v = m[1].trim()
      let kind: "order" | "carrier" | "tracking" | null = null
      if (ORDER_CODE_RE.test(v)) kind = "order"
      else if (KNOWN_CARRIERS.has(v) || CARRIER_CODE_LABELS[v.toLowerCase()])
        kind = "carrier"
      else if (/^[A-Z0-9]{6,30}$/.test(v)) kind = "tracking"
      if (!kind) continue
      hit = true
      if (m.index > cursor) {
        frag.appendChild(document.createTextNode(text.slice(cursor, m.index)))
      }
      const btn = document.createElement("button")
      btn.type = "button"
      // 快递公司：英文代号（如 auto）转中文展示，data-value 仍存原值供点击逻辑使用。
      btn.textContent = kind === "carrier" ? carrierLabel(v) : v
      btn.setAttribute("data-chip", kind)
      btn.setAttribute("data-value", v)
      btn.className = chipClass(kind)
      frag.appendChild(btn)
      cursor = m.index + m[0].length
    }
    if (!hit) continue
    if (cursor < text.length) {
      frag.appendChild(document.createTextNode(text.slice(cursor)))
    }
    tasks.push({ node: node as Text, frag })
  }
  for (const { node, frag } of tasks) {
    node.parentNode?.replaceChild(frag, node)
  }
  return tpl.innerHTML
}

function chipClass(kind: "order" | "carrier" | "tracking"): string {
  // 让徽章与所在文本行视觉等高：
  //   - h-[1.5em] 跟随当前字号自适应（text-sm 14px × 1.5 ≈ 21px，与外层 leading-7 28px 行高居中后留有舒适气槽）
  //   - inline-flex + items-center 让内部文本垂直居中
  //   - align-middle 把徽章中线对齐到外层 baseline + x-height/2 的位置；leading-none 防止内部 line-height 把它撑高
  const base =
    "mx-0.5 inline-flex h-[1.5em] items-center gap-1 rounded-full px-2 align-middle text-[12px] leading-none font-medium transition-colors duration-150 cursor-pointer select-text focus:outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
  switch (kind) {
    case "order":
      return (
        base +
        " bg-primary/10 text-primary hover:bg-primary/20 font-mono tabular-nums"
      )
    case "carrier":
      return (
        base + " bg-sky-100 text-sky-700 hover:bg-sky-200 dark:bg-sky-950/60 dark:text-sky-300 dark:hover:bg-sky-900"
      )
    case "tracking":
    default:
      return (
        base + " bg-amber-100 text-amber-800 hover:bg-amber-200 dark:bg-amber-950/60 dark:text-amber-300 dark:hover:bg-amber-900 font-mono tabular-nums"
      )
  }
}

/**
 * NotificationDetailView 通知详情视图。
 *
 * 商城前台消息中心、后台通知铃铛共用：标题 + 打开链接 + 时间 + 富文本正文，
 * 正文里的订单号 / 快递公司 / 运单号渲染成可点击徽章，点击就地展开订单 + 物流。
 */
export function NotificationDetailView({
  n,
  onNavigate,
}: {
  n: Notification
  /** 点「打开链接」站内跳转前调用（例如关闭所在弹窗）。 */
  onNavigate?: () => void
}) {
  const navigate = useNavigate()
  const linkPath = React.useMemo(
    () => notificationLinkPath(n.link_url),
    [n.link_url],
  )
  // 同一通知里第一个订单号；用于默认展开内联订单视图 & 给徽章点击作回退目标。
  const linkedOrderCode = React.useMemo(
    () => findFirstOrderCode(n.content),
    [n.content],
  )
  const enrichedHtml = React.useMemo(
    () => enrichNotificationHtml(n.content),
    [n.content],
  )

  // 内联订单视图：通知里只要含订单号就默认展开（订单详情段为常驻可见），
  // 用户切换通知时随 linkedOrderCode 自动重置。
  // 运单号专属（无关联订单）的查询仍可由徽章点击触发。
  const [inline, setInline] = React.useState<
    | { kind: "order"; code: string }
    | { kind: "shipment"; carrier: string; tracking: string }
    | null
  >(() =>
    linkedOrderCode ? { kind: "order", code: linkedOrderCode } : null,
  )
  React.useEffect(() => {
    setInline(linkedOrderCode ? { kind: "order", code: linkedOrderCode } : null)
  }, [n.id, linkedOrderCode])

  // 事件委托：徽章在 RichTextView 渲染出的 DOM 里，通过冒泡到外层 div 上统一处理。
  const onClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement
    const chip = target.closest<HTMLElement>("[data-chip]")
    if (!chip) return
    e.preventDefault()
    const kind = chip.getAttribute("data-chip")
    const value = chip.getAttribute("data-value") ?? ""
    if (kind === "order") {
      setInline({ kind: "order", code: value })
      return
    }
    // carrier / tracking：优先打开同通知里的订单（包含 shipment 信息）；
    // 若通知里没有订单号，退化为仅按运单号查（管理端权限才能用 logisticsApi.adminTest）。
    if (linkedOrderCode) {
      setInline({ kind: "order", code: linkedOrderCode })
      return
    }
    if (kind === "tracking") {
      // 没有上下文订单号：用快递公司 + 运单号尝试一次直查
      const carrier = findAdjacentCarrier(chip) ?? "auto"
      setInline({ kind: "shipment", carrier, tracking: value })
    }
  }

  return (
    <article className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center gap-2">
        <h3 className="flex-1 text-lg font-semibold">{n.title}</h3>
        {linkPath ? (
          <Button
            variant="outline"
            size="sm"
            className="shrink-0"
            onClick={() => {
              onNavigate?.()
              navigate(linkPath)
            }}
          >
            <ExternalLinkIcon className="mr-1 size-3.5" />
            打开链接
          </Button>
        ) : null}
      </header>
      <div className="text-xs text-muted-foreground">
        {new Date(n.created_at).toLocaleString("zh-CN")}
        {n.read_at && " · 已读"}
      </div>
      <div className="text-sm leading-7" onClick={onClick}>
        <RichTextView html={enrichedHtml} />
      </div>

      {/* 内联视图：订单 / 物流 */}
      {inline?.kind === "order" ? (
        <InlineOrderView code={inline.code} />
      ) : inline?.kind === "shipment" ? (
        <InlineShipmentByTracking
          carrier={inline.carrier}
          tracking={inline.tracking}
          onClose={() => setInline(null)}
        />
      ) : null}
    </article>
  )
}

// 在徽章 DOM 中往前找最近的 carrier 徽章作为运单的公司参数。
function findAdjacentCarrier(trackingChip: HTMLElement): string | null {
  let n: HTMLElement | null = trackingChip
  for (let i = 0; i < 8; i++) {
    n = n?.previousElementSibling as HTMLElement | null
    if (!n) break
    if (n.getAttribute?.("data-chip") === "carrier") {
      return n.getAttribute("data-value")
    }
  }
  return null
}

// 内联订单 + 物流时间线（常驻可见，不提供关闭按钮）
function InlineOrderView({ code }: { code: string }) {
  const qc = useQueryClient()
  const q = useQuery({
    queryKey: ["mall", "order", "detail", code],
    queryFn: () => orderApi.get(code),
  })
  const refreshMut = useMutation({
    mutationFn: () => logisticsApi.userRefresh(code),
    onSuccess: () => {
      toast.success("物流已刷新")
      qc.invalidateQueries({ queryKey: ["mall", "order", "detail", code] })
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "刷新失败"),
  })

  return (
    <section className="mt-2 overflow-hidden rounded-xl border bg-card animate-in fade-in slide-in-from-top-1 duration-200">
      <header className="flex items-center gap-2 border-b bg-muted/40 px-3 py-2 text-sm font-semibold">
        <PackageIcon className="size-4 text-primary" />
        订单详情
        <span className="font-mono text-[11px] font-normal tabular-nums text-muted-foreground">
          {code}
        </span>
      </header>
      <div className="p-3">
        {q.isPending ? (
          <InlineLoading />
        ) : q.isError || !q.data ? (
          <p className="py-6 text-center text-xs text-destructive">
            {q.error instanceof Error ? q.error.message : "加载失败"}
          </p>
        ) : (
          <OrderBody
            order={q.data}
            onRefreshShipment={() => refreshMut.mutate()}
            refreshing={refreshMut.isPending}
          />
        )}
      </div>
    </section>
  )
}

function OrderBody({
  order,
  onRefreshShipment,
  refreshing,
}: {
  order: OrderDetail
  onRefreshShipment: () => void
  refreshing: boolean
}) {
  return (
    <div className="flex flex-col gap-3">
      {/* 订单基础信息 */}
      <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
        <Field label="状态">
          <Badge variant="outline" className="text-[10px]">
            {ORDER_STATUS_LABEL[order.status] ?? order.status}
          </Badge>
        </Field>
        <Field label="金额">
          <span className="font-mono tabular-nums">
            {order.total_amount} {order.currency_code}
          </span>
        </Field>
        <Field label="下单时间">
          <span className="font-mono text-[11px] tabular-nums">
            {new Date(order.placed_at).toLocaleString("zh-CN")}
          </span>
        </Field>
        {order.paid_at ? (
          <Field label="支付时间">
            <span className="font-mono text-[11px] tabular-nums">
              {new Date(order.paid_at).toLocaleString("zh-CN")}
            </span>
          </Field>
        ) : null}
      </div>

      {/* 商品 */}
      {order.items?.length ? (
        <div className="rounded-md border bg-background/60">
          {order.items.map((it) => (
            <div
              key={it.id}
              className="flex items-center justify-between gap-2 border-b px-2.5 py-1.5 text-xs last:border-b-0"
            >
              <div className="min-w-0">
                <div className="line-clamp-1 font-medium">{it.product_name}</div>
                {it.sku_spec_text ? (
                  <div className="line-clamp-1 text-[10px] text-muted-foreground">
                    {it.sku_spec_text}
                  </div>
                ) : null}
              </div>
              <span className="font-mono tabular-nums text-muted-foreground">
                × {it.qty}
              </span>
              <span className="font-mono tabular-nums">{it.line_total}</span>
            </div>
          ))}
        </div>
      ) : null}

      {/* 收货地址 */}
      {order.address ? (
        <div className="rounded-md border bg-background/60 px-2.5 py-2 text-xs">
          <div className="font-medium">{order.address.recipient_name} · {order.address.phone}</div>
          <div className="mt-0.5 text-muted-foreground">
            {order.address.province}
            {order.address.city}
            {order.address.district ?? ""}
            {order.address.street ?? ""} {order.address.detail}
          </div>
        </div>
      ) : null}

      {/* 物流 */}
      {order.shipment ? (
        <ShipmentBlock
          shipment={order.shipment}
          onRefresh={onRefreshShipment}
          refreshing={refreshing}
        />
      ) : order.product_type === "physical" ? (
        <p className="rounded-md bg-muted/40 px-2.5 py-2 text-xs text-muted-foreground">
          暂无快递信息
        </p>
      ) : null}
    </div>
  )
}

function ShipmentBlock({
  shipment,
  onRefresh,
  refreshing,
}: {
  shipment: Shipment
  onRefresh?: () => void
  refreshing?: boolean
}) {
  const events = parseShipmentEvents(shipment)
  return (
    <div className="rounded-md border bg-background/60">
      <div className="flex items-center justify-between gap-2 border-b px-2.5 py-2 text-xs">
        <div className="flex items-center gap-1.5 font-semibold">
          <TruckIcon className="size-3.5 text-primary" />
          快递物流
          <Badge variant="outline" className="text-[10px]">
            {SHIPMENT_STATUS_LABEL[shipment.status] ?? shipment.status}
          </Badge>
        </div>
        {onRefresh ? (
          <Button
            variant="ghost"
            size="sm"
            className="h-6 px-1.5 text-[11px]"
            onClick={onRefresh}
            disabled={refreshing}
          >
            <RefreshCwIcon
              className={refreshing ? "size-3 animate-spin" : "size-3"}
            />
            刷新
          </Button>
        ) : null}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-2.5 py-1.5 text-[11px] text-muted-foreground">
        <span>
          {shipment.carrier_name ?? shipment.carrier_code}
        </span>
        <span className="font-mono tabular-nums text-foreground">
          {shipment.tracking_number}
        </span>
        {shipment.refreshed_at ? (
          <span className="ml-auto">
            最近刷新 {new Date(shipment.refreshed_at).toLocaleString("zh-CN")}
          </span>
        ) : null}
      </div>
      <div className="max-h-56 overflow-auto px-2.5 py-2">
        {events.length === 0 ? (
          <p className="py-3 text-center text-[11px] text-muted-foreground">
            暂无物流轨迹
          </p>
        ) : (
          <ol className="space-y-0">
            {events.map((ev, i) => (
              <li key={`${ev.time}-${i}`} className="relative flex gap-2 pb-2 last:pb-0">
                <div className="flex flex-col items-center">
                  <CircleDotIcon
                    className={
                      "mt-0.5 size-3 " +
                      (i === 0
                        ? "text-emerald-600 dark:text-emerald-400"
                        : "text-muted-foreground/60")
                    }
                  />
                  {i < events.length - 1 ? (
                    <span className="my-0.5 w-px flex-1 bg-border" />
                  ) : null}
                </div>
                <div className="flex flex-1 flex-col pb-1">
                  <span
                    className={cn(
                      "text-[11px] leading-5",
                      i === 0
                        ? "font-medium text-emerald-600 dark:text-emerald-400"
                        : "text-muted-foreground",
                    )}
                  >
                    {ev.context}
                  </span>
                  <span className="font-mono text-[10px] text-muted-foreground tabular-nums">
                    {ev.time}
                  </span>
                </div>
              </li>
            ))}
          </ol>
        )}
      </div>
    </div>
  )
}

// 无订单上下文时按 carrier + tracking 直查（要求管理端权限；普通买家会拿到 403）。
function InlineShipmentByTracking({
  carrier,
  tracking,
  onClose,
}: {
  carrier: string
  tracking: string
  onClose: () => void
}) {
  const q = useQuery({
    queryKey: ["mall", "shipment", "lookup", carrier, tracking],
    queryFn: () =>
      logisticsApi.adminTest({
        carrier_code: carrier,
        tracking_number: tracking,
      }),
    retry: false,
  })
  return (
    <section className="mt-2 overflow-hidden rounded-xl border bg-card animate-in fade-in slide-in-from-top-1 duration-200">
      <header className="flex items-center justify-between gap-2 border-b bg-muted/40 px-3 py-2">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <TruckIcon className="size-4 text-primary" />
          物流查询
          <span className="font-mono text-[11px] font-normal tabular-nums text-muted-foreground">
            {carrier} · {tracking}
          </span>
        </div>
        <Button variant="ghost" size="sm" onClick={onClose} className="-mr-1 h-7">
          <XIcon className="size-3.5" />
        </Button>
      </header>
      <div className="p-3">
        {q.isPending ? (
          <InlineLoading />
        ) : q.isError || !q.data ? (
          <p className="py-6 text-center text-xs text-destructive">
            该通知里没有订单号，直接按运单查询失败（需要管理员权限）
          </p>
        ) : (
          <ShipmentBlock shipment={q.data} />
        )}
      </div>
    </section>
  )
}

function InlineLoading() {
  return (
    <div className="flex items-center justify-center gap-2 py-6 text-xs text-muted-foreground">
      <Loader2Icon className="size-3.5 animate-spin" />
      加载中…
    </div>
  )
}

function Field({
  label,
  children,
}: {
  label: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <span className="text-[10px] uppercase tracking-wide text-muted-foreground">
        {label}
      </span>
      <span className="text-xs">{children}</span>
    </div>
  )
}

const ORDER_STATUS_LABEL: Record<string, string> = {
  pending_ops: "待运营处理",
  quoted: "已报价",
  pending_pay: "待支付",
  pending_form: "待填表",
  in_progress: "进行中",
  pending_accept: "待验收",
  completed: "已完成",
  closed: "已关闭",
}
