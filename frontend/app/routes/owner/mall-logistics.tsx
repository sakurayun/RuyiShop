import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  RefreshCwIcon,
  SearchIcon,
  UploadIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import {
  Panel,
  PanelContent,
  PanelHeader,
  PanelTitle,
  PanelDescription,
  PanelFooter,
} from "~/components/right-panel/right-panel"
import { ShipmentStatusBadge } from "~/components/shipment/shipment-status-badge"
import {
  logisticsApi,
  COMMON_CARRIERS,
  type ImportRow,
  type ShipmentListRow,
} from "~/lib/api/logistics"
import { queryKeys } from "~/lib/query-keys"

const PAGE_SIZE = 20

export default function MallLogisticsPage() {
  const qc = useQueryClient()
  const [page, setPage] = React.useState(1)
  const [status, setStatus] = React.useState<string>("all")
  const [carrier, setCarrier] = React.useState<string>("all")
  const [keyword, setKeyword] = React.useState("")
  const [debounced, setDebounced] = React.useState("")
  const [importOpen, setImportOpen] = React.useState(false)
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)

  React.useEffect(() => {
    const t = window.setTimeout(() => setDebounced(keyword.trim()), 300)
    return () => window.clearTimeout(t)
  }, [keyword])

  const queryArgs = {
    page,
    size: PAGE_SIZE,
    status: status === "all" ? undefined : status,
    carrier_code: carrier === "all" ? undefined : carrier,
    keyword: debounced || undefined,
  }

  const listQuery = useQuery({
    queryKey: ["shipments", "admin", queryArgs],
    queryFn: () => logisticsApi.adminListShipments(queryArgs),
    placeholderData: (prev) => prev,
  })

  const refreshOne = useMutation({
    mutationFn: (code: string) => logisticsApi.adminRefresh(code),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["shipments"] })
      toast.success("已刷新")
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "刷新失败"),
  })

  const batchRefresh = useMutation({
    mutationFn: () =>
      logisticsApi.adminBatchRefresh({ only_older_than_minutes: 30 }),
    onSuccess: (rep) => {
      qc.invalidateQueries({ queryKey: ["shipments"] })
      toast.success(
        `批量刷新完成：成功 ${rep.refreshed} / 失败 ${rep.failed} / 共 ${rep.total}`,
      )
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "批量刷新失败"),
  })

  const total = listQuery.data?.total ?? 0
  const items = listQuery.data?.items
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            物流管理
          </h1>
          <p className="text-sm text-muted-foreground tabular-nums">
            跨订单查看 / 刷新 / 导入物流。后台 daemon 每 30 分钟自动巡检一次。
            {listQuery.isPending ? " 加载中..." : ` 共 ${total} 条`}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            size="sm"
            variant="outline"
            onClick={() => batchRefresh.mutate()}
            disabled={batchRefresh.isPending}
          >
            <RefreshCwIcon className={batchRefresh.isPending ? "animate-spin" : ""} />
            {batchRefresh.isPending ? "刷新中…" : "批量刷新"}
          </Button>
          <Button size="sm" onClick={() => setImportOpen(true)}>
            <UploadIcon /> 批量导入
          </Button>
          <div ref={setHeaderSlot} />
        </div>
      </header>

      {/* 筛选条 */}
      <div className="flex flex-wrap items-center gap-3 rounded-xl border bg-muted/30 px-4 py-2.5 text-xs">
        <div className="flex items-center gap-1.5 flex-1 min-w-[220px] max-w-md">
          <SearchIcon className="size-3.5 text-muted-foreground" />
          <Input
            value={keyword}
            onChange={(e) => {
              setKeyword(e.target.value)
              setPage(1)
            }}
            placeholder="搜索：单号 / 订单号 / 用户名 / Bilibili UID"
            className="h-7 border-0 bg-transparent text-xs shadow-none focus-visible:ring-0"
          />
        </div>
        <span className="h-4 w-px bg-border" />
        <FilterGroup label="状态">
          {[
            { v: "all", l: "全部" },
            { v: "dispatched", l: "已发货" },
            { v: "in_transit", l: "运输中" },
            { v: "delivering", l: "派送中" },
            { v: "delivered", l: "已签收" },
            { v: "exception", l: "异常" },
          ].map((o) => (
            <FilterChip
              key={o.v}
              active={status === o.v}
              onClick={() => {
                setStatus(o.v)
                setPage(1)
              }}
            >
              {o.l}
            </FilterChip>
          ))}
        </FilterGroup>
        <span className="h-4 w-px bg-border" />
        <FilterGroup label="快递">
          <FilterChip
            active={carrier === "all"}
            onClick={() => {
              setCarrier("all")
              setPage(1)
            }}
          >
            全部
          </FilterChip>
          {COMMON_CARRIERS.filter((c) => c.code !== "auto").map((c) => (
            <FilterChip
              key={c.code}
              active={carrier === c.code}
              onClick={() => {
                setCarrier(c.code)
                setPage(1)
              }}
            >
              {c.label}
            </FilterChip>
          ))}
        </FilterGroup>
      </div>

      <OwnerDataGrid<ShipmentListRow>
        headerSlot={headerSlot}
        data={items}
        loading={listQuery.isPending}
        rowId={(s) => s.id}
        emptyText="暂无物流记录"
        columns={[
          {
            id: "order",
            header: "订单",
            cell: (s) => (
              <Link
                to={`/owner/mall/orders/${s.order_code}`}
                className="font-mono tabular-nums hover:underline underline-offset-2"
              >
                {s.order_code}
                <ExternalLinkIcon className="ml-1 inline size-3 -translate-y-px opacity-60" />
              </Link>
            ),
          },
          {
            id: "buyer",
            header: "买家",
            width: 180,
            cell: (s) => (
              <div className="flex flex-col text-xs leading-tight">
                <span className="font-medium">
                  {s.buyer_nickname || s.buyer_username || `#${s.buyer_user_id}`}
                </span>
                {s.buyer_bili_uid && (
                  <span className="text-muted-foreground tabular-nums">
                    UID · {s.buyer_bili_uid}
                  </span>
                )}
              </div>
            ),
          },
          {
            id: "product",
            header: "商品",
            cell: (s) => (
              <span className="truncate text-sm">
                {s.product_name ?? "—"}
              </span>
            ),
          },
          {
            id: "carrier",
            header: "快递",
            width: 110,
            cell: (s) => (
              <div className="flex items-center gap-2">
                {s.logo && (
                  <img
                    src={s.logo}
                    alt={s.carrier_name ?? s.carrier_code}
                    className="size-5 rounded bg-white object-contain p-px ring-1 ring-black/5"
                  />
                )}
                <span className="text-xs">
                  {s.carrier_name || s.carrier_code}
                </span>
              </div>
            ),
          },
          {
            id: "tracking",
            header: "单号",
            width: 180,
            cell: (s) => (
              <code className="font-mono text-xs tabular-nums">
                {s.tracking_number}
              </code>
            ),
          },
          {
            id: "status",
            header: "状态",
            width: 100,
            cell: (s) => <ShipmentStatusBadge status={s.status} />,
          },
          {
            id: "refreshed",
            header: "上次刷新",
            width: 150,
            cell: (s) => (
              <span className="text-xs text-muted-foreground tabular-nums">
                {s.refreshed_at
                  ? new Date(s.refreshed_at).toLocaleString()
                  : "—"}
              </span>
            ),
          },
          {
            id: "actions",
            header: "",
            width: 100,
            pin: "end",
            cell: (s) => (
              <div className="flex items-center gap-1">
                <Button
                  size="icon-sm"
                  variant="ghost"
                  disabled={refreshOne.isPending}
                  onClick={() => refreshOne.mutate(s.order_code)}
                  title="刷新"
                >
                  <RefreshCwIcon
                    className={
                      refreshOne.isPending ? "animate-spin" : ""
                    }
                  />
                </Button>
                <Button size="sm" variant="ghost" asChild>
                  <Link to={`/owner/mall/orders/${s.order_code}`}>详情</Link>
                </Button>
              </div>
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
                  size="icon-sm"
                  disabled={page <= 1}
                  onClick={() => setPage((p) => p - 1)}
                >
                  <ChevronLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon-sm"
                  disabled={page >= totalPages}
                  onClick={() => setPage((p) => p + 1)}
                >
                  <ChevronRightIcon />
                </Button>
              </div>
            </>
          ) : null
        }
      />

      <ImportSheet
        open={importOpen}
        onOpenChange={setImportOpen}
        onSuccess={() =>
          qc.invalidateQueries({ queryKey: ["shipments"] })
        }
      />
    </div>
  )
}

function FilterGroup({
  label,
  children,
}: {
  label: string
  children: React.ReactNode
}) {
  return (
    <div className="flex items-center gap-1.5">
      <span className="text-muted-foreground">{label}:</span>
      <div className="flex flex-wrap items-center gap-1">{children}</div>
    </div>
  )
}

function FilterChip({
  active,
  onClick,
  children,
}: {
  active: boolean
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={
        "inline-flex h-6 items-center rounded-full px-2.5 text-[11px] font-medium transition-all duration-150 " +
        (active
          ? "bg-foreground text-background shadow-sm"
          : "bg-background text-muted-foreground hover:bg-muted hover:text-foreground")
      }
    >
      {children}
    </button>
  )
}

// ============ 批量导入 ============

type ParsedRow = ImportRow & { _line: number; _error?: string }

function parsePastedText(text: string): ParsedRow[] {
  const rows: ParsedRow[] = []
  const lines = text.split(/\r?\n/)
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i]
    const line = raw.trim()
    if (!line) continue
    if (line.startsWith("#")) continue
    // 支持 TSV / CSV / 多空格 分隔
    const cells = line.split(/\s*[,\t]\s*|\s{2,}|\s+/).map((s) => s.trim()).filter(Boolean)
    const [identifier = "", tracking = "", carrier = ""] = cells
    const row: ParsedRow = {
      _line: i + 1,
      identifier,
      tracking_number: tracking,
      carrier_code: carrier || "auto",
    }
    if (!identifier) row._error = "缺少订单号 / UID"
    else if (!tracking) row._error = "缺少快递单号"
    rows.push(row)
  }
  return rows
}

const IMPORT_PLACEHOLDER = `# 每行三列：标识 [TAB] 快递单号 [TAB] 可选快递编码
# 示例（按订单号导入）
O20260504123456ABCD\tYT6493188734653\tyuantong
O20260504123457EFGH\tSF1234567890\tshunfeng

# 切换上方"标识类型"为 Bilibili UID 后：
# 12345678\tYT6493188734653
# 87654321\tSF1234567890
`

function ImportSheet({
  open,
  onOpenChange,
  onSuccess,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSuccess: () => void
}) {
  const [identifierType, setIdentifierType] = React.useState<
    "order_code" | "bili_uid"
  >("order_code")
  const [text, setText] = React.useState("")
  const [autoRefresh, setAutoRefresh] = React.useState(true)
  const [report, setReport] = React.useState<{
    total: number
    success: number
    failed: number
    items: { identifier: string; ok: boolean; error?: string; order_code?: string }[]
  } | null>(null)

  const parsed = React.useMemo(() => parsePastedText(text), [text])
  const validCount = parsed.filter((r) => !r._error).length
  const invalidCount = parsed.length - validCount

  const submitMut = useMutation({
    mutationFn: () =>
      logisticsApi.adminImport({
        identifier_type: identifierType,
        items: parsed
          .filter((r) => !r._error)
          .map(({ _line, _error, ...rest }) => {
            void _line
            void _error
            return rest
          }),
        auto_refresh: autoRefresh,
      }),
    onSuccess: (rep) => {
      setReport(rep)
      if (rep.failed === 0) {
        toast.success(`全部 ${rep.success} 条导入成功`)
      } else {
        toast.message(
          `导入完成：成功 ${rep.success} · 失败 ${rep.failed}`,
          { description: "请查看下方结果" },
        )
      }
      onSuccess()
    },
    onError: (err) =>
      toast.error(err instanceof Error ? err.message : "导入失败"),
  })

  const reset = () => {
    setText("")
    setReport(null)
  }

  return (
    <Panel
      open={open}
      onOpenChange={(o) => {
        onOpenChange(o)
        if (!o) reset()
      }}
    >
      <PanelContent
        className="flex w-full flex-col gap-0 "
      >
        <PanelHeader>
          <PanelTitle>批量导入物流单号</PanelTitle>
          <PanelDescription>
            粘贴 TSV/CSV，每行：标识 + 快递单号 + 可选快递编码（默认 auto 自动识别）
          </PanelDescription>
        </PanelHeader>

        <div className="flex-1 overflow-auto px-6 py-4">
          {/* 标识类型 */}
          <div className="mb-4">
            <div className="mb-2 text-xs font-medium text-muted-foreground">
              标识类型
            </div>
            <div role="radiogroup" className="grid grid-cols-2 gap-2">
              {(
                [
                  {
                    v: "order_code",
                    label: "订单号",
                    desc: "每行的标识为 Order.code（推荐：1 对 1 精确）",
                  },
                  {
                    v: "bili_uid",
                    label: "Bilibili UID",
                    desc: "通过用户的 bili_uid 反查；要求该用户名下唯一一笔未发货实体订单",
                  },
                ] as const
              ).map((o) => {
                const active = o.v === identifierType
                return (
                  <button
                    key={o.v}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    onClick={() => setIdentifierType(o.v)}
                    className={
                      "flex flex-col items-start gap-0.5 rounded-xl border px-3.5 py-2.5 text-left transition-all duration-200 " +
                      (active
                        ? "border-foreground bg-foreground/[0.04]"
                        : "border-border/70 hover:border-foreground/30 hover:bg-muted/40")
                    }
                  >
                    <span className="text-sm font-medium">{o.label}</span>
                    <span className="text-[11px] text-muted-foreground">
                      {o.desc}
                    </span>
                  </button>
                )
              })}
            </div>
          </div>

          {/* 输入区 */}
          <div className="mb-3 flex items-center justify-between">
            <span className="text-xs font-medium text-muted-foreground">
              数据（每行一条）
            </span>
            <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
              <span className="tabular-nums">
                总 {parsed.length} · 有效{" "}
                <span className="text-foreground font-medium">
                  {validCount}
                </span>
                {invalidCount > 0 && (
                  <span className="ml-1 text-rose-600">
                    · 错误 {invalidCount}
                  </span>
                )}
              </span>
            </div>
          </div>
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={IMPORT_PLACEHOLDER}
            spellCheck={false}
            className="h-44 w-full resize-y rounded-md border bg-muted/20 px-3 py-2 font-mono text-xs leading-relaxed tabular-nums focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          />

          {/* 解析预览 */}
          {parsed.length > 0 && (
            <div className="mt-3 max-h-56 overflow-auto rounded-md border bg-background">
              <table className="w-full text-xs">
                <thead className="sticky top-0 bg-muted/60 text-left">
                  <tr>
                    <th className="px-3 py-1.5 font-normal">行</th>
                    <th className="px-3 py-1.5 font-normal">
                      {identifierType === "order_code" ? "订单号" : "Bilibili UID"}
                    </th>
                    <th className="px-3 py-1.5 font-normal">快递单号</th>
                    <th className="px-3 py-1.5 font-normal">快递</th>
                    <th className="px-3 py-1.5 font-normal">校验</th>
                  </tr>
                </thead>
                <tbody>
                  {parsed.map((r) => (
                    <tr key={r._line} className="border-t">
                      <td className="px-3 py-1.5 text-muted-foreground tabular-nums">
                        {r._line}
                      </td>
                      <td className="px-3 py-1.5 font-mono tabular-nums">
                        {r.identifier || "—"}
                      </td>
                      <td className="px-3 py-1.5 font-mono tabular-nums">
                        {r.tracking_number || "—"}
                      </td>
                      <td className="px-3 py-1.5 text-muted-foreground">
                        {r.carrier_code}
                      </td>
                      <td className="px-3 py-1.5">
                        {r._error ? (
                          <span className="text-rose-600">{r._error}</span>
                        ) : (
                          <span className="text-emerald-600">就绪</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <label className="mt-3 flex items-center gap-2 text-xs text-muted-foreground">
            <input
              type="checkbox"
              checked={autoRefresh}
              onChange={(e) => setAutoRefresh(e.target.checked)}
            />
            导入后立即拉取一次远端物流（自动消耗 showapi 配额）
          </label>

          {/* 结果 */}
          {report && (
            <div className="mt-4 rounded-lg border bg-muted/20 p-3 text-xs">
              <div className="flex items-center justify-between">
                <span className="font-medium">导入结果</span>
                <span className="tabular-nums text-muted-foreground">
                  共 {report.total} · 成功 {report.success} · 失败 {report.failed}
                </span>
              </div>
              <div className="mt-2 max-h-44 overflow-auto">
                <table className="w-full">
                  <thead className="sticky top-0 bg-background">
                    <tr>
                      <th className="px-2 py-1 text-left font-normal text-muted-foreground">
                        标识
                      </th>
                      <th className="px-2 py-1 text-left font-normal text-muted-foreground">
                        订单
                      </th>
                      <th className="px-2 py-1 text-left font-normal text-muted-foreground">
                        结果
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {report.items.map((it, i) => (
                      <tr key={i} className="border-t">
                        <td className="px-2 py-1 font-mono tabular-nums">
                          {it.identifier}
                        </td>
                        <td className="px-2 py-1 font-mono tabular-nums">
                          {it.order_code ?? "—"}
                        </td>
                        <td className="px-2 py-1">
                          {it.ok ? (
                            <Badge>OK</Badge>
                          ) : (
                            <span className="text-rose-600">{it.error}</span>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </div>

        <PanelFooter className="border-t bg-background/80 px-6 py-3 backdrop-blur">
          <div className="flex w-full items-center justify-between gap-2">
            <Button variant="ghost" onClick={reset}>
              清空
            </Button>
            <div className="flex gap-2">
              <Button
                variant="outline"
                onClick={() => onOpenChange(false)}
              >
                关闭
              </Button>
              <Button
                disabled={validCount === 0 || submitMut.isPending}
                onClick={() => submitMut.mutate()}
              >
                <UploadIcon />
                {submitMut.isPending ? "导入中…" : `提交导入 ${validCount} 条`}
              </Button>
            </div>
          </div>
        </PanelFooter>
      </PanelContent>
    </Panel>
  )
}
