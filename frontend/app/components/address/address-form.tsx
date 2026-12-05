import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Loader2Icon, SparklesIcon, TagIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { Label } from "~/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Checkbox } from "~/components/ui/checkbox"
import { Separator } from "~/components/ui/separator"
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

import { AddressLabelManager } from "./address-label-manager"

type Props = {
  initial?: UserAddress | null
  onSaved: (a: UserAddress) => void
  onCancel: () => void
}

export function AddressForm({ initial, onSaved, onCancel }: Props) {
  const qc = useQueryClient()
  const [raw, setRaw] = React.useState("")
  const [highlight, setHighlight] = React.useState<Record<string, boolean>>({})
  const [form, setForm] = React.useState<AddressInput>(() => ({
    recipient_name: initial?.recipient_name ?? "",
    phone: initial?.phone ?? "",
    province: initial?.province ?? "",
    city: initial?.city ?? "",
    district: initial?.district ?? "",
    street: initial?.street ?? "",
    detail: initial?.detail ?? "",
    raw_address: initial?.raw_address ?? "",
    is_default: initial?.is_default ?? false,
    label_id: initial?.label_id ?? null,
  }))

  const labelsQuery = useQuery<UserAddressLabel[]>({
    queryKey: queryKeys.addresses.labels(),
    queryFn: () => addressLabelApi.list(),
  })
  const [labelManagerOpen, setLabelManagerOpen] = React.useState(false)

  const set = <K extends keyof AddressInput>(k: K, v: AddressInput[K]) =>
    setForm((s) => ({ ...s, [k]: v }))

  const parseMutation = useMutation({
    mutationFn: () => addressApi.parse(raw.trim()),
    onSuccess: (parsed) => {
      const next: AddressInput = {
        ...form,
        recipient_name: parsed.name || form.recipient_name,
        phone: parsed.phone || form.phone,
        province: parsed.province || form.province,
        city: parsed.city || form.city,
        district: parsed.district || form.district,
        street: parsed.street || form.street,
        detail: parsed.detail || form.detail,
        raw_address: raw,
      }
      setForm(next)
      const fields = [
        "recipient_name",
        "phone",
        "province",
        "city",
        "district",
        "street",
        "detail",
      ] as const
      const high: Record<string, boolean> = {}
      for (const k of fields) high[k] = true
      setHighlight(high)
      window.setTimeout(() => setHighlight({}), 900)
      const missingRegion = !parsed.province || !parsed.city
      if (missingRegion) {
        toast.warning("未能拆分省/市，请手动核对")
      } else {
        toast.success("识别成功，请核对各字段")
      }
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "识别失败")
    },
  })

  const saveMutation = useMutation({
    mutationFn: () =>
      initial
        ? addressApi.update(initial.id, form)
        : addressApi.create(form),
    onSuccess: (row) => {
      qc.invalidateQueries({ queryKey: queryKeys.addresses.me() })
      toast.success(initial ? "已更新" : "已添加")
      onSaved(row)
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "保存失败")
    },
  })

  const fieldClass = (k: string) =>
    cn(
      "transition-colors duration-500 motion-reduce:transition-none",
      highlight[k] && "bg-amber-50 ring-1 ring-inset ring-amber-300/50",
    )

  const labels = labelsQuery.data ?? []
  const currentLabel = labels.find((l) => l.id === form.label_id)

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (!form.recipient_name || !form.phone || !form.detail) {
          toast.error("请补全姓名、手机、详细地址")
          return
        }
        if (!/^1[3-9]\d{9}$/.test(form.phone)) {
          toast.error("手机号格式不正确")
          return
        }
        saveMutation.mutate()
      }}
    >
      {/* 智能识别 */}
      <div className="rounded-xl bg-muted/40 p-3">
        <div className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
          <SparklesIcon className="size-3.5" /> 智能识别
        </div>
        <textarea
          rows={3}
          value={raw}
          onChange={(e) => setRaw(e.target.value)}
          placeholder="粘贴整段地址，例如：张三 13800001111 广东省珠海市香洲区狮山路盘古茶庄"
          className="mt-2 w-full resize-none rounded-lg border bg-background p-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <div className="mt-2 flex items-center justify-between">
          <span className="text-[11px] text-muted-foreground">
            识别后下方字段会自动填充，可再修改。
          </span>
          <Button
            type="button"
            size="sm"
            variant="secondary"
            onClick={() => parseMutation.mutate()}
            disabled={!raw.trim() || parseMutation.isPending}
          >
            {parseMutation.isPending ? (
              <Loader2Icon className="animate-spin" />
            ) : (
              <SparklesIcon />
            )}
            {parseMutation.isPending ? "识别中…" : "识别地址"}
          </Button>
        </div>
      </div>

      <div className="relative">
        <Separator />
        <span className="absolute top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 bg-background px-2 text-[11px] text-muted-foreground">
          或手动填写
        </span>
      </div>

      <div className="grid grid-cols-2 gap-3">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="addr-name">姓名 *</Label>
          <Input
            id="addr-name"
            value={form.recipient_name}
            onChange={(e) => set("recipient_name", e.target.value)}
            className={fieldClass("recipient_name")}
            maxLength={60}
            autoComplete="name"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="addr-phone">手机 *</Label>
          <Input
            id="addr-phone"
            value={form.phone}
            onChange={(e) => set("phone", e.target.value)}
            className={fieldClass("phone")}
            maxLength={32}
            inputMode="tel"
            autoComplete="tel"
          />
        </div>
      </div>

      <div className="grid grid-cols-3 gap-3">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="addr-prov">省 *</Label>
          <Input
            id="addr-prov"
            value={form.province}
            onChange={(e) => set("province", e.target.value)}
            className={fieldClass("province")}
            autoComplete="address-level1"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="addr-city">市 *</Label>
          <Input
            id="addr-city"
            value={form.city}
            onChange={(e) => set("city", e.target.value)}
            className={fieldClass("city")}
            autoComplete="address-level2"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="addr-dist">区</Label>
          <Input
            id="addr-dist"
            value={form.district ?? ""}
            onChange={(e) => set("district", e.target.value)}
            className={fieldClass("district")}
            autoComplete="address-level3"
          />
        </div>
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="addr-street">街道</Label>
        <Input
          id="addr-street"
          value={form.street ?? ""}
          onChange={(e) => set("street", e.target.value)}
          className={fieldClass("street")}
          autoComplete="address-line2"
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="addr-detail">详细地址 *</Label>
        <Input
          id="addr-detail"
          value={form.detail}
          onChange={(e) => set("detail", e.target.value)}
          className={fieldClass("detail")}
          maxLength={255}
          autoComplete="street-address"
        />
      </div>

      <div className="flex flex-wrap items-center gap-3">
        <div className="flex items-center gap-2">
          <Label className="text-xs text-muted-foreground">标签</Label>
          {labels.length === 0 ? (
            <span className="text-xs text-muted-foreground">（暂无）</span>
          ) : (
            <Select
              value={form.label_id != null ? String(form.label_id) : "none"}
              onValueChange={(v) =>
                set("label_id", v === "none" ? null : Number(v))
              }
            >
              <SelectTrigger size="sm" className="h-8 w-[160px] text-sm">
                <SelectValue placeholder="不打标签" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">不打标签</SelectItem>
                {labels.map((l) => (
                  <SelectItem key={l.id} value={String(l.id)}>
                    <span className="flex items-center gap-2">
                      <span
                        aria-hidden
                        className="size-2 rounded-full"
                        style={{ backgroundColor: l.color }}
                      />
                      {l.name}
                    </span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
          {currentLabel && (
            <span
              className="size-2.5 rounded-full"
              style={{ backgroundColor: currentLabel.color }}
              aria-hidden
            />
          )}
        </div>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => setLabelManagerOpen(true)}
        >
          <TagIcon /> 管理标签
        </Button>
      </div>

      <label className="flex items-center gap-2 text-sm">
        <Checkbox
          checked={!!form.is_default}
          onCheckedChange={(v) => set("is_default", !!v)}
        />
        设为默认地址
      </label>

      <div className="mt-2 flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onCancel}>
          取消
        </Button>
        <Button type="submit" disabled={saveMutation.isPending}>
          {saveMutation.isPending && <Loader2Icon className="animate-spin" />}
          保存地址
        </Button>
      </div>

      <AddressLabelManager
        open={labelManagerOpen}
        onOpenChange={setLabelManagerOpen}
      />
    </form>
  )
}
