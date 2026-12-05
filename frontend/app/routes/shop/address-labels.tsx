import * as React from "react"
import { useNavigate } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  ArrowLeftIcon,
  CheckIcon,
  Loader2Icon,
  PencilIcon,
  PlusIcon,
  TagIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react"

import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  ADDRESS_LABEL_PRESET_COLORS,
  addressLabelApi,
  type LabelInput,
  type UserAddressLabel,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

/**
 * /shop/address/labels — 收货地址标签管理（移动端原生页）
 *  - 顶部表单：名称 + 色板（8 预设 + 自定义） + 新增 / 保存
 *  - 列表：每条 chip 行支持编辑与删除（带二次确认）
 */
export default function ShopAddressLabelsPage() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const ask = useConfirm()

  const labelsQuery = useQuery<UserAddressLabel[]>({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
  })
  const labels = labelsQuery.data ?? []

  const [editing, setEditing] = React.useState<UserAddressLabel | null>(null)
  const [name, setName] = React.useState("")
  const [color, setColor] = React.useState<string>(ADDRESS_LABEL_PRESET_COLORS[0])

  const resetForm = () => {
    setEditing(null)
    setName("")
    setColor(ADDRESS_LABEL_PRESET_COLORS[0])
  }
  const startEdit = (l: UserAddressLabel) => {
    setEditing(l)
    setName(l.name)
    setColor(l.color)
  }

  const saveMu = useMutation({
    mutationFn: (input: LabelInput) =>
      editing
        ? addressLabelApi.update(editing.id, input)
        : addressLabelApi.create(input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.labels() })
      toast.success(editing ? "已保存" : "已新增")
      resetForm()
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })
  const removeMu = useMutation({
    mutationFn: (id: number) => addressLabelApi.remove(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.labels() })
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已删除")
      if (editing && removeMu.variables === editing.id) resetForm()
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      {/* Header */}
      <header className="sticky top-0 z-30 flex items-center justify-between gap-2 bg-white/85 px-3 py-2.5 backdrop-blur">
        <button
          type="button"
          aria-label="返回"
          onClick={() => navigate(-1)}
          className="grid size-10 place-items-center rounded-full text-foreground transition active:scale-90"
        >
          <ArrowLeftIcon className="size-5" />
        </button>
        <h1 className="text-[15px] font-semibold">管理标签</h1>
        <span className="size-10" aria-hidden />
      </header>

      {/* 编辑表单 */}
      <section className="mx-2.5 mt-3 flex flex-col gap-3 rounded-2xl bg-white p-4">
        <div className="flex items-center gap-1.5">
          <span className="grid size-7 place-items-center rounded-full bg-[var(--brand-primary)]/10 text-[var(--brand-primary)]">
            <TagIcon className="size-4" />
          </span>
          <span className="text-[13px] font-semibold">
            {editing ? `编辑：${editing.name}` : "新增标签"}
          </span>
          {editing && (
            <button
              type="button"
              onClick={resetForm}
              className="ml-auto inline-flex items-center gap-0.5 rounded-full px-2 py-1 text-[11px] text-muted-foreground transition active:scale-95 hover:text-foreground"
            >
              <XIcon className="size-3" />
              取消编辑
            </button>
          )}
        </div>

        {/* 名称 */}
        <input
          type="text"
          value={name}
          onChange={(e) => setName(e.target.value)}
          maxLength={20}
          placeholder="标签名称（如 家、公司）"
          className="h-10 w-full rounded-xl bg-[#fafafa] px-3 text-[16px] outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-[var(--brand-primary)]/40"
        />

        {/* 色板 */}
        <div className="flex flex-wrap items-center gap-2">
          {ADDRESS_LABEL_PRESET_COLORS.map((c) => (
            <button
              key={c}
              type="button"
              aria-label={`选择颜色 ${c}`}
              onClick={() => setColor(c)}
              className={cn(
                "grid size-8 place-items-center rounded-full transition active:scale-90",
                color === c ? "ring-2 ring-foreground ring-offset-2" : "",
              )}
              style={{ backgroundColor: c }}
            >
              {color === c && (
                <CheckIcon className="size-4 text-white" strokeWidth={3} />
              )}
            </button>
          ))}
          <label
            className={cn(
              "relative grid size-8 cursor-pointer place-items-center overflow-hidden rounded-full ring-1 ring-inset ring-black/10 transition active:scale-90",
              !ADDRESS_LABEL_PRESET_COLORS.includes(color as typeof ADDRESS_LABEL_PRESET_COLORS[number]) &&
                "ring-2 ring-offset-2 ring-foreground",
            )}
            title="自定义颜色"
          >
            <input
              type="color"
              value={color}
              onChange={(e) => setColor(e.target.value)}
              className="absolute inset-0 size-full cursor-pointer opacity-0"
              aria-label="自定义颜色"
            />
            <span
              className="size-full rounded-full"
              style={{ backgroundColor: color }}
              aria-hidden
            />
          </label>
        </div>

        <button
          type="button"
          disabled={!name.trim() || saveMu.isPending}
          onClick={() => {
            const trimmed = name.trim()
            if (!trimmed) return
            saveMu.mutate({ name: trimmed, color })
          }}
          className="inline-flex h-10 w-full items-center justify-center gap-1.5 rounded-full bg-[var(--brand-primary)] text-[13px] font-semibold text-white transition active:scale-[0.97] disabled:opacity-50"
        >
          {saveMu.isPending ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : editing ? (
            <CheckIcon className="size-4" />
          ) : (
            <PlusIcon className="size-4" />
          )}
          {editing ? "保存修改" : "新增标签"}
        </button>
      </section>

      {/* 列表 */}
      <main className="mx-2.5 mt-3 flex flex-col gap-2 pb-10">
        {labelsQuery.isPending ? (
          <ul className="flex flex-col gap-2">
            {Array.from({ length: 3 }).map((_, i) => (
              <li key={i} className="h-14 animate-pulse rounded-2xl bg-white" />
            ))}
          </ul>
        ) : labels.length === 0 ? (
          <div className="flex flex-col items-center gap-2 rounded-2xl bg-white px-6 py-12 text-center">
            <TagIcon className="size-7 opacity-50" />
            <p className="text-[13px] text-muted-foreground">
              还没有自定义标签
            </p>
            <p className="text-[11px] text-muted-foreground">
              用上方表单创建一个吧
            </p>
          </div>
        ) : (
          labels.map((l) => (
            <article
              key={l.id}
              className="group flex items-center gap-3 rounded-2xl bg-white p-3.5"
            >
              <span
                className="size-9 shrink-0 rounded-full ring-1 ring-inset ring-black/10"
                style={{ backgroundColor: l.color }}
                aria-hidden
              />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="truncate text-[14px] font-medium">
                  {l.name}
                </span>
                <span className="text-[11px] tabular-nums text-muted-foreground">
                  {l.color.toUpperCase()}
                </span>
              </div>
              <button
                type="button"
                onClick={() => startEdit(l)}
                aria-label={`编辑 ${l.name}`}
                className="grid size-9 place-items-center rounded-full text-foreground/85 transition active:scale-90 hover:bg-muted/60"
              >
                <PencilIcon className="size-4" />
              </button>
              <button
                type="button"
                aria-label={`删除 ${l.name}`}
                onClick={async () => {
                  const ok = await ask({
                    title: `删除标签 “${l.name}”？`,
                    description: "已使用此标签的地址会变成未打标",
                    tone: "destructive",
                  })
                  if (ok) removeMu.mutate(l.id)
                }}
                className="grid size-9 place-items-center rounded-full text-rose-600 transition active:scale-90 hover:bg-rose-50"
              >
                <Trash2Icon className="size-4" />
              </button>
            </article>
          ))
        )}
      </main>
    </div>
  )
}
