import * as React from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { Link } from "react-router"
import {
  CheckCircle2Icon,
  CircleDashedIcon,
  CircleXIcon,
  ExternalLinkIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Skeleton } from "~/components/ui/skeleton"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import {
  formatWorkshopFen,
  workshopApi,
  type AdminRedemptionDetail,
  type AdminRedemptionQuery,
  type AdminRedemptionRow,
} from "~/lib/api/bili-workshop"

const SIZE = 20

const ORDER_STATUS: Record<string, string> = {
  pending_ops: "待报价",
  quoted: "已报价",
  pending_pay: "待支付",
  pending_form: "待填表",
  in_progress: "履约中",
  pending_accept: "待验收",
  completed: "已完成",
  closed: "已关闭",
}
const RESULT_LABEL: Record<string, string> = {
  success: "成功",
  failed: "失败（计入）",
  error: "失败（不计入）",
  blocked: "已禁用，拦截",
  need_address: "待选地址",
}
const ENTRY_LABEL: Record<string, string> = {
  global: "快捷兑换",
  product: "商品页",
}
function time(s?: string) {
  if (!s) return "—"
  const d = new Date(s)
  return Number.isNaN(d.getTime())
    ? "—"
    : d.toLocaleString("zh-CN", { hour12: false })
}

const sourceName = (s: string) => (s === "shop" ? "小店" : "工坊")

function buyerName(r: AdminRedemptionRow) {
  return r.buyer_nickname || r.buyer_username || `用户 #${r.buyer_user_id}`
}

/**
 * 订单兑换管理（超管）：全局的工坊 / 小店订单兑换记录。点开一条看完整流程：
 * 提交兑换 → 查单命中 → 规格匹配 → 商城订单 → 应用授权 → 退款巡检。
 */
export default function WorkshopRedemptionsPage() {
  return (
    <SuperAdminGate>
      <div className="flex min-w-0 flex-col gap-6 p-6">
        <header>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            订单兑换管理
          </h1>
          <p className="mt-1 max-w-3xl text-sm text-pretty text-muted-foreground">
            全部店铺的B站工坊 /
            小店订单兑换记录。点开一条可以看到这次兑换的完整流程：
            用户提交、命中哪家B站店铺与规格、生成的商城订单、应用授权，以及退款巡检结果。兑换的输入防刷与禁用用户见
            <Link to="/owner/system/workshop-redeem" className="mx-1 underline">
              兑换统计
            </Link>
            。
          </p>
        </header>
        <RedemptionList />
      </div>
    </SuperAdminGate>
  )
}

function RedemptionList() {
  const { open } = useRightPanel()
  const [draft, setDraft] = React.useState("")
  const [q, setQ] = React.useState<AdminRedemptionQuery>({ page: 1 })
  const query = useQuery({
    queryKey: ["bili-workshop", "admin-redemptions", q],
    queryFn: () => workshopApi.adminRedemptions({ ...q, size: SIZE }),
    placeholderData: keepPreviousData,
  })
  const set = (patch: Partial<AdminRedemptionQuery>) =>
    setQ((prev) => ({ ...prev, ...patch, page: patch.page ?? 1 }))
  const data = query.data
  const pages = data ? Math.max(1, Math.ceil(data.total / SIZE)) : 1
  const sm = data?.summary

  const showDetail = (r: AdminRedemptionRow) =>
    open({
      title: `兑换流程 · B站订单 ${r.external_order_id}`,
      content: <RedemptionFlow id={r.id} />,
    })

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <SummaryCard
          label="兑换"
          value={sm?.total}
          hint={sm ? `共 ${sm.qty} 件` : undefined}
        />
        <SummaryCard label="小店" value={sm?.shop} />
        <SummaryCard label="工坊" value={sm?.workshop} />
        <SummaryCard label="已退款撤销" value={sm?.revoked} tone="bad" />
      </div>

      <Card className="min-w-0 gap-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <form
            className="flex min-w-[260px] flex-1 gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              set({ keyword: draft.trim() })
            }}
          >
            <Input
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              placeholder="B站订单号 / 商城订单号 / 用户 / B站昵称或UID / 商品 / 规格"
            />
            <Button type="submit" variant="outline">
              搜索
            </Button>
          </form>
          <FilterSelect
            label="来源"
            value={q.source ?? ""}
            onChange={(v) =>
              set({ source: v as AdminRedemptionQuery["source"] })
            }
            options={[
              ["", "全部来源"],
              ["shop", "小店"],
              ["workshop", "工坊"],
            ]}
          />
          <FilterSelect
            label="状态"
            value={q.status ?? ""}
            onChange={(v) =>
              set({ status: v as AdminRedemptionQuery["status"] })
            }
            options={[
              ["", "全部状态"],
              ["valid", "有效"],
              ["revoked", "已退款撤销"],
            ]}
          />
        </div>

        {query.isPending ? (
          <div className="flex flex-col gap-2">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-12 w-full rounded-lg" />
            ))}
          </div>
        ) : query.error ? (
          <p role="alert" className="text-sm text-destructive">
            加载失败：{query.error.message}
          </p>
        ) : data!.items.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted-foreground">
            没有匹配的兑换记录
          </p>
        ) : (
          <div
            className={`w-0 min-w-full overflow-x-auto transition-opacity ${query.isFetching ? "opacity-60" : ""}`}
          >
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>兑换时间</TableHead>
                  <TableHead>B站订单</TableHead>
                  <TableHead>B站买家 / 商城用户</TableHead>
                  <TableHead>商品与规格</TableHead>
                  <TableHead>店铺</TableHead>
                  <TableHead>商城订单</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {data!.items.map((r) => (
                  <TableRow
                    key={r.id}
                    className="cursor-pointer"
                    onClick={() => showDetail(r)}
                  >
                    <TableCell className="text-xs whitespace-nowrap text-muted-foreground tabular-nums">
                      {time(r.created_at)}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-col gap-1">
                        <span className="font-mono text-xs tabular-nums">
                          {r.external_order_id}
                        </span>
                        <span className="flex gap-1">
                          <Badge variant="outline">
                            {sourceName(r.source)}
                          </Badge>
                          {r.revoked_at && (
                            <Badge variant="destructive">已退款</Badge>
                          )}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell className="text-sm">
                      <p className="max-w-[160px] truncate">
                        {r.bili_name ||
                          (r.bili_mid ? `UID ${r.bili_mid}` : "—")}
                      </p>
                      <p className="max-w-[160px] truncate text-xs text-muted-foreground">
                        {buyerName(r)}
                      </p>
                    </TableCell>
                    <TableCell>
                      <div className="flex max-w-[280px] items-center gap-2">
                        {r.product_cover ? (
                          <img
                            src={r.product_cover}
                            alt=""
                            width={32}
                            height={32}
                            loading="lazy"
                            className="size-8 shrink-0 rounded object-cover"
                          />
                        ) : null}
                        <div className="min-w-0">
                          <p className="truncate text-sm">
                            {r.product_name} × {r.qty}
                          </p>
                          <p
                            className="truncate text-xs text-muted-foreground"
                            title={r.external_label}
                          >
                            {r.sku_spec_text || r.external_label || "—"}
                          </p>
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className="text-sm">
                      <p className="max-w-[140px] truncate">
                        {r.account_label}
                      </p>
                      <p className="max-w-[140px] truncate text-xs text-muted-foreground">
                        {r.merchant_name}
                      </p>
                    </TableCell>
                    <TableCell className="text-sm">
                      <p className="font-mono text-xs">{r.order_code || "—"}</p>
                      <p className="text-xs text-muted-foreground">
                        {ORDER_STATUS[r.order_status] ?? r.order_status}
                      </p>
                    </TableCell>
                    <TableCell>
                      <Button variant="ghost" size="sm">
                        流程
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
        {pages > 1 && (
          <div className="flex items-center justify-end gap-2 text-sm">
            <Button
              variant="outline"
              size="sm"
              disabled={(q.page ?? 1) <= 1 || query.isFetching}
              onClick={() => set({ page: (q.page ?? 1) - 1 })}
            >
              上一页
            </Button>
            <span className="text-muted-foreground tabular-nums">
              {q.page ?? 1} / {pages}
            </span>
            <Button
              variant="outline"
              size="sm"
              disabled={(q.page ?? 1) >= pages || query.isFetching}
              onClick={() => set({ page: (q.page ?? 1) + 1 })}
            >
              下一页
            </Button>
          </div>
        )}
      </Card>
    </div>
  )
}

function SummaryCard({
  label,
  value,
  hint,
  tone,
}: {
  label: string
  value?: number
  hint?: string
  tone?: "ok" | "warn" | "bad"
}) {
  const color =
    tone === "ok"
      ? "text-emerald-600 dark:text-emerald-400"
      : tone === "warn"
        ? "text-amber-600 dark:text-amber-400"
        : tone === "bad"
          ? "text-destructive"
          : ""
  return (
    <Card className="gap-1 p-4">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className={`text-2xl font-semibold tabular-nums ${color}`}>
        {value ?? "—"}
      </p>
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </Card>
  )
}

function FilterSelect({
  label,
  value,
  onChange,
  options,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  options: [string, string][]
}) {
  // Radix Select 不接受空字符串取值，用 "all" 代表全部。
  return (
    <Select
      value={value || "all"}
      onValueChange={(v) => onChange(v === "all" ? "" : v)}
    >
      <SelectTrigger aria-label={label} className="h-10 w-[150px]">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {options.map(([v, text]) => (
          <SelectItem key={v || "all"} value={v || "all"}>
            {text}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

type StepState = "ok" | "warn" | "bad" | "idle"

function Step({
  index,
  title,
  state,
  last,
  children,
}: {
  index: number
  title: string
  state: StepState
  last?: boolean
  children: React.ReactNode
}) {
  const icon =
    state === "ok" ? (
      <CheckCircle2Icon className="size-5 text-emerald-600 dark:text-emerald-400" />
    ) : state === "bad" ? (
      <CircleXIcon className="size-5 text-destructive" />
    ) : state === "warn" ? (
      <CheckCircle2Icon className="size-5 text-amber-600 dark:text-amber-400" />
    ) : (
      <CircleDashedIcon className="size-5 text-muted-foreground" />
    )
  return (
    <li className="relative flex gap-3 pb-6">
      {!last && (
        <span className="absolute top-6 bottom-0 left-[9px] w-px bg-border" />
      )}
      <span className="relative z-10 shrink-0 bg-background">{icon}</span>
      <div className="min-w-0 flex-1">
        <p className="text-sm font-medium">
          {index}. {title}
        </p>
        <div className="mt-1.5 flex flex-col gap-1.5 text-sm">{children}</div>
      </div>
    </li>
  )
}

function KV({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <p className="flex gap-2">
      <span className="w-20 shrink-0 text-muted-foreground">{k}</span>
      <span className="min-w-0 flex-1 break-all">{children}</span>
    </p>
  )
}

/** 一条兑换的完整流程（右侧面板）。 */
function RedemptionFlow({ id }: { id: number }) {
  const q = useQuery({
    queryKey: ["bili-workshop", "admin-redemption", id],
    queryFn: () => workshopApi.adminRedemption(id),
  })
  if (q.isPending)
    return (
      <div className="flex flex-col gap-3 p-1">
        {Array.from({ length: 6 }).map((_, i) => (
          <Skeleton key={i} className="h-16 w-full rounded-lg" />
        ))}
      </div>
    )
  if (q.error)
    return (
      <p role="alert" className="text-sm text-destructive">
        {q.error.message}
      </p>
    )
  return <FlowSteps d={q.data} />
}

function FlowSteps({ d }: { d: AdminRedemptionDetail }) {
  const r = d.redemption
  const success = d.attempts.find((a) => a.result === "success")
  const failures = d.attempts.filter((a) => a.result !== "success")
  const paid =
    !!d.order &&
    (!!d.order.paid_at ||
      ["in_progress", "pending_accept", "completed"].includes(d.order.status))
  return (
    <ol className="flex flex-col">
      <Step
        index={1}
        title="用户提交兑换"
        state={d.attempts.length ? "ok" : "idle"}
      >
        <KV k="商城用户">
          {buyerName(r)}（#{r.buyer_user_id}）
        </KV>
        {success ? (
          <KV k="入口">
            {ENTRY_LABEL[success.entry] ?? success.entry}
            {success.client_id ? ` · ${success.client_id}` : " · 网页"}
            {success.ip ? ` · ${success.ip}` : ""} · 耗时 {success.duration_ms}{" "}
            ms
          </KV>
        ) : (
          <p className="text-muted-foreground">
            没有留存提交记录（早期兑换）。
          </p>
        )}
        {d.attempts.length > 0 && (
          <ul className="mt-1 flex flex-col gap-1 rounded-md border p-2 text-xs">
            {d.attempts.map((a) => (
              <li key={a.id} className="flex flex-wrap gap-x-2">
                <span className="text-muted-foreground tabular-nums">
                  {time(a.created_at)}
                </span>
                <span>{a.nickname || a.username || `#${a.user_id}`}</span>
                <span
                  className={
                    a.result === "success"
                      ? "text-emerald-600 dark:text-emerald-400"
                      : "text-destructive"
                  }
                >
                  {RESULT_LABEL[a.result] ?? a.result}
                </span>
                {a.message && (
                  <span className="w-full text-muted-foreground">
                    {a.message}
                  </span>
                )}
              </li>
            ))}
          </ul>
        )}
        {failures.length > 0 && (
          <p className="text-xs text-muted-foreground">
            这个订单号共提交 {d.attempts.length} 次，其中 {failures.length}{" "}
            次没有成功。
          </p>
        )}
      </Step>

      <Step index={2} title="B站查单命中" state={d.account ? "ok" : "warn"}>
        <KV k="来源">
          B站{sourceName(r.source)} · 订单 {r.external_order_id}
        </KV>
        <KV k="店铺">
          {d.account
            ? `${d.account.label || d.account.shop_name || d.account.shop_id}（${d.account.merchant_name}）`
            : `账号 #${r.account_id}（已删除）`}
          {d.account && !d.account.connected ? " · 当前未登录" : ""}
        </KV>
        <KV k="B站买家">
          {r.bili_mid ? (
            <a
              href={`https://space.bilibili.com/${encodeURIComponent(r.bili_mid)}`}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 underline"
            >
              {r.bili_name || `UID ${r.bili_mid}`}
              <ExternalLinkIcon className="size-3" />
            </a>
          ) : (
            "—"
          )}
        </KV>
        <KV k="B站规格">
          {r.external_label || "—"}（商品 {r.item_id} / 规格 {r.external_sku_id}
          ）× {r.qty}
        </KV>
      </Step>

      <Step
        index={3}
        title="匹配商城规格"
        state={d.binding.exists ? "ok" : "warn"}
      >
        {d.binding.exists ? (
          <div className="flex items-center gap-2">
            {d.binding.image ? (
              <img
                src={d.binding.image}
                alt=""
                width={36}
                height={36}
                className="size-9 rounded object-cover"
              />
            ) : null}
            <span className="min-w-0 flex-1">
              {[d.binding.item_name, d.binding.spec_label]
                .filter(Boolean)
                .join(" · ") || r.external_label}
              {d.binding.price
                ? `（¥${formatWorkshopFen(d.binding.price)}）`
                : ""}
              <span className="text-muted-foreground"> → </span>
              <span className="font-medium">
                {d.binding.sku_code || `SKU #${d.binding.sku_id}`}
              </span>
            </span>
          </div>
        ) : (
          <p className="text-muted-foreground">
            兑换时匹配的绑定已解除（兑换记录与订单不受影响）。
          </p>
        )}
      </Step>

      <Step
        index={4}
        title="生成商城订单"
        state={!d.order ? "bad" : d.order.status === "closed" ? "bad" : "ok"}
      >
        {d.order ? (
          <>
            <KV k="订单">
              <Link
                to={`/owner/mall/orders/${d.order.code}`}
                className="font-mono underline"
              >
                {d.order.code}
              </Link>{" "}
              · {ORDER_STATUS[d.order.status] ?? d.order.status}
            </KV>
            <KV k="商品">
              {r.product_name}
              {d.order.items.map((it) => (
                <span
                  key={it.sku_code}
                  className="block text-xs text-muted-foreground"
                >
                  {it.sku_spec_text || it.sku_code} × {it.qty}
                </span>
              ))}
            </KV>
            <KV k="时间">
              下单 {time(d.order.placed_at)}
              {d.order.paid_at ? ` · 支付 ${time(d.order.paid_at)}` : ""}
              {d.order.closed_at ? ` · 结束 ${time(d.order.closed_at)}` : ""}
            </KV>
          </>
        ) : (
          <p className="text-destructive">商城订单已删除。</p>
        )}
      </Step>

      <Step
        index={5}
        title="应用授权"
        state={d.grants.length ? "ok" : "idle"}
      >
        {d.grants.length > 0 ? (
          <KV k="应用授权">
            {d.grants.map((g, i) => (
              <span key={i} className="block">
                {g.permanent ? "永久" : `${Math.round(g.seconds / 86400)} 天`} ·
                自 {time(g.effective_at)}
                {g.revoked_at ? " · 已撤销" : ""}
                {g.suspended_at ? " · 管理员已暂停" : ""}
              </span>
            ))}
          </KV>
        ) : (
          <p className="text-muted-foreground">这笔兑换不涉及应用授权。</p>
        )}
      </Step>

      <Step
        index={6}
        title="退款巡检"
        state={r.revoked_at ? "bad" : r.refund_checked_at ? "ok" : "idle"}
        last
      >
        {r.revoked_at ? (
          <p className="text-destructive">
            {time(r.revoked_at)} 发现B站订单已退款，已关闭商城订单并撤销授权
            {r.revoke_reason ? `：${r.revoke_reason}` : ""}
          </p>
        ) : r.refund_checked_at ? (
          <p>
            最近一次巡检 {time(r.refund_checked_at)}：未退款，兑换有效
            {paid ? "" : "（订单当前未支付）"}
          </p>
        ) : (
          <p className="text-muted-foreground">
            还没有巡检过（兑换后每小时巡检，每笔至少间隔 12 小时）。
          </p>
        )}
      </Step>
    </ol>
  )
}
