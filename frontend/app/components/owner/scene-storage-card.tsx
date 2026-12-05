import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { CloudIcon, InfoIcon } from "lucide-react"

import { Field, FieldDescription, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import type { SceneStorage } from "~/lib/api/files"
import {
  BACKEND_LABEL,
  DELIVERY_LABEL,
  STORAGE_CLASSES,
  formatBytes,
  storageApi,
} from "~/lib/api/storage"
import { useAuth } from "~/lib/auth"

const MiB = 1 << 20
const INHERIT = "__inherit__"

/**
 * 文件场景表单里的「存储与 CDN」：每项都可以留空继承「存储与 CDN」页的默认值。
 * 超管能看到这个场景当前实际生效的策略（其他管理员拿不到策略接口，只显示设置项）。
 */
export function SceneStorageCard({
  sceneCode,
  visibility,
  value,
  onChange,
}: {
  sceneCode?: string
  visibility: string
  value: SceneStorage
  onChange: (v: SceneStorage) => void
}) {
  const { isSuperAdmin } = useAuth()
  const policies = useQuery({
    queryKey: ["storage", "policies"],
    queryFn: storageApi.policies,
    enabled: isSuperAdmin && !!sceneCode,
    staleTime: 30_000,
  })
  const effective = policies.data?.policies.find((p) => p.scene === sceneCode)
  const set = (patch: Partial<SceneStorage>) => onChange({ ...value, ...patch })

  return (
    <div className="flex flex-col gap-4 rounded-xl border p-4">
      <div className="flex items-center gap-2">
        <CloudIcon className="size-4" />
        <span className="text-sm font-medium">存储与 CDN</span>
        <span className="text-xs text-muted-foreground">
          留空 = 继承默认设置
        </span>
      </div>

      {effective && (
        <div className="flex gap-2 rounded-lg bg-muted/50 p-3 text-xs text-pretty">
          <InfoIcon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
          <span>
            当前生效：存到 {BACKEND_LABEL[effective.backend]}
            {effective.backend === "s3" && effective.storage_class
              ? `（${effective.storage_class}）`
              : ""}
            ，下载用{DELIVERY_LABEL[effective.delivery]}，
            {effective.direct_upload ? "允许直传" : "上传经服务端中转"}
            ，上传地址 {effective.upload_url_ttl}s / 下载地址{" "}
            {effective.download_url_ttl}s， 超过{" "}
            {formatBytes(effective.single_put_max)} 分片（每片{" "}
            {formatBytes(effective.part_size)}）
            {effective.expire_days
              ? `，${effective.expire_days} 天后自动删除`
              : ""}
            {effective.notes?.length ? `。${effective.notes.join("；")}` : "。"}
          </span>
        </div>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        <InheritSelect
          label="存到"
          value={value.backend ?? ""}
          options={[
            ["local", "本地磁盘"],
            ["s3", "S3"],
          ]}
          onChange={(v) => set({ backend: v as SceneStorage["backend"] })}
        />
        <InheritSelect
          label="下载方式"
          hint="按查看者加水印的图片始终由服务端处理"
          value={value.delivery ?? ""}
          options={[
            ["cdn_signed", DELIVERY_LABEL.cdn_signed],
            ...(visibility === "public"
              ? ([["cdn_public", "CloudFront 长期地址（可长期缓存）"]] as [
                  string,
                  string,
                ][])
              : []),
            ["s3_presigned", DELIVERY_LABEL.s3_presigned],
            ["proxy", DELIVERY_LABEL.proxy],
          ]}
          onChange={(v) => set({ delivery: v as SceneStorage["delivery"] })}
        />
        <InheritSelect
          label="存储类别"
          value={value.storage_class ?? ""}
          options={STORAGE_CLASSES.map(([v, l]) => [v, l] as [string, string])}
          onChange={(v) => set({ storage_class: v })}
        />
        <InheritSelect
          label="允许客户端直传"
          value={
            value.direct_upload === true
              ? "on"
              : value.direct_upload === false
                ? "off"
                : ""
          }
          options={[
            ["on", "允许"],
            ["off", "不允许（经服务端中转）"],
          ]}
          onChange={(v) => set({ direct_upload: v === "" ? null : v === "on" })}
        />
        <InheritSelect
          label="默认打开方式"
          value={value.content_disposition ?? ""}
          options={[
            ["inline", "在浏览器里打开"],
            ["attachment", "下载"],
          ]}
          onChange={(v) =>
            set({
              content_disposition: v as SceneStorage["content_disposition"],
            })
          }
        />
        <InheritSelect
          label="服务端加密"
          value={value.sse ?? ""}
          options={[
            ["AES256", "SSE-S3（AES256）"],
            ["aws:kms", "SSE-KMS"],
          ]}
          onChange={(v) => set({ sse: v as SceneStorage["sse"] })}
        />
        {value.sse === "aws:kms" && (
          <TextInput
            label="KMS Key ID"
            value={value.kms_key_id ?? ""}
            onChange={(v) => set({ kms_key_id: v })}
          />
        )}
        <TextInput
          label="对象 key 前缀"
          hint="新文件放在这个前缀下，如 avatars"
          value={value.key_prefix ?? ""}
          onChange={(v) => set({ key_prefix: v })}
        />
        <NumInput
          label="上传地址有效期（秒）"
          value={value.upload_url_ttl}
          onChange={(v) => set({ upload_url_ttl: v })}
        />
        <NumInput
          label="下载地址有效期（秒）"
          hint="可撤销的内容建议短一些（如 300）"
          value={value.download_url_ttl}
          onChange={(v) => set({ download_url_ttl: v })}
        />
        <NumInput
          label="下载地址取整（秒）"
          value={value.url_quantize}
          onChange={(v) => set({ url_quantize: v })}
        />
        <NumInput
          label="单次上传上限（MiB）"
          hint="超过就分片上传"
          value={
            value.single_put_max
              ? Math.round(value.single_put_max / MiB)
              : undefined
          }
          onChange={(v) => set({ single_put_max: v ? v * MiB : 0 })}
        />
        <NumInput
          label="分片大小（MiB）"
          hint="5–512"
          value={
            value.part_size ? Math.round(value.part_size / MiB) : undefined
          }
          onChange={(v) => set({ part_size: v ? v * MiB : 0 })}
        />
        <NumInput
          label="自动删除（天）"
          hint="上传后多少天自动删除；空 = 不删除"
          value={value.expire_days}
          onChange={(v) => set({ expire_days: v })}
        />
        <TextInput
          label="Cache-Control"
          hint="写入对象时附带"
          value={value.cache_control ?? ""}
          onChange={(v) => set({ cache_control: v })}
        />
      </div>
    </div>
  )
}

function InheritSelect({
  label,
  hint,
  value,
  options,
  onChange,
}: {
  label: string
  hint?: string
  value: string
  options: [string, string][]
  onChange: (v: string) => void
}) {
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      <Select
        value={value || INHERIT}
        onValueChange={(v) => onChange(v === INHERIT ? "" : v)}
      >
        <SelectTrigger className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={INHERIT}>继承默认</SelectItem>
          {options.map(([v, l]) => (
            <SelectItem key={v} value={v}>
              {l}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {hint && <FieldDescription>{hint}</FieldDescription>}
    </Field>
  )
}

function TextInput({
  label,
  hint,
  value,
  onChange,
}: {
  label: string
  hint?: string
  value: string
  onChange: (v: string) => void
}) {
  const id = React.useId()
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        value={value}
        placeholder="继承默认"
        onChange={(e) => onChange(e.target.value)}
      />
      {hint && <FieldDescription>{hint}</FieldDescription>}
    </Field>
  )
}

function NumInput({
  label,
  hint,
  value,
  onChange,
}: {
  label: string
  hint?: string
  value?: number
  onChange: (v: number) => void
}) {
  const id = React.useId()
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type="number"
        min={0}
        placeholder="继承默认"
        value={value ? value : ""}
        onChange={(e) => onChange(Math.max(0, Number(e.target.value) || 0))}
      />
      {hint && <FieldDescription>{hint}</FieldDescription>}
    </Field>
  )
}
