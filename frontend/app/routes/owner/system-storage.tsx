import * as React from "react"
import { StorageCOSPanel } from "~/components/owner/storage-cos-panel"
import { StorageMigrationPanel } from "~/components/owner/storage-migration-panel"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckCircle2Icon,
  ChevronDownIcon,
  CircleSlashIcon,
  CloudIcon,
  CopyIcon,
  DatabaseIcon,
  GlobeIcon,
  KeyRoundIcon,
  Loader2Icon,
  PlugZapIcon,
  RotateCcwIcon,
  SaveIcon,
  ServerIcon,
  SlidersHorizontalIcon,
  TriangleAlertIcon,
  XCircleIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Field, FieldDescription, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { Skeleton } from "~/components/ui/skeleton"
import { Switch } from "~/components/animate-ui/components/base/switch"
import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import {
  BACKEND_LABEL,
  DELIVERY_LABEL,
  SECRET_CLEAR,
  SECRET_MASK,
  STORAGE_CLASSES,
  SUBSYSTEM_LABEL,
  formatBytes,
  storageApi,
  type StorageChecksumTrust,
  type StorageChecksumTrustState,
  type StorageSettings,
  type StorageSettingsView,
  type StorageTestResult,
} from "~/lib/api/storage"
import dayjs from "~/lib/dayjs"
import { cn } from "~/lib/utils"

const KEY = ["storage", "settings"] as const
const MiB = 1 << 20

/**
 * 存储与 CDN（超管）：S3 连接、CloudFront 签名下载、全局默认策略、COS 副本、迁移与对账。
 * 「测试连接」用页面上还没保存的设置真实地跑一遍上传 / 下载 / 签名 / CORS。
 */
export default function SystemStoragePage() {
  return (
    <SuperAdminGate>
      <div className="flex min-w-0 flex-col gap-5 p-6">
        <header>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            存储与 CDN
          </h1>
          <p className="mt-1 max-w-3xl text-sm text-pretty text-muted-foreground">
            文件存到 AWS
            S3，客户端拿服务端签发的短时地址直接上传（大文件分片），
            下载时由服务端签 CloudFront 地址直接从 CDN
            拉取。每个文件场景还可以单独设置，见
            <Link
              to="/owner/file-scenes"
              className="mx-1 underline underline-offset-2"
            >
              文件场景
            </Link>
            。
          </p>
        </header>
        <SettingsLoader />
        <StorageCOSPanel />
        <MigrationSection />
      </div>
    </SuperAdminGate>
  )
}

/** 迁移与对账：本地 / 数据库 → S3 的一键迁移、无引用对象、应用孤儿文件。 */
function MigrationSection() {
  return (
    <section className="flex flex-col gap-3">
      <h2 className="text-lg font-semibold tracking-tight">迁移与对账</h2>
      <StorageMigrationPanel />
    </section>
  )
}

function SettingsLoader() {
  const q = useQuery({ queryKey: KEY, queryFn: storageApi.get })
  if (q.isPending)
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-16 w-full rounded-2xl" />
        <Skeleton className="h-72 w-full rounded-2xl" />
        <Skeleton className="h-72 w-full rounded-2xl" />
      </div>
    )
  if (q.error)
    return (
      <p role="alert" className="text-sm text-destructive">
        读取失败：{q.error.message}
      </p>
    )
  return <Editor key={q.data.status.reloaded_at} view={q.data} />
}

function Editor({ view }: { view: StorageSettingsView }) {
  const qc = useQueryClient()
  const [s, setS] = React.useState<StorageSettings>(view.settings)
  const [results, setResults] = React.useState<StorageTestResult[] | null>(null)
  const dirty = JSON.stringify(s) !== JSON.stringify(view.settings)
  const s3Locked = view.file_managed.includes("s3")
  const cfLocked = view.file_managed.includes("cloudfront")

  const save = useMutation({
    mutationFn: () => storageApi.save(s),
    onSuccess: (v) => {
      qc.setQueryData(KEY, v)
      qc.invalidateQueries({ queryKey: ["storage", "policies"] })
      toast.success(
        v.status.error
          ? `已保存，但生效失败：${v.status.error}`
          : "已保存并生效"
      )
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const test = useMutation({
    mutationFn: () => storageApi.test(s),
    onSuccess: (r) => {
      setResults(r.results)
      // 只更新校验信任状态（reloaded_at 不变，编辑中的内容保留）。
      qc.setQueryData<StorageSettingsView>(KEY, (old) =>
        old ? { ...old, checksum_trust: r.checksum_trust } : old
      )
      const failed = r.results.filter((x) => x.level === "fail").length
      if (failed) toast.error(`有 ${failed} 项没有通过`)
      else toast.success("测试完成")
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const set = <K extends keyof StorageSettings>(
    k: K,
    patch: Partial<StorageSettings[K]>
  ) =>
    setS((prev) => ({
      ...prev,
      [k]: { ...(prev[k] as object), ...patch } as StorageSettings[K],
    }))

  return (
    <div className="flex flex-col gap-4">
      <StatusRibbon view={view} />

      <SectionCard
        icon={<DatabaseIcon className="size-4" />}
        title="S3 存储"
        badge={s3Locked ? "由配置文件管理" : undefined}
      >
        <div className="flex flex-col gap-4">
          <SwitchRow
            label="启用 S3"
            desc="关闭时所有文件读写都在本地磁盘；已经在 S3 上的文件会读不到"
            checked={s.s3.enabled}
            disabled={s3Locked}
            onChange={(v) => set("s3", { enabled: v })}
          />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField
              label="区域"
              hint="如 ap-northeast-1（东京）、ap-east-1（香港）"
              value={s.s3.region}
              disabled={s3Locked}
              onChange={(v) => set("s3", { region: v })}
            />
            <TextField
              label="桶名"
              value={s.s3.bucket}
              disabled={s3Locked}
              onChange={(v) => set("s3", { bucket: v })}
            />
            <TextField
              label="根前缀（可选）"
              hint="桶内所有对象放在这个前缀下，如 pointshop/"
              value={s.s3.prefix}
              disabled={s3Locked}
              onChange={(v) => set("s3", { prefix: v })}
            />
            <TextField
              label="服务端 Endpoint（可选）"
              hint="后端读写 S3 的地址，留空使用 AWS；兼容存储可填内网地址"
              value={s.s3.endpoint}
              disabled={s3Locked}
              onChange={(v) => set("s3", { endpoint: v })}
            />
            <TextField
              label="客户端访问 Endpoint（可选）"
              hint="直传与 S3 签名下载使用的完整地址，如 https://objects.example.com；留空沿用服务端地址。CloudFront 下载域名在下方单独设置"
              value={s.s3.public_endpoint || ""}
              disabled={s3Locked}
              onChange={(v) => set("s3", { public_endpoint: v })}
            />
            <TextField
              label="Access Key ID"
              hint="留空使用服务器的 AWS 默认凭据（环境变量 / 实例角色）"
              value={s.s3.access_key_id}
              disabled={s3Locked}
              onChange={(v) => set("s3", { access_key_id: v })}
            />
            <SecretField
              label="Secret Access Key"
              value={s.s3.secret_access_key}
              disabled={s3Locked}
              onChange={(v) => set("s3", { secret_access_key: v })}
            />
            <Field>
              <FieldLabel>默认存储类别</FieldLabel>
              <Select
                value={s.s3.storage_class || "STANDARD"}
                onValueChange={(v) =>
                  set("s3", { storage_class: v === "STANDARD" ? "" : v })
                }
              >
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {STORAGE_CLASSES.map(([v, l]) => (
                    <SelectItem key={v} value={v}>
                      {l}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <FieldDescription>
                小文件多时保持标准：低频类别有 128 KB 计费下限和取回费
              </FieldDescription>
            </Field>
            <Field>
              <FieldLabel>服务端加密</FieldLabel>
              <Select
                value={s.s3.sse || "none"}
                onValueChange={(v) => set("s3", { sse: v === "none" ? "" : v })}
              >
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">跟随桶默认（推荐）</SelectItem>
                  <SelectItem value="AES256">SSE-S3（AES256）</SelectItem>
                  <SelectItem value="aws:kms">SSE-KMS</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            {s.s3.sse === "aws:kms" && (
              <TextField
                label="KMS Key ID"
                value={s.s3.kms_key_id}
                onChange={(v) => set("s3", { kms_key_id: v })}
              />
            )}
          </div>
          <SwitchRow
            label="Path-style 访问"
            desc="https://endpoint/桶/对象；只有兼容存储需要"
            checked={s.s3.path_style}
            disabled={s3Locked}
            onChange={(v) => set("s3", { path_style: v })}
          />
        </div>
      </SectionCard>

      <SectionCard
        icon={<CloudIcon className="size-4" />}
        title={view.status.cdn_provider === "edgeone" ? "CloudFront（已由 EdgeOne 替代）" : "CloudFront 签名下载"}
        badge={cfLocked ? "由配置文件管理" : undefined}
      >
        <div className="flex flex-col gap-4">
          <SwitchRow
            label="启用 CloudFront"
            desc="关闭时下载使用 S3 预签名地址"
            checked={s.cloudfront.enabled}
            disabled={cfLocked}
            onChange={(v) => set("cloudfront", { enabled: v })}
          />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField
              label="下载域名"
              hint="独立文件域名，如 files.example.com，需绑定到 CloudFront 分发并配置证书；主站无需配置 /files 转发"
              value={s.cloudfront.domain}
              disabled={cfLocked}
              onChange={(v) => set("cloudfront", { domain: v })}
            />
            <TextField
              label="公钥 ID"
              hint="CloudFront → 公钥 里的 ID（属于受信任密钥组）"
              value={s.cloudfront.key_pair_id}
              disabled={cfLocked}
              onChange={(v) => set("cloudfront", { key_pair_id: v })}
            />
            <TextField
              label="分发 ID"
              hint="用于刷新缓存与读取 CloudFront 指标"
              value={s.cloudfront.distribution_id}
              disabled={cfLocked}
              onChange={(v) => set("cloudfront", { distribution_id: v })}
            />
            <TextField
              label="路径前缀（可选）"
              hint="分发设置了 Origin Path 时填同样的值"
              value={s.cloudfront.path_prefix}
              disabled={cfLocked}
              onChange={(v) => set("cloudfront", { path_prefix: v })}
            />
          </div>
          <SecretField
            label="签名私钥（RSA PEM）"
            multiline
            value={s.cloudfront.private_key}
            disabled={cfLocked}
            onChange={(v) => set("cloudfront", { private_key: v })}
          />
        </div>
      </SectionCard>

      <SectionCard
        icon={<SlidersHorizontalIcon className="size-4" />}
        title="默认策略"
        desc="文件场景没有单独设置时使用"
      >
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <Field>
            <FieldLabel>新文件存到</FieldLabel>
            <Select
              value={s.defaults.backend}
              onValueChange={(v) =>
                set("defaults", { backend: v as "local" | "s3" })
              }
            >
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="local">本地磁盘</SelectItem>
                <SelectItem value="s3">S3</SelectItem>
              </SelectContent>
            </Select>
            <FieldDescription>
              已有文件不受影响；搬到 S3 用本页下方的迁移
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel>下载方式</FieldLabel>
            <Select
              value={s.defaults.delivery}
              onValueChange={(v) =>
                set("defaults", {
                  delivery: v as StorageSettings["defaults"]["delivery"],
                })
              }
            >
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {(["cdn_signed", "s3_presigned", "proxy"] as const).map((d) => (
                  <SelectItem key={d} value={d}>
                    {DELIVERY_LABEL[d]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FieldDescription>
              按查看者加水印的文件始终由服务端处理
            </FieldDescription>
          </Field>
          <NumberField
            label="上传地址有效期（秒）"
            value={s.defaults.upload_url_ttl}
            onChange={(v) => set("defaults", { upload_url_ttl: v })}
          />
          <NumberField
            label="下载地址有效期（秒）"
            value={s.defaults.download_url_ttl}
            onChange={(v) => set("defaults", { download_url_ttl: v })}
          />
          <NumberField
            label="下载地址取整（秒）"
            hint="同一时间窗内签出相同地址，浏览器与 CDN 缓存更有效；0 = 不取整"
            value={s.defaults.url_quantize ?? 300}
            onChange={(v) => set("defaults", { url_quantize: v })}
          />
          <NumberField
            label="单次上传上限（MiB）"
            hint="超过就分片上传"
            value={Math.round(s.defaults.single_put_max / MiB)}
            onChange={(v) => set("defaults", { single_put_max: v * MiB })}
          />
          <NumberField
            label="分片大小（MiB）"
            hint="5–512"
            value={Math.round(s.defaults.part_size / MiB)}
            onChange={(v) => set("defaults", { part_size: v * MiB })}
          />
          <TextField
            label="Cache-Control（可选）"
            hint="写入对象时附带，如 public, max-age=31536000, immutable"
            value={s.defaults.cache_control}
            onChange={(v) => set("defaults", { cache_control: v })}
          />
        </div>
        <div className="mt-4 flex flex-wrap gap-3">
          <SwitchRow
            label="允许客户端直传"
            desc="关闭后上传都经过服务端中转"
            checked={s.defaults.direct_upload ?? true}
            onChange={(v) => set("defaults", { direct_upload: v })}
          />
        </div>
      </SectionCard>

      <SectionCard
        icon={<GlobeIcon className="size-4" />}
        title="网页来源（CORS）"
        desc="测试连接时检查，并用于生成桶的 CORS 配置"
      >
        <Field>
          <FieldLabel>允许的来源（每行一个）</FieldLabel>
          <textarea
            className="min-h-20 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-sm shadow-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
            value={s.cors_origins.join("\n")}
            placeholder="https://shop.example.com"
            onChange={(e) =>
              setS((p) => ({
                ...p,
                cors_origins: e.target.value
                  .split(/\n|,/)
                  .map((x) => x.trim())
                  .filter(Boolean),
              }))
            }
          />
        </Field>
      </SectionCard>

      <Templates />
      <Policies />

      <ActionBar
        dirty={dirty}
        saving={save.isPending}
        testing={test.isPending}
        results={results}
        trust={view.checksum_trust}
        onTest={() => test.mutate()}
        onReset={() => {
          setS(view.settings)
          setResults(null)
        }}
        onSave={() => save.mutate()}
      />
    </div>
  )
}

function StatusRibbon({ view }: { view: StorageSettingsView }) {
  const st = view.status
  return (
    <Card
      className={cn(
        "flex-row flex-wrap items-center gap-x-5 gap-y-2 rounded-2xl border-0 px-5 py-3 shadow-none",
        st.error ? "bg-destructive/10" : "bg-foreground/[0.03]"
      )}
    >
      <StatusPill on={st.s3_active} label="S3" />
      <StatusPill on={st.cloudfront_active || st.cdn_provider === "edgeone"} label={st.cdn_provider === "edgeone" ? "EdgeOne" : "CloudFront"} />
      {st.cdn_provider === "edgeone" && <span className="text-xs text-muted-foreground">{st.cdn_domain} · 签名下载由部署配置管理</span>}
      <span className="text-xs text-muted-foreground">
        新文件默认存到 {BACKEND_LABEL[view.settings.defaults.backend]}
      </span>
      {st.error && (
        <span className="flex items-center gap-1.5 text-sm text-destructive">
          <TriangleAlertIcon className="size-4" />
          {st.error}
        </span>
      )}
    </Card>
  )
}

function StatusPill({ on, label }: { on: boolean; label: string }) {
  return (
    <span className="flex items-center gap-1.5 text-sm font-medium">
      {on ? (
        <CheckCircle2Icon className="size-4 text-emerald-600 dark:text-emerald-400" />
      ) : (
        <CircleSlashIcon className="size-4 text-muted-foreground" />
      )}
      {label} {on ? "已生效" : "未启用"}
    </span>
  )
}

function SectionCard({
  icon,
  title,
  badge,
  desc,
  children,
}: {
  icon: React.ReactNode
  title: string
  badge?: string
  desc?: string
  children: React.ReactNode
}) {
  return (
    <Card className="gap-0 rounded-2xl border-0 p-5 shadow-none">
      <header className="mb-4 flex flex-wrap items-center gap-2">
        {icon}
        <h2 className="text-[15px] font-semibold tracking-tight">{title}</h2>
        {badge && (
          <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
            {badge}
          </Badge>
        )}
        {desc && (
          <span className="ml-auto text-[11px] text-muted-foreground">
            {desc}
          </span>
        )}
      </header>
      {children}
    </Card>
  )
}

function SwitchRow({
  label,
  desc,
  checked,
  onChange,
  disabled,
}: {
  label: string
  desc?: string
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}) {
  return (
    <label
      className={cn(
        "flex min-w-[220px] flex-1 cursor-pointer items-center justify-between gap-3 rounded-xl bg-foreground/[0.03] px-3.5 py-2.5 transition-colors hover:bg-foreground/[0.06]",
        disabled && "cursor-not-allowed opacity-60"
      )}
    >
      <span className="flex flex-col gap-0.5">
        <span className="text-sm font-medium">{label}</span>
        {desc && (
          <span className="text-[11px] text-pretty text-muted-foreground">
            {desc}
          </span>
        )}
      </span>
      <span className="grid size-10 shrink-0 place-items-center">
        <Switch
          checked={checked}
          onCheckedChange={onChange}
          disabled={disabled}
        />
      </span>
    </label>
  )
}

function TextField({
  label,
  hint,
  value,
  onChange,
  disabled,
}: {
  label: string
  hint?: string
  value: string
  onChange: (v: string) => void
  disabled?: boolean
}) {
  const id = React.useId()
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        value={value}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value)}
      />
      {hint && <FieldDescription>{hint}</FieldDescription>}
    </Field>
  )
}

function NumberField({
  label,
  hint,
  value,
  onChange,
}: {
  label: string
  hint?: string
  value: number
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
        value={Number.isFinite(value) ? value : 0}
        onChange={(e) => onChange(Math.max(0, Number(e.target.value) || 0))}
      />
      {hint && <FieldDescription>{hint}</FieldDescription>}
    </Field>
  )
}

/** 密钥：已保存时显示「已保存」，可以替换或清空；不会把明文发回页面。 */
function SecretField({
  label,
  value,
  onChange,
  multiline,
  disabled,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  multiline?: boolean
  disabled?: boolean
}) {
  const id = React.useId()
  const saved = value === SECRET_MASK
  const cleared = value === SECRET_CLEAR
  return (
    <Field>
      <FieldLabel htmlFor={id} className="flex items-center gap-2">
        <KeyRoundIcon className="size-3.5" />
        {label}
        {saved && (
          <Badge variant="secondary" className="h-5 px-1.5 text-[10px]">
            已保存
          </Badge>
        )}
      </FieldLabel>
      {saved || cleared ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm text-muted-foreground">
            {saved ? "已保存（不显示内容）" : "保存后清空"}
          </span>
          {!disabled && (
            <>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => onChange("")}
              >
                替换
              </Button>
              {saved ? (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => onChange(SECRET_CLEAR)}
                >
                  清空
                </Button>
              ) : (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => onChange(SECRET_MASK)}
                >
                  撤销
                </Button>
              )}
            </>
          )}
        </div>
      ) : multiline ? (
        <textarea
          id={id}
          disabled={disabled}
          className="min-h-28 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs shadow-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
          placeholder="-----BEGIN RSA PRIVATE KEY-----"
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : (
        <Input
          id={id}
          type="password"
          autoComplete="off"
          disabled={disabled}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </Field>
  )
}

function Templates() {
  const [open, setOpen] = React.useState(false)
  const q = useQuery({
    queryKey: ["storage", "templates"],
    queryFn: storageApi.templates,
    enabled: open,
  })
  return (
    <Card className="rounded-2xl border-0 p-0 shadow-none">
      <button
        type="button"
        className="flex w-full items-center gap-2 px-5 py-4 text-left"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
      >
        <ServerIcon className="size-4" />
        <span className="text-[15px] font-semibold tracking-tight">
          AWS 配置模板
        </span>
        <span className="text-[11px] text-muted-foreground">
          IAM 权限、桶 CORS、OAC 桶策略、生命周期、CloudFront 设置
        </span>
        <ChevronDownIcon
          className={cn(
            "ml-auto size-4 transition-transform",
            open && "rotate-180"
          )}
        />
      </button>
      {open && (
        <div className="flex flex-col gap-4 px-5 pb-5">
          {q.isPending ? (
            <Skeleton className="h-40 w-full rounded-xl" />
          ) : q.error ? (
            <p className="text-sm text-destructive">
              读取失败：{q.error.message}
            </p>
          ) : (
            q.data.templates.map((t) => (
              <div key={t.key} className="flex min-w-0 flex-col gap-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="text-sm font-medium">{t.title}</h3>
                  <span className="text-xs text-muted-foreground">
                    {t.where}
                  </span>
                  <Button
                    size="sm"
                    variant="ghost"
                    className="ml-auto"
                    onClick={() => {
                      navigator.clipboard
                        ?.writeText(t.body)
                        .then(() => toast.success("已复制"))
                    }}
                  >
                    <CopyIcon /> 复制
                  </Button>
                </div>
                {t.notes && (
                  <p className="text-xs text-pretty text-muted-foreground">
                    {t.notes}
                  </p>
                )}
                <pre className="max-h-72 w-0 min-w-full overflow-auto rounded-lg bg-muted/60 p-3 text-xs whitespace-pre-wrap">
                  {t.body}
                </pre>
              </div>
            ))
          )}
        </div>
      )}
    </Card>
  )
}

function Policies() {
  const q = useQuery({
    queryKey: ["storage", "policies"],
    queryFn: storageApi.policies,
  })
  return (
    <SectionCard
      icon={<SlidersHorizontalIcon className="size-4" />}
      title="各场景实际生效的策略"
      desc="在文件场景页单独修改"
    >
      {q.isPending ? (
        <Skeleton className="h-32 w-full rounded-xl" />
      ) : q.error ? (
        <p className="text-sm text-destructive">读取失败：{q.error.message}</p>
      ) : (
        <div className="w-0 min-w-full overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted-foreground">
              <tr>
                <th className="py-2 pr-3 font-medium">场景</th>
                <th className="py-2 pr-3 font-medium">存到</th>
                <th className="py-2 pr-3 font-medium">下载</th>
                <th className="py-2 pr-3 font-medium">直传</th>
                <th className="py-2 pr-3 font-medium">有效期（上传 / 下载）</th>
                <th className="py-2 pr-3 font-medium">分片</th>
                <th className="py-2 font-medium">说明</th>
              </tr>
            </thead>
            <tbody>
              {q.data.policies.map((p) => (
                <tr key={p.scene} className="border-t align-top">
                  <td className="py-2 pr-3">
                    <p className="font-mono text-xs">{p.scene}</p>
                    {p.subsystem !== "files" && (
                      <p className="text-xs text-muted-foreground">
                        {SUBSYSTEM_LABEL[p.subsystem] ?? p.subsystem}
                      </p>
                    )}
                  </td>
                  <td className="py-2 pr-3 whitespace-nowrap">
                    {BACKEND_LABEL[p.backend]}
                    {p.storage_class && p.backend === "s3" && (
                      <span className="ml-1 text-xs text-muted-foreground">
                        {p.storage_class}
                      </span>
                    )}
                  </td>
                  <td className="py-2 pr-3 whitespace-nowrap">
                    {DELIVERY_LABEL[p.delivery]}
                  </td>
                  <td className="py-2 pr-3">{p.direct_upload ? "是" : "否"}</td>
                  <td className="py-2 pr-3 whitespace-nowrap tabular-nums">
                    {p.upload_url_ttl}s / {p.download_url_ttl}s
                  </td>
                  <td className="py-2 pr-3 whitespace-nowrap tabular-nums">
                    &gt;{formatBytes(p.single_put_max)} ·{" "}
                    {formatBytes(p.part_size)}
                  </td>
                  <td className="py-2 text-xs text-muted-foreground">
                    {(p.notes ?? []).join("；") || "—"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </SectionCard>
  )
}

const LEVEL_ICON = {
  ok: (
    <CheckCircle2Icon className="size-4 text-emerald-600 dark:text-emerald-400" />
  ),
  warn: (
    <TriangleAlertIcon className="size-4 text-amber-600 dark:text-amber-400" />
  ),
  fail: <XCircleIcon className="size-4 text-destructive" />,
  skip: <CircleSlashIcon className="size-4 text-muted-foreground" />,
}

/** 单次直传完成时是否回读：取决于当前生效的 S3 设置有没有经测试连接确认「存储会校验 SHA-256」。 */
function ChecksumTrustNote({
  trust,
  dirty,
}: {
  trust: StorageChecksumTrust
  dirty: boolean
}) {
  if (trust.state === "inactive") return null
  const at = trust.tested_at
    ? `（${dayjs(trust.tested_at).format("YYYY-MM-DD HH:mm")} 测试）`
    : ""
  const note: Record<
    Exclude<StorageChecksumTrustState, "inactive">,
    { level: StorageTestResult["level"]; text: string }
  > = {
    enforcing: {
      level: "ok",
      text: `已确认存储会校验 SHA-256${at}：单次直传完成时直接采用存储校验过的值，不再回读。改动 S3 设置后需要重新测试。`,
    },
    not_enforcing: {
      level: "warn",
      text: `存储没有通过 SHA-256 校验测试${at}：单次直传完成时由服务端回读一遍对象核对。`,
    },
    untested: {
      level: "skip",
      text: "当前 S3 设置还没有测试过：单次直传完成时由服务端回读核对。点「测试连接」确认存储会校验后可以省去回读。",
    },
    stale: {
      level: "warn",
      text: "最近一次测试针对的是另一组 S3 设置（或之后改过设置）：单次直传完成时由服务端回读核对。保存后重新测试连接即可。",
    },
  }
  const n = note[trust.state]
  return (
    <p className="flex items-start gap-2 px-1 text-xs text-pretty text-muted-foreground">
      <span className="mt-px shrink-0">{LEVEL_ICON[n.level]}</span>
      <span>
        <span className="font-medium text-foreground">直传校验</span>
        <span className="ml-2">{n.text}</span>
        {dirty && <span className="ml-1">（按已保存的设置）</span>}
      </span>
    </p>
  )
}

function ActionBar({
  dirty,
  saving,
  testing,
  results,
  trust,
  onTest,
  onReset,
  onSave,
}: {
  dirty: boolean
  saving: boolean
  testing: boolean
  results: StorageTestResult[] | null
  trust: StorageChecksumTrust
  onTest: () => void
  onReset: () => void
  onSave: () => void
}) {
  return (
    <div className="sticky bottom-3 z-10 flex flex-col gap-3 rounded-2xl bg-background/90 p-3 shadow-[0_8px_24px_-12px_rgba(0,0,0,0.18)] backdrop-blur dark:shadow-[0_8px_24px_-12px_rgba(0,0,0,0.6)]">
      <ChecksumTrustNote trust={trust} dirty={dirty} />
      {results && (
        <ul className="flex max-h-64 flex-col gap-1.5 overflow-y-auto px-1 text-sm">
          {results.map((r, i) => (
            <li key={i} className="flex items-start gap-2">
              <span className="mt-0.5 shrink-0">{LEVEL_ICON[r.level]}</span>
              <span className="min-w-0">
                <span className="font-medium">{r.check}</span>
                <span className="ml-2 text-xs text-muted-foreground tabular-nums">
                  {r.ms} ms
                </span>
                <span className="block text-xs text-pretty text-muted-foreground">
                  {r.detail}
                </span>
              </span>
            </li>
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <span className="mr-auto pl-1 text-xs text-muted-foreground">
          {testing
            ? "正在测试：会在桶里写入并删除几个小文件…"
            : dirty
              ? "有未保存的修改"
              : "所有修改已保存"}
        </span>
        <Button variant="outline" onClick={onTest} disabled={testing}>
          {testing ? <Loader2Icon className="animate-spin" /> : <PlugZapIcon />}
          测试连接
        </Button>
        <Button variant="ghost" onClick={onReset} disabled={!dirty || saving}>
          <RotateCcwIcon /> 还原
        </Button>
        <Button onClick={onSave} disabled={!dirty || saving}>
          {saving ? <Loader2Icon className="animate-spin" /> : <SaveIcon />}
          保存
        </Button>
      </div>
    </div>
  )
}
