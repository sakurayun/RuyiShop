import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PackageIcon } from "lucide-react"
import { toast } from "sonner"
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
import {
  workshopApi,
  type WorkshopRedeemAnyResult,
} from "~/lib/api/bili-workshop"
import { addressApi } from "~/lib/api/address"
import { useAuth } from "~/lib/auth-context"
import { queryKeys } from "~/lib/query-keys"

const ORDER_ID = /^[1-9][0-9]{0,24}$/

/** 兑换到的商品的封面（没有封面或加载失败时显示占位图标）。 */
function ProductCover({ url, className = "size-14" }: { url?: string; className?: string }) {
  const [broken, setBroken] = React.useState(false)
  return (
    <span
      className={`grid shrink-0 place-items-center overflow-hidden rounded-lg bg-muted ring-1 ring-black/5 ${className}`}
    >
      {url && !broken ? (
        <img
          src={url}
          alt=""
          loading="lazy"
          onError={() => setBroken(true)}
          className="h-full w-full object-cover"
        />
      ) : (
        <PackageIcon className="size-5 text-muted-foreground/60" />
      )}
    </span>
  )
}

/**
 * 全局订单兑换：只输入B站工坊 / 小店订单号，系统在商城接入的全部B站店铺里查单，
 * 找到对应商品后直接兑换（实物商品再选收货地址）。
 * 与商品页兑换共用「连续失败 5 次暂停兑换」的防刷，暂停后需联系管理员解除。
 */
export function WorkshopRedeemAny({ surface }: { surface: "mall" | "shop" }) {
  const { user } = useAuth()
  const qc = useQueryClient()
  const [orderID, setOrderID] = React.useState("")
  const [pending, setPending] = React.useState<WorkshopRedeemAnyResult | null>(
    null
  )
  const [addressID, setAddressID] = React.useState("")
  const [done, setDone] = React.useState<WorkshopRedeemAnyResult | null>(null)
  const status = useQuery({
    queryKey: ["bili-workshop", "redeem-status"],
    queryFn: () => workshopApi.redeemStatus(),
    enabled: !!user,
  })
  const addresses = useQuery({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
    enabled: !!user && !!pending?.need_address,
  })
  const selectedAddress =
    addressID ||
    String(
      addresses.data?.find((a) => a.is_default)?.id ||
        addresses.data?.[0]?.id ||
        ""
    )
  const redeem = useMutation({
    mutationFn: () =>
      workshopApi.redeemAny(
        pending?.need_address && pending.product
          ? {
              order_id: orderID.trim(),
              product_code: pending.product.code,
              address_id: Number(selectedAddress),
            }
          : { order_id: orderID.trim() }
      ),
    onSuccess: (res) => {
      if (res.need_address) {
        setPending(res)
        return
      }
      setPending(null)
      setDone(res)
      setOrderID("")
      if (res.notice) toast.warning(res.notice, { duration: 15000 })
      else
        toast.success(
          res.already
            ? "这张订单之前已兑换过"
            : `兑换成功：${res.product?.name ?? "商品"}`
        )
      qc.invalidateQueries({ queryKey: ["bili-workshop", "redemptions"] })
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
    },
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ["bili-workshop", "redeem-status"] })
    },
  })

  if (!user) return null
  const st = status.data
  const blocked = !!st?.blocked
  const valid = ORDER_ID.test(orderID.trim())

  return (
    <Card className="gap-3 p-4">
      <div>
        <h2 className="font-semibold">订单兑换</h2>
        <p className="mt-1 text-xs leading-relaxed text-pretty text-muted-foreground">
          在B站工坊或小店买过本站的商品？直接输入订单号，系统会在所有已接入的店铺里查找并兑换到当前账号（订单需已完成且无售后）。每个订单只能兑换一次，请勿向他人泄露订单号。
        </p>
      </div>
      {blocked ? (
        <p
          role="alert"
          className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive"
        >
          连续兑换失败 {st?.max_failures ?? 5}{" "}
          次，兑换功能已暂停。请联系管理员核实后解除。
        </p>
      ) : (
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault()
            setDone(null)
            redeem.mutate()
          }}
        >
          <div className="flex flex-col gap-2 sm:flex-row">
            <Input
              aria-label="B站订单号"
              autoComplete="off"
              inputMode="numeric"
              spellCheck={false}
              required
              value={orderID}
              onChange={(e) => {
                setOrderID(e.target.value)
                setPending(null)
              }}
              placeholder="请输入B站工坊 / 小店订单号"
              className="h-10 flex-1 scroll-my-4 text-base md:text-sm"
            />
            <Button
              type="submit"
              className="h-10"
              disabled={
                redeem.isPending ||
                !valid ||
                (!!pending?.need_address && !selectedAddress)
              }
            >
              {redeem.isPending
                ? "正在查找订单…"
                : pending?.need_address
                  ? "确认兑换"
                  : "兑换"}
            </Button>
          </div>
          {orderID.trim() !== "" && !valid && (
            <p className="text-xs text-muted-foreground">
              订单号是纯数字，请从B站订单详情复制。
            </p>
          )}
          {pending?.need_address && (
            <div className="flex flex-col gap-2 rounded-lg bg-muted/50 p-3 text-sm">
              <div className="flex items-center gap-3">
                <ProductCover url={pending.product?.cover_url} />
                <span className="min-w-0 flex-1">
                  找到了「{pending.product?.name}
                  」，这是实物商品，请选择收货地址：
                </span>
              </div>
              <Select
                value={selectedAddress || undefined}
                onValueChange={(v) => setAddressID(v)}
              >
                <SelectTrigger aria-label="收货地址" className="h-10 w-full">
                  <SelectValue placeholder="请选择收货地址" />
                </SelectTrigger>
                <SelectContent>
                  {addresses.data?.map((a) => (
                    <SelectItem key={a.id} value={String(a.id)}>
                      {a.recipient_name} · {a.province}
                      {a.city}
                      {a.detail}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Link className="text-xs underline" to="/address">
                管理收货地址
              </Link>
            </div>
          )}
          {redeem.isPending && (
            <p className="text-xs text-muted-foreground">
              正在向各家B站店铺查询订单，可能需要几十秒…
            </p>
          )}
          {redeem.error && (
            <p role="alert" className="text-sm text-destructive">
              {redeem.error.message}
            </p>
          )}
          {!redeem.error && st && st.failures > 0 && (
            <p className="text-xs text-muted-foreground">
              已连续失败 {st.failures} 次，再失败 {st.remaining}{" "}
              次将暂停兑换功能。
            </p>
          )}
        </form>
      )}
      {done?.order && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg bg-emerald-500/10 p-3 text-sm text-emerald-700 dark:text-emerald-400">
          <ProductCover url={done.product?.cover_url} className="size-16" />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-xs opacity-80">
              {done.already ? "之前已兑换" : "兑换成功"}
            </span>
            <span className="font-medium break-words text-foreground">
              {done.product?.name}
            </span>
          </span>
          <Link
            className="shrink-0 underline"
            to={`/orders/${done.order.code}`}
          >
            查看订单
          </Link>
          {done.notice && (
            <p
              role="status"
              className="w-full rounded-md bg-amber-500/15 px-2.5 py-1.5 text-amber-800 dark:text-amber-300"
            >
              {done.notice}
            </p>
          )}
        </div>
      )}
    </Card>
  )
}
