import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Trash2Icon } from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Checkbox } from "~/components/ui/checkbox"
import { Input } from "~/components/ui/input"
import { useConfirm } from "~/components/confirm-dialog"
import { useAuth } from "~/lib/auth-context"
import { ProductBindEditor } from "~/components/bili-workshop/product-bind-editor"
import { MallProductBrowser } from "~/components/bili-workshop/mall-product-browser"
import { AccountHealth } from "~/components/bili-workshop/account-health"
import { workshopApi, type WorkshopAccountRow } from "~/lib/api/bili-workshop"
import type { Product } from "~/lib/api/mall"

/**
 * B站店铺与跨店绑定（超管）。
 *
 * 用于「同一个商品由多个商家分别在各自的B站工坊/小店代售」：
 * 超管把商品的每个规格挂到多家店铺上，用户拿任意一家的订单号都能兑换。
 * 商家自己看不到别家的店铺，也改不了绑定。
 */
export default function WorkshopShopsPage() {
  const { isSuperAdmin, loading } = useAuth()
  if (loading) return null
  if (!isSuperAdmin) {
    return (
      <div className="p-6">
        <Card className="p-6 text-sm text-muted-foreground" role="alert">
          仅超级管理员可以管理B站店铺与跨店绑定。
        </Card>
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-6 p-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight text-balance">
          B站店铺与跨店绑定
        </h1>
        <p className="mt-1 text-sm text-pretty text-muted-foreground">
          同一个商品可以由多个商家在各自的B站工坊/小店代售。在这里把商品规格挂到多家店铺，
          用户拿任意一家的订单号都能兑换；兑换时系统会并发查询所有已绑定店铺，并记录订单来自哪一家。
        </p>
      </header>
      <AccountPool />
      <RefundWatch />
      <ProductBindings />
    </div>
  )
}

/** 退款巡检：后台每小时自动跑；这里可以手动立即跑一轮。 */
function RefundWatch() {
  const qc = useQueryClient()
  const sweep = useMutation({
    mutationFn: () => workshopApi.adminRefundSweep(),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ["bili-workshop", "redemptions"] })
      toast.success(
        r.revoked > 0
          ? `检查 ${r.checked} 笔，撤销 ${r.revoked} 笔已退款订单的授权`
          : `检查 ${r.checked} 笔，没有发现退款${r.skipped ? `（${r.skipped} 笔暂时查不了，稍后自动重试）` : ""}`
      )
    },
    onError: (e: Error) => toast.error(e.message),
  })
  return (
    <Card className="flex-row flex-wrap items-center justify-between gap-4 p-6">
      <div className="min-w-0 flex-1">
        <h2 className="text-lg font-semibold">退款自动撤销</h2>
        <p className="mt-1 text-sm text-pretty text-muted-foreground">
          系统每小时回查仍在有效期内的兑换（兑换后 180
          天内、授权未过期，每笔至少间隔 12 小时查一次）。
          B站订单一旦出现退款，自动关闭对应的商城订单并撤销授权，兑换记录上会标出「已退款
          · 授权已撤销」。
          只在明确查到退款时才撤销；误撤销时把商城订单状态改回「已完成」即可恢复。
        </p>
      </div>
      <Button
        variant="outline"
        disabled={sweep.isPending}
        onClick={() => sweep.mutate()}
      >
        {sweep.isPending ? "检查中…" : "立即检查"}
      </Button>
    </Card>
  )
}

function AccountPool() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const accounts = useQuery({
    queryKey: ["bili-workshop", "admin", "accounts"],
    queryFn: () => workshopApi.adminAccounts(),
    retry: false,
  })
  const refresh = () =>
    qc.invalidateQueries({ queryKey: ["bili-workshop", "admin"] })

  const update = useMutation({
    mutationFn: (v: { id: number; label?: string; is_enabled?: boolean }) =>
      workshopApi.adminUpdateAccount(v.id, {
        label: v.label,
        is_enabled: v.is_enabled,
      }),
    onSuccess: () => {
      refresh()
      toast.success("已保存")
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const remove = useMutation({
    mutationFn: (id: number) => workshopApi.adminDeleteAccount(id),
    onSuccess: () => {
      refresh()
      toast.success("店铺已删除")
    },
    onError: (e: Error) => toast.error(e.message),
  })

  return (
    <Card className="gap-4 p-6">
      <div>
        <h2 className="text-lg font-semibold">B站店铺账号</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          账号仍归属于各自的商家，在「店铺设置」页扫码或粘贴 Cookie
          登录后出现在这里。停用后该店铺不再参与兑换查单。
          「检测」会分别验证工坊与小店两套后台的接口；小店不可用时请让商家用小店商家账号重新扫码登录（已有绑定不受影响）。
        </p>
      </div>
      {accounts.isPending ? (
        <p className="text-sm text-muted-foreground">正在读取…</p>
      ) : accounts.error ? (
        <p role="alert" className="text-sm text-destructive">
          {accounts.error.message}
        </p>
      ) : accounts.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          还没有任何B站店铺账号。请让各商家在「店铺设置」页完成扫码或 Cookie
          登录。
        </p>
      ) : (
        <div className="flex flex-col gap-2">
          {accounts.data.map((a) => (
            <AccountRow
              key={a.id}
              account={a}
              busy={update.isPending || remove.isPending}
              onSave={(label) => update.mutate({ id: a.id, label })}
              onToggle={(v) => update.mutate({ id: a.id, is_enabled: v })}
              onDelete={async () => {
                const ok = await ask({
                  title: `删除店铺「${a.label || a.shop_name || a.shop_id}」？`,
                  description:
                    a.binding_count > 0
                      ? `该店铺还有 ${a.binding_count} 条绑定，需要先解除。`
                      : "删除后该店铺不再参与兑换；历史兑换记录保留。",
                  tone: "destructive",
                })
                if (ok) remove.mutate(a.id)
              }}
            />
          ))}
        </div>
      )}
    </Card>
  )
}

function AccountRow({
  account,
  busy,
  onSave,
  onToggle,
  onDelete,
}: {
  account: WorkshopAccountRow
  busy: boolean
  onSave: (label: string) => void
  onToggle: (v: boolean) => void
  onDelete: () => void
}) {
  const [label, setLabel] = React.useState(account.label)
  React.useEffect(() => setLabel(account.label), [account.label])
  const dirty = label.trim() !== account.label

  return (
    <div className="flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm">
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2">
          <span className="font-medium">
            {account.shop_name || `店铺 ${account.shop_id}`}
          </span>
          <Badge variant="outline">{account.merchant_name || "未知商家"}</Badge>
          {account.connected ? (
            <Badge variant="secondary">已连接</Badge>
          ) : (
            <Badge variant="outline">未登录</Badge>
          )}
          {!account.is_enabled && <Badge variant="outline">已停用</Badge>}
        </p>
        <p className="mt-0.5 text-muted-foreground tabular-nums">
          店铺 {account.shop_id}
          {account.shop_merchant_id &&
          account.shop_merchant_id !== account.shop_id
            ? ` · 小店 ${account.shop_merchant_id}`
            : ""}
          {account.mall_shop_id && account.mall_shop_id !== account.shop_id
            ? ` · 工坊 ${account.mall_shop_id}`
            : ""}
          {account.bili_uid ? ` · UID ${account.bili_uid}` : ""} ·{" "}
          {account.binding_count} 条绑定
        </p>
        <div className="mt-1.5">
          <AccountHealth account={account} />
        </div>
      </div>
      <Input
        className="max-w-[180px]"
        value={label}
        maxLength={200}
        placeholder="备注名（便于区分）"
        onChange={(e) => setLabel(e.target.value)}
      />
      <Button
        variant="outline"
        size="sm"
        disabled={!dirty || busy}
        onClick={() => onSave(label.trim())}
      >
        保存备注
      </Button>
      <label className="flex items-center gap-2">
        <Checkbox
          checked={account.is_enabled}
          disabled={busy}
          onCheckedChange={(v) => onToggle(v === true)}
        />
        启用
      </label>
      <Button variant="ghost" size="icon-sm" disabled={busy} onClick={onDelete}>
        <Trash2Icon />
      </Button>
    </div>
  )
}

function ProductBindings() {
  // 选中的商城商品；选好后收起浏览列表，只留一行摘要（可以随时更换）。
  const [selected, setSelected] = React.useState<{
    product: Product
    merchant: string
  } | null>(null)
  const [browsing, setBrowsing] = React.useState(true)

  return (
    <Card className="gap-4 p-6">
      <div>
        <h2 className="text-lg font-semibold">商品的跨店绑定</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          展开商城店铺选商品 →
          展开B站店铺选小店或工坊，在它的全部商品里选择或搜索 →
          给每个B站规格选对应的商城规格 →
          保存。同一个商城规格可以绑定多家店铺、多个B站规格（如首发款与常规款）；
          一个B站规格只对应一个商城规格，用户拿订单兑换时，按订单里买的B站规格兑换对应的商城规格。
        </p>
      </div>

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-medium">选择商城商品</h3>
          {selected && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => setBrowsing((v) => !v)}
            >
              {browsing ? "收起商品列表" : "更换商品"}
            </Button>
          )}
        </div>
        {selected && !browsing && (
          <div className="flex items-center gap-3 rounded-lg border border-primary/40 bg-accent/40 p-3 text-sm">
            {selected.product.cover_url ? (
              <img
                src={selected.product.cover_url}
                alt=""
                width={44}
                height={44}
                className="size-11 shrink-0 rounded-md object-cover"
              />
            ) : (
              <div className="size-11 shrink-0 rounded-md bg-muted" />
            )}
            <div className="min-w-0 flex-1">
              <p className="truncate font-medium">{selected.product.name}</p>
              <p className="truncate text-xs text-muted-foreground">
                {selected.merchant} · {selected.product.code}
              </p>
            </div>
          </div>
        )}
        {browsing && (
          <MallProductBrowser
            selectedID={selected?.product.id ?? 0}
            onSelect={(product, merchant) => {
              setSelected({ product, merchant })
              setBrowsing(false)
            }}
          />
        )}
      </section>

      {selected && (
        <ProductBindEditor
          key={selected.product.id}
          productID={selected.product.id}
        />
      )}
    </Card>
  )
}
