import * as React from "react"
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useSearchParams } from "react-router"
import { toast } from "sonner"

import { SuperAdminGate } from "~/components/owner/super-admin-gate"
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
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { ApiError } from "~/lib/api"
import { LISTING_REVIEW_LABEL, listingReviewApi, type ListingReviewRow } from "~/lib/api/mall"
import { useConfirm } from "~/components/confirm-dialog"
import { readinessFromError } from "~/components/owner/product/listing-checklist"

export function meta() {
  return [{ title: "上架审核" }]
}

const SIZE = 20

function fmt(t?: string | null) {
  if (!t) return ""
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleString("zh-CN", { hour12: false })
}

/**
 * 上架审核（超管）：所有店铺的商品上架申请。通过即上架（会再检查一遍上架条件），驳回必须写原因，商家会收到通知。
 */
export default function ListingReviewPage() {
  return (
    <SuperAdminGate>
      <div className="flex flex-col gap-6 p-6">
        <header>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">上架审核</h1>
          <p className="mt-1 max-w-3xl text-sm text-pretty text-muted-foreground">
            所有店铺的商品都要经过平台审核才能上架（超管自己上架不需要）。审核中的商品对买家不可见、不能购买；
            商家可以在审核前撤回申请。通过后商品立即上架，驳回需要填写原因，商品回到提交前的状态。
          </p>
        </header>
        <Reviews />
      </div>
    </SuperAdminGate>
  )
}

function Reviews() {
  const [status, setStatus] = React.useState("pending")
  const [q, setQ] = React.useState("")
  const [debounced, setDebounced] = React.useState("")
  const [page, setPage] = React.useState(1)
  const [rejecting, setRejecting] = React.useState<ListingReviewRow | null>(null)
  const qc = useQueryClient()

  React.useEffect(() => {
    const id = window.setTimeout(() => setDebounced(q.trim()), 300)
    return () => window.clearTimeout(id)
  }, [q])

  const list = useQuery({
    queryKey: ["listing-reviews", status, debounced, page],
    queryFn: () =>
      listingReviewApi.list({ status: status === "all" ? undefined : status, q: debounced || undefined, page, size: SIZE }),
    placeholderData: keepPreviousData,
  })
  const refresh = () => qc.invalidateQueries({ queryKey: ["listing-reviews"] })
  const ask = useConfirm()
  const approve = useMutation({
    mutationFn: ({ id, force }: { id: number; force?: boolean }) => listingReviewApi.approve(id, "", force),
    onSuccess: () => {
      refresh()
      toast.success("已通过，商品已上架")
    },
    onError: async (e, vars) => {
      // 通过前会再查一遍上架条件：没满足时列出缺什么；只缺可跳过的项（可售 SKU、封面）时可以「仍然通过」。
      const r = readinessFromError(e)
      if (!r) {
        toast.error(e instanceof ApiError ? e.message : "操作失败")
        return
      }
      if (!r.can_force || vars.force) {
        toast.error(e instanceof ApiError ? e.message : "还不满足上架条件")
        return
      }
      const ok = await ask({
        title: `还有 ${r.blockers} 项不满足上架条件`,
        // 对话框的说明是 <p>：只能放行内元素，所以用 block 的 span 排列
        description: (
          <>
            {r.items
              .filter((it) => it.level === "blocker")
              .map((it) => (
                <span key={it.key} className="block text-foreground">
                  · {it.title}
                  {it.detail ? <span className="block pl-3 text-xs text-muted-foreground">{it.detail}</span> : null}
                </span>
              ))}
            <span className="mt-2 block text-xs">可以驳回让商家补全；也可以仍然通过（会记在审核记录里）。</span>
          </>
        ),
        confirmText: "仍然通过",
      })
      if (ok) approve.mutate({ id: vars.id, force: true })
    },
  })
  // 站内通知「新的商品上架申请」的链接带 ?review=<申请ID>：这一条显示在最上面，可以直接审批。
  const [params, setParams] = useSearchParams()
  const focusID = Number(params.get("review")) || 0
  const focused = useQuery({
    queryKey: ["listing-reviews", "one", focusID],
    queryFn: () => listingReviewApi.get(focusID),
    enabled: focusID > 0,
  })
  const clearFocus = () => {
    const next = new URLSearchParams(params)
    next.delete("review")
    setParams(next, { replace: true })
  }
  const cardProps = {
    approving: approve.isPending,
    onApprove: (r: ListingReviewRow) => approve.mutate({ id: r.id }),
    onReject: setRejecting,
  }

  const total = list.data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / SIZE))
  return (
    <div className="flex flex-col gap-4">
      {focusID > 0 ? (
        <section className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-sm font-medium">通知里的上架申请</h2>
            <Button variant="ghost" size="sm" onClick={clearFocus}>
              收起
            </Button>
          </div>
          {focused.isPending ? (
            <Skeleton className="h-28 w-full rounded-2xl" />
          ) : focused.error ? (
            <Card className="p-4 text-sm text-destructive" role="alert">
              {focused.error instanceof ApiError && focused.error.status === 404
                ? "这条上架申请不存在（可能商品已删除）。"
                : `加载失败：${focused.error.message}`}
            </Card>
          ) : (
            <ReviewCard r={focused.data} highlight {...cardProps} />
          )}
        </section>
      ) : null}
      <div className="flex flex-wrap items-center gap-3">
        <Tabs
          value={status}
          onValueChange={(v) => {
            setStatus(v)
            setPage(1)
          }}
        >
          <TabsList>
            <TabsTrigger value="pending">待审核</TabsTrigger>
            <TabsTrigger value="approved">已通过</TabsTrigger>
            <TabsTrigger value="rejected">已驳回</TabsTrigger>
            <TabsTrigger value="withdrawn">已撤回</TabsTrigger>
            <TabsTrigger value="all">全部</TabsTrigger>
          </TabsList>
        </Tabs>
        <Input
          className="max-w-xs"
          placeholder="搜索商品名 / 编码 / 店铺"
          value={q}
          onChange={(e) => {
            setQ(e.target.value)
            setPage(1)
          }}
        />
      </div>
      {list.isPending ? (
        <Skeleton className="h-40 w-full rounded-2xl" />
      ) : list.error ? (
        <Card className="p-4 text-sm text-destructive" role="alert">
          加载失败：{list.error.message}
        </Card>
      ) : list.data.items.length === 0 ? (
        <Card className="p-8 text-center text-sm text-muted-foreground">
          {status === "pending" ? "没有待审核的上架申请。" : "没有记录。"}
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {list.data.items.map((r) => (
            <ReviewCard key={r.id} r={r} {...cardProps} />
          ))}
          {pages > 1 ? (
            <div className="flex items-center justify-end gap-2 text-sm">
              <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>
                上一页
              </Button>
              <span className="tabular-nums">
                {page} / {pages}
              </span>
              <Button variant="outline" size="sm" disabled={page >= pages} onClick={() => setPage(page + 1)}>
                下一页
              </Button>
            </div>
          ) : null}
        </div>
      )}
      <RejectDialog row={rejecting} onClose={() => setRejecting(null)} onDone={refresh} />
    </div>
  )
}

/** 一条上架申请：商品、店铺、提交人、商家说明、审核结果；待审核的带「驳回 / 通过并上架」。highlight = 从通知打开的那一条。 */
function ReviewCard({
  r,
  highlight,
  approving,
  onApprove,
  onReject,
}: {
  r: ListingReviewRow
  highlight?: boolean
  approving: boolean
  onApprove: (r: ListingReviewRow) => void
  onReject: (r: ListingReviewRow) => void
}) {
  return (
      <Card className={`flex flex-col gap-3 p-4 sm:flex-row sm:items-start${highlight ? " ring-2 ring-primary" : ""}`}>
        {r.cover_url ? (
          <img
            src={resolveFileUrl(r.cover_url)}
            alt=""
            className="size-20 shrink-0 rounded-lg border border-border object-cover"
          />
        ) : (
          <div className="size-20 shrink-0 rounded-lg border border-border bg-muted/40" />
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <Link to={`/owner/mall/products/${r.product_id}`} className="font-medium hover:underline">
              {r.product_name}
            </Link>
            <Badge variant={r.status === "pending" ? "default" : r.status === "rejected" ? "destructive" : "secondary"}>
              {LISTING_REVIEW_LABEL[r.status]}
            </Badge>
          </div>
          <span className="text-xs text-muted-foreground tabular-nums">
            {r.merchant_name || `店铺 #${r.merchant_id}`} · {r.product_code} · {r.submitter_name || `用户 #${r.submitted_by}`} 提交于{" "}
            {fmt(r.created_at)}
          </span>
          {r.note ? <p className="text-sm">商家说明：{r.note}</p> : null}
          {r.status !== "pending" && r.status !== "withdrawn" ? (
            <p className="text-sm text-muted-foreground">
              {r.reviewer_name || "超管"} 于 {fmt(r.reviewed_at)} {r.status === "approved" ? "通过" : "驳回"}
              {r.review_note ? `：${r.review_note}` : ""}
            </p>
          ) : null}
          {r.status === "withdrawn" ? (
            <p className="text-sm text-muted-foreground">商家于 {fmt(r.withdrawn_at)} 撤回了申请</p>
          ) : null}
        </div>
        <div className="flex shrink-0 flex-wrap gap-2">
          <Button variant="outline" size="sm" asChild>
            <Link to={`/owner/mall/products/${r.product_id}`}>查看商品</Link>
          </Button>
          {r.status === "pending" ? (
            <>
              <Button
                variant="outline"
                size="sm"
                className="text-destructive"
                onClick={() => onReject(r)}
              >
                驳回
              </Button>
              <Button size="sm" disabled={approving} onClick={() => onApprove(r)}>
                通过并上架
              </Button>
            </>
          ) : null}
        </div>
      </Card>
  )
}

function RejectDialog({
  row,
  onClose,
  onDone,
}: {
  row: ListingReviewRow | null
  onClose: () => void
  onDone: () => void
}) {
  const [note, setNote] = React.useState("")
  React.useEffect(() => {
    if (row) setNote("")
  }, [row])
  const reject = useMutation({
    mutationFn: () => listingReviewApi.reject(row!.id, note.trim()),
    onSuccess: () => {
      onDone()
      onClose()
      toast.success("已驳回，商家会收到通知")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })
  return (
    <Dialog open={!!row} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>驳回上架申请</DialogTitle>
          <DialogDescription>「{row?.product_name}」会回到提交前的状态。请写明原因，商家会看到。</DialogDescription>
        </DialogHeader>
        <textarea
          value={note}
          maxLength={500}
          onChange={(e) => setNote(e.target.value)}
          rows={4}
          placeholder="例如：封面图不清晰；使用了未授权的素材"
          className="w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={reject.isPending}>
            取消
          </Button>
          <Button variant="destructive" disabled={!note.trim() || reject.isPending} onClick={() => reject.mutate()}>
            驳回
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
