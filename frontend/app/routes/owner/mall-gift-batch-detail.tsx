import * as React from "react"
import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { Link, useNavigate, useParams } from "react-router"
import {
  ArrowLeftIcon,
  GiftIcon,
  PackagePlusIcon,
  PencilIcon,
  RocketIcon,
  Trash2Icon,
  UploadIcon,
  UserPlusIcon,
  UsersRoundIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Checkbox } from "~/components/ui/checkbox"
import { Skeleton } from "~/components/ui/skeleton"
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import {
  giftBatchApi,
  recipientDisplayName,
  recipientIdLabel,
  type GiftBatchDetail,
  type GiftBatchRecipientDetail,
  type RecipientInput,
} from "~/lib/api/gift-batch"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import { useConfirm } from "~/components/confirm-dialog"
import {
  UserMultiSelect,
  type UserMultiSelectValue,
} from "~/components/owner/user-multi-select"
import {
  currencyApi,
  productApi,
  skuApi,
  specApi,
  type Currency,
  type SkuView,
  type SpecAxis,
} from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { fromLocalInput, toLocalInput } from "~/lib/gift-batch-helpers"
import {
  applyMapping,
  parseRecipientExcel,
  RECIPIENT_FIELDS,
  type ColumnMapping,
  type ParsedRecipientRow,
  type RecipientField,
} from "~/lib/excel-recipient-parser"
import { StatusBadge } from "./mall-gift-batches"

export default function GiftBatchDetailPage() {
  const { id } = useParams()
  const taskID = Number(id)
  const navigate = useNavigate()
  const qc = useQueryClient()

  const [selected, setSelected] = React.useState<Set<number>>(new Set())
  const [editingTask, setEditingTask] = React.useState(false)
  const [importing, setImporting] = React.useState(false)
  const [addingRecipients, setAddingRecipients] = React.useState(false)
  const [addingItems, setAddingItems] = React.useState(false)
  const [editRecipient, setEditRecipient] =
    React.useState<GiftBatchRecipientDetail | null>(null)
  const [confirmPublish, setConfirmPublish] = React.useState(false)

  const detailQuery = useQuery({
    queryKey: queryKeys.giftBatches.detail(taskID),
    queryFn: () => giftBatchApi.getTask(taskID),
    enabled: Number.isFinite(taskID) && taskID > 0,
  })

  const detail = detailQuery.data
  const task = detail?.task
  const recipients = detail?.recipients ?? []
  const isDraft = task?.status === "draft"

  const invalidate = () =>
    qc.invalidateQueries({ queryKey: queryKeys.giftBatches.all })

  const toggle = (rid: number) =>
    setSelected((prev) => {
      const next = new Set(prev)
      next.has(rid) ? next.delete(rid) : next.add(rid)
      return next
    })
  const toggleAll = () =>
    setSelected((prev) =>
      prev.size === recipients.length
        ? new Set()
        : new Set(recipients.map((r) => r.id)),
    )

  const publishMut = useMutation({
    mutationFn: () => giftBatchApi.publish(taskID),
    onSuccess: (rep) => {
      toast.success(`已发布：生成 ${rep.order_count} 个订单`)
      setConfirmPublish(false)
      invalidate()
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "发布失败"),
  })

  if (detailQuery.isPending) {
    return (
      <div className="flex flex-col gap-4 p-6">
        <Skeleton className="h-9 w-64" />
        <Skeleton className="h-32 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    )
  }

  if (detailQuery.isError || !task) {
    return (
      <div className="flex flex-col items-center gap-3 p-12 text-sm text-muted-foreground">
        <p>任务不存在或加载失败</p>
        <Button variant="outline" onClick={() => navigate("/owner/mall/gift-batches")}>
          返回列表
        </Button>
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-6 p-6">
      {/* 顶部 */}
      <div className="flex flex-col gap-3">
        <Link
          to="/owner/mall/gift-batches"
          className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeftIcon className="size-4" /> 返回派单列表
        </Link>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex items-start gap-3">
            <GiftIcon className="mt-0.5 size-6 text-muted-foreground" />
            <div>
              <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight text-balance">
                {task.name}
                <StatusBadge status={task.status} />
              </h1>
              <p className="text-pretty text-sm text-muted-foreground">
                {task.note || "暂无备注"}
              </p>
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="outline" onClick={() => setEditingTask(true)}>
              <PencilIcon /> 编辑任务
            </Button>
            {isDraft && (
              <Button
                size="sm"
                onClick={() => setConfirmPublish(true)}
                disabled={recipients.length === 0}
              >
                <RocketIcon /> 发布
              </Button>
            )}
          </div>
        </div>
      </div>

      {/* 改址策略概览 */}
      <div className="flex flex-wrap gap-x-8 gap-y-2 rounded-xl border bg-muted/30 px-4 py-3 text-sm">
        <Stat label="收件人" value={`${task.recipient_count} 人`} />
        <Stat label="已生成订单" value={`${task.order_count} 个`} />
        <Stat
          label="改址"
          value={task.allow_address_change ? "允许修改" : "不允许修改"}
        />
        <Stat
          label="改址截止"
          value={
            task.address_change_deadline
              ? new Date(task.address_change_deadline).toLocaleString()
              : "不限"
          }
        />
        {task.published_at && (
          <Stat
            label="发布时间"
            value={new Date(task.published_at).toLocaleString()}
          />
        )}
      </div>

      {/* 名单工具条 */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <h2 className="text-lg font-semibold">收件人名单</h2>
          {selected.size > 0 && (
            <Badge variant="secondary" className="tabular-nums">
              已选 {selected.size}
            </Badge>
          )}
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="outline" onClick={() => setImporting(true)}>
            <UploadIcon /> 导入名单
          </Button>
          <Button
            size="sm"
            variant="outline"
            onClick={() => setAddingRecipients(true)}
          >
            <UserPlusIcon /> 添加收件人
          </Button>
          <Button
            size="sm"
            disabled={selected.size === 0}
            onClick={() => setAddingItems(true)}
          >
            <PackagePlusIcon /> 为选中收件人添加商品
          </Button>
        </div>
      </div>

      {/* 名单表格 */}
      {recipients.length === 0 ? (
        <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed py-16 text-sm text-muted-foreground">
          <span
            aria-hidden
            className="grid size-12 place-items-center rounded-full bg-muted/60 text-muted-foreground/70"
          >
            <UsersRoundIcon className="size-6" />
          </span>
          <p className="text-pretty">名单还是空的，先导入一批收件人吧</p>
          <Button size="sm" variant="outline" onClick={() => setImporting(true)}>
            <UploadIcon /> 导入收件人
          </Button>
        </div>
      ) : (
        <div className="overflow-hidden rounded-xl border">
          <table className="w-full text-sm">
            <thead className="bg-muted/50 text-left text-xs text-muted-foreground">
              <tr>
                <th className="w-10 px-3 py-2.5">
                  <Checkbox
                    checked={
                      selected.size === recipients.length &&
                      recipients.length > 0
                    }
                    onCheckedChange={toggleAll}
                    aria-label="全选"
                  />
                </th>
                <th className="px-3 py-2.5 font-medium">用户</th>
                <th className="px-3 py-2.5 font-medium">收货信息</th>
                <th className="px-3 py-2.5 font-medium">派发商品</th>
                <th className="px-3 py-2.5 font-medium">订单</th>
                <th className="w-24 px-3 py-2.5" />
              </tr>
            </thead>
            <tbody>
              {recipients.map((r, idx) => (
                <RecipientRow
                  key={r.id}
                  index={idx}
                  taskID={taskID}
                  recipient={r}
                  isDraft={isDraft}
                  checked={selected.has(r.id)}
                  onToggle={() => toggle(r.id)}
                  onEdit={() => setEditRecipient(r)}
                  onChanged={invalidate}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}

      {/* 弹层 */}
      <EditTaskSheet
        open={editingTask}
        onOpenChange={setEditingTask}
        detail={detail!}
        onSaved={invalidate}
      />
      <ImportRecipientsSheet
        open={importing}
        onOpenChange={setImporting}
        taskID={taskID}
        onImported={invalidate}
      />
      <AddRecipientsSheet
        open={addingRecipients}
        onOpenChange={setAddingRecipients}
        taskID={taskID}
        onAdded={invalidate}
      />
      <AddItemsSheet
        open={addingItems}
        onOpenChange={setAddingItems}
        taskID={taskID}
        merchantID={task.merchant_id}
        recipientIDs={[...selected]}
        onAdded={() => {
          invalidate()
          setSelected(new Set())
        }}
      />
      <EditRecipientSheet
        recipient={editRecipient}
        taskID={taskID}
        onOpenChange={(v) => !v && setEditRecipient(null)}
        onSaved={invalidate}
      />
      <ConfirmPublishSheet
        open={confirmPublish}
        onOpenChange={setConfirmPublish}
        recipientCount={recipients.length}
        pending={publishMut.isPending}
        onConfirm={() => publishMut.mutate()}
      />

      <style>{`
        @keyframes gb-row-in {
          from { opacity: 0; transform: translateY(4px); }
          to { opacity: 1; transform: translateY(0); }
        }
        .gb-row-in {
          animation: gb-row-in 300ms cubic-bezier(0.22, 1, 0.36, 1) both;
        }
        @media (prefers-reduced-motion: reduce) {
          .gb-row-in { animation: none !important; }
        }
      `}</style>
    </div>
  )
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col leading-tight">
      <span className="text-xs text-muted-foreground">{label}</span>
      <span className="font-medium tabular-nums">{value}</span>
    </div>
  )
}

// ===== 名单行 =====

function RecipientRow({
  index,
  taskID,
  recipient,
  isDraft,
  checked,
  onToggle,
  onEdit,
  onChanged,
}: {
  index: number
  taskID: number
  recipient: GiftBatchRecipientDetail
  isDraft: boolean
  checked: boolean
  onToggle: () => void
  onEdit: () => void
  onChanged: () => void
}) {
  const removeRecipientMut = useMutation({
    mutationFn: () => giftBatchApi.removeRecipient(taskID, recipient.id),
    onSuccess: () => {
      toast.success("已移除收件人")
      onChanged()
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "移除失败"),
  })
  const removeItemMut = useMutation({
    mutationFn: (itemID: number) => giftBatchApi.removeItem(taskID, itemID),
    onSuccess: () => {
      toast.success("已移除商品")
      onChanged()
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "移除失败"),
  })

  return (
    <tr
      className="gb-row-in border-t transition-colors hover:bg-muted/30"
      style={{ animationDelay: `${Math.min(index, 12) * 28}ms` }}
    >
      <td className="px-3 py-3 align-top">
        <Checkbox
          checked={checked}
          onCheckedChange={onToggle}
          aria-label={`选择 ${recipientDisplayName(recipient)}`}
        />
      </td>
      <td className="px-3 py-3 align-top">
        <div className="flex items-center gap-2.5">
          <Avatar className="size-8 shrink-0 ring-1 ring-black/10 dark:ring-white/10">
            {recipient.avatar && (
              <AvatarImage src={recipient.avatar} alt={recipient.nickname} />
            )}
            <AvatarFallback className="text-[11px]">
              {recipientDisplayName(recipient).slice(0, 1).toUpperCase()}
            </AvatarFallback>
          </Avatar>
          <div className="flex min-w-0 flex-col leading-tight">
            <span className="truncate font-medium">
              {recipientDisplayName(recipient)}
            </span>
            <span className="text-[11px] text-muted-foreground tabular-nums">
              {recipientIdLabel(recipient)}
            </span>
          </div>
        </div>
      </td>
      <td className="px-3 py-3 align-top">
        {recipient.recipient_name || recipient.address ? (
          <div className="flex max-w-[240px] flex-col leading-tight">
            <span>
              {recipient.recipient_name || "—"}
              {recipient.phone ? (
                <span className="ml-1.5 text-muted-foreground tabular-nums">
                  {recipient.phone}
                </span>
              ) : null}
            </span>
            {recipient.address ? (
              <span className="line-clamp-2 text-[11px] text-muted-foreground">
                {recipient.address}
              </span>
            ) : null}
          </div>
        ) : (
          <span className="text-xs text-muted-foreground">未填</span>
        )}
      </td>
      <td className="px-3 py-3 align-top">
        {recipient.items.length === 0 ? (
          <span className="text-xs text-muted-foreground">未分配</span>
        ) : (
          <div className="flex max-w-[280px] flex-wrap gap-1.5">
            {recipient.items.map((it) => (
              <span
                key={it.id}
                className="group/chip inline-flex items-center gap-1 rounded-md bg-muted py-1 pl-2 pr-1 text-[11px] ring-1 ring-inset ring-foreground/[0.04] transition-colors hover:bg-muted/70"
              >
                <span className="max-w-[140px] truncate">
                  {it.product_name}
                  {it.sku_spec_text ? ` · ${it.sku_spec_text}` : ""}
                </span>
                <span className="tabular-nums text-muted-foreground">
                  ×{it.qty}
                </span>
                <button
                  type="button"
                  aria-label={`移除商品 ${it.product_name}`}
                  className="relative grid size-4 place-items-center rounded-sm text-muted-foreground opacity-50 transition-[opacity,color] duration-150 after:absolute after:-inset-2 hover:text-destructive group-hover/chip:opacity-100 focus-visible:text-destructive focus-visible:opacity-100 focus-visible:outline-none disabled:opacity-30"
                  disabled={removeItemMut.isPending}
                  onClick={() => removeItemMut.mutate(it.id)}
                >
                  <XIcon className="size-3" />
                </button>
              </span>
            ))}
          </div>
        )}
      </td>
      <td className="px-3 py-3 align-top">
        {recipient.order_code ? (
          <Link
            to={`/owner/mall/orders/${recipient.order_code}`}
            className="font-mono text-[11px] tabular-nums text-primary hover:underline"
          >
            {recipient.order_code}
          </Link>
        ) : (
          <span className="text-xs text-muted-foreground">—</span>
        )}
      </td>
      <td className="px-3 py-3 align-top">
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" variant="ghost" onClick={onEdit}>
            编辑
          </Button>
          {isDraft && (
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label="移除收件人"
              disabled={removeRecipientMut.isPending}
              onClick={() => removeRecipientMut.mutate()}
            >
              <Trash2Icon className="size-4 text-muted-foreground" />
            </Button>
          )}
        </div>
      </td>
    </tr>
  )
}

// ===== 编辑任务 =====

function EditTaskSheet({
  open,
  onOpenChange,
  detail,
  onSaved,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  detail: GiftBatchDetail
  onSaved: () => void
}) {
  const task = detail.task
  const [name, setName] = React.useState(task.name)
  const [note, setNote] = React.useState(task.note ?? "")
  const [allowAddr, setAllowAddr] = React.useState(task.allow_address_change)
  const [deadline, setDeadline] = React.useState(
    toLocalInput(task.address_change_deadline),
  )

  React.useEffect(() => {
    if (open) {
      setName(task.name)
      setNote(task.note ?? "")
      setAllowAddr(task.allow_address_change)
      setDeadline(toLocalInput(task.address_change_deadline))
    }
  }, [open, task])

  const mut = useMutation({
    mutationFn: () =>
      giftBatchApi.updateTask(task.id, {
        name: name.trim(),
        note: note.trim(),
        merchant_id: task.merchant_id,
        allow_address_change: allowAddr,
        address_change_deadline: deadline ? fromLocalInput(deadline) : null,
      }),
    onSuccess: () => {
      toast.success("任务已更新")
      onSaved()
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "保存失败"),
  })

  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="w-full ">
        <PanelHeader>
          <PanelTitle>编辑派单任务</PanelTitle>
          <PanelDescription>
            改址策略对该任务下所有礼物订单动态生效。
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
                <FieldLabel htmlFor="et-name">任务名称</FieldLabel>
                <Input
                  id="et-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="et-note">备注</FieldLabel>
                <textarea
                  id="et-note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  rows={3}
                  className="w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
                />
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="et-allow"
                  checked={allowAddr}
                  onCheckedChange={(v) => setAllowAddr(v === true)}
                />
                <FieldLabel htmlFor="et-allow" className="font-normal">
                  允许用户随时多次修改收货地址
                </FieldLabel>
              </Field>
              <Field>
                <FieldLabel htmlFor="et-deadline">改址截止时间</FieldLabel>
                <Input
                  id="et-deadline"
                  type="datetime-local"
                  value={deadline}
                  disabled={!allowAddr}
                  onChange={(e) => setDeadline(e.target.value)}
                />
                <FieldDescription>留空表示不限截止时间。</FieldDescription>
              </Field>
            </FieldGroup>
          </div>
          <PanelFooter>
            <Button type="submit" disabled={mut.isPending}>
              {mut.isPending ? "保存中…" : "保存"}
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

// ===== 导入名单 =====

function ImportRecipientsSheet({
  open,
  onOpenChange,
  taskID,
  onImported,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  taskID: number
  onImported: () => void
}) {
  const [mode, setMode] = React.useState<"manual" | "excel">("manual")
  const [manualText, setManualText] = React.useState("")
  // Excel 解析中间态
  const [columns, setColumns] = React.useState<string[]>([])
  const [rawRows, setRawRows] = React.useState<Record<string, string>[]>([])
  const [mapping, setMapping] = React.useState<ColumnMapping | null>(null)
  const [parseError, setParseError] = React.useState("")

  React.useEffect(() => {
    if (open) {
      setMode("manual")
      setManualText("")
      setColumns([])
      setRawRows([])
      setMapping(null)
      setParseError("")
    }
  }, [open])

  const handleFile = async (file: File) => {
    setParseError("")
    try {
      const res = await parseRecipientExcel(file)
      if (res.rawRows.length === 0) {
        setParseError("文件里没有数据行")
        return
      }
      setColumns(res.columns)
      setRawRows(res.rawRows)
      setMapping(res.mapping)
    } catch (e) {
      setParseError(e instanceof Error ? e.message : "解析失败")
    }
  }

  // 手填：每行 "uid" 或 "uid,昵称"
  const manualRows = React.useMemo(() => {
    return manualText
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean)
      .map((line) => {
        const [uid, nickname] = line.split(/[,，\t]/).map((s) => s.trim())
        return { bili_uid: uid, nickname: nickname || "" }
      })
      .filter((r) => r.bili_uid)
  }, [manualText])

  const excelRows: ParsedRecipientRow[] = React.useMemo(() => {
    if (!mapping) return []
    return applyMapping(rawRows, mapping)
  }, [rawRows, mapping])

  const mut = useMutation({
    mutationFn: () => {
      const rows =
        mode === "manual"
          ? manualRows
          : excelRows.map((r) => ({
              bili_uid: r.bili_uid,
              nickname: r.nickname,
              recipient_name: r.recipient_name,
              phone: r.phone,
              address: r.address,
            }))
      if (rows.length === 0) {
        throw new Error("没有可导入的名单")
      }
      return giftBatchApi.importRecipients(taskID, rows)
    },
    onSuccess: (rep) => {
      toast.success(
        `导入完成：新增 ${rep.imported} 人` +
          (rep.created_users ? `，自动建号 ${rep.created_users}` : "") +
          (rep.skipped ? `，跳过 ${rep.skipped}` : ""),
      )
      if (rep.errors?.length) {
        toast.warning(rep.errors.slice(0, 3).join("；"))
      }
      onImported()
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "导入失败"),
  })

  const canImport =
    mode === "manual" ? manualRows.length > 0 : excelRows.length > 0

  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="w-full ">
        <PanelHeader>
          <PanelTitle>导入收件人名单</PanelTitle>
          <PanelDescription>
            按 B 站 UID 添加收件人；发布（或给已发布的任务加商品）时，系统中找不到的 UID
            会自动建占位号，等其首次登录复用。每次最多导入 500 行。
          </PanelDescription>
        </PanelHeader>
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex-1 overflow-y-auto px-4">
            {/* 模式切换 */}
            <div className="mb-4 inline-flex rounded-lg border bg-muted/40 p-0.5">
              {(
                [
                  { v: "manual", l: "手填 UID" },
                  { v: "excel", l: "上传 Excel" },
                ] as const
              ).map((o) => (
                <button
                  key={o.v}
                  type="button"
                  onClick={() => setMode(o.v)}
                  className={
                    "rounded-md px-3 py-1.5 text-sm font-medium transition-[color,background-color,box-shadow,transform] duration-150 active:scale-[0.97] " +
                    (mode === o.v
                      ? "bg-background shadow-sm"
                      : "text-muted-foreground hover:text-foreground")
                  }
                >
                  {o.l}
                </button>
              ))}
            </div>

            {mode === "manual" ? (
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="im-text">UID 列表</FieldLabel>
                  <textarea
                    id="im-text"
                    value={manualText}
                    onChange={(e) => setManualText(e.target.value)}
                    rows={10}
                    placeholder={"每行一个 UID，可选附昵称：\n1234567\n7654321,小明"}
                    className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 font-mono text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
                  />
                  <FieldDescription>
                    已识别 {manualRows.length} 个有效 UID。
                  </FieldDescription>
                </Field>
              </FieldGroup>
            ) : (
              <div className="flex flex-col gap-4">
                <label className="flex cursor-pointer flex-col items-center gap-2 rounded-xl border border-dashed py-8 text-sm text-muted-foreground transition-colors hover:border-primary/50 hover:bg-muted/30">
                  <UploadIcon className="size-6" />
                  <span>点击选择 Excel / CSV 文件</span>
                  <span className="text-[11px]">
                    支持列：uid、用户昵称、收件人、联系电话、收货地址、数量
                  </span>
                  <input
                    type="file"
                    accept=".xlsx,.xls,.csv"
                    className="hidden"
                    onChange={(e) => {
                      const f = e.target.files?.[0]
                      if (f) handleFile(f)
                      e.target.value = ""
                    }}
                  />
                </label>
                {parseError && (
                  <p className="text-sm text-destructive">{parseError}</p>
                )}
                {mapping && columns.length > 0 && (
                  <>
                    <div className="rounded-lg border p-3">
                      <p className="mb-2 text-sm font-medium">
                        字段映射确认（共 {rawRows.length} 行）
                      </p>
                      <div className="grid gap-2 sm:grid-cols-2">
                        {RECIPIENT_FIELDS.map((f) => (
                          <div
                            key={f.key}
                            className="flex items-center justify-between gap-2"
                          >
                            <span className="text-sm">
                              {f.label}
                              {f.required && (
                                <span className="ml-0.5 text-destructive">
                                  *
                                </span>
                              )}
                            </span>
                            <Select
                              value={mapping[f.key] ?? "__none__"}
                              onValueChange={(v) =>
                                setMapping((m) =>
                                  m
                                    ? {
                                        ...m,
                                        [f.key]:
                                          v === "__none__" ? null : v,
                                      }
                                    : m,
                                )
                              }
                            >
                              <SelectTrigger className="h-8 w-40 text-xs">
                                <SelectValue placeholder="未映射" />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectItem value="__none__">
                                  （不映射）
                                </SelectItem>
                                {columns.map((c) => (
                                  <SelectItem key={c} value={c}>
                                    {c}
                                  </SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          </div>
                        ))}
                      </div>
                    </div>
                    <ExcelPreview rows={excelRows} />
                  </>
                )}
              </div>
            )}
          </div>
          <PanelFooter>
            <Button
              disabled={!canImport || mut.isPending}
              onClick={() => {
                if (mode === "excel" && mapping && !mapping.bili_uid) {
                  toast.error("请先把「UID」映射到一列")
                  return
                }
                mut.mutate()
              }}
            >
              {mut.isPending
                ? "导入中…"
                : `确认导入${
                    canImport
                      ? ` (${mode === "manual" ? manualRows.length : excelRows.length})`
                      : ""
                  }`}
            </Button>
            <Button variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
          </PanelFooter>
        </div>
      </PanelContent>
    </Panel>
  )
}

function ExcelPreview({ rows }: { rows: ParsedRecipientRow[] }) {
  const preview = rows.slice(0, 5)
  return (
    <div className="overflow-hidden rounded-lg border">
      <table className="w-full text-xs">
        <thead className="bg-muted/50 text-left text-muted-foreground">
          <tr>
            {(["UID", "昵称", "收件人", "电话", "地址", "数量"] as const).map(
              (h) => (
                <th key={h} className="px-2 py-1.5 font-medium">
                  {h}
                </th>
              ),
            )}
          </tr>
        </thead>
        <tbody>
          {preview.map((r, i) => (
            <tr key={i} className="border-t">
              <td className="px-2 py-1.5 tabular-nums">{r.bili_uid || "—"}</td>
              <td className="px-2 py-1.5">{r.nickname || "—"}</td>
              <td className="px-2 py-1.5">{r.recipient_name || "—"}</td>
              <td className="px-2 py-1.5 tabular-nums">{r.phone || "—"}</td>
              <td className="max-w-[160px] truncate px-2 py-1.5">
                {r.address || "—"}
              </td>
              <td className="px-2 py-1.5 tabular-nums">{r.qty}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {rows.length > preview.length && (
        <p className="border-t bg-muted/30 px-2 py-1 text-[11px] text-muted-foreground">
          仅预览前 5 行，共 {rows.length} 行
        </p>
      )}
    </div>
  )
}

// ===== 添加商品 =====

type ItemDraft = {
  key: string
  sku_code: string
  qty: number
  label: string
}

// skuSpecLabel 把 SKU 的规格选项 ID 组合翻译成可读名称，如「黑色 · M」。
function skuSpecLabel(
  sku: SkuView,
  axes: SpecAxis[],
  optionLabel: Map<number, Map<number, string>>,
): string {
  const optByAxis = new Map<number, number | null>()
  for (const so of sku.options ?? []) {
    optByAxis.set(so.axis_id, so.option_id ?? null)
  }
  const parts: string[] = []
  for (const a of axes) {
    const oid = optByAxis.get(a.id) ?? null
    if (oid == null) continue
    const label = optionLabel.get(a.id)?.get(oid)
    if (label) parts.push(label)
  }
  return parts.join(" · ")
}

// skuPriceLabel 取 SKU 启用价格里排序最前的一条，格式「￥99 CNY」。
function skuPriceLabel(
  sku: SkuView,
  currencyMap: Map<number, Currency>,
): string {
  const enabled = (sku.prices ?? []).filter((p) => p.is_enabled)
  if (enabled.length === 0) return ""
  const sortKey = (cid: number) => currencyMap.get(cid)?.sort_order ?? 999
  const sorted = [...enabled].sort(
    (a, b) => sortKey(a.currency_id) - sortKey(b.currency_id),
  )
  const p = sorted[0]!
  const c = currencyMap.get(p.currency_id)
  const main = `${c?.symbol ?? ""}${p.price} ${c?.code ?? ""}`.trim()
  return enabled.length > 1 ? `${main} +${enabled.length - 1}` : main
}

// ===== 添加收件人（手填 UID / 从用户列表选取） =====
//
// 两个 Tab 共用同一个 import 接口：
//   - 手填 UID：textarea 一行一条，支持行内 CSV 补充字段
//                "uid,昵称,姓名,电话,地址"  → 后续逗号会被合并到 address 字段，保留地址里的逗号
//   - 用户选取：UserMultiSelect 服务端搜索多选，提交时只传 user_id
//
// 重复检测走后端：首次提交不带 confirm，若 requires_confirm=true 弹 useConfirm 二次确认，
// 用户点继续后带 confirm=true 重发，重复项静默跳过。
function AddRecipientsSheet({
  open,
  onOpenChange,
  taskID,
  onAdded,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  taskID: number
  onAdded: () => void
}) {
  const [tab, setTab] = React.useState<"manual" | "users">("manual")
  const [raw, setRaw] = React.useState("")
  const [picked, setPicked] = React.useState<UserMultiSelectValue[]>([])
  const confirmDialog = useConfirm()

  // 关闭时清空状态：避免下次打开还残留旧选择
  React.useEffect(() => {
    if (!open) {
      setRaw("")
      setPicked([])
      setTab("manual")
    }
  }, [open])

  // 把粘贴的 textarea 解析成 RecipientInput[]。
  // 行内 CSV：第 1 列必须是 UID，2-4 是昵称/姓名/电话；第 5 个逗号起的全部内容当 address
  // （保留地址中的逗号，如 "广州市,天河区"）。
  const manualParsed = React.useMemo<RecipientInput[]>(() => {
    return raw
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean)
      .map((line) => {
        const parts = line.split(",")
        const uid = parts[0]?.trim() ?? ""
        const nickname = parts[1]?.trim() ?? ""
        const recipient_name = parts[2]?.trim() ?? ""
        const phone = parts[3]?.trim() ?? ""
        const address = parts.slice(4).join(",").trim()
        return {
          bili_uid: uid,
          nickname: nickname || undefined,
          recipient_name: recipient_name || undefined,
          phone: phone || undefined,
          address: address || undefined,
        }
      })
      .filter((r) => !!r.bili_uid)
  }, [raw])

  const payload: RecipientInput[] = React.useMemo(() => {
    if (tab === "manual") return manualParsed
    return picked.map((u) => ({ user_id: u.id }))
  }, [tab, manualParsed, picked])

  const canSubmit = payload.length > 0

  const importMu = useMutation({
    mutationFn: (confirm: boolean) =>
      giftBatchApi.importRecipients(taskID, payload, confirm),
    onSuccess: async (rep) => {
      // 二次确认分支：本次未入库，弹窗征求用户意见
      if (rep.requires_confirm) {
        const dups = rep.duplicates ?? []
        const sample = dups.slice(0, 5).join(", ")
        const more = dups.length > 5 ? ` 等 ${dups.length} 个` : ""
        const ok = await confirmDialog({
          title: "检测到重复 UID",
          description: `${sample}${more} 已在该任务名单中。继续将把其余新 UID 写入，重复项静默跳过。`,
          confirmText: "继续提交",
          tone: "default",
        })
        if (ok) {
          importMu.mutate(true)
        }
        return
      }
      // 正常完成
      const tail = rep.errors?.length ? ` · ${rep.errors.length} 条提示` : ""
      toast.success(
        `成功 ${rep.imported}，跳过 ${rep.skipped}${tail}`,
      )
      onAdded()
      onOpenChange(false)
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "添加失败"),
  })

  const submit = () => importMu.mutate(false)

  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="flex w-full flex-col gap-0 p-0 ">
        <PanelHeader className="border-b">
          <PanelTitle>添加收件人</PanelTitle>
          <PanelDescription>
            支持手填 B 站 UID 或从平台用户中多选（需要平台用户管理权限）；重复的会被去重。
          </PanelDescription>
        </PanelHeader>

        <div className="flex-1 overflow-y-auto px-6 py-5">
          <Tabs value={tab} onValueChange={(v) => setTab(v as "manual" | "users")}>
            <TabsList className="mb-4">
              <TabsTrigger value="manual">手填 UID</TabsTrigger>
              <TabsTrigger value="users">从用户列表选取</TabsTrigger>
            </TabsList>

            <TabsContent value="manual" className="flex flex-col gap-3">
              <textarea
                value={raw}
                onChange={(e) => setRaw(e.target.value)}
                rows={8}
                placeholder={`一行一个，支持 CSV：\n123456\n789012,小明,张三,13800138000,广东省深圳市南山区科技园 1 号`}
                className="w-full resize-y rounded-md border bg-background px-3 py-2 font-mono text-sm leading-relaxed outline-none placeholder:text-muted-foreground/60 focus-visible:ring-2 focus-visible:ring-ring"
              />
              <p className="text-xs text-muted-foreground">
                每行格式：<code className="font-mono">UID,昵称,收件人,电话,地址</code>
                （除 UID 外都可省）。地址内的逗号会自动保留。
              </p>
              <div className="text-xs tabular-nums">
                <span className="font-medium">{manualParsed.length}</span>
                <span className="text-muted-foreground"> 行将被提交</span>
              </div>
            </TabsContent>

            <TabsContent value="users" className="flex flex-col gap-2">
              <UserMultiSelect value={picked} onChange={setPicked} />
              <p className="text-xs text-muted-foreground">
                只取用户的 B 站 UID + 昵称；未绑定 B 站的用户会在后端跳过并提示。
              </p>
            </TabsContent>
          </Tabs>
        </div>

        <PanelFooter className="border-t">
          <Button
            variant="ghost"
            onClick={() => onOpenChange(false)}
            disabled={importMu.isPending}
          >
            取消
          </Button>
          <Button
            onClick={submit}
            disabled={!canSubmit || importMu.isPending}
          >
            {importMu.isPending
              ? "提交中…"
              : `添加 ${payload.length} 人`}
          </Button>
        </PanelFooter>
      </PanelContent>
    </Panel>
  )
}

function AddItemsSheet({
  open,
  onOpenChange,
  taskID,
  merchantID,
  recipientIDs,
  onAdded,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  taskID: number
  merchantID: number
  recipientIDs: number[]
  onAdded: () => void
}) {
  const [productID, setProductID] = React.useState<number | null>(null)
  const [skuCode, setSkuCode] = React.useState("")
  const [qty, setQty] = React.useState(1)
  const [drafts, setDrafts] = React.useState<ItemDraft[]>([])

  React.useEffect(() => {
    if (open) {
      setProductID(null)
      setSkuCode("")
      setQty(1)
      setDrafts([])
    }
  }, [open])

  const productsQuery = useQuery({
    queryKey: queryKeys.products.adminList({ merchant: merchantID, all: 1 }),
    queryFn: () => productApi.adminList({ page: 1, size: 200 }),
    enabled: open,
  })
  const products = productsQuery.data?.items ?? []

  const skusQuery = useQuery({
    queryKey: queryKeys.skus.list(productID ?? 0),
    queryFn: () => skuApi.list(productID!),
    enabled: open && !!productID,
  })
  const skus = skusQuery.data ?? []

  // 规格轴 + 各轴选项 → optionLabel 查找表，用于把 SKU 选项 ID 翻译成可读名称
  const axesQuery = useQuery({
    queryKey: queryKeys.specs.axes(productID ?? 0),
    queryFn: () => specApi.listAxes(productID!),
    enabled: open && !!productID,
  })
  const axes = axesQuery.data ?? []

  const optionQueries = useQueries({
    queries: axes.map((a) => ({
      queryKey: queryKeys.specs.options(productID ?? 0, a.id),
      queryFn: () => specApi.listOptions(productID!, a.id),
      staleTime: 30_000,
    })),
  })
  const optionLabel = React.useMemo(() => {
    const map = new Map<number, Map<number, string>>()
    axes.forEach((axis, idx) => {
      const inner = new Map<number, string>()
      for (const o of optionQueries[idx]?.data ?? []) {
        inner.set(o.id, o.label)
      }
      map.set(axis.id, inner)
    })
    return map
  }, [axes, optionQueries])

  // 币种字典 → 价格列显示币符 / code
  const currenciesQuery = useQuery({
    queryKey: queryKeys.currencies.adminList(),
    queryFn: () => currencyApi.adminList(),
    staleTime: 60_000,
    enabled: open,
  })
  const currencyMap = React.useMemo(() => {
    const m = new Map<number, Currency>()
    for (const c of currenciesQuery.data ?? []) m.set(c.id, c)
    return m
  }, [currenciesQuery.data])

  const addDraft = () => {
    if (!productID || !skuCode) {
      toast.error("请选择商品与 SKU")
      return
    }
    const product = products.find((p) => p.id === productID)
    const sku = skus.find((s) => s.code === skuCode)
    const spec = sku ? skuSpecLabel(sku, axes, optionLabel) : ""
    const price = sku ? skuPriceLabel(sku, currencyMap) : ""
    setDrafts((prev) => [
      ...prev,
      {
        key: `${skuCode}-${Date.now()}`,
        sku_code: skuCode,
        qty: Math.max(1, qty),
        label:
          `${product?.name ?? ""} · ${
            spec || (axes.length === 0 ? "默认规格" : skuCode)
          }` + (price ? ` · ${price}` : ""),
      },
    ])
    setSkuCode("")
    setQty(1)
  }

  const mut = useMutation({
    mutationFn: () =>
      giftBatchApi.addItems(taskID, {
        recipient_ids: recipientIDs,
        items: drafts.map((d) => ({ sku_code: d.sku_code, qty: d.qty })),
      }),
    onSuccess: (rep) => {
      toast.success(`已为 ${recipientIDs.length} 位收件人添加 ${rep.added} 件商品`)
      onAdded()
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "添加失败"),
  })

  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="w-full ">
        <PanelHeader>
          <PanelTitle>为收件人添加商品</PanelTitle>
          <PanelDescription>
            将为选中的 {recipientIDs.length} 位收件人各添加以下商品。
          </PanelDescription>
        </PanelHeader>
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex-1 overflow-y-auto px-4">
            <FieldGroup>
              <Field>
                <FieldLabel>商品</FieldLabel>
                <Select
                  value={productID ? String(productID) : ""}
                  onValueChange={(v) => {
                    setProductID(Number(v))
                    setSkuCode("")
                  }}
                >
                  <SelectTrigger>
                    <SelectValue placeholder="选择商品" />
                  </SelectTrigger>
                  <SelectContent>
                    {products.map((p) => (
                      <SelectItem key={p.id} value={String(p.id)}>
                        {p.name}
                        <span className="ml-1.5 text-xs text-muted-foreground">
                          {p.product_type === "virtual" ? "虚拟" : "实体"}
                        </span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel>SKU 规格</FieldLabel>
                <Select
                  value={skuCode}
                  onValueChange={setSkuCode}
                  disabled={!productID || skusQuery.isPending}
                >
                  <SelectTrigger>
                    <SelectValue
                      placeholder={
                        !productID
                          ? "请先选择商品"
                          : skusQuery.isPending
                            ? "加载中…"
                            : "选择 SKU"
                      }
                    />
                  </SelectTrigger>
                  <SelectContent>
                    {skus.map((s) => {
                      const spec = skuSpecLabel(s, axes, optionLabel)
                      const price = skuPriceLabel(s, currencyMap)
                      const avail = s.stock_total - s.stock_reserved
                      return (
                        <SelectItem key={s.id} value={s.code}>
                          <span className="flex items-center gap-2">
                            <span className="font-medium">
                              {spec ||
                                (axes.length === 0 ? "默认规格" : s.code)}
                            </span>
                            {price && (
                              <span className="tabular-nums text-xs font-medium text-emerald-700 dark:text-emerald-400">
                                {price}
                              </span>
                            )}
                            <span className="text-xs text-muted-foreground tabular-nums">
                              库存 {avail}
                            </span>
                          </span>
                        </SelectItem>
                      )
                    })}
                  </SelectContent>
                </Select>
              </Field>
              <Field orientation="horizontal">
                <FieldLabel htmlFor="ai-qty" className="shrink-0">
                  数量
                </FieldLabel>
                <Input
                  id="ai-qty"
                  type="number"
                  min={1}
                  value={qty}
                  onChange={(e) => setQty(Math.max(1, Number(e.target.value)))}
                  className="w-24"
                />
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="ml-auto"
                  onClick={addDraft}
                >
                  <PackagePlusIcon /> 加入清单
                </Button>
              </Field>
            </FieldGroup>

            {drafts.length > 0 && (
              <div className="mt-4 flex flex-col gap-1.5">
                <p className="text-xs font-medium text-muted-foreground tabular-nums">
                  待添加清单 ({drafts.length})
                </p>
                {drafts.map((d) => (
                  <div
                    key={d.key}
                    className="gb-row-in flex items-center justify-between gap-2 rounded-md border bg-muted/30 px-2.5 py-1.5 text-sm"
                  >
                    <span className="truncate">{d.label}</span>
                    <span className="flex items-center gap-2">
                      <span className="tabular-nums text-muted-foreground">
                        ×{d.qty}
                      </span>
                      <button
                        type="button"
                        aria-label={`移除 ${d.label}`}
                        className="relative grid size-5 place-items-center rounded-sm text-muted-foreground transition-colors after:absolute after:-inset-1.5 hover:text-destructive focus-visible:text-destructive focus-visible:outline-none"
                        onClick={() =>
                          setDrafts((prev) =>
                            prev.filter((x) => x.key !== d.key),
                          )
                        }
                      >
                        <XIcon className="size-4" />
                      </button>
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>
          <PanelFooter>
            <Button
              disabled={drafts.length === 0 || mut.isPending}
              onClick={() => mut.mutate()}
            >
              {mut.isPending ? "添加中…" : `确认添加 (${drafts.length})`}
            </Button>
            <Button variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
          </PanelFooter>
        </div>
      </PanelContent>
    </Panel>
  )
}

// ===== 编辑收件人 =====

function EditRecipientSheet({
  recipient,
  taskID,
  onOpenChange,
  onSaved,
}: {
  recipient: GiftBatchRecipientDetail | null
  taskID: number
  onOpenChange: (v: boolean) => void
  onSaved: () => void
}) {
  const open = !!recipient
  const [name, setName] = React.useState("")
  const [phone, setPhone] = React.useState("")
  const [address, setAddress] = React.useState("")
  // 改址覆盖：follow=跟随任务；allow/deny=覆盖
  const [override, setOverride] = React.useState<"follow" | "allow" | "deny">(
    "follow",
  )
  const [deadline, setDeadline] = React.useState("")

  React.useEffect(() => {
    if (recipient) {
      setName(recipient.recipient_name ?? "")
      setPhone(recipient.phone ?? "")
      setAddress(recipient.address ?? "")
      setOverride(
        recipient.allow_address_change_override == null
          ? "follow"
          : recipient.allow_address_change_override
            ? "allow"
            : "deny",
      )
      setDeadline(toLocalInput(recipient.address_deadline_override))
    }
  }, [recipient])

  const mut = useMutation({
    mutationFn: () => {
      if (!recipient) throw new Error("no recipient")
      return giftBatchApi.updateRecipient(taskID, recipient.id, {
        recipient_name: name.trim(),
        phone: phone.trim(),
        address: address.trim(),
        allow_address_change_override:
          override === "follow" ? null : override === "allow",
        address_deadline_override: deadline ? fromLocalInput(deadline) : null,
      })
    },
    onSuccess: () => {
      toast.success("收件人已更新")
      onSaved()
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "保存失败"),
  })

  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="w-full ">
        <PanelHeader>
          <PanelTitle>编辑收件人</PanelTitle>
          <PanelDescription>
            {recipient
              ? `${recipientDisplayName(recipient)} · ${recipientIdLabel(recipient)}`
              : ""}
          </PanelDescription>
        </PanelHeader>
        <form
          className="flex min-h-0 flex-1 flex-col"
          onSubmit={(e) => {
            e.preventDefault()
            mut.mutate()
          }}
        >
          <div className="flex-1 overflow-y-auto px-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="er-name">收件人</FieldLabel>
                <Input
                  id="er-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="er-phone">联系电话</FieldLabel>
                <Input
                  id="er-phone"
                  value={phone}
                  onChange={(e) => setPhone(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="er-addr">收货地址</FieldLabel>
                <textarea
                  id="er-addr"
                  value={address}
                  onChange={(e) => setAddress(e.target.value)}
                  rows={3}
                  className="w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring/50"
                />
                <FieldDescription>
                  实体礼物需要填写；虚拟礼物可留空。
                </FieldDescription>
              </Field>
              <Field>
                <FieldLabel>改址权限（覆盖任务默认）</FieldLabel>
                <Select
                  value={override}
                  onValueChange={(v) =>
                    setOverride(v as "follow" | "allow" | "deny")
                  }
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="follow">跟随任务默认</SelectItem>
                    <SelectItem value="allow">单独允许改址</SelectItem>
                    <SelectItem value="deny">单独禁止改址</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel htmlFor="er-deadline">
                  改址截止时间（覆盖任务默认）
                </FieldLabel>
                <Input
                  id="er-deadline"
                  type="datetime-local"
                  value={deadline}
                  onChange={(e) => setDeadline(e.target.value)}
                />
                <FieldDescription>留空则跟随任务级截止时间。</FieldDescription>
              </Field>
            </FieldGroup>
          </div>
          <PanelFooter>
            <Button type="submit" disabled={mut.isPending}>
              {mut.isPending ? "保存中…" : "保存"}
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

// ===== 发布确认 =====

function ConfirmPublishSheet({
  open,
  onOpenChange,
  recipientCount,
  pending,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  recipientCount: number
  pending: boolean
  onConfirm: () => void
}) {
  return (
    <Panel open={open} onOpenChange={onOpenChange}>
      <PanelContent className="w-full ">
        <PanelHeader>
          <PanelTitle>确认发布派单任务</PanelTitle>
          <PanelDescription>
            发布后，名单中已分配商品的收件人将生成正式礼物订单并立即可见。
            发布后仍可继续增删收件人与商品，改动即时生效。
          </PanelDescription>
        </PanelHeader>
        <div className="px-4 text-sm text-muted-foreground">
          当前名单共 {recipientCount} 位收件人。
        </div>
        <PanelFooter>
          <Button disabled={pending} onClick={onConfirm}>
            {pending ? "发布中…" : "确认发布"}
          </Button>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
        </PanelFooter>
      </PanelContent>
    </Panel>
  )
}
