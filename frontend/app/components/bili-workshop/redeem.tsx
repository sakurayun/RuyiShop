import * as React from "react"
import { Link, useLocation, useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Input } from "~/components/ui/input"
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "~/components/ui/sheet"
import { workshopApi } from "~/lib/api/bili-workshop"
import { addressApi } from "~/lib/api/address"
import { type Product } from "~/lib/api/mall"
import { useAuth } from "~/lib/auth-context"
import { queryKeys } from "~/lib/query-keys"

/**
 * 当前用户能否在这个商品上用B站工坊订单兑换（未登录不查）。
 * 商品页据此决定是否显示「工坊订单兑换」标签，和兑换表单共用同一份缓存。
 */
export function useWorkshopAvailability(productCode: string) {
  const { user } = useAuth()
  return useQuery({
    queryKey: ["bili-workshop", "available", productCode],
    queryFn: () => workshopApi.availability(productCode),
    enabled: !!user,
  })
}

/**
 * WorkshopRedeem 商品页的B站工坊订单兑换表单。
 * bare：放进商品页标签时用，不带卡片和标题（标签名就是标题）。
 */
export function WorkshopRedeem({
  product,
  mobile = false,
  bare = false,
}: {
  product: Product
  mobile?: boolean
  bare?: boolean
}) {
  const { user } = useAuth()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [orderID, setOrderID] = React.useState("")
  const [addressID, setAddressID] = React.useState("")
  const physical = product.product_type === "physical"
  const available = useWorkshopAvailability(product.code)
  const [tick, setTick] = React.useState(() => Date.now())
  const startAt = available.data?.start_at
  const serverMs = Date.parse(available.data?.server_time ?? "")
  const skew = Number.isFinite(serverMs) ? serverMs - available.dataUpdatedAt : 0
  const notStarted = !!startAt && Math.max(tick, available.dataUpdatedAt) + skew < Date.parse(startAt)
  React.useEffect(() => {
    if (!notStarted) return
    const timer = window.setInterval(() => setTick(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [notStarted])
  const addresses = useQuery({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
    enabled: !!user && physical && !!available.data?.enabled,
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
      workshopApi.redeem(
        product.code,
        orderID.trim(),
        physical ? Number(selectedAddress) : 0
      ),
    onSuccess: (order) => {
      qc.invalidateQueries({ queryKey: queryKeys.products.all })
      if (order.notice) toast.warning(order.notice, { duration: 15000 })
      else toast.success("兑换成功，可在订单中查看交付内容")
      navigate(`/orders/${order.code}`)
    },
  })
  if (!user || available.isPending) return null
  if (available.error)
    return (
      <p className="text-sm text-destructive">
        工坊兑换状态加载失败。
        <Button variant="link" onClick={() => available.refetch()}>
          重试
        </Button>
      </p>
    )
  if (!available.data?.enabled) return null
  const intro = (
    <p
      className={
        bare
          ? "text-sm leading-relaxed text-pretty text-muted-foreground"
          : "mt-1 text-xs leading-relaxed text-muted-foreground"
      }
    >
      输入已完成且无售后的订单号，领取对应规格与数量，无需积分。每个订单只能兑换一次，请勿向他人泄露订单号。
      <Link
        className="ml-1 underline"
        to={`/workshop-redemptions`}
      >
        我的兑换记录
      </Link>
    </p>
  )
  const form = (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (notStarted) {
          toast.error("尚未到兑换时间")
          return
        }
        redeem.mutate()
      }}
    >
      <label className="flex flex-col gap-2 text-sm">
        B站订单号
        <Input
          autoComplete="off"
          disabled={notStarted}
          className="scroll-my-4 text-base md:text-sm"
          inputMode="numeric"
          required
          pattern="[1-9][0-9]{0,24}"
          value={orderID}
          onChange={(e) => setOrderID(e.target.value)}
          placeholder="请输入B站工坊订单号"
        />
      </label>
      {physical && (
        <div className="flex flex-col gap-2 text-sm">
          收货地址
          {/* Radix Select 不接受 value=""（空串保留给占位），未选中时传 undefined */}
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
          {addresses.error && (
            <span role="alert" className="text-destructive">
              {addresses.error.message}
            </span>
          )}
        </div>
      )}
      {notStarted && (
        <p role="status" className="text-sm text-muted-foreground">
          尚未到兑换时间，将于 {new Date(startAt!).toLocaleString()} 开放兑换。
        </p>
      )}
      {redeem.error && (
        <p role="alert" className="text-sm text-destructive">
          {redeem.error.message}
        </p>
      )}
      <Button
        type="submit"
        disabled={notStarted || redeem.isPending || (physical && !selectedAddress)}
      >
        {redeem.isPending ? "正在核验并兑换…" : "用订单号兑换"}
      </Button>
    </form>
  )
  if (bare) {
    return (
      <div className="flex max-w-xl flex-col gap-4">
        {intro}
        {form}
      </div>
    )
  }
  return (
    <Card className="gap-3 p-4">
      <div>
        <h2 className="font-semibold">B站工坊订单兑换</h2>
        {intro}
      </div>
      {form}
    </Card>
  )
}

/**
 * WorkshopRedeemSheet 手机端商品页的B站订单兑换抽屉：由底栏「兑换」（B站购买的商品）或主信息卡里的
 * 「B站订单兑换」入口打开。没登录时引导登录（登录后回到这个商品页）；这个商品不支持兑换时说明。
 */
export function WorkshopRedeemSheet({
  product,
  open,
  onOpenChange,
}: {
  product: Product
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { user } = useAuth()
  const location = useLocation()
  const available = useWorkshopAvailability(product.code)
  const back = encodeURIComponent(location.pathname + location.search)
  const sheetRef = React.useRef<HTMLDivElement>(null)
  const [viewportStyle, setViewportStyle] = React.useState<React.CSSProperties>({})
  React.useEffect(() => {
    if (!open) return
    const viewport = window.visualViewport
    let frame = 0
    const update = () => {
      const height = viewport?.height ?? window.innerHeight
      const offset = viewport?.offsetTop ?? 0
      // fixed 定位基于布局视口；软键盘只缩小可视视口，需要同时调整底边与可滚动高度。
      setViewportStyle({
        bottom: Math.max(0, window.innerHeight - height - offset),
        maxHeight: Math.max(0, height - 24),
      })
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        const focused = document.activeElement
        if (focused instanceof HTMLElement && sheetRef.current?.contains(focused)) {
          focused.scrollIntoView({ block: "nearest" })
        }
      })
    }
    update()
    viewport?.addEventListener("resize", update)
    viewport?.addEventListener("scroll", update)
    window.addEventListener("resize", update)
    return () => {
      cancelAnimationFrame(frame)
      viewport?.removeEventListener("resize", update)
      viewport?.removeEventListener("scroll", update)
      window.removeEventListener("resize", update)
    }
  }, [open])
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        ref={sheetRef}
        side="bottom"
        style={viewportStyle}
        className="max-h-[88dvh] min-h-0 gap-4 overflow-y-auto overscroll-contain rounded-t-3xl border-0 p-5 pb-[max(1.25rem,env(safe-area-inset-bottom))]"
      >
        <div className="flex flex-col gap-1 pr-8">
          <SheetTitle className="text-base font-semibold">B站订单兑换</SheetTitle>
          <SheetDescription className="text-xs">
            在B站工坊 / 小店买好后，用B站订单号兑换，商品会到你的账号里。
          </SheetDescription>
        </div>
        {!user ? (
          <div className="flex flex-col gap-3">
            <p className="text-sm text-pretty text-muted-foreground">
              兑换前需要先登录（用来接收兑换到的商品）。
            </p>
            <Button asChild size="lg">
              <Link to={`/login?redirect=${back}`}>登录后兑换</Link>
            </Button>
          </div>
        ) : available.isPending ? (
          <p className="py-6 text-center text-sm text-muted-foreground">正在检查能否兑换…</p>
        ) : available.data && !available.data.enabled ? (
          <p className="rounded-xl bg-muted/60 px-3 py-3 text-sm text-pretty text-muted-foreground">
            这个商品暂不支持用B站订单兑换。
          </p>
        ) : (
          <WorkshopRedeem product={product} bare />
        )}
      </SheetContent>
    </Sheet>
  )
}
