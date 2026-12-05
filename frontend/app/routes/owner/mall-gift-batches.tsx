import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "react-router"
import { GiftIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import {
  Panel,
  PanelContent,
  PanelDescription,
  PanelFooter,
  PanelHeader,
  PanelTitle,
} from "~/components/right-panel/right-panel"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Checkbox } from "~/components/ui/checkbox"
import { giftBatchApi, type GiftBatchTaskRow } from "~/lib/api/gift-batch"
import { queryKeys } from "~/lib/query-keys"
import { fromLocalInput } from "~/lib/gift-batch-helpers"
import { useShop } from "~/lib/shop-context"

const PAGE_SIZE = 20

export default function MallGiftBatchesPage() {
  const [page, setPage] = React.useState(1)
  const [status, setStatus] = React.useState("all")
  const [creating, setCreating] = React.useState(false)
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)
  const { currentMerchantId } = useShop()

  const listQuery = useQuery({
    queryKey: queryKeys.giftBatches.list({ page, status, merchant_id: currentMerchantId }),
    queryFn: () =>
      giftBatchApi.listTasks({
        page,
        size: PAGE_SIZE,
        status: status === "all" ? undefined : status,
        merchant_id: currentMerchantId ?? undefined,
      }),
    enabled: !!currentMerchantId,
    placeholderData: (prev) => prev,
  })

  const total = listQuery.data?.total ?? 0
  const items = listQuery.data?.items
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-balance">
            <GiftIcon className="size-6 text-muted-foreground" />
            礼物派单
          </h1>
          <p className="text-pretty text-sm text-muted-foreground">
            批量为指定用户派发虚拟 / 实体礼物。导入名单 → 分配商品 → 发布。
            <span className="tabular-nums">
              {listQuery.isPending ? " 加载中…" : ` 共 ${total} 个任务`}
            </span>
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" onClick={() => setCreating(true)}>
            <PlusIcon /> 新建派单任务
          </Button>
          <div ref={setHeaderSlot} />
        </div>
      </header>

      <OwnerDataGrid<GiftBatchTaskRow>
        headerSlot={headerSlot}
        data={items}
        loading={listQuery.isPending}
        rowId={(t) => t.id}
        emptyText="暂无派单任务，点击右上角新建"
        rowHeight={52}
        tab={status}
        onTabChange={(v) => {
          setStatus(v)
          setPage(1)
        }}
        tabs={[
          { value: "all", label: "全部" },
          { value: "draft", label: "草稿" },
          { value: "published", label: "已发布" },
        ]}
        columns={[
          {
            id: "name",
            header: "任务名称",
            width: 280,
            cell: (t) => (
              <Link
                to={`/owner/mall/gift-batches/${t.id}`}
                className="flex flex-col leading-tight transition-colors hover:text-primary"
              >
                <span className="font-medium">{t.name}</span>
                {t.note ? (
                  <span className="line-clamp-1 text-[11px] text-muted-foreground">
                    {t.note}
                  </span>
                ) : null}
              </Link>
            ),
          },
          {
            id: "status",
            header: "状态",
            width: 100,
            cell: (t) => <StatusBadge status={t.status} />,
          },
          {
            id: "recipients",
            header: "收件人",
            width: 90,
            cell: (t) => (
              <span className="tabular-nums">{t.recipient_count}</span>
            ),
          },
          {
            id: "orders",
            header: "已生成订单",
            width: 110,
            cell: (t) => (
              <span className="tabular-nums">{t.order_count}</span>
            ),
          },
          {
            id: "addr",
            header: "改址",
            width: 120,
            cell: (t) =>
              t.allow_address_change ? (
                <span className="text-xs text-emerald-600 dark:text-emerald-400">
                  {t.address_change_deadline
                    ? `允许 · ${new Date(
                        t.address_change_deadline,
                      ).toLocaleDateString()}前`
                    : "允许"}
                </span>
              ) : (
                <span className="text-xs text-muted-foreground">不允许</span>
              ),
          },
          {
            id: "created",
            header: "创建时间",
            cell: (t) => (
              <span className="text-muted-foreground tabular-nums">
                {new Date(t.created_at).toLocaleString()}
              </span>
            ),
          },
          {
            id: "actions",
            header: "",
            width: 90,
            pin: "end",
            cell: (t) => (
              <Button size="sm" variant="ghost" asChild>
                <Link to={`/owner/mall/gift-batches/${t.id}`}>管理</Link>
              </Button>
            ),
          },
        ]}
        footer={
          totalPages > 1 ? (
            <>
              <span className="text-muted-foreground tabular-nums">
                第 {page} / {totalPages} 页
              </span>
              <div className="flex items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  disabled={page <= 1}
                  onClick={() => setPage((p) => p - 1)}
                >
                  上一页
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={page >= totalPages}
                  onClick={() => setPage((p) => p + 1)}
                >
                  下一页
                </Button>
              </div>
            </>
          ) : null
        }
      />

      <CreateTaskSheet open={creating} onOpenChange={setCreating} />
    </div>
  )
}

export function StatusBadge({ status }: { status: "draft" | "published" }) {
  return status === "published" ? (
    <Badge className="border-emerald-500/30 bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300">
      已发布
    </Badge>
  ) : (
    <Badge variant="secondary">草稿</Badge>
  )
}

function CreateTaskSheet({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
}) {
  const qc = useQueryClient()
  const [name, setName] = React.useState("")
  const [note, setNote] = React.useState("")
  const [allowAddr, setAllowAddr] = React.useState(true)
  const [deadline, setDeadline] = React.useState("")

  React.useEffect(() => {
    if (open) {
      setName("")
      setNote("")
      setAllowAddr(true)
      setDeadline("")
    }
  }, [open])

  const shopId = useShop().currentMerchantId

  const mut = useMutation({
    mutationFn: () => {
      if (!shopId) {
        throw new Error("请先选择店铺")
      }
      return giftBatchApi.createTask({
        name: name.trim(),
        note: note.trim(),
        merchant_id: shopId,
        allow_address_change: allowAddr,
        address_change_deadline: deadline ? fromLocalInput(deadline) : null,
      })
    },
    onSuccess: () => {
      toast.success("派单任务已创建")
      qc.invalidateQueries({ queryKey: queryKeys.giftBatches.all })
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "创建失败"),
  })

  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="w-full ">
        <PanelHeader>
          <PanelTitle>新建派单任务</PanelTitle>
          <PanelDescription>
            创建后进入任务详情导入名单、分配商品，最后发布。
          </PanelDescription>
        </PanelHeader>
        <form
          className="flex min-h-0 flex-1 flex-col"
          onSubmit={(e) => {
            e.preventDefault()
            if (!name.trim()) {
              toast.error("请填写任务名称")
              return
            }
            mut.mutate()
          }}
        >
          <div className="flex-1 overflow-y-auto px-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="gb-name">任务名称</FieldLabel>
                <Input
                  id="gb-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="例如：五月感谢回馈"
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="gb-note">备注</FieldLabel>
                <textarea
                  id="gb-note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  rows={3}
                  placeholder="给运营同事看的说明（可选）"
                  className="w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
                />
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="gb-allow"
                  checked={allowAddr}
                  onCheckedChange={(v) => setAllowAddr(v === true)}
                />
                <FieldLabel htmlFor="gb-allow" className="font-normal">
                  允许用户随时多次修改收货地址
                </FieldLabel>
              </Field>
              <Field>
                <FieldLabel htmlFor="gb-deadline">改址截止时间</FieldLabel>
                <Input
                  id="gb-deadline"
                  type="datetime-local"
                  value={deadline}
                  disabled={!allowAddr}
                  onChange={(e) => setDeadline(e.target.value)}
                />
                <FieldDescription>
                  留空表示不限截止时间；超过该时间后用户无法再改址。
                </FieldDescription>
              </Field>
            </FieldGroup>
          </div>
          <PanelFooter>
            <Button type="submit" disabled={mut.isPending}>
              {mut.isPending ? "创建中…" : "创建任务"}
            </Button>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
            >
              取消
            </Button>
          </PanelFooter>
        </form>
      </PanelContent>
    </Panel>
  )
}
