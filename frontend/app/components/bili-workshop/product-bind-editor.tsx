import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { ChevronRightIcon } from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  WorkshopItemPicker,
  workshopPriceText,
  workshopSkuShortLabel,
} from "~/components/bili-workshop/item-picker"
import {
  AccountHealth,
  accountName,
} from "~/components/bili-workshop/account-health"
import {
  formatWorkshopFen,
  workshopBindApi,
  type MallSkuOption,
  type WorkshopAccountRow,
  type WorkshopBindApi,
  type WorkshopBindScope,
  type WorkshopItemSummary,
  type WorkshopOrderLine,
  type WorkshopProductBinding,
  type WorkshopSource,
} from "~/lib/api/bili-workshop"

const sourceName = (s: WorkshopSource) => (s === "shop" ? "小店" : "工坊")

/** 编辑器内各组件共用的接口与视角（超管 / 商家），由 ProductBindEditor 提供。 */
const BindApiContext = React.createContext<{
  api: WorkshopBindApi
  scope: WorkshopBindScope
} | null>(null)
function useBindApi() {
  const v = React.useContext(BindApiContext)
  if (!v) throw new Error("useBindApi outside ProductBindEditor")
  return v
}

/** 绑定的展示名：「商品名 · 规格」，旧绑定没存展示信息时退回备注。 */
function bindingSpec(b: WorkshopProductBinding) {
  return b.spec_label || b.label || `规格 ${b.external_sku_id}`
}

/**
 * ProductBindEditor 一个商城商品的B站绑定编辑器：
 * 选店铺 → 选B站商品（列表 / 订单号反查 / 手动ID）→ 给每个B站规格选商城规格 → 保存。
 * scope=super 走 /super，可用任意商家的店铺（跨店代售）；scope=merchant 走商家接口，店主 / 管理员只能用
 * 本店登记的B站店铺，超管配置的跨店绑定只读，员工只能查看。
 * 下方是「商城规格覆盖」（每个商城规格能被哪些B站规格兑换）与按店铺、商品分组的绑定列表。
 *
 * 一个B站规格只对应一个商城规格；多个B站规格可以对应同一个商城规格
 * （如小店「首发款·包月」与「常规款·包月」都兑换商城的「包月」）。
 *
 * 「系统设置 → B站店铺与跨店绑定」和商品编辑页的「工坊商品绑定」共用这一份。
 */
export function ProductBindEditor({
  productID,
  merchantID,
  scope = "super",
}: {
  productID: number
  /** 商品所属商家；商家视角下据此区分本店绑定与超管配置的跨店代售绑定。 */
  merchantID?: number
  scope?: WorkshopBindScope
}) {
  const qc = useQueryClient()
  const api = React.useMemo(
    () => workshopBindApi(scope, productID),
    [scope, productID]
  )
  // 编辑已有绑定时把店铺与商品带进绑定面板。
  const [editing, setEditing] = React.useState<{
    accountID: number
    itemID: string
    source: WorkshopSource
    nonce: number
  } | null>(null)
  const wizardRef = React.useRef<HTMLDivElement>(null)

  const context = useQuery({
    queryKey: [...api.key, "context"],
    queryFn: () => api.context(),
    retry: false,
  })
  const bindings = useQuery({
    queryKey: [...api.key, "bindings", productID],
    queryFn: () => api.bindings(),
    retry: false,
  })
  const mallSkus = useQuery({
    queryKey: [...api.key, "mall-skus", productID],
    queryFn: () => api.mallSkus(),
  })
  const refresh = () => qc.invalidateQueries({ queryKey: api.key })
  const canEdit = context.data?.can_edit ?? false

  const skuName = (id: number) => {
    const s = mallSkus.data?.find((k) => k.id === id)
    return s ? `${s.label}（${s.code}）` : `SKU #${id}`
  }

  const ctx = React.useMemo(() => ({ api, scope }), [api, scope])

  return (
    <BindApiContext.Provider value={ctx}>
      <div className="flex flex-col gap-5">
        {context.isPending ? (
          <p className="text-sm text-muted-foreground">正在读取B站店铺…</p>
        ) : context.error ? (
          <p role="alert" className="text-sm text-destructive">
            {context.error.message}
          </p>
        ) : canEdit ? (
          <div ref={wizardRef}>
            <BindWizard
              key={editing?.nonce ?? 0}
              accounts={context.data.accounts}
              mallSkus={mallSkus.data ?? []}
              bindings={bindings.data ?? []}
              initial={editing}
              onDone={refresh}
            />
          </div>
        ) : (
          <p className="rounded-lg border border-dashed p-3 text-sm text-muted-foreground">
            你在本店是员工，只能查看绑定；需要新增或修改请联系店主或管理员。
          </p>
        )}
        {bindings.isPending ? (
          <p className="text-sm text-muted-foreground">正在读取绑定…</p>
        ) : bindings.error ? (
          <p role="alert" className="text-sm text-destructive">
            {bindings.error.message}
          </p>
        ) : (
          <>
            <Coverage mallSkus={mallSkus.data ?? []} bindings={bindings.data} />
            <BoundGroups
              bindings={bindings.data}
              skuName={skuName}
              onChanged={refresh}
              canEdit={canEdit}
              ownMerchantID={merchantID}
              onEdit={(b) => {
                setEditing({
                  accountID: b.account_id,
                  itemID: b.item_id,
                  source: b.source,
                  nonce: Date.now(),
                })
                wizardRef.current?.scrollIntoView({
                  behavior: "smooth",
                  block: "start",
                })
              }}
            />
          </>
        )}
      </div>
    </BindApiContext.Provider>
  )
}

/** 商城规格覆盖：每个商城规格能用哪些B站规格的订单兑换，一眼看出漏绑的规格。 */
function Coverage({
  mallSkus,
  bindings,
}: {
  mallSkus: MallSkuOption[]
  bindings: WorkshopProductBinding[]
}) {
  if (mallSkus.length === 0) return null
  const bySku = new Map<number, WorkshopProductBinding[]>()
  for (const b of bindings)
    bySku.set(b.sku_id, [...(bySku.get(b.sku_id) ?? []), b])
  const covered = mallSkus.filter((m) => bySku.has(m.id)).length
  return (
    <section className="flex flex-col gap-2">
      <h3 className="flex items-center gap-2 text-sm font-medium">
        商城规格覆盖
        <span className="font-normal text-muted-foreground tabular-nums">
          {covered} / {mallSkus.length} 个规格可用B站订单兑换
        </span>
      </h3>
      <div className="grid gap-2 sm:grid-cols-2">
        {mallSkus.map((m) => {
          const list = bySku.get(m.id) ?? []
          return (
            <div
              key={m.id}
              className={`flex flex-col gap-1.5 rounded-lg border p-3 text-sm ${
                list.length === 0 ? "border-dashed" : ""
              }`}
            >
              <p className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{m.label}</span>
                <span className="text-xs text-muted-foreground">{m.code}</span>
                {m.status !== "active" && (
                  <Badge variant="outline">未上架</Badge>
                )}
                <span className="ml-auto text-xs text-muted-foreground tabular-nums">
                  {list.length > 0 ? `${list.length} 个B站规格` : "未绑定"}
                </span>
              </p>
              {list.length > 0 ? (
                <div className="flex flex-wrap gap-1.5">
                  {list.map((b) => (
                    <span
                      key={b.id}
                      title={`${b.account_label} · 商品 ${b.item_id} / 规格 ${b.external_sku_id}`}
                      className={`inline-flex max-w-full items-center gap-1 truncate rounded-md border px-2 py-0.5 text-xs ${
                        b.account_active
                          ? ""
                          : "text-muted-foreground line-through"
                      }`}
                    >
                      <span className="text-muted-foreground">
                        {sourceName(b.source)}
                      </span>
                      <span className="truncate">
                        {b.item_name ? `${b.item_name} · ` : ""}
                        {bindingSpec(b)}
                      </span>
                    </span>
                  ))}
                </div>
              ) : (
                <p className="text-xs text-muted-foreground">
                  这个规格还不能用B站订单兑换。
                </p>
              )}
            </div>
          )
        })}
      </div>
    </section>
  )
}

/** 已绑定：按「店铺 + B站商品」分组，每组列出规格 → 商城规格。 */
function BoundGroups({
  bindings,
  skuName,
  onChanged,
  canEdit,
  ownMerchantID,
  onEdit,
}: {
  bindings: WorkshopProductBinding[]
  skuName: (id: number) => string
  onChanged: () => void
  canEdit: boolean
  ownMerchantID?: number
  onEdit: (b: WorkshopProductBinding) => void
}) {
  const { api, scope } = useBindApi()
  const ask = useConfirm()
  const unbind = useMutation({
    mutationFn: async (ids: number[]) => {
      for (const id of ids) await api.unbind(id)
    },
    onSuccess: (_, ids) => {
      onChanged()
      toast.success(
        ids.length > 1 ? `已解除 ${ids.length} 条绑定` : "已解除绑定"
      )
    },
    onError: (e: Error) => {
      onChanged()
      toast.error(e.message)
    },
  })

  const groups = React.useMemo(() => {
    const m = new Map<string, WorkshopProductBinding[]>()
    for (const b of bindings) {
      const k = `${b.account_id}:${b.item_id}`
      m.set(k, [...(m.get(k) ?? []), b])
    }
    return [...m.values()]
  }, [bindings])

  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">
        已绑定（{bindings.length} 个B站规格）
      </h3>
      {groups.length === 0 ? (
        <p className="text-sm text-muted-foreground">该商品还没有任何绑定。</p>
      ) : (
        groups.map((rows) => {
          const head = rows[0]
          const cover = rows.find((r) => r.image)?.image
          // 同一组（同一店铺账号）可编辑性相同；商家看到的跨店代售绑定由超管配置，只读。
          const editable = canEdit && rows.every((r) => r.editable)
          return (
            <div
              key={`${head.account_id}:${head.item_id}`}
              className="flex flex-col gap-3 rounded-lg border p-3 text-sm"
            >
              <div className="flex flex-wrap items-center gap-3">
                {cover ? (
                  <img
                    src={cover}
                    alt=""
                    width={44}
                    height={44}
                    loading="lazy"
                    className="size-11 shrink-0 rounded-md object-cover"
                  />
                ) : (
                  <div className="size-11 shrink-0 rounded-md bg-muted" />
                )}
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2">
                    <span className="truncate font-medium">
                      {head.item_name || `B站商品 ${head.item_id}`}
                    </span>
                    <Badge variant="outline">{sourceName(head.source)}</Badge>
                    {!head.account_active && (
                      <Badge variant="outline" className="text-destructive">
                        店铺未启用
                      </Badge>
                    )}
                    {scope === "merchant" &&
                      head.merchant_id !== ownMerchantID && (
                        <Badge variant="secondary">
                          其它店铺代售 · 超管配置
                        </Badge>
                      )}
                  </p>
                  <p className="text-xs text-muted-foreground tabular-nums">
                    {head.account_label} · 商品 {head.item_id}
                  </p>
                </div>
                {editable && (
                  <div className="flex gap-2">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => onEdit(head)}
                    >
                      编辑
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={unbind.isPending}
                      onClick={async () => {
                        const ok = await ask({
                          title: `解除这个B站商品的全部 ${rows.length} 条绑定？`,
                          description: `${head.item_name || head.item_id} → ${head.account_label}`,
                          tone: "destructive",
                        })
                        if (ok) unbind.mutate(rows.map((r) => r.id))
                      }}
                    >
                      全部解除
                    </Button>
                  </div>
                )}
              </div>
              <div className="flex flex-col divide-y rounded-md border">
                {rows.map((b) => (
                  <div
                    key={b.id}
                    className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2"
                  >
                    <div className="min-w-0 flex-1">
                      <p className="truncate">{bindingSpec(b)}</p>
                      <p className="text-xs text-muted-foreground tabular-nums">
                        规格 {b.external_sku_id}
                        {b.price ? ` · ¥${formatWorkshopFen(b.price)}` : ""}
                      </p>
                    </div>
                    <span className="text-muted-foreground">→</span>
                    <span className="min-w-0 truncate font-medium sm:max-w-[45%]">
                      {skuName(b.sku_id)}
                    </span>
                    {editable && (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={unbind.isPending}
                        onClick={async () => {
                          const ok = await ask({
                            title: "解除这条绑定？",
                            description: `${bindingSpec(b)} → ${skuName(b.sku_id)}`,
                            tone: "destructive",
                          })
                          if (ok) unbind.mutate([b.id])
                        }}
                      >
                        解除
                      </Button>
                    )}
                  </div>
                ))}
              </div>
            </div>
          )
        })
      )}
    </section>
  )
}

/** 一个待对照的B站规格。来自商品列表 / 详情，或（读不到时）来自订单反查 / 手动填写。 */
type ExternalSku = {
  sku_id: string
  label: string
  short?: string
  image?: string
  price?: number
  discount_price?: number
  stock?: number
  sold_count?: number
  on_sale?: boolean
}

/** 从列表或详情里选中的商品；skus 非空时直接用来对照，不必再查详情。 */
type PickedItem = {
  item_id: string
  name?: string
  cover?: string
  status_text?: string
  skus?: ExternalSku[]
}

type FindMode = "catalog" | "order" | "manual"

const FIND_MODES: [FindMode, string][] = [
  ["catalog", "从商品列表选"],
  ["order", "按订单号反查"],
  ["manual", "手动填写ID"],
]

function fromSummary(item: WorkshopItemSummary): PickedItem {
  return {
    item_id: item.item_id,
    name: item.name,
    cover: item.cover,
    status_text: item.status_text,
    skus: item.skus?.map((s) => ({
      sku_id: s.sku_id,
      label: s.label,
      short: workshopSkuShortLabel(s),
      image: s.image,
      price: s.price,
      discount_price: s.discount_price,
      stock: s.stock,
      sold_count: s.sold_count,
      on_sale: s.on_sale,
    })),
  }
}

/** 选中的B站商品：来自哪家店铺、哪套后台，以及（详情读不到时）订单反查 / 手动补的规格。 */
type Picked = {
  accountID: number
  source: WorkshopSource
  item: PickedItem
  extra: ExternalSku[]
}

function BindWizard({
  accounts,
  mallSkus,
  bindings,
  initial,
  onDone,
}: {
  accounts: WorkshopAccountRow[]
  mallSkus: MallSkuOption[]
  bindings: WorkshopProductBinding[]
  initial: { accountID: number; itemID: string; source: WorkshopSource } | null
  onDone: () => void
}) {
  // 全部B站店铺都列出来；登录且启用的可以展开，在小店 / 工坊的全部商品里挑选或搜索。
  const usable = accounts.filter((a) => a.connected && a.is_enabled)
  const [expanded, setExpanded] = React.useState<Set<number>>(
    () => new Set(initial ? [initial.accountID] : [])
  )
  // 只有一家可用店铺时直接展开（账号列表晚于首次渲染到达）。
  const onlyAccount = usable.length === 1 ? usable[0].id : 0
  React.useEffect(() => {
    if (onlyAccount)
      setExpanded((s) => (s.size > 0 ? s : new Set([onlyAccount])))
  }, [onlyAccount])
  const [picked, setPicked] = React.useState<Picked | null>(
    initial
      ? {
          accountID: initial.accountID,
          source: initial.source,
          item: { item_id: initial.itemID },
          extra: [],
        }
      : null
  )
  const mappingRef = React.useRef<HTMLDivElement>(null)
  const pick = (next: Picked) => {
    const fresh =
      next.accountID !== picked?.accountID ||
      next.source !== picked?.source ||
      next.item.item_id !== picked?.item.item_id
    setPicked(next)
    if (fresh)
      requestAnimationFrame(() =>
        mappingRef.current?.scrollIntoView({
          behavior: "smooth",
          block: "nearest",
        })
      )
  }
  const { scope } = useBindApi()
  const allOpen = usable.length > 0 && usable.every((a) => expanded.has(a.id))
  const pickedAccount = accounts.find((a) => a.id === picked?.accountID)

  return (
    <div className="flex flex-col gap-5 rounded-lg border p-4">
      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-medium">
            1. 展开B站店铺，选小店或工坊，再从它的全部商品里选择或搜索
          </h3>
          {usable.length > 1 && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() =>
                setExpanded(
                  allOpen ? new Set() : new Set(usable.map((a) => a.id))
                )
              }
            >
              {allOpen ? "全部收起" : "全部展开"}
            </Button>
          )}
        </div>
        <p className="text-xs text-muted-foreground">
          小店与工坊是同一店铺、同一套商品/规格ID：小店列表直接带每个规格的价格、粉丝价、库存与销量，小店订单直接带规格ID，兑换定位最准；
          工坊订单不带规格ID，兑换时按规格文案反查。来源只决定兑换时优先查哪套订单接口，另一套会自动兜底。
        </p>
        {accounts.length === 0 ? (
          scope === "merchant" ? (
            <p className="text-sm text-destructive">
              本店还没有登录B站店铺，请先到{" "}
              <Link className="underline" to="/owner/mall/shop">
                店铺设置
              </Link>{" "}
              的「B站工坊」扫码或粘贴 Cookie 登录。
            </p>
          ) : (
            <p className="text-sm text-destructive">
              还没有任何B站店铺账号，请先让商家在「店铺设置」页登录。
            </p>
          )
        ) : (
          <div className="flex flex-col divide-y rounded-lg border">
            {accounts.map((a) => (
              <AccountSection
                key={a.id}
                account={a}
                open={expanded.has(a.id)}
                onToggle={() =>
                  setExpanded((s) => {
                    const next = new Set(s)
                    if (next.has(a.id)) next.delete(a.id)
                    else next.add(a.id)
                    return next
                  })
                }
                bindings={bindings.filter((b) => b.account_id === a.id)}
                picked={picked?.accountID === a.id ? picked : null}
                initialSource={
                  initial?.accountID === a.id ? initial.source : undefined
                }
                onPick={(source, item, extra) =>
                  pick({ accountID: a.id, source, item, extra })
                }
              />
            ))}
          </div>
        )}
      </section>

      {picked && (
        <div ref={mappingRef}>
          <SkuMapping
            key={`${picked.accountID}:${picked.source}:${picked.item.item_id}`}
            accountID={picked.accountID}
            accountLabel={pickedAccount ? accountName(pickedAccount) : ""}
            source={picked.source}
            item={picked.item}
            extra={picked.extra}
            mallSkus={mallSkus}
            bindings={bindings}
            onDone={onDone}
          />
        </div>
      )}
    </div>
  )
}

/** 账号列表里的一家B站店铺：展开后选小店 / 工坊，再用商品列表、订单号反查或手动ID找到商品。 */
function AccountSection({
  account,
  open,
  onToggle,
  bindings,
  picked,
  initialSource,
  onPick,
}: {
  account: WorkshopAccountRow
  open: boolean
  onToggle: () => void
  bindings: WorkshopProductBinding[]
  picked: Picked | null
  initialSource?: WorkshopSource
  onPick: (
    source: WorkshopSource,
    item: PickedItem,
    extra: ExternalSku[]
  ) => void
}) {
  const { api, scope } = useBindApi()
  const usable = account.connected && account.is_enabled
  // 小店列表直接带全部规格与价格，订单接口也直接返回规格ID，默认用小店。
  const [source, setSource] = React.useState<WorkshopSource>(
    initialSource ?? "shop"
  )
  const [mode, setMode] = React.useState<FindMode>("catalog")
  // 本商品在这家店已绑定的B站规格，商品列表里标出「已绑定」。
  const boundHere = React.useMemo(
    () => new Set(bindings.map((b) => b.external_sku_id)),
    [bindings]
  )
  const sourceDown =
    !!account.checked_at &&
    (source === "shop" ? !account.shop_ok : !account.workshop_ok)
  const pickedHere = picked && picked.source === source ? picked : null

  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5">
        <button
          type="button"
          aria-expanded={open}
          disabled={!usable}
          onClick={onToggle}
          title={
            usable
              ? open
                ? "收起"
                : "展开，浏览这家店铺的商品"
              : "这家店铺未登录或已停用"
          }
          className="flex min-w-0 flex-1 items-center gap-2 text-left text-sm disabled:cursor-not-allowed disabled:opacity-60"
        >
          <ChevronRightIcon
            className={`size-4 shrink-0 text-muted-foreground transition-transform ${open && usable ? "rotate-90" : ""}`}
          />
          <span className="truncate font-medium">{accountName(account)}</span>
          {scope === "super" && account.merchant_name && (
            <span className="truncate text-xs text-muted-foreground">
              {account.merchant_name}
            </span>
          )}
          {!account.connected ? (
            <Badge variant="outline">未登录</Badge>
          ) : !account.is_enabled ? (
            <Badge variant="outline">已停用</Badge>
          ) : null}
          {bindings.length > 0 && (
            <Badge variant="secondary">
              本商品已绑 {bindings.length} 个规格
            </Badge>
          )}
          {picked && (
            <Badge className="max-w-[220px] truncate">
              已选：{picked.item.name || `商品 ${picked.item.item_id}`}
            </Badge>
          )}
        </button>
        {account.connected && (
          <AccountHealth account={account} compact api={api} />
        )}
      </div>
      {open && usable && (
        <div className="flex flex-col gap-3 border-t bg-muted/20 px-3 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="inline-flex rounded-lg bg-muted p-1" role="tablist">
              {(["shop", "workshop"] as const).map((v) => (
                <button
                  key={v}
                  type="button"
                  role="tab"
                  aria-selected={source === v}
                  onClick={() => setSource(v)}
                  className={`rounded-md px-4 py-1 text-sm transition-colors ${
                    source === v
                      ? "bg-background font-medium text-foreground shadow-sm"
                      : "text-muted-foreground hover:text-foreground"
                  }`}
                >
                  {sourceName(v)}
                </button>
              ))}
            </div>
            <span className="mx-1 h-5 w-px bg-border" />
            {FIND_MODES.map(([m, label]) => (
              <Button
                key={m}
                type="button"
                size="sm"
                variant={mode === m ? "secondary" : "ghost"}
                onClick={() => setMode(m)}
              >
                {label}
              </Button>
            ))}
          </div>
          {sourceDown && (
            <p role="alert" className="text-sm text-destructive">
              这家店铺的{sourceName(source)}
              接口上次检测不可用，商品列表可能读不出来；
              可以先点「检测」重试，或改用「按订单号反查」「手动填写ID」。
            </p>
          )}
          {mode === "catalog" && (
            <WorkshopItemPicker
              key={`${account.id}:${source}`}
              accountID={account.id}
              source={source}
              selectedItemID={pickedHere?.item.item_id}
              boundSkuIDs={boundHere}
              api={api}
              onSelect={(it) => onPick(source, fromSummary(it), [])}
            />
          )}
          {mode === "order" && (
            <OrderLookup
              accountID={account.id}
              onPick={(id, name, fallback) =>
                onPick(source, { item_id: id, name }, fallback)
              }
            />
          )}
          {mode === "manual" && (
            <ManualEntry
              itemID={pickedHere?.item.item_id ?? ""}
              onPick={(id) => onPick(source, { item_id: id }, [])}
              onAddSku={(sku) => {
                if (!pickedHere) return
                if (pickedHere.extra.some((x) => x.sku_id === sku.sku_id))
                  return
                onPick(source, pickedHere.item, [...pickedHere.extra, sku])
              }}
            />
          )}
        </div>
      )}
    </div>
  )
}

function OrderLookup({
  accountID,
  onPick,
}: {
  accountID: number
  onPick: (itemID: string, name: string, fallback: ExternalSku[]) => void
}) {
  const { api } = useBindApi()
  const [orderID, setOrderID] = React.useState("")
  const lookup = useMutation({
    mutationFn: () => api.orderLines(accountID, orderID.trim()),
    onError: (e: Error) => toast.error(e.message),
  })
  // 同一订单可能含多个商品，按商品分组；每组的规格作为详情取不到时的兜底。
  const groups = new Map<string, WorkshopOrderLine[]>()
  for (const l of lookup.data ?? [])
    groups.set(l.item_id, [...(groups.get(l.item_id) ?? []), l])

  return (
    <div className="flex flex-col gap-3">
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (orderID.trim()) lookup.mutate()
        }}
      >
        <Input
          className="max-w-[260px]"
          value={orderID}
          inputMode="numeric"
          placeholder="该商品在这家店的任一B站订单号"
          onChange={(e) => setOrderID(e.target.value.trim())}
        />
        <Button type="submit" size="sm" disabled={!orderID || lookup.isPending}>
          {lookup.isPending ? "查询中…" : "反查"}
        </Button>
      </form>
      <p className="text-xs text-muted-foreground">
        订单状态不限（未收货、已退款都可以），只用来读出商品ID与规格ID。
      </p>
      {[...groups.entries()].map(([item, rows]) => (
        <div
          key={item}
          className="flex flex-wrap items-center justify-between gap-3 rounded-lg border p-3 text-sm"
        >
          <div className="min-w-0">
            <p className="font-medium">{rows[0].name || `商品 ${item}`}</p>
            <p className="text-muted-foreground tabular-nums">
              商品 {item} ·{" "}
              {rows
                .map((r) =>
                  r.resolved
                    ? `${r.label || "规格"} ${r.sku_id}`
                    : `${r.label || "规格"}（未定位到规格ID）`
                )
                .join("；")}
            </p>
          </div>
          <Button
            type="button"
            size="sm"
            onClick={() =>
              onPick(
                item,
                rows[0].name,
                rows
                  .filter((r) => r.resolved)
                  .map((r) => ({
                    sku_id: r.sku_id,
                    label: r.label || `规格 ${r.sku_id}`,
                  }))
              )
            }
          >
            选这个商品
          </Button>
        </div>
      ))}
    </div>
  )
}

const workshopIDRe = /^[1-9][0-9]{0,24}$/

function ManualEntry({
  itemID,
  onPick,
  onAddSku,
}: {
  itemID: string
  onPick: (itemID: string) => void
  onAddSku: (sku: ExternalSku) => void
}) {
  const [item, setItem] = React.useState(itemID)
  const [sku, setSku] = React.useState("")
  const [label, setLabel] = React.useState("")
  return (
    <div className="flex flex-col gap-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <Input
          className="max-w-[220px]"
          value={item}
          inputMode="numeric"
          placeholder="B站商品ID（itemsId）"
          onChange={(e) => setItem(e.target.value.trim())}
        />
        <Button
          type="button"
          size="sm"
          disabled={!workshopIDRe.test(item)}
          onClick={() => onPick(item)}
        >
          加载规格
        </Button>
      </div>
      {itemID && (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-muted-foreground">
            读不到规格列表时，手动补一个：
          </span>
          <Input
            className="max-w-[200px]"
            value={sku}
            inputMode="numeric"
            placeholder="B站规格ID（skuId）"
            onChange={(e) => setSku(e.target.value.trim())}
          />
          <Input
            className="max-w-[180px]"
            value={label}
            maxLength={100}
            placeholder="规格名（可选）"
            onChange={(e) => setLabel(e.target.value)}
          />
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={!workshopIDRe.test(sku)}
            onClick={() => {
              onAddSku({ sku_id: sku, label: label.trim() || `规格 ${sku}` })
              setSku("")
              setLabel("")
            }}
          >
            添加规格
          </Button>
        </div>
      )}
    </div>
  )
}

/** 把「颜色：黑色 / 尺码：L」拆成取值集合，用于B站规格与商城规格的自动对照。 */
function specKey(label: string) {
  return label
    .split(/\s*\/\s*/)
    .map((p) => (p.includes("：") ? p.split("：").slice(1).join("：") : p))
    .map((v) => v.trim().toLowerCase())
    .filter(Boolean)
    .sort()
    .join("|")
}

/** 取值集合是否互相包含（「开售首发：包月」也能对上商城的「包月」）。 */
function specLoose(a: string, b: string) {
  if (!a || !b) return false
  const x = a.split("|")
  const y = b.split("|")
  return x.every((v) => y.includes(v)) || y.every((v) => x.includes(v))
}

function SkuMapping({
  accountID,
  accountLabel,
  source,
  item,
  extra,
  mallSkus,
  bindings,
  onDone,
}: {
  accountID: number
  accountLabel?: string
  source: WorkshopSource
  item: PickedItem
  extra: ExternalSku[]
  mallSkus: MallSkuOption[]
  bindings: WorkshopProductBinding[]
  onDone: () => void
}) {
  const { api } = useBindApi()
  const itemID = item.item_id
  const mine = React.useMemo(
    () =>
      bindings.filter(
        (b) => b.account_id === accountID && b.item_id === itemID
      ),
    [bindings, accountID, itemID]
  )
  // 列表项已带规格（小店）时不再查详情；否则按来源查，小店带上已绑定的规格ID便于精确定位。
  const preset = item.skus && item.skus.length > 0 ? item.skus : null
  const detail = useQuery({
    queryKey: [...api.key, "account-item", accountID, source, itemID],
    queryFn: () =>
      api.accountItem(accountID, itemID, {
        source,
        sku_ids: mine.map((b) => b.external_sku_id),
      }),
    enabled: !preset,
    retry: false,
  })
  const itemName = item.name || detail.data?.name || mine[0]?.item_name || ""
  const cover =
    item.cover || detail.data?.cover || mine.find((b) => b.image)?.image

  // 列表 / 详情可读时以它为准；读不到（只在小店上架、或接口不可用）时用订单反查 / 手动补的规格，
  // 再加上已有绑定里出现过的规格，保证能改、能解除。
  const rows: ExternalSku[] = React.useMemo(() => {
    if (preset) return preset
    if (detail.data)
      return detail.data.skus.map((s) => ({
        sku_id: s.sku_id,
        label: s.label,
        short: workshopSkuShortLabel(s),
        image: s.image,
        price: s.price,
        discount_price: s.discount_price,
        stock: s.stock,
        sold_count: s.sold_count,
        on_sale: s.on_sale,
      }))
    const list = [...extra]
    for (const b of mine) {
      if (!list.some((x) => x.sku_id === b.external_sku_id))
        list.push({
          sku_id: b.external_sku_id,
          label: bindingSpec(b),
          image: b.image || undefined,
          price: b.price || undefined,
        })
    }
    return list
  }, [preset, detail.data, extra, mine])
  const live = !!preset || !!detail.data

  const existing = React.useMemo(() => {
    const m = new Map<string, number>()
    for (const b of mine) m.set(b.external_sku_id, b.sku_id)
    return m
  }, [mine])

  // 初值：已有绑定 > 双方都只有一个规格时直接对上 > 规格名精确匹配 > 规格名包含匹配（唯一时）> 不绑定。
  // 不把多个B站规格自动塞给唯一的商城规格：体验款（如 ¥0.01 一天体验）不该默认能兑换正式商品。
  const initial = React.useMemo(() => {
    const picked: Record<string, string> = {}
    const auto: Record<string, boolean> = {}
    for (const r of rows) {
      const bound = existing.get(r.sku_id)
      let value = "0"
      if (bound) value = String(bound)
      else if (rows.length === 1 && mallSkus.length === 1)
        value = String(mallSkus[0].id)
      else {
        const key = specKey(r.label)
        let hits = mallSkus.filter((m) => key && specKey(m.label) === key)
        if (hits.length === 0)
          hits = mallSkus.filter((m) => specLoose(key, specKey(m.label)))
        if (hits.length === 1) value = String(hits[0].id)
      }
      picked[r.sku_id] = value
      auto[r.sku_id] = !bound && value !== "0"
    }
    return { picked, auto }
  }, [rows, existing, mallSkus])

  const [picked, setPicked] = React.useState(initial.picked)
  const [touched, setTouched] = React.useState<Record<string, boolean>>({})
  React.useEffect(() => {
    setPicked(initial.picked)
    setTouched({})
  }, [initial])

  const save = useMutation({
    mutationFn: () =>
      api.bindItem({
        account_id: accountID,
        source,
        item_id: itemID,
        item_name: itemName || undefined,
        rows: rows.map((r) => ({
          external_sku_id: r.sku_id,
          sku_id: Number(picked[r.sku_id] ?? 0),
          label: r.label,
          spec_label: r.label,
          image: r.image,
          price: r.price,
        })),
      }),
    onSuccess: (res) => {
      onDone()
      toast.success(`已保存，${res.bound} 个规格已绑定`)
    },
    onError: (e: Error) =>
      toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  const setAll = (v: string) => {
    setPicked(Object.fromEntries(rows.map((r) => [r.sku_id, v])))
    setTouched(Object.fromEntries(rows.map((r) => [r.sku_id, true])))
  }
  // 多个B站规格对应同一个商城规格是允许的（兑换时数量合并），这里只提示一下。
  const shared = new Map<string, number>()
  for (const r of rows) {
    const v = picked[r.sku_id] ?? "0"
    if (v !== "0") shared.set(v, (shared.get(v) ?? 0) + 1)
  }
  const sharedNames = [...shared.entries()]
    .filter(([, n]) => n > 1)
    .map(([id]) => mallSkus.find((m) => String(m.id) === id)?.label ?? id)
  const changed = rows.some(
    (r) => (picked[r.sku_id] ?? "0") !== String(existing.get(r.sku_id) ?? 0)
  )
  const boundCount = rows.filter(
    (r) => (picked[r.sku_id] ?? "0") !== "0"
  ).length

  return (
    <section className="flex flex-col gap-3">
      <h3 className="text-sm font-medium">2. 给每个B站规格选对应的商城规格</h3>
      <div className="flex flex-wrap items-center gap-3 rounded-lg bg-muted/50 p-3 text-sm">
        {cover ? (
          <img
            src={cover}
            alt=""
            width={48}
            height={48}
            loading="lazy"
            className="size-12 shrink-0 rounded-md object-cover"
          />
        ) : (
          <div className="size-12 shrink-0 rounded-md bg-muted" />
        )}
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-2">
            <span className="truncate font-medium">
              {itemName || `B站商品 ${itemID}`}
            </span>
            <Badge variant="outline">{sourceName(source)}</Badge>
            {item.status_text && (
              <Badge variant="secondary">{item.status_text}</Badge>
            )}
          </p>
          <p className="text-xs text-muted-foreground tabular-nums">
            {accountLabel ? `${accountLabel} · ` : ""}商品 {itemID} ·{" "}
            {rows.length} 个规格 · 已对应 {boundCount} 个
          </p>
        </div>
        {rows.length > 1 && mallSkus.length > 0 && (
          <Select value="" onValueChange={setAll}>
            <SelectTrigger aria-label="全部规格设为" className="h-9 w-[180px]">
              <SelectValue placeholder="全部设为…" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="0">全部不绑定</SelectItem>
              {mallSkus.map((m) => (
                <SelectItem key={m.id} value={String(m.id)}>
                  {m.label}（{m.code}）
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
      {!preset && detail.isPending ? (
        <p className="text-sm text-muted-foreground">正在读取商品规格…</p>
      ) : !live && detail.error ? (
        <p className="text-sm text-muted-foreground">
          读不到该商品的规格列表（{detail.error.message}）。
          {rows.length === 0
            ? "请用「按订单号反查」或「手动填写ID」补充规格。"
            : "下面是订单反查 / 手动填写 / 已有绑定里的规格。"}
        </p>
      ) : null}
      {mallSkus.length === 0 && (
        <p className="text-sm text-destructive">
          该商城商品还没有任何规格（SKU），请先在商品编辑页生成规格。
        </p>
      )}
      {rows.length > 0 && (
        <div className="flex flex-col gap-2">
          {rows.map((r) => {
            const value = picked[r.sku_id] ?? "0"
            return (
              <div
                key={r.sku_id}
                className={`flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm ${
                  value === "0" ? "" : "border-primary/30"
                }`}
              >
                {r.image ? (
                  <img
                    src={r.image}
                    alt=""
                    width={40}
                    height={40}
                    loading="lazy"
                    className="size-10 shrink-0 rounded-md object-cover"
                  />
                ) : null}
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2">
                    <span className="font-medium" title={r.label}>
                      {r.short || r.label}
                    </span>
                    {r.short && r.short !== r.label && (
                      <span className="truncate text-xs text-muted-foreground">
                        {r.label}
                      </span>
                    )}
                    {r.on_sale === false && (
                      <Badge variant="outline">不可售</Badge>
                    )}
                    {existing.has(r.sku_id) && (
                      <Badge variant="secondary">已绑定</Badge>
                    )}
                    {initial.auto[r.sku_id] &&
                      !touched[r.sku_id] &&
                      value !== "0" && (
                        <Badge variant="outline">自动匹配</Badge>
                      )}
                  </p>
                  <p className="text-xs text-muted-foreground tabular-nums">
                    规格 {r.sku_id}
                    {r.price !== undefined &&
                      ` · ${workshopPriceText(r.price, r.discount_price ?? 0)}`}
                    {r.stock !== undefined && ` · 库存 ${r.stock}`}
                    {r.sold_count ? ` · 已售 ${r.sold_count}` : ""}
                  </p>
                </div>
                <span className="text-muted-foreground">→</span>
                <Select
                  value={value}
                  onValueChange={(v) => {
                    setPicked((m) => ({ ...m, [r.sku_id]: v }))
                    setTouched((m) => ({ ...m, [r.sku_id]: true }))
                  }}
                >
                  <SelectTrigger
                    aria-label={`${r.label} 对应的商城规格`}
                    className="h-10 w-full sm:w-[280px]"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="0">不绑定</SelectItem>
                    {mallSkus.map((m) => (
                      <SelectItem key={m.id} value={String(m.id)}>
                        {m.label}（{m.code}）
                        {m.status !== "active" ? " · 未上架" : ""}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )
          })}
          {sharedNames.length > 0 && (
            <p className="text-xs text-muted-foreground">
              多个B站规格对应了同一个商城规格（{sharedNames.join("、")}
              ）：允许， 一张订单里同时买了这几个规格时，兑换数量合并计算。
            </p>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <Button
              type="button"
              disabled={save.isPending || !changed}
              onClick={() => save.mutate()}
            >
              {save.isPending ? "保存中…" : "保存绑定"}
            </Button>
            <span className="text-xs text-muted-foreground">
              选「不绑定」会解除该规格在这家店铺的旧绑定。用户兑换时，订单里的规格决定兑换哪个商城规格。
            </span>
          </div>
        </div>
      )}
    </section>
  )
}
