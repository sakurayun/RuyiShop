import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { useConfirm } from "~/components/confirm-dialog"
import { ListingDialog } from "~/components/owner/product/listing-checklist"
import { ApiError } from "~/lib/api"
import { useAuth } from "~/lib/auth"
import { productApi, type Product, type ReadinessItem } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"

/**
 * 商品上架审核在商家侧的呈现：状态徽标（审核中 / 审核未通过）与「上架」动作。
 * 「上架」先打开上架对话框看清单（还差什么），满足了才能提交：超管直接上架；
 * 其他人 = 提交上架审核（可附说明），审核中可以撤回申请。
 */

export const PRODUCT_STATUS_LABEL: Record<Product["status"], string> = {
  draft: "草稿",
  listed: "在售",
  delisted: "下架",
  pending_review: "审核中",
}

/** 状态徽标：在售 / 下架 / 草稿 / 审核中；最近一次申请被驳回时再加「审核未通过」（悬停看原因）。 */
export function ProductStatusBadges({ product }: { product: Product }) {
  const rv = product.listing_review
  return (
    <>
      {product.status === "listed" ? (
        <Badge>在售</Badge>
      ) : product.status === "delisted" ? (
        <Badge variant="outline">下架</Badge>
      ) : product.status === "pending_review" ? (
        <Badge
          variant="outline"
          className="border-amber-500/40 bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300"
          title="已提交上架审核，等待平台审核"
        >
          审核中
        </Badge>
      ) : (
        <Badge variant="secondary">{PRODUCT_STATUS_LABEL[product.status]}</Badge>
      )}
      {product.status !== "listed" &&
      product.status !== "pending_review" &&
      rv?.status === "rejected" ? (
        <Badge
          variant="outline"
          className="border-destructive/40 text-destructive"
          title={`驳回原因：${rv.review_note}`}
        >
          审核未通过
        </Badge>
      ) : null}
    </>
  )
}

/** 最近一次驳回的原因（商品页顶部的提示条用）。 */
export function rejectionNote(product: Product): string | null {
  const rv = product.listing_review
  if (!rv || rv.status !== "rejected") return null
  if (product.status === "listed" || product.status === "pending_review") return null
  return rv.review_note || "未填写原因"
}

function useInvalidateProduct(id: number) {
  const qc = useQueryClient()
  return () => {
    qc.invalidateQueries({ queryKey: queryKeys.products.all })
    qc.invalidateQueries({ queryKey: queryKeys.products.detail(id) })
  }
}

/**
 * 上架 / 下架 / 提交审核 / 撤回申请。返回主动作与文案；「上架」「提交上架审核」打开上架对话框（先看清单）：
 * 默认用返回的 dialog（放在页面里渲染），onAskSubmit 时交给调用方（下拉菜单里不能放对话框）。
 * onGo：对话框里点「去处理」时的跳转（商品页传切 tab；其他地方默认打开商品页）。
 */
export function useListingActions(
  product: Product,
  opts: { onAskSubmit?: () => void; onGo?: (item: ReadinessItem) => void } = {}
) {
  const { isSuperAdmin } = useAuth()
  const ask = useConfirm()
  const invalidate = useInvalidateProduct(product.id)
  const [askNote, setAskNote] = React.useState(false)

  const setStatus = useMutation({
    mutationFn: (status: "listed" | "delisted") => productApi.adminSetStatus(product.id, status),
    onSuccess: (r) => {
      invalidate()
      toast.success(r.status === "listed" ? "已上架" : "已下架")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })
  const withdraw = useMutation({
    mutationFn: () => productApi.adminWithdrawListing(product.id),
    onSuccess: () => {
      invalidate()
      toast.success("已撤回上架申请")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "撤回失败"),
  })

  const busy = setStatus.isPending || withdraw.isPending
  const pending = product.status === "pending_review"
  const listed = product.status === "listed"

  /** 主动作：下架（在售）/ 撤回申请或通过（审核中）/ 上架（超管）/ 提交上架审核（商家）。 */
  const askListing = () => (opts.onAskSubmit ? opts.onAskSubmit() : setAskNote(true))
  const primary = listed
    ? { label: "下架", run: () => setStatus.mutate("delisted") }
    : pending
      ? isSuperAdmin
        ? { label: "通过并上架", run: askListing }
        : {
            label: "撤回上架申请",
            run: async () => {
              const ok = await ask({
                title: "撤回上架申请？",
                description: "撤回后商品回到提交前的状态，修改后可以重新提交审核。",
                confirmText: "撤回",
              })
              if (ok) withdraw.mutate()
            },
          }
      : isSuperAdmin
        ? { label: "上架", run: askListing }
        : { label: "提交上架审核", run: askListing }

  const dialog = (
    <ListingSubmitDialog product={product} open={askNote} onOpenChange={setAskNote} onGo={opts.onGo} />
  )
  return { primary, busy, pending, listed, isSuperAdmin, dialog }
}

/** 上架对话框（先看清单，满足了才能提交；商家可附说明，超管可「仍然上架」）。 */
export function ListingSubmitDialog({
  product,
  open,
  onOpenChange,
  onGo,
}: {
  product: Product | null
  open: boolean
  onOpenChange: (open: boolean) => void
  onGo?: (item: ReadinessItem) => void
}) {
  return <ListingDialog product={product} open={open} onOpenChange={onOpenChange} onGo={onGo} />
}
