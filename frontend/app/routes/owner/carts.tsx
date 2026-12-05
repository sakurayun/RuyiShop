import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  RefreshCcwIcon,
  SearchIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Panel,
  PanelContent,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "~/components/right-panel/right-panel"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table"
import { Skeleton } from "~/components/ui/skeleton"
import { ApiError } from "~/lib/api"
import {
  cartAdminApi,
  type AdminCartUserSummary,
  type CartItemDTO,
} from "~/lib/api/cart"
import { useConfirm } from "~/components/confirm-dialog"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { formatMoney } from "~/lib/currency"

const PAGE_SIZE = 20

export default function AdminCartsPage() {
  const [page, setPage] = React.useState(1)
  const [keyword, setKeyword] = React.useState("")
  const [submittedKeyword, setSubmittedKeyword] = React.useState("")
  const [openUser, setOpenUser] = React.useState<AdminCartUserSummary | null>(
    null,
  )

  const listQuery = useQuery({
    queryKey: ["admin", "carts", "list", page, submittedKeyword],
    queryFn: () =>
      cartAdminApi.listUsers({
        page,
        size: PAGE_SIZE,
        keyword: submittedKeyword || undefined,
      }),
    placeholderData: (prev) => prev,
  })

  const total = listQuery.data?.total ?? 0
  const rows = listQuery.data?.rows ?? []
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  const submitSearch = (e: React.FormEvent) => {
    e.preventDefault()
    setPage(1)
    setSubmittedKeyword(keyword.trim())
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            购物车
          </h1>
          <p className="text-sm text-muted-foreground tabular-nums">
            查看所有用户当前的购物车明细，便于跟单与备货预测。
            {listQuery.isPending ? " 加载中..." : ` 共 ${total} 位用户`}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            size="sm"
            variant="outline"
            onClick={() => listQuery.refetch()}
            disabled={listQuery.isFetching}
          >
            <RefreshCcwIcon /> 刷新
          </Button>
        </div>
      </header>

      <form
        onSubmit={submitSearch}
        className="flex flex-wrap items-center gap-2"
      >
        <div className="relative flex-1 min-w-[240px] max-w-md">
          <SearchIcon className="absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            placeholder="按用户名 / 昵称 / 商品名搜索"
            className="pl-9"
          />
        </div>
        <Button type="submit" size="sm" variant="secondary">
          搜索
        </Button>
        {submittedKeyword && (
          <Button
            type="button"
            size="sm"
            variant="ghost"
            onClick={() => {
              setKeyword("")
              setSubmittedKeyword("")
              setPage(1)
            }}
          >
            清空
          </Button>
        )}
      </form>

      <Card className="p-0 overflow-hidden">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-[80px]">用户 ID</TableHead>
              <TableHead>用户</TableHead>
              <TableHead className="text-right">商品行数</TableHead>
              <TableHead className="text-right">总件数</TableHead>
              <TableHead>最后更新</TableHead>
              <TableHead className="w-[120px] text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {listQuery.isPending ? (
              Array.from({ length: 6 }).map((_, i) => (
                <TableRow key={i}>
                  <TableCell colSpan={6}>
                    <Skeleton className="h-6 w-full" />
                  </TableCell>
                </TableRow>
              ))
            ) : rows.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={6}
                  className="text-center text-sm text-muted-foreground py-12"
                >
                  暂无用户拥有非空购物车
                </TableCell>
              </TableRow>
            ) : (
              rows.map((r) => (
                <TableRow key={r.user_id}>
                  <TableCell className="tabular-nums">{r.user_id}</TableCell>
                  <TableCell>
                    <div className="flex flex-col">
                      <span className="font-medium">{r.username}</span>
                      <span className="text-xs text-muted-foreground">
                        {r.nickname || "—"}
                        {r.email && ` · ${r.email}`}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {r.item_count}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {r.total_qty}
                  </TableCell>
                  <TableCell className="text-xs tabular-nums text-muted-foreground">
                    {new Date(r.updated_at).toLocaleString()}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => setOpenUser(r)}
                    >
                      查看明细
                    </Button>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </Card>

      {/* 分页 */}
      <div className="flex items-center justify-end gap-2 text-sm">
        <span className="tabular-nums text-muted-foreground">
          第 {page} / {totalPages} 页
        </span>
        <Button
          size="icon-sm"
          variant="outline"
          onClick={() => setPage((p) => Math.max(1, p - 1))}
          disabled={page <= 1}
        >
          <ChevronLeftIcon />
        </Button>
        <Button
          size="icon-sm"
          variant="outline"
          onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
          disabled={page >= totalPages}
        >
          <ChevronRightIcon />
        </Button>
      </div>

      <Panel
        open={!!openUser}
        onOpenChange={(o) => {
          if (!o) setOpenUser(null)
        }}
      >
        <PanelContent className="w-full  overflow-y-auto">
          <PanelHeader>
            <PanelTitle>
              {openUser?.username} 的购物车
            </PanelTitle>
            <PanelDescription>
              {openUser?.item_count} 个商品行 · 共 {openUser?.total_qty} 件
            </PanelDescription>
          </PanelHeader>
          {openUser && (
            <UserCartDetail
              userId={openUser.user_id}
              onAfterChange={() => listQuery.refetch()}
            />
          )}
        </PanelContent>
      </Panel>
    </div>
  )
}

function UserCartDetail({
  userId,
  onAfterChange,
}: {
  userId: number
  onAfterChange: () => void
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const detailQuery = useQuery({
    queryKey: ["admin", "carts", "user", userId],
    queryFn: () => cartAdminApi.getUserCart(userId),
  })

  const removeMut = useMutation({
    mutationFn: (id: number) => cartAdminApi.removeItem(id),
    onSuccess: () => {
      toast.success("已删除该商品行")
      qc.invalidateQueries({ queryKey: ["admin", "carts", "user", userId] })
      onAfterChange()
    },
    onError: (e) => {
      toast.error(e instanceof ApiError ? e.message : "删除失败")
    },
  })

  if (detailQuery.isPending) {
    return (
      <div className="mt-4 flex flex-col gap-2">
        {Array.from({ length: 3 }).map((_, i) => (
          <Skeleton key={i} className="h-20 w-full rounded-xl" />
        ))}
      </div>
    )
  }

  const items = detailQuery.data ?? []
  if (items.length === 0) {
    return (
      <p className="mt-6 text-sm text-muted-foreground text-center">
        购物车已为空
      </p>
    )
  }

  return (
    <ul className="mt-4 flex flex-col gap-3">
      {items.map((it) => (
        <li
          key={it.id}
          className="flex gap-3 rounded-xl border bg-card p-3"
        >
          <CartItemRow
            item={it}
            onDelete={async () => {
              const ok = await ask({
                title: "确认删除？",
                description: `将从该用户购物车中删除「${it.product_name}」`,
                confirmText: "删除",
                tone: "destructive",
              })
              if (ok) removeMut.mutate(it.id)
            }}
          />
        </li>
      ))}
    </ul>
  )
}

function CartItemRow({
  item,
  onDelete,
}: {
  item: CartItemDTO
  onDelete: () => void
}) {
  const cover = resolveFileUrl(item.product_cover)
  const labels = parseJSON<string[]>(item.addon_labels) ?? []
  return (
    <>
      <div className="size-20 shrink-0 overflow-hidden rounded-lg bg-muted">
        {cover ? (
          <AuthImage
            src={cover}
            alt={item.product_name}
            className="size-full object-cover"
            wrapperClassName="size-full"
          />
        ) : (
          <div className="flex size-full items-center justify-center text-[10px] text-muted-foreground/60">
            no cover
          </div>
        )}
      </div>
      <div className="flex flex-1 flex-col gap-1 min-w-0">
        <div className="flex items-start justify-between gap-2">
          <div className="font-medium truncate">{item.product_name}</div>
          <Button size="icon-sm" variant="ghost" onClick={onDelete}>
            <Trash2Icon />
          </Button>
        </div>
        <div className="text-xs text-muted-foreground tabular-nums">
          SKU · {item.sku_code}
          {item.sku_spec_text && ` · ${item.sku_spec_text}`}
        </div>
        {labels.length > 0 && (
          <div className="flex flex-wrap gap-1 mt-1">
            {labels.map((l, i) => (
              <Badge key={`${l}-${i}`} variant="secondary" className="text-[10px]">
                + {l}
              </Badge>
            ))}
          </div>
        )}
        <div className="mt-2 flex items-center justify-between text-sm tabular-nums">
          <span>
            × {item.qty}{" "}
            <span className="text-muted-foreground">
              ({formatMoney(item.unit_price_snapshot, item.currency_code)})
            </span>
          </span>
          <span className="font-medium">
            {formatMoney(item.line_total_snapshot, item.currency_code)}
          </span>
        </div>
      </div>
    </>
  )
}

function parseJSON<T>(s: string | undefined | null): T | null {
  if (!s) return null
  try {
    return JSON.parse(s) as T
  } catch {
    return null
  }
}
