import * as React from "react"
import { Link } from "react-router"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { workshopApi, type WorkshopRedemption } from "~/lib/api/bili-workshop"

const STATUS_LABEL: Record<string, string> = {
  pending_ops: "待报价",
  quoted: "已报价",
  pending_pay: "待支付",
  pending_form: "待填表",
  in_progress: "履约中",
  pending_accept: "待验收",
  completed: "已完成",
  closed: "已关闭",
}
const SIZE = 20

/** B站头像缩到 64px；图床按 @宽w_高h 后缀出缩略图。 */
function biliThumb(face: string) {
  return face.includes("@") ? face : `${face}@64w_64h_1c.webp`
}

/**
 * B站买家：头像 + 昵称，点击打开对方的B站个人空间。
 * 兑换时从工坊订单记录 mid / 昵称，头像稍后补查；旧记录由退款巡检逐步补齐。
 */
function BiliBuyer({ r }: { r: WorkshopRedemption }) {
  const [broken, setBroken] = React.useState(false)
  if (!r.bili_mid) {
    return (
      <span
        className="inline-flex h-7 items-center rounded-full bg-muted px-2.5 text-xs text-muted-foreground"
        title="旧兑换记录的B站买家会在退款巡检时自动补齐"
      >
        B站买家待巡检补齐
      </span>
    )
  }
  const name = r.bili_name || `UID ${r.bili_mid}`
  return (
    <a
      href={`https://space.bilibili.com/${encodeURIComponent(r.bili_mid)}`}
      target="_blank"
      rel="noopener noreferrer"
      title={`打开「${name}」的B站个人空间（UID ${r.bili_mid}）`}
      className="group inline-flex h-7 max-w-full items-center gap-1.5 rounded-full bg-[#fb7299]/10 pr-2.5 pl-0.5 text-xs text-[#d4507a] transition-colors hover:bg-[#fb7299]/20 dark:text-[#ff8fb3]"
    >
      {r.bili_face && !broken ? (
        <img
          src={biliThumb(r.bili_face)}
          alt=""
          referrerPolicy="no-referrer"
          loading="lazy"
          onError={() => setBroken(true)}
          className="size-6 shrink-0 rounded-full object-cover ring-1 ring-black/5"
        />
      ) : (
        <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-[#fb7299]/20 text-[11px] font-semibold">
          {name.trim().charAt(0).toUpperCase()}
        </span>
      )}
      <span className="truncate font-medium group-hover:underline">{name}</span>
      <span className="shrink-0 tabular-nums opacity-70">UID {r.bili_mid}</span>
    </a>
  )
}

/**
 * B站工坊兑换记录。传 merchantID 为店铺后台视角（显示兑换人、可按用户搜索），
 * 不传则为当前用户自己的记录；surface 决定订单详情跳到哪个前台。
 */
export function WorkshopRedemptions({
  merchantID,
  surface = "mall",
  bare = false,
}: {
  merchantID?: number
  surface?: "mall" | "shop"
  bare?: boolean
}) {
  const [draft, setDraft] = React.useState("")
  const [keyword, setKeyword] = React.useState("")
  const [page, setPage] = React.useState(1)
  const merchant = merchantID !== undefined
  const query = useQuery({
    queryKey: [
      "bili-workshop",
      "redemptions",
      merchantID ?? "me",
      keyword,
      page,
    ],
    queryFn: () =>
      merchant
        ? workshopApi.merchantRedemptions(merchantID, {
            keyword,
            page,
            size: SIZE,
          })
        : workshopApi.myRedemptions({ keyword, page, size: SIZE }),
    placeholderData: keepPreviousData,
    retry: false,
  })
  const pages = Math.max(1, Math.ceil((query.data?.total ?? 0) / SIZE))
  const orderLink = (code: string) =>
    merchant ? `/owner/mall/orders/${code}` : `/orders/${code}`

  const body = (
    <div className="flex flex-col gap-3">
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          setPage(1)
          setKeyword(draft.trim())
        }}
      >
        <Input
          aria-label="搜索兑换记录"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          placeholder={
            merchant
              ? "B站订单号 / 商城订单号 / 用户名 / B站昵称 / B站UID"
              : "B站订单号 / 商城订单号 / 商品名"
          }
        />
        <Button type="submit" variant="outline">
          搜索
        </Button>
      </form>
      {query.isPending ? (
        <div className="flex flex-col gap-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-14 w-full rounded-lg" />
          ))}
        </div>
      ) : query.error ? (
        <p role="alert" className="text-sm text-destructive">
          兑换记录加载失败：{query.error.message}
          <Button variant="link" onClick={() => query.refetch()}>
            重试
          </Button>
        </p>
      ) : query.data.items.length === 0 ? (
        <p className="py-6 text-center text-sm text-muted-foreground">
          {keyword ? "没有匹配的兑换记录" : "暂无兑换记录"}
        </p>
      ) : (
        <ul className="flex flex-col divide-y rounded-lg border">
          {query.data.items.map((r) => (
            <li key={r.id} className="flex flex-col gap-1 p-3 text-sm">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="flex flex-wrap items-center gap-2">
                  <span className="font-mono tabular-nums">
                    B站订单 {r.external_order_id}
                  </span>
                  {r.revoked_at && (
                    <span
                      className="inline-flex h-5 items-center rounded-full bg-destructive/10 px-2 text-xs font-medium text-destructive"
                      title={`${r.revoke_reason || "B站订单已退款"} · ${new Date(r.revoked_at).toLocaleString()}`}
                    >
                      已退款 · 授权已撤销
                    </span>
                  )}
                </span>
                <span className="text-xs text-muted-foreground tabular-nums">
                  {new Date(r.created_at).toLocaleString()}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground">
                <span className="text-foreground">
                  {r.product_name || `商品 #${r.product_id}`} × {r.qty}
                </span>
                {r.external_label && (
                  <span
                    className="inline-flex h-5 max-w-full items-center truncate rounded-md border px-1.5 text-xs"
                    title={
                      merchant
                        ? `B站${r.source === "shop" ? "小店" : "工坊"}商品 ${r.item_id} / 规格 ${r.external_sku_id}`
                        : undefined
                    }
                  >
                    {r.source === "shop" ? "小店" : "工坊"}：{r.external_label}
                  </span>
                )}
                {r.order_code ? (
                  <Link
                    className="font-mono underline"
                    to={orderLink(r.order_code)}
                  >
                    {r.order_code}
                  </Link>
                ) : (
                  <span>订单已删除</span>
                )}
                {r.order_status && (
                  <span>{STATUS_LABEL[r.order_status] ?? r.order_status}</span>
                )}
                {merchant && <BiliBuyer r={r} />}
                {merchant && (
                  <span>
                    兑换人：
                    {r.buyer_nickname ||
                      r.buyer_username ||
                      `用户 #${r.buyer_user_id}`}
                    {r.buyer_username && r.buyer_nickname
                      ? `（${r.buyer_username}）`
                      : ""}
                  </span>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {pages > 1 && (
        <div className="flex items-center justify-end gap-2 text-sm">
          <Button
            variant="outline"
            size="sm"
            disabled={page <= 1 || query.isFetching}
            onClick={() => setPage((p) => p - 1)}
          >
            上一页
          </Button>
          <span className="text-muted-foreground tabular-nums">
            {page} / {pages}
          </span>
          <Button
            variant="outline"
            size="sm"
            disabled={page >= pages || query.isFetching}
            onClick={() => setPage((p) => p + 1)}
          >
            下一页
          </Button>
        </div>
      )}
    </div>
  )
  if (bare) return body
  return (
    <Card className="gap-3 p-4">
      <div>
        <h2 className="font-semibold">B站工坊兑换记录</h2>
        <p className="mt-1 text-xs text-muted-foreground">
          {merchant
            ? "每个B站订单号只能兑换一次，并与兑换用户绑定。"
            : "你用B站工坊订单号兑换过的商品。每个订单号只能兑换一次。"}
        </p>
      </div>
      {body}
    </Card>
  )
}
