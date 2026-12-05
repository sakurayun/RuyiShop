import * as React from "react"
import { useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronDownIcon,
  ChevronRightIcon,
  CircleAlertIcon,
  CircleCheckIcon,
  ListChecksIcon,
  Loader2Icon,
  TriangleAlertIcon,
} from "lucide-react"
import { toast } from "sonner"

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
import { ApiError } from "~/lib/api"
import { useAuth } from "~/lib/auth"
import {
  CODE_LISTING_BLOCKED,
  productApi,
  type Product,
  type ProductReadiness,
  type ReadinessItem,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

/**
 * 上架清单：商品离「能上架、买家能买到」还差什么。规则在后端（service/mall_product_readiness.go），
 * 商品页顶部的清单卡、新建向导最后一步、上架对话框都读同一份结果。
 */

/** 会影响上架清单的数据（商品、规格、SKU、媒体、交付物）：这些查询刷新后清单跟着刷新。 */
const RELATED_ROOTS = new Set(["products", "specs", "skus", "content", "addons"])

/**
 * 一个商品的上架清单。商品页里的各种表单改完会让对应查询失效重取；这里订阅查询缓存，
 * 相关查询一刷新就重新拉清单，不用每个表单各自记得刷新它。
 */
export function useReadiness(productID: number, enabled = true) {
  const qc = useQueryClient()
  const key = queryKeys.products.readiness(productID)
  React.useEffect(() => {
    if (!enabled || !productID) return
    let timer: number | undefined
    const poke = () => {
      window.clearTimeout(timer)
      timer = window.setTimeout(() => qc.invalidateQueries({ queryKey: key }), 250)
    }
    const unsubQ = qc.getQueryCache().subscribe((e) => {
      if (e.type !== "updated" || e.action.type !== "success") return
      const qk = e.query.queryKey
      if (!Array.isArray(qk) || !RELATED_ROOTS.has(String(qk[0]))) return
      if (qk[0] === "products" && qk[1] === "readiness") return
      poke()
    })
    const unsubM = qc.getMutationCache().subscribe((e) => {
      if (e.type === "updated" && e.action.type === "success") poke()
    })
    return () => {
      window.clearTimeout(timer)
      unsubQ()
      unsubM()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [qc, productID, enabled])
  return useQuery({
    queryKey: key,
    queryFn: () => productApi.adminReadiness(productID),
    enabled: enabled && !!productID,
    staleTime: 5_000,
  })
}

/** 上架失败（422）时后端带回来的清单。 */
export function readinessFromError(e: unknown): ProductReadiness | null {
  if (e instanceof ApiError && e.code === CODE_LISTING_BLOCKED && e.data && typeof e.data === "object") {
    return e.data as ProductReadiness
  }
  return null
}

const LEVEL_STYLE = {
  blocker: { icon: CircleAlertIcon, tone: "text-destructive", label: "必须补全" },
  warning: { icon: TriangleAlertIcon, tone: "text-amber-600 dark:text-amber-400", label: "建议补充" },
  ok: { icon: CircleCheckIcon, tone: "text-emerald-600 dark:text-emerald-400", label: "已完成" },
} as const

/** 清单列表：blocker / warning / ok，每项可以「去处理」。 */
export function ReadinessList({
  readiness,
  onGo,
  showOk = true,
  dense,
}: {
  readiness: ProductReadiness
  onGo?: (item: ReadinessItem) => void
  showOk?: boolean
  dense?: boolean
}) {
  const items = readiness.items.filter((it) => showOk || it.level !== "ok")
  if (items.length === 0) return null
  return (
    <ul className={cn("flex flex-col", dense ? "gap-1" : "gap-1.5")}>
      {items.map((it) => {
        const s = LEVEL_STYLE[it.level]
        const Icon = s.icon
        return (
          <li
            key={it.key}
            className={cn(
              "flex items-start gap-2.5 rounded-lg px-2.5",
              dense ? "py-1.5" : "py-2",
              it.level === "blocker" && "bg-destructive/5",
              it.level === "warning" && "bg-amber-500/5"
            )}
          >
            <Icon className={cn("mt-0.5 size-4 shrink-0", s.tone)} aria-label={s.label} />
            <div className="min-w-0 flex-1">
              <p className={cn("text-sm font-medium", it.level === "ok" && "font-normal text-muted-foreground")}>
                {it.title}
              </p>
              {it.detail && it.level !== "ok" ? (
                <p className="mt-0.5 text-xs text-pretty text-muted-foreground">{it.detail}</p>
              ) : null}
            </div>
            {onGo && it.level !== "ok" && it.action ? (
              <Button
                type="button"
                size="sm"
                variant={it.level === "blocker" ? "outline" : "ghost"}
                className="h-7 shrink-0 px-2 text-xs"
                onClick={() => onGo(it)}
              >
                {it.action}
                <ChevronRightIcon className="size-3.5" />
              </Button>
            ) : null}
          </li>
        )
      })}
    </ul>
  )
}

/** 完成度：已完成的项 / 全部项（不算 warning）。 */
function progressOf(r: ProductReadiness) {
  const required = r.items.filter((it) => it.level !== "warning")
  const done = required.filter((it) => it.level === "ok").length
  return { done, total: required.length }
}

/**
 * 商品页顶部的上架清单卡：折叠时一行摘要，展开看每一项。在售商品只在出了问题（买家买不了）时提醒。
 */
export function ChecklistCard({
  product,
  readiness,
  onGo,
}: {
  product: Product
  readiness: ProductReadiness | undefined
  onGo: (item: ReadinessItem) => void
}) {
  const listed = product.status === "listed"
  const [open, setOpen] = React.useState<boolean | null>(null)
  if (!readiness) return null
  const { done, total } = progressOf(readiness)
  const ready = readiness.blockers === 0
  if (listed && ready && readiness.warnings === 0) return null
  const expanded = open ?? !ready
  const summary = listed
    ? ready
      ? `在售中 · ${readiness.warnings} 条建议`
      : `在售中，但买家现在买不了：${readiness.items.find((i) => i.level === "blocker")?.title ?? ""}`
    : ready
      ? readiness.warnings > 0
        ? `已满足上架条件 · 还有 ${readiness.warnings} 条建议`
        : "已满足上架条件，可以提交上架"
      : `还差 ${readiness.blockers} 项才能上架`
  return (
    <Card
      className={cn(
        "gap-0 overflow-hidden p-0",
        !ready && "border-destructive/30",
        ready && !listed && "border-emerald-500/30"
      )}
    >
      <button
        type="button"
        onClick={() => setOpen(!expanded)}
        aria-expanded={expanded}
        className="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-muted/40"
      >
        <span
          className={cn(
            "flex size-8 shrink-0 items-center justify-center rounded-full",
            ready ? "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400" : "bg-destructive/10 text-destructive"
          )}
        >
          {ready ? <CircleCheckIcon className="size-4" /> : <ListChecksIcon className="size-4" />}
        </span>
        <span className="min-w-0 flex-1">
          <span className="block text-sm font-medium">上架清单</span>
          <span className="block truncate text-xs text-muted-foreground">{summary}</span>
        </span>
        {!listed ? (
          <span className="hidden items-center gap-2 sm:flex" aria-hidden>
            <span className="h-1.5 w-24 overflow-hidden rounded-full bg-muted">
              <span
                className={cn("block h-full rounded-full", ready ? "bg-emerald-500" : "bg-primary")}
                style={{ width: `${total ? Math.round((done / total) * 100) : 0}%` }}
              />
            </span>
            <span className="text-xs text-muted-foreground tabular-nums">
              {done}/{total}
            </span>
          </span>
        ) : null}
        <ChevronDownIcon className={cn("size-4 shrink-0 text-muted-foreground transition-transform", expanded && "rotate-180")} />
      </button>
      {expanded ? (
        <div className="border-t px-3 py-3">
          <ReadinessList readiness={readiness} onGo={onGo} />
        </div>
      ) : null}
    </Card>
  )
}

/** 跳到清单项对应的位置：商品页里切 tab + 滚动；不在商品页时打开商品页并带上位置。 */
export function useReadinessNavigator(productID: number, setTab?: (tab: string) => void) {
  const navigate = useNavigate()
  return React.useCallback(
    (item: ReadinessItem) => {
      if (!setTab) {
        const q = new URLSearchParams({ tab: item.section })
        if (item.anchor) q.set("anchor", item.anchor)
        navigate(`/owner/mall/products/${productID}?${q}`)
        return
      }
      setTab(item.section)
      if (item.anchor) scrollToAnchor(item.anchor)
    },
    [navigate, productID, setTab]
  )
}

/** 滚动到 data-anchor 元素并闪一下（tab 切换后元素才渲染，所以稍等再找）。 */
export function scrollToAnchor(anchor: string) {
  let tries = 0
  const find = () => {
    const el = document.querySelector<HTMLElement>(`[data-anchor="${CSS.escape(anchor)}"]`)
    if (!el) {
      if (tries++ < 20) window.setTimeout(find, 60)
      return
    }
    el.scrollIntoView({ behavior: "smooth", block: "center" })
    el.classList.remove("readiness-flash")
    void el.offsetWidth
    el.classList.add("readiness-flash")
    window.setTimeout(() => el.classList.remove("readiness-flash"), 1600)
  }
  window.setTimeout(find, 30)
}

/**
 * 上架对话框：先看清单，满足了才能提交。商家 = 提交上架审核（可写说明）；超管 = 直接上架，
 * 只剩可跳过的项时可以勾「仍然上架」。服务端回 422 时用它带回的清单刷新对话框。
 */
export function ListingDialog({
  product,
  open,
  onOpenChange,
  onGo,
  initialReadiness,
}: {
  product: Product | null
  open: boolean
  onOpenChange: (open: boolean) => void
  /** 「去处理」：默认打开商品页对应位置 */
  onGo?: (item: ReadinessItem) => void
  initialReadiness?: ProductReadiness | null
}) {
  const { isSuperAdmin } = useAuth()
  const qc = useQueryClient()
  const pid = product?.id ?? 0
  const fallbackGo = useReadinessNavigator(pid)
  const go = onGo ?? fallbackGo
  const [note, setNote] = React.useState("")
  const [force, setForce] = React.useState(false)
  const [blocked, setBlocked] = React.useState<ProductReadiness | null>(null)
  const query = useReadiness(pid, open && !!product)
  React.useEffect(() => {
    if (open) {
      setNote("")
      setForce(false)
      setBlocked(initialReadiness ?? null)
    }
  }, [open, initialReadiness])
  const readiness = blocked ?? query.data
  const pendingProduct = product?.status === "pending_review"

  const submit = useMutation({
    mutationFn: () => productApi.adminSetStatus(pid, "listed", note.trim(), force),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      onOpenChange(false)
      toast.success(r.status === "pending_review" ? "已提交上架审核，审核通过后自动上架" : "已上架")
    },
    onError: (e) => {
      const r = readinessFromError(e)
      if (r) {
        setBlocked(r)
        qc.setQueryData(queryKeys.products.readiness(pid), r)
        toast.error(`还有 ${r.blockers} 项需要补全才能上架`)
        return
      }
      toast.error(e instanceof ApiError ? e.message : "提交失败")
    },
  })

  const canSubmit = !!readiness && (readiness.can_submit || (isSuperAdmin && force && readiness.can_force))
  const title = isSuperAdmin ? (pendingProduct ? "通过并上架" : "上架商品") : "提交上架审核"
  return (
    <Dialog open={open && !!product} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {isSuperAdmin
              ? `「${product?.name ?? ""}」会立即对买家可见。`
              : `「${product?.name ?? ""}」需要平台审核后才会上架。审核期间商品对买家不可见，你可以随时撤回申请。`}
          </DialogDescription>
        </DialogHeader>
        {!readiness ? (
          <div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
            <Loader2Icon className="size-4 animate-spin" /> 正在检查上架条件…
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {readiness.blockers > 0 ? (
              <p className="text-sm font-medium text-destructive">
                还差 {readiness.blockers} 项才能上架，补全后再提交：
              </p>
            ) : (
              <p className="flex items-center gap-1.5 text-sm font-medium text-emerald-700 dark:text-emerald-400">
                <CircleCheckIcon className="size-4" /> 已满足上架条件
              </p>
            )}
            <ReadinessList
              readiness={readiness}
              showOk={false}
              dense
              onGo={(it) => {
                onOpenChange(false)
                go(it)
              }}
            />
            {isSuperAdmin && readiness.blockers > 0 && readiness.can_force ? (
              <label className="flex items-start gap-2 rounded-lg border border-dashed px-3 py-2 text-sm">
                <input
                  type="checkbox"
                  className="mt-0.5 size-4 accent-primary"
                  checked={force}
                  onChange={(e) => setForce(e.target.checked)}
                />
                <span>
                  <span className="font-medium">仍然上架</span>
                  <span className="block text-xs text-muted-foreground">
                    超管可以跳过「可售 SKU」「封面」这类检查（会记在审核记录里）；交付物检查不能跳过。
                  </span>
                </span>
              </label>
            ) : null}
            {!isSuperAdmin && readiness.can_submit ? (
              <label className="flex flex-col gap-1.5 text-sm">
                <span className="text-muted-foreground">给审核人的说明（可选）</span>
                <textarea
                  value={note}
                  maxLength={500}
                  onChange={(e) => setNote(e.target.value)}
                  rows={3}
                  placeholder="例如：新品首发，素材均为原创"
                  className="w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
                />
              </label>
            ) : null}
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={submit.isPending}>
            {readiness && !canSubmit ? "去补全" : "取消"}
          </Button>
          <Button onClick={() => submit.mutate()} disabled={submit.isPending || !canSubmit}>
            {submit.isPending ? <Loader2Icon className="animate-spin" /> : null}
            {isSuperAdmin ? (force && readiness && readiness.blockers > 0 ? "仍然上架" : "上架") : "提交审核"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** 列表行上的小标签：还差 N 项 / 可提交上架。 */
export function ReadinessChip({ product, className }: { product: Product; className?: string }) {
  const r = product.readiness
  if (!r || product.status === "listed" || product.status === "pending_review") return null
  if (r.blockers > 0) {
    return (
      <span
        className={cn(
          "inline-flex items-center gap-1 rounded-full bg-destructive/10 px-2 py-0.5 text-[11px] font-medium text-destructive",
          className
        )}
        title={r.first ? `还差：${r.first}…` : undefined}
      >
        <CircleAlertIcon className="size-3" />
        还差 {r.blockers} 项
      </span>
    )
  }
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:text-emerald-400",
        className
      )}
    >
      <CircleCheckIcon className="size-3" />
      可提交上架
    </span>
  )
}
