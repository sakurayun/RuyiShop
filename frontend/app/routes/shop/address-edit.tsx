import * as React from "react"
import { Link, useNavigate, useParams } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  ArrowLeftIcon,
  ChevronRightIcon,
  Loader2Icon,
  SparklesIcon,
  TagIcon,
  Trash2Icon,
} from "lucide-react"

import { useConfirm } from "~/components/confirm-dialog"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { ApiError } from "~/lib/api"
import {
  addressApi,
  addressLabelApi,
  type AddressInput,
  type UserAddress,
  type UserAddressLabel,
} from "~/lib/api/address"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

const PHONE_RE = /^1[3-9]\d{9}$/

/**
 * /shop/address/new  &  /shop/address/:id  —— 共用一个组件，
 * 由 useParams().id 区分新增 / 编辑。
 */
export default function ShopAddressEditPage() {
  const { id: idParam } = useParams()
  const editing = idParam && idParam !== "new" ? Number(idParam) : null
  const isEdit = editing != null && !Number.isNaN(editing)
  const navigate = useNavigate()
  const qc = useQueryClient()
  const ask = useConfirm()

  /* ---- 数据：编辑模式拉取地址；标签列表始终拉 ---- */
  const listQuery = useQuery<UserAddress[]>({
    queryKey: queryKeys.addresses.me(),
    queryFn: () => addressApi.list(),
  })
  const initial = React.useMemo(
    () => listQuery.data?.find((a) => a.id === editing) ?? null,
    [listQuery.data, editing]
  )
  const labelsQuery = useQuery<UserAddressLabel[]>({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
  })
  const labels = labelsQuery.data ?? []

  /* ---- 表单状态 ---- */
  const [form, setForm] = React.useState<AddressInput>(() => emptyForm())
  const [raw, setRaw] = React.useState("")
  const [highlight, setHighlight] = React.useState<Record<string, boolean>>({})
  const set = <K extends keyof AddressInput>(k: K, v: AddressInput[K]) =>
    setForm((s) => ({ ...s, [k]: v }))

  React.useEffect(() => {
    if (isEdit && initial) {
      setForm({
        recipient_name: initial.recipient_name,
        phone: initial.phone,
        province: initial.province,
        city: initial.city,
        district: initial.district ?? "",
        street: initial.street ?? "",
        detail: initial.detail,
        raw_address: initial.raw_address ?? "",
        is_default: initial.is_default,
        label_id: initial.label_id ?? null,
      })
    }
  }, [isEdit, initial])

  /* ---- 智能解析 ---- */
  const parseMu = useMutation({
    mutationFn: (rawText: string) => addressApi.parse(rawText),
    onSuccess: (p) => {
      const next: AddressInput = {
        ...form,
        recipient_name: p.name || form.recipient_name,
        phone: p.phone || form.phone,
        province: p.province || form.province,
        city: p.city || form.city,
        district: p.district || form.district || "",
        street: p.street || form.street || "",
        detail: p.detail || form.detail,
        raw_address: p.raw_address || rawAddressFromParts(p) || raw,
      }
      setForm(next)
      const flags: Record<string, boolean> = {
        recipient_name: !!p.name,
        phone: !!p.phone,
        province: !!p.province,
        city: !!p.city,
        district: !!p.district,
        street: !!p.street,
        detail: !!p.detail,
      }
      setHighlight(flags)
      window.setTimeout(() => setHighlight({}), 700)
      if (!p.province || !p.city) {
        toast.warning("未能拆分省 / 市，请手动核对", { duration: 3500 })
      } else {
        toast.success("识别成功，请核对各字段")
      }
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "识别失败"),
  })

  /* ---- 保存 / 删除 ---- */
  const saveMu = useMutation({
    mutationFn: () => {
      const input: AddressInput = {
        recipient_name: form.recipient_name.trim(),
        phone: form.phone.trim(),
        province: form.province.trim(),
        city: form.city.trim(),
        district: form.district?.trim() || undefined,
        street: form.street?.trim() || undefined,
        detail: form.detail.trim(),
        raw_address: form.raw_address?.trim() || undefined,
        is_default: !!form.is_default,
        label_id: form.label_id ?? null,
      }
      return isEdit
        ? addressApi.update(editing as number, input)
        : addressApi.create(input)
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success(isEdit ? "已保存" : "已新增")
      navigate("/address", { replace: true })
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })

  const removeMu = useMutation({
    mutationFn: () => addressApi.remove(editing as number),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success("已删除")
      navigate("/address", { replace: true })
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const validate = (): string | null => {
    if (!form.recipient_name.trim()) return "请填写收件人姓名"
    if (!form.phone.trim()) return "请填写电话"
    if (!PHONE_RE.test(form.phone.trim())) return "电话格式有误"
    if (!form.province.trim() || !form.city.trim()) return "请填写省 / 市"
    if (!form.detail.trim()) return "请填写详细地址"
    return null
  }

  return (
    <div className="min-h-svh bg-[#fafafa] text-foreground">
      <style>{editCss}</style>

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
        <h1 className="text-[15px] font-semibold">
          {isEdit ? "编辑地址" : "新增地址"}
        </h1>
        <button
          type="button"
          disabled={saveMu.isPending}
          onClick={() => {
            const err = validate()
            if (err) {
              toast.error(err)
              return
            }
            saveMu.mutate()
          }}
          className="inline-flex h-9 items-center rounded-full bg-[var(--brand-primary)] px-4 text-[13px] font-semibold text-white transition active:scale-95 disabled:opacity-60"
        >
          {saveMu.isPending ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : (
            "保存"
          )}
        </button>
      </header>

      <main className="flex flex-col gap-2.5 pt-3 pb-32">
        {/* 智能解析卡 */}
        <section className="mx-2.5 overflow-hidden rounded-2xl bg-white p-3.5">
          <div className="flex items-center gap-1.5">
            <span className="grid size-7 place-items-center rounded-full bg-[var(--brand-primary)]/10 text-[var(--brand-primary)]">
              <SparklesIcon className="size-4" />
            </span>
            <span className="text-[13px] font-semibold">智能识别</span>
            <span className="text-[11px] text-muted-foreground">
              · 粘贴含姓名 / 电话 / 地址的文本自动拆分
            </span>
          </div>
          <textarea
            value={raw}
            onChange={(e) => setRaw(e.target.value)}
            rows={3}
            placeholder={
              "示例：张三 13800001111 上海市浦东新区世纪大道 1 号绿地中心 2502"
            }
            className="mt-2 w-full resize-y rounded-xl bg-[#fafafa] px-3 py-2 text-[16px] leading-snug outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-[var(--brand-primary)]/40"
          />
          <button
            type="button"
            disabled={!raw.trim() || parseMu.isPending}
            onClick={() => parseMu.mutate(raw.trim())}
            className="mt-2 inline-flex h-9 items-center justify-center gap-1.5 rounded-full bg-[var(--brand-primary)]/10 px-4 text-[13px] font-semibold text-[var(--brand-primary)] transition active:scale-95 disabled:opacity-40"
          >
            {parseMu.isPending ? (
              <Loader2Icon className="size-4 animate-spin" />
            ) : (
              <SparklesIcon className="size-4" />
            )}
            一键识别
          </button>
        </section>

        {/* 字段卡 */}
        <section className="mx-2.5 flex flex-col overflow-hidden rounded-2xl bg-white">
          <FormRow label="收件人">
            <FieldInput
              value={form.recipient_name}
              onChange={(v) => set("recipient_name", v)}
              autoComplete="name"
              maxLength={60}
              placeholder="请输入姓名"
              highlight={highlight.recipient_name}
            />
          </FormRow>
          <FormRow label="电话">
            <FieldInput
              value={form.phone}
              onChange={(v) => set("phone", v.replace(/\s+/g, ""))}
              autoComplete="tel"
              inputMode="tel"
              maxLength={32}
              placeholder="11 位手机号"
              highlight={highlight.phone}
            />
          </FormRow>
          <FormRow label="省 / 市 / 区">
            <div className="flex flex-col gap-1.5">
              <FieldInput
                value={form.province}
                onChange={(v) => set("province", v)}
                autoComplete="address-level1"
                placeholder="省 / 直辖市"
                highlight={highlight.province}
              />
              <FieldInput
                value={form.city}
                onChange={(v) => set("city", v)}
                autoComplete="address-level2"
                placeholder="城市"
                highlight={highlight.city}
              />
              <FieldInput
                value={form.district ?? ""}
                onChange={(v) => set("district", v)}
                autoComplete="address-level3"
                placeholder="区 / 县（可选）"
                highlight={highlight.district}
              />
            </div>
          </FormRow>
          <FormRow label="街道">
            <FieldInput
              value={form.street ?? ""}
              onChange={(v) => set("street", v)}
              placeholder="街道、镇、村（可选）"
              highlight={highlight.street}
            />
          </FormRow>
          <FormRow label="详细地址" last>
            <textarea
              value={form.detail}
              onChange={(e) => set("detail", e.target.value)}
              rows={2}
              maxLength={255}
              placeholder="门牌号、楼栋、单元、房间号"
              className={cn(
                "w-full resize-y rounded-xl bg-[#fafafa] px-3 py-2 text-[16px] leading-snug outline-none placeholder:text-muted-foreground",
                "transition-[box-shadow] duration-500",
                highlight.detail && "shadow-[0_0_0_3px_rgba(34,197,94,0.30)]"
              )}
            />
          </FormRow>
        </section>

        {/* 标签 + 设为默认 */}
        <section className="mx-2.5 flex flex-col overflow-hidden rounded-2xl bg-white">
          <FormRow label="标签">
            <div className="flex items-center gap-1.5">
              {/* Radix Select 不接受 value=""，「无标签」用 none 哨兵值来回映射 */}
              <Select
                value={form.label_id == null ? "none" : String(form.label_id)}
                onValueChange={(v) =>
                  set("label_id", v === "none" ? null : Number(v))
                }
              >
                <SelectTrigger
                  aria-label="标签"
                  className="h-10 flex-1 rounded-xl bg-[#fafafa] px-3 text-[14px]"
                >
                  <SelectValue placeholder="无标签" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">无标签</SelectItem>
                  {labels.map((l) => (
                    <SelectItem key={l.id} value={String(l.id)}>
                      {l.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Link
                to="/address/labels"
                aria-label="管理标签"
                className="inline-flex h-10 items-center gap-1 rounded-xl bg-[#fafafa] px-3 text-[12px] font-medium text-foreground/80 transition active:scale-95"
              >
                <TagIcon className="size-3.5" />
                管理
                <ChevronRightIcon className="size-3.5" />
              </Link>
            </div>
          </FormRow>
          <FormRow label="设为默认" last>
            <label className="flex cursor-pointer items-center justify-between gap-2">
              <span className="text-[12px] text-muted-foreground">
                下单时优先选用
              </span>
              <SwitchLite
                checked={!!form.is_default}
                onChange={(v) => set("is_default", v)}
              />
            </label>
          </FormRow>
        </section>

        {/* 删除按钮（仅编辑模式） */}
        {isEdit && (
          <section className="mx-2.5 mt-2">
            <button
              type="button"
              disabled={removeMu.isPending}
              onClick={async () => {
                const ok = await ask({
                  title: "删除该地址？",
                  description: `${form.recipient_name} · ${form.phone}`,
                  tone: "destructive",
                })
                if (ok) removeMu.mutate()
              }}
              className="inline-flex h-12 w-full items-center justify-center gap-1.5 rounded-full bg-rose-50 text-[14px] font-semibold text-rose-600 transition active:scale-[0.97] disabled:opacity-50"
            >
              <Trash2Icon className="size-4" />
              删除地址
            </button>
          </section>
        )}
      </main>
    </div>
  )
}

/* ───────────────────────── 子组件 ───────────────────────── */

function FormRow({
  label,
  children,
  last,
}: {
  label: string
  children: React.ReactNode
  last?: boolean
}) {
  return (
    <div
      className={cn(
        "flex flex-col gap-1.5 px-4 py-3",
        !last && "border-b border-black/[0.04]"
      )}
    >
      <span className="text-[11px] font-medium text-muted-foreground">
        {label}
      </span>
      {children}
    </div>
  )
}

function FieldInput({
  value,
  onChange,
  highlight,
  ...rest
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, "onChange"> & {
  value: string
  onChange: (v: string) => void
  highlight?: boolean
}) {
  return (
    <input
      type="text"
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className={cn(
        "h-10 w-full rounded-xl bg-[#fafafa] px-3 text-[16px] outline-none placeholder:text-muted-foreground",
        "transition-[box-shadow] duration-500",
        highlight && "shadow-[0_0_0_3px_rgba(34,197,94,0.30)]"
      )}
      {...rest}
    />
  )
}

function SwitchLite({
  checked,
  onChange,
}: {
  checked: boolean
  onChange: (v: boolean) => void
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      onClick={() => onChange(!checked)}
      className={cn(
        "relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors duration-200",
        checked ? "bg-[var(--brand-primary)]" : "bg-muted"
      )}
    >
      <span
        className={cn(
          "absolute top-0.5 size-5 rounded-full bg-white shadow transition-[left] duration-200 [transition-timing-function:cubic-bezier(0.22,1,0.36,1)]",
          checked ? "left-[1.375rem]" : "left-0.5"
        )}
      />
    </button>
  )
}

/* ───────────────────────── helpers ───────────────────────── */

function emptyForm(): AddressInput {
  return {
    recipient_name: "",
    phone: "",
    province: "",
    city: "",
    district: "",
    street: "",
    detail: "",
    raw_address: "",
    is_default: false,
    label_id: null,
  }
}

function rawAddressFromParts(p: {
  name: string
  phone: string
  province: string
  city: string
  district: string
  street: string
  detail: string
}): string {
  return [p.name, p.phone, p.province, p.city, p.district, p.street, p.detail]
    .filter(Boolean)
    .join(" ")
}

const editCss = `
@media (prefers-reduced-motion: reduce) {
  * { transition: none !important; }
}
`
