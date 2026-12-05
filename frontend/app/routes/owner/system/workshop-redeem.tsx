import * as React from "react"
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { toast } from "sonner"
import { Link } from "react-router"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog"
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import {
  workshopApi,
  type WorkshopRedeemAttempt,
  type WorkshopRedeemCounts,
  type WorkshopRedeemGuard,
} from "~/lib/api/bili-workshop"

const SIZE = 50

const RESULT_LABEL: Record<string, string> = {
  success: "成功",
  failed: "失败（计入）",
  error: "失败（不计入）",
  blocked: "已禁用，拦截",
  need_address: "待选地址",
  reset: "超管解除",
  block: "超管禁用",
}
const RESULT_TONE: Record<
  string,
  "default" | "secondary" | "destructive" | "outline"
> = {
  success: "default",
  failed: "destructive",
  error: "secondary",
  blocked: "destructive",
  need_address: "outline",
  reset: "outline",
  block: "outline",
}
const ENTRY_LABEL: Record<string, string> = {
  global: "快捷兑换",
  product: "商品页",
  admin: "超管操作",
}

function time(s?: string) {
  if (!s) return "—"
  const d = new Date(s)
  return Number.isNaN(d.getTime())
    ? "—"
    : d.toLocaleString("zh-CN", { hour12: false })
}

function who(u: { username: string; nickname: string; user_id: number }) {
  const name = u.nickname || u.username
  return name ? `${name}（#${u.user_id}）` : `#${u.user_id}`
}

/**
 * 兑换统计（超管）：B站订单兑换的全部输入与结果、被禁用 / 正在累计失败的用户，以及解除 / 禁用操作。
 * 规则：快捷兑换与商品页兑换共用计数；从第一次失败起连续失败 5 次即禁用兑换，中途成功一次清零。
 */
export default function WorkshopRedeemPage() {
  return (
    <SuperAdminGate>
      <div className="flex flex-col gap-6 p-6">
        <header>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            兑换统计
          </h1>
          <p className="mt-1 max-w-3xl text-sm text-pretty text-muted-foreground">
            记录所有B站工坊 /
            小店订单兑换的输入与结果（快捷兑换与商品页兑换）。同一用户从第一次失败起连续失败
            5
            次会被禁用兑换，中途成功一次即清零；禁用后需在这里解除。订单号无效、查无此单、订单已被他人兑换、不是该商品的订单计入次数；
            B站接口故障或超时、店铺配置问题、订单已找到但暂不满足兑换条件（未确认收货
            / 售后中）不计入。
          </p>
        </header>
        <Stats />
        <Main />
      </div>
    </SuperAdminGate>
  )
}

function Stats() {
  const q = useQuery({
    queryKey: ["bili-workshop", "redeem-admin", "stats"],
    queryFn: () => workshopApi.adminRedeemStats(),
  })
  if (q.isPending) return <Skeleton className="h-28 w-full rounded-2xl" />
  if (q.error)
    return (
      <Card className="p-4 text-sm text-destructive" role="alert">
        统计加载失败：{q.error.message}
      </Card>
    )
  const s = q.data
  const block = (title: string, c: WorkshopRedeemCounts) => (
    <Card className="gap-2 p-4">
      <span className="text-sm text-muted-foreground">{title}</span>
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-sm tabular-nums">
        <span>
          <b className="text-xl font-semibold">{c.attempts}</b> 次兑换
        </span>
        <span className="text-emerald-600 dark:text-emerald-400">
          成功 {c.successes}
        </span>
        <span className="text-destructive">失败 {c.failures}</span>
        {c.blocked > 0 && (
          <span className="text-muted-foreground">拦截 {c.blocked}</span>
        )}
      </div>
    </Card>
  )
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      {block("今天", s.today)}
      {block("近 7 天", s.last_7_days)}
      {block("全部", s.all)}
      <Card className="gap-2 p-4">
        <span className="text-sm text-muted-foreground">用户</span>
        <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-sm tabular-nums">
          <span>
            <b className="text-xl font-semibold text-destructive">
              {s.blocked_users}
            </b>{" "}
            人被禁用
          </span>
          <span>{s.failing_users} 人正在累计失败</span>
        </div>
      </Card>
    </div>
  )
}

function Main() {
  const [tab, setTab] = React.useState("guards")
  const [userFilter, setUserFilter] = React.useState<number | null>(null)
  return (
    <Tabs value={tab} onValueChange={setTab}>
      <TabsList>
        <TabsTrigger value="guards">禁用与失败的用户</TabsTrigger>
        <TabsTrigger value="attempts">全部兑换记录</TabsTrigger>
      </TabsList>
      <TabsContent value="guards" className="mt-4">
        <Guards
          onShowUser={(id) => {
            setUserFilter(id)
            setTab("attempts")
          }}
        />
      </TabsContent>
      <TabsContent value="attempts" className="mt-4">
        <Attempts userID={userFilter} onClearUser={() => setUserFilter(null)} />
      </TabsContent>
    </Tabs>
  )
}

type Action = { kind: "reset" | "block"; userID: number; label: string }

function useGuardAction(onDone: () => void) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ action, note }: { action: Action; note: string }) =>
      action.kind === "reset"
        ? workshopApi.adminRedeemReset(action.userID, note)
        : workshopApi.adminRedeemBlock(action.userID, note),
    onSuccess: (_, { action }) => {
      toast.success(
        action.kind === "reset"
          ? `已解除 ${action.label} 的兑换限制`
          : `已禁用 ${action.label} 的兑换`
      )
      qc.invalidateQueries({ queryKey: ["bili-workshop", "redeem-admin"] })
      onDone()
    },
    onError: (e: Error) => toast.error(e.message),
  })
}

function ActionDialog({
  action,
  onClose,
}: {
  action: Action | null
  onClose: () => void
}) {
  const [note, setNote] = React.useState("")
  const run = useGuardAction(onClose)
  React.useEffect(() => setNote(""), [action])
  const reset = action?.kind === "reset"
  return (
    <Dialog open={!!action} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{reset ? "解除兑换限制" : "禁用兑换"}</DialogTitle>
          <DialogDescription>
            {reset
              ? `解除 ${action?.label} 的禁用，并把连续失败次数清零。`
              : `禁用 ${action?.label} 的订单兑换，直到再次解除。`}
          </DialogDescription>
        </DialogHeader>
        <Input
          aria-label="备注"
          placeholder="备注（可选），会记录在兑换记录里"
          value={note}
          maxLength={200}
          onChange={(e) => setNote(e.target.value)}
        />
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            取消
          </Button>
          <Button
            variant={reset ? "default" : "destructive"}
            disabled={run.isPending || !action}
            onClick={() => action && run.mutate({ action, note })}
          >
            {run.isPending ? "处理中…" : reset ? "解除并清零" : "禁用"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Guards({ onShowUser }: { onShowUser: (id: number) => void }) {
  const [status, setStatus] = React.useState<"" | "blocked" | "failing">("")
  const [draft, setDraft] = React.useState("")
  const [keyword, setKeyword] = React.useState("")
  const [page, setPage] = React.useState(1)
  const [action, setAction] = React.useState<Action | null>(null)
  const [blockID, setBlockID] = React.useState("")
  const q = useQuery({
    queryKey: [
      "bili-workshop",
      "redeem-admin",
      "guards",
      status,
      keyword,
      page,
    ],
    queryFn: () =>
      workshopApi.adminRedeemGuards({ status, keyword, page, size: SIZE }),
    placeholderData: keepPreviousData,
  })
  const rows: WorkshopRedeemGuard[] = q.data?.items ?? []
  const pages = Math.max(1, Math.ceil((q.data?.total ?? 0) / SIZE))
  return (
    <Card className="gap-4 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <Select
          value={status || "all"}
          onValueChange={(v) => {
            setStatus(v === "all" ? "" : (v as "blocked" | "failing"))
            setPage(1)
          }}
        >
          <SelectTrigger className="h-9 w-40" aria-label="状态">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">禁用 + 累计失败</SelectItem>
            <SelectItem value="blocked">仅被禁用</SelectItem>
            <SelectItem value="failing">仅累计失败</SelectItem>
          </SelectContent>
        </Select>
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            setKeyword(draft.trim())
            setPage(1)
          }}
        >
          <Input
            className="h-9 w-56"
            placeholder="用户名 / 昵称 / 用户 ID"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
          <Button type="submit" variant="outline" size="sm" className="h-9">
            搜索
          </Button>
        </form>
        <form
          className="ml-auto flex gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            const id = Number(blockID)
            if (Number.isInteger(id) && id > 0)
              setAction({ kind: "block", userID: id, label: `用户 #${id}` })
          }}
        >
          <Input
            className="h-9 w-32"
            inputMode="numeric"
            placeholder="用户 ID"
            value={blockID}
            onChange={(e) => setBlockID(e.target.value)}
          />
          <Button
            type="submit"
            variant="outline"
            size="sm"
            className="h-9"
            disabled={!/^[1-9][0-9]*$/.test(blockID)}
          >
            手动禁用
          </Button>
        </form>
      </div>
      {q.error ? (
        <p className="text-sm text-destructive" role="alert">
          加载失败：{q.error.message}
        </p>
      ) : q.isPending ? (
        <Skeleton className="h-40 w-full" />
      ) : rows.length === 0 ? (
        <p className="py-8 text-center text-sm text-muted-foreground">
          没有被禁用或正在累计失败的用户。
        </p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>用户</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">连续失败</TableHead>
              <TableHead>首次失败 / 最近失败</TableHead>
              <TableHead className="text-right">累计兑换 / 成功</TableHead>
              <TableHead>最近处理</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((g) => (
              <TableRow key={g.user_id}>
                <TableCell>
                  <button
                    type="button"
                    className="text-left underline-offset-2 hover:underline"
                    onClick={() => onShowUser(g.user_id)}
                    title="查看该用户的兑换记录"
                  >
                    {who(g)}
                  </button>
                </TableCell>
                <TableCell>
                  {g.blocked ? (
                    <Badge variant="destructive">已禁用</Badge>
                  ) : (
                    <Badge variant="secondary">累计中</Badge>
                  )}
                </TableCell>
                <TableCell className="text-right tabular-nums">
                  {g.failures} / 5
                </TableCell>
                <TableCell className="text-xs text-muted-foreground">
                  {time(g.first_failure_at)}
                  <br />
                  {time(g.last_failure_at)}
                </TableCell>
                <TableCell className="text-right tabular-nums">
                  {g.attempts} / {g.successes}
                </TableCell>
                <TableCell className="max-w-56 text-xs text-muted-foreground">
                  {g.reset_at
                    ? `${g.reset_username || "#" + g.reset_by} · ${time(g.reset_at)}`
                    : "—"}
                  {g.note ? (
                    <div className="truncate" title={g.note}>
                      {g.note}
                    </div>
                  ) : null}
                </TableCell>
                <TableCell className="text-right">
                  <div className="flex justify-end gap-2">
                    <Button
                      size="sm"
                      onClick={() =>
                        setAction({
                          kind: "reset",
                          userID: g.user_id,
                          label: who(g),
                        })
                      }
                    >
                      {g.blocked ? "解除禁用" : "清零"}
                    </Button>
                    {!g.blocked && (
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          setAction({
                            kind: "block",
                            userID: g.user_id,
                            label: who(g),
                          })
                        }
                      >
                        禁用
                      </Button>
                    )}
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <Pager page={page} pages={pages} onPage={setPage} />
      <ActionDialog action={action} onClose={() => setAction(null)} />
    </Card>
  )
}

function Attempts({
  userID,
  onClearUser,
}: {
  userID: number | null
  onClearUser: () => void
}) {
  const [result, setResult] = React.useState("")
  const [entry, setEntry] = React.useState("")
  const [draft, setDraft] = React.useState("")
  const [keyword, setKeyword] = React.useState("")
  const [page, setPage] = React.useState(1)
  React.useEffect(() => setPage(1), [userID])
  const q = useQuery({
    queryKey: [
      "bili-workshop",
      "redeem-admin",
      "attempts",
      userID,
      result,
      entry,
      keyword,
      page,
    ],
    queryFn: () =>
      workshopApi.adminRedeemAttempts({
        user_id: userID ?? undefined,
        result,
        entry,
        keyword,
        page,
        size: SIZE,
      }),
    placeholderData: keepPreviousData,
  })
  const rows: WorkshopRedeemAttempt[] = q.data?.items ?? []
  const pages = Math.max(1, Math.ceil((q.data?.total ?? 0) / SIZE))
  return (
    <Card className="gap-4 p-4">
      <div className="flex flex-wrap items-center gap-2">
        {userID ? (
          <Badge variant="outline" className="h-9 gap-2 px-3">
            仅用户 #{userID}
            <button type="button" className="underline" onClick={onClearUser}>
              清除
            </button>
          </Badge>
        ) : null}
        <Select
          value={result || "all"}
          onValueChange={(v) => {
            setResult(v === "all" ? "" : v)
            setPage(1)
          }}
        >
          <SelectTrigger className="h-9 w-40" aria-label="结果">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部结果</SelectItem>
            <SelectItem value="failures">所有失败</SelectItem>
            {Object.entries(RESULT_LABEL).map(([k, v]) => (
              <SelectItem key={k} value={k}>
                {v}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={entry || "all"}
          onValueChange={(v) => {
            setEntry(v === "all" ? "" : v)
            setPage(1)
          }}
        >
          <SelectTrigger className="h-9 w-36" aria-label="入口">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部入口</SelectItem>
            {Object.entries(ENTRY_LABEL).map(([k, v]) => (
              <SelectItem key={k} value={k}>
                {v}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            setKeyword(draft.trim())
            setPage(1)
          }}
        >
          <Input
            className="h-9 w-64"
            placeholder="B站订单号 / 用户 / 商品 / 商城订单"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
          <Button type="submit" variant="outline" size="sm" className="h-9">
            搜索
          </Button>
        </form>
        <span className="ml-auto text-sm text-muted-foreground tabular-nums">
          共 {q.data?.total ?? 0} 条
        </span>
      </div>
      {q.error ? (
        <p className="text-sm text-destructive" role="alert">
          加载失败：{q.error.message}
        </p>
      ) : q.isPending ? (
        <Skeleton className="h-40 w-full" />
      ) : rows.length === 0 ? (
        <p className="py-8 text-center text-sm text-muted-foreground">
          没有记录。
        </p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>时间</TableHead>
              <TableHead>用户</TableHead>
              <TableHead>入口</TableHead>
              <TableHead>输入的订单号</TableHead>
              <TableHead>结果</TableHead>
              <TableHead className="text-right">连续失败</TableHead>
              <TableHead>商品 / 商城订单</TableHead>
              <TableHead>说明</TableHead>
              <TableHead>来源</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((a) => (
              <TableRow key={a.id}>
                <TableCell className="text-xs whitespace-nowrap text-muted-foreground">
                  {time(a.created_at)}
                </TableCell>
                <TableCell className="whitespace-nowrap">{who(a)}</TableCell>
                <TableCell className="whitespace-nowrap">
                  {ENTRY_LABEL[a.entry] ?? a.entry}
                </TableCell>
                <TableCell className="font-mono text-xs">
                  {a.external_order_id || "—"}
                </TableCell>
                <TableCell>
                  <Badge variant={RESULT_TONE[a.result] ?? "outline"}>
                    {RESULT_LABEL[a.result] ?? a.result}
                  </Badge>
                </TableCell>
                <TableCell className="text-right tabular-nums">
                  {a.entry === "admin" && a.result === "reset"
                    ? "清零"
                    : a.failures}
                </TableCell>
                <TableCell className="text-xs">
                  {a.product_name || a.product_code || "—"}
                  {a.order_code ? (
                    <div>
                      <Link
                        className="underline"
                        to={`/owner/mall/orders/${a.order_code}`}
                      >
                        {a.order_code}
                      </Link>
                    </div>
                  ) : null}
                </TableCell>
                <TableCell className="max-w-80 text-xs text-muted-foreground">
                  <span className="line-clamp-3" title={a.message}>
                    {a.entry === "admin" && a.operator_username
                      ? `${a.operator_username}：`
                      : ""}
                    {a.message || (a.result === "success" ? "—" : "")}
                  </span>
                </TableCell>
                <TableCell className="text-xs whitespace-nowrap text-muted-foreground">
                  {a.client_id || (a.entry === "admin" ? "后台" : "网页")}
                  {a.ip ? <div>{a.ip}</div> : null}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <Pager page={page} pages={pages} onPage={setPage} />
    </Card>
  )
}

function Pager({
  page,
  pages,
  onPage,
}: {
  page: number
  pages: number
  onPage: (p: number) => void
}) {
  if (pages <= 1) return null
  return (
    <div className="flex items-center justify-end gap-2 text-sm">
      <Button
        variant="outline"
        size="sm"
        disabled={page <= 1}
        onClick={() => onPage(page - 1)}
      >
        上一页
      </Button>
      <span className="text-muted-foreground tabular-nums">
        {page} / {pages}
      </span>
      <Button
        variant="outline"
        size="sm"
        disabled={page >= pages}
        onClick={() => onPage(page + 1)}
      >
        下一页
      </Button>
    </div>
  )
}
