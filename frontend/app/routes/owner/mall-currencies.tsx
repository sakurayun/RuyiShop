import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  MoreHorizontalIcon,
  PlusIcon,
  Trash2Icon,
  PencilIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { ApiError } from "~/lib/api"
import { currencyApi, type Currency } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { AnimatedText } from "~/components/animated-text"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"

export default function MallCurrenciesPage() {
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(
    null,
  )
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()

  const listQuery = useQuery({
    queryKey: queryKeys.currencies.adminList(),
    queryFn: () => currencyApi.adminList(),
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => currencyApi.adminDelete(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.currencies.all })
      toast.success("已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const data = listQuery.data ?? []
  const total = data.length

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            币种字典
          </h1>
          <p className="text-sm text-muted-foreground tabular-nums">
            决定 SKU 可挂哪些币种价；积分等"非小数币"用 decimal_places=0。
            {listQuery.isPending ? " 加载中..." : ` 共 ${total} 个`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<Currency>
        headerSlot={headerSlot}
        data={data}
        loading={listQuery.isPending}
        rowId={(c) => c.id}
        emptyText="还没有币种"
        toolbar={
          <Button
            onClick={() =>
              open({
                title: "新建币种",
                content: <CurrencyForm onDone={close} />,
              })
            }
          >
            <PlusIcon data-icon="inline-start" />
            新建币种
          </Button>
        }
        columns={[
          {
            id: "code",
            header: "Code",
            cell: (c) => (
              <span className="font-medium tabular-nums">{c.code}</span>
            ),
          },
          {
            id: "name",
            header: "名称",
            cell: (c) => (
              <span>
                {c.name}
                {c.symbol && (
                  <span className="ml-2 text-muted-foreground tabular-nums">
                    {c.symbol}
                  </span>
                )}
              </span>
            ),
          },
          {
            id: "decimal",
            header: "小数位",
            width: 80,
            cell: (c) => (
              <span className="tabular-nums">{c.decimal_places}</span>
            ),
          },
          {
            id: "status",
            header: "状态",
            width: 90,
            cell: (c) =>
              c.is_enabled ? (
                <Badge>启用</Badge>
              ) : (
                <Badge variant="outline">禁用</Badge>
              ),
          },
          {
            id: "actions",
            header: "",
            width: 60,
            pin: "end",
            cell: (c) => (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm">
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem
                    onClick={() =>
                      open({
                        title: `编辑 ${c.code}`,
                        content: <CurrencyForm initial={c} onDone={close} />,
                      })
                    }
                  >
                    <PencilIcon /> 编辑
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={async () => {
                      const ok = await ask({
                        title: `删除币种 ${c.code}？`,
                        description:
                          "如果该币种已被 SKU 价格引用，删除会因外键失败。",
                        tone: "destructive",
                      })
                      if (ok) deleteMutation.mutate(c.id)
                    }}
                  >
                    <Trash2Icon /> 删除
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ),
          },
        ]}
      />
    </div>
  )
}

function CurrencyForm({
  initial,
  onDone,
}: {
  initial?: Currency
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [code, setCode] = React.useState(initial?.code ?? "")
  const [name, setName] = React.useState(initial?.name ?? "")
  const [symbol, setSymbol] = React.useState(initial?.symbol ?? "")
  const [decimalPlaces, setDecimalPlaces] = React.useState(
    initial?.decimal_places ?? 2,
  )
  const [isEnabled, setIsEnabled] = React.useState(initial?.is_enabled ?? true)
  const [sortOrder, setSortOrder] = React.useState(initial?.sort_order ?? 0)
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    setSubmitting(true)
    try {
      const body = {
        code: code || undefined,
        name,
        symbol,
        decimal_places: decimalPlaces,
        is_enabled: isEnabled,
        sort_order: sortOrder,
      }
      if (initial) {
        await currencyApi.adminUpdate(initial.id, body)
      } else {
        await currencyApi.adminCreate(body)
      }
      qc.invalidateQueries({ queryKey: queryKeys.currencies.all })
      onDone()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "保存失败")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form id="currency-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="code">Code</FieldLabel>
          <Input
            id="code"
            value={code}
            onChange={(e) => setCode(e.target.value.toUpperCase())}
            disabled={!!initial}
            required={!initial}
            placeholder="CNY / USD / points"
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="name">名称</FieldLabel>
          <Input
            id="name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="symbol">符号</FieldLabel>
          <Input
            id="symbol"
            value={symbol}
            onChange={(e) => setSymbol(e.target.value)}
            placeholder="¥ $ pt"
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="dp">小数位</FieldLabel>
          <Input
            id="dp"
            type="number"
            min={0}
            max={8}
            value={decimalPlaces}
            onChange={(e) => setDecimalPlaces(Number(e.target.value))}
          />
          <FieldDescription>积分等整数币种填 0</FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor="sort">排序</FieldLabel>
          <Input
            id="sort"
            type="number"
            value={sortOrder}
            onChange={(e) => setSortOrder(Number(e.target.value))}
          />
        </Field>
        <Field orientation="horizontal">
          <Checkbox
            id="enabled"
            checked={isEnabled}
            onCheckedChange={(v) => setIsEnabled(v === true)}
          />
          <FieldLabel htmlFor="enabled">启用</FieldLabel>
        </Field>
      </FieldGroup>
      {error && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">{error}</FieldDescription>
        </Field>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={submitting}
        >
          取消
        </Button>
        <Button type="submit" form="currency-form" disabled={submitting}>
          <AnimatedText value={submitting ? "保存中..." : initial ? "保存" : "创建"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}
