import * as React from "react"
import {
  CopyIcon,
  ExternalLinkIcon,
  SmartphoneIcon,
  TicketIcon,
  TvMinimalPlayIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Sheet, SheetContent, SheetTitle } from "~/components/ui/sheet"
import { biliBuyQrURL, type BiliBuyItem } from "~/lib/api/mall"
import { appSchemeBlocked, openInBiliApp } from "~/lib/bili-app"
import { cn } from "~/lib/utils"

const sourceLabel = (it: BiliBuyItem) =>
  it.source === "shop" ? "B站小店" : "B站工坊"

/**
 * BiliBuyPanel 展示商品已绑定的B站购买二维码，买完用B站订单号兑换。
 * 商品页依据 bili_only 决定是否同时保留商城付款入口。
 * mobile：手机上扫不了自己的屏幕，主按钮直接拉起B站 App 打开商品；拉不起来（没装 App、
 * 微信 / QQ 里打开等）时给出网页版和复制链接。appFailed：底栏已经试过拉起 App 但没打开。
 */
export function BiliBuyPanel({
  items,
  code,
  shopCode,
  mobile = false,
  appFailed = false,
}: {
  items: BiliBuyItem[]
  code: string
  shopCode?: string
  mobile?: boolean
  appFailed?: boolean
}) {
  const [active, setActive] = React.useState(0)
  const [failed, setFailed] = React.useState(appFailed)
  const [opening, setOpening] = React.useState(false)
  React.useEffect(() => setFailed(appFailed), [appFailed])
  const item = items[Math.min(active, items.length - 1)]
  if (!item) return null
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(item.url)
      toast.success("已复制B站购买链接")
    } catch {
      toast.error("复制失败，请手动复制：" + item.url)
    }
  }
  const openApp = async () => {
    setOpening(true)
    const opened = await openInBiliApp(item.url)
    setOpening(false)
    setFailed(!opened)
  }
  return (
    <div className="flex flex-col gap-4">
      <div>
        <div className="text-sm font-semibold">到B站购买</div>
        <p className="mt-1 text-xs text-muted-foreground">
          这个商品已绑定{sourceLabel(item)}，是否在售以B站商品页为准。
          {mobile ? (
            <>
              点下面的按钮会直接打开<b className="text-foreground"> B站 App </b>里的商品页；
            </>
          ) : (
            <>
              请用手机打开<b className="text-foreground"> B站 App </b>扫一扫下面的二维码购买；
            </>
          )}
          买完后通过商品页的订单兑换入口填写B站订单号，领取对应商品或授权。
        </p>
      </div>
      {items.length > 1 && (
        <div className="flex flex-wrap gap-1.5" role="tablist" aria-label="B站商品">
          {items.map((it, i) => (
            <button
              key={it.source + it.item_id}
              type="button"
              role="tab"
              aria-selected={i === active}
              onClick={() => setActive(i)}
              className={cn(
                "max-w-full rounded-full border px-3 py-1 text-xs wrap-anywhere transition-colors",
                i === active
                  ? "border-primary bg-primary/10 text-foreground"
                  : "text-muted-foreground hover:text-foreground"
              )}
            >
              {sourceLabel(it)}
              {it.name ? ` · ${it.name}` : ""}
            </button>
          ))}
        </div>
      )}

      {mobile ? (
        <div className="flex flex-col gap-2">
          <Button size="lg" onClick={() => void openApp()} disabled={opening}>
            <TvMinimalPlayIcon /> {opening ? "正在打开B站 App…" : "打开B站 App 购买"}
          </Button>
          {failed ? (
            <p role="status" className="rounded-xl bg-amber-500/10 px-3 py-2 text-xs leading-relaxed text-amber-900 dark:text-amber-100">
              {appSchemeBlocked()
                ? "当前是在微信 / QQ 等 App 里打开的网页，不能直接打开B站 App：可以点右上角用浏览器打开，或用下面的网页版、复制链接。"
                : "没有打开B站 App？可能还没安装，或者在系统弹窗里点了取消。可以再试一次，或者用网页版、复制链接到B站打开。"}
            </p>
          ) : null}
          <div className="grid grid-cols-2 gap-2">
            <Button asChild size="lg" variant="secondary">
              <a href={item.url} target="_blank" rel="noreferrer">
                <ExternalLinkIcon /> 网页版
              </a>
            </Button>
            <Button size="lg" variant="secondary" onClick={() => void copy()}>
              <CopyIcon /> 复制链接
            </Button>
          </div>
        </div>
      ) : null}

      <div className="flex flex-col items-center gap-2">
        {/* 二维码固定白底，深色模式下也能扫 */}
        <img
          src={biliBuyQrURL(code, shopCode, item.item_id)}
          alt={`用B站 App 扫码购买${item.name ? `「${item.name}」` : ""}`}
          width={192}
          height={192}
          className={cn("rounded-lg border bg-white p-1.5", mobile ? "size-36" : "size-48")}
        />
        <span className="flex items-center gap-1 text-xs font-medium">
          <SmartphoneIcon className="size-3.5" />
          {mobile ? "也可以用另一台手机的B站 App 扫码" : "请用B站 App 扫码购买"}
        </span>
        {item.name && items.length === 1 ? (
          <span className="max-w-full text-center text-xs wrap-anywhere text-muted-foreground">
            {sourceLabel(item)} · {item.name}
          </span>
        ) : null}
      </div>

      {!mobile ? (
        <Button size="lg" variant="secondary" onClick={() => void copy()}>
          <CopyIcon /> 复制购买链接
        </Button>
      ) : null}
    </div>
  )
}

/**
 * BiliBuyDock 手机端商品页的固定底栏：代替「加入购物车 / 立即下单」。
 * 「到B站购买」直接拉起B站 App 打开商品（只有一个B站商品时）；拉不起来或要选商品时打开购买抽屉。
 * onRedeem：左边的「兑换」按钮（打开B站订单兑换抽屉）。
 */
export function BiliBuyDock({
  items,
  code,
  shopCode,
  onRedeem,
}: {
  items: BiliBuyItem[]
  code: string
  shopCode?: string
  onRedeem?: () => void
}) {
  const [open, setOpen] = React.useState(false)
  const [appFailed, setAppFailed] = React.useState(false)
  const [opening, setOpening] = React.useState(false)

  const buy = async () => {
    if (items.length !== 1) {
      setAppFailed(false)
      setOpen(true)
      return
    }
    setOpening(true)
    const opened = await openInBiliApp(items[0].url)
    setOpening(false)
    if (!opened) {
      setAppFailed(true)
      setOpen(true)
    }
  }

  return (
    <>
      <div
        className="fixed inset-x-0 bottom-0 z-40 bg-white/95 backdrop-blur supports-[backdrop-filter]:bg-white/80"
        style={{ paddingBottom: "env(safe-area-inset-bottom)" }}
      >
        <div className="mx-auto flex max-w-[640px] items-center gap-2 px-3 py-1.5">
          {onRedeem ? (
            <button
              type="button"
              onClick={onRedeem}
              className="flex h-10 shrink-0 items-center justify-center gap-1.5 rounded-full bg-foreground/[0.06] px-4 text-[13px] font-semibold text-foreground ring-1 ring-foreground/10 transition active:scale-[0.97]"
            >
              <TicketIcon className="size-4" strokeWidth={2} />
              兑换
            </button>
          ) : null}
          <button
            type="button"
            onClick={() => void buy()}
            disabled={opening}
            className="flex h-10 flex-1 items-center justify-center gap-1.5 rounded-full bg-[var(--brand-primary)] px-3 text-[13px] font-semibold text-white transition active:scale-[0.97] disabled:opacity-80"
          >
            <TvMinimalPlayIcon className="size-4" strokeWidth={2} />
            {opening ? "正在打开B站 App…" : "到B站购买"}
          </button>
        </div>
      </div>
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent
          side="bottom"
          className="max-h-[88svh] overflow-y-auto rounded-t-3xl border-0 p-5"
        >
          <SheetTitle className="sr-only">到B站购买</SheetTitle>
          <BiliBuyPanel items={items} code={code} shopCode={shopCode} mobile appFailed={appFailed} />
        </SheetContent>
      </Sheet>
    </>
  )
}
