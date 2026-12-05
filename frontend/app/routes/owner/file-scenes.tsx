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
import { Switch } from "~/components/animate-ui/components/base/switch"
import { cn } from "~/lib/utils"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { ApiError } from "~/lib/api"
import { filesApi, type FileScene, type FileSceneInput } from "~/lib/api/files"
import { BACKEND_LABEL, DELIVERY_LABEL, storageApi } from "~/lib/api/storage"
import { SceneStorageCard } from "~/components/owner/scene-storage-card"
import { useAuth } from "~/lib/auth"
import { watermarkApi } from "~/lib/api/watermark"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"

function humanSize(bytes: number) {
  const u = ["B", "KB", "MB", "GB"]
  let i = 0
  let n = bytes
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(n >= 10 || i === 0 ? 0 : 1)} ${u[i]}`
}

export default function FileScenesPage() {
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(
    null
  )

  const listQuery = useQuery({
    queryKey: queryKeys.fileScenes.list(),
    queryFn: () => filesApi.listScenes(),
  })

  // 当前活跃的水印库（全局只有一条 active key），用于在每个开启水印的场景行展示。
  const wmCfgQuery = useQuery({
    queryKey: ["system", "settings", "watermark"] as const,
    queryFn: () => watermarkApi.getConfig(),
    staleTime: 60_000,
  })
  const wmGloballyEnabled = wmCfgQuery.data?.config?.enabled ?? false
  const wmFixedGloballyEnabled =
    wmCfgQuery.data?.config?.fixed?.enabled ?? false
  const activeProvider = wmCfgQuery.data?.active_provider ?? ""

  const deleteMutation = useMutation({
    mutationFn: (id: number) => filesApi.deleteScene(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.fileScenes.all })
      toast.success("场景已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const handleCreate = () =>
    open({ title: "新建文件场景", content: <SceneForm onDone={close} /> })

  const handleEdit = (s: FileScene) =>
    open({
      title: `编辑 ${s.code}`,
      content: <SceneForm initial={s} onDone={close} />,
    })

  const handleDelete = async (s: FileScene) => {
    const ok = await ask({
      title: `删除场景 "${s.code}"？`,
      description: "已上传的文件不会被一同删除。",
      tone: "destructive",
    })
    if (ok) deleteMutation.mutate(s.id)
  }

  const items = listQuery.data
  // 各场景实际生效的存储策略（只有超管能读；其他管理员这一列显示「—」）。
  const { isSuperAdmin } = useAuth()
  const policyQuery = useQuery({
    queryKey: ["storage", "policies"],
    queryFn: storageApi.policies,
    enabled: isSuperAdmin,
    staleTime: 30_000,
  })
  const policyOf = (code: string) =>
    policyQuery.data?.policies.find((p) => p.scene === code)

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">文件场景</h1>
          <p className="text-sm text-muted-foreground">
            配置每个上传场景允许的类型、大小与访问权限。
            {listQuery.isPending
              ? " 加载中..."
              : ` 共 ${items?.length ?? 0} 个`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<FileScene>
        headerSlot={headerSlot}
        data={items}
        loading={listQuery.isPending}
        errorText={
          listQuery.isError
            ? listQuery.error instanceof ApiError
              ? listQuery.error.message
              : "加载失败"
            : null
        }
        rowId={(s) => s.id}
        emptyText='还没有场景，点击"新建场景"开始添加。'
        tabs={[
          { value: "all", label: "全部", filter: (s) => !s.is_system },
          {
            value: "public",
            label: "公开",
            filter: (s) => !s.is_system && s.visibility === "public",
          },
          {
            value: "auth",
            label: "登录可读",
            filter: (s) => !s.is_system && s.visibility === "authenticated",
          },
          {
            value: "role",
            label: "权限可读",
            filter: (s) => !s.is_system && s.visibility === "role",
          },
          {
            value: "system",
            label: "系统",
            filter: (s) => !!s.is_system,
          },
        ]}
        toolbar={
          <Button onClick={handleCreate}>
            <PlusIcon data-icon="inline-start" />
            新建场景
          </Button>
        }
        columns={[
          {
            id: "code",
            header: "代码",
            field: "code",
            cell: (s) => <span className="font-mono text-xs">{s.code}</span>,
          },
          {
            id: "name",
            header: "名称",
            field: "name",
            cell: (s) => <span className="font-medium">{s.name}</span>,
          },
          {
            id: "allowed_mimes",
            header: "允许类型",
            field: "allowed_mimes",
            cell: (s) => (
              <span className="truncate text-muted-foreground">
                {s.allowed_mimes || "任意"}
              </span>
            ),
          },
          {
            id: "max_bytes",
            header: "最大大小",
            field: "max_bytes",
            cell: (s) => (
              <span className="text-muted-foreground">
                {humanSize(s.max_bytes)}
              </span>
            ),
          },
          {
            id: "visibility",
            header: "可见性",
            cell: (s) => (
              <Badge
                variant={
                  s.visibility === "public"
                    ? "default"
                    : s.visibility === "authenticated"
                      ? "secondary"
                      : "outline"
                }
              >
                {s.visibility}
              </Badge>
            ),
          },
          {
            id: "watermark",
            header: "水印层",
            cell: (s) => {
              const fx = !!s.watermark_fixed_enabled
              const v = !!s.watermark_visible_enabled
              const b = !!s.watermark_blind_enabled
              const t = !!s.watermark_binary_enabled
              const anyOn = fx || v || b || t
              // 仅固定层（无暗水印、无动态明水印）且公开场景 → 产物字节一致，CDN 可缓存。
              const cdnReady =
                fx &&
                !v &&
                !b &&
                wmFixedGloballyEnabled &&
                s.visibility === "public"
              return (
                <div className="flex items-center gap-1.5">
                  <LayerDot tone="fixed" on={fx} />
                  <LayerDot tone="visible" on={v} />
                  <LayerDot tone="blind" on={b} />
                  <LayerDot tone="binary" on={t} />
                  {cdnReady && (
                    <Badge
                      variant="outline"
                      className="ml-1 border-teal-400/40 bg-teal-50 text-[10px] text-teal-700 dark:bg-teal-950/30 dark:text-teal-300"
                      title="仅固定文字水印 + 公开场景：产物对所有用户一致，CDN 可缓存、节省带宽"
                    >
                      CDN 可缓存
                    </Badge>
                  )}
                  {anyOn &&
                    !cdnReady &&
                    fx &&
                    !wmFixedGloballyEnabled &&
                    !v &&
                    !b && (
                      <Badge
                        variant="outline"
                        className="ml-1 border-amber-400/40 bg-amber-50 text-[10px] text-amber-700 dark:bg-amber-950/30 dark:text-amber-300"
                        title="场景已勾选固定文字水印，但其全局开关未开启，实际不会嵌入"
                      >
                        全局未开
                      </Badge>
                    )}
                  {(b || v) && !wmGloballyEnabled && (
                    <Badge
                      variant="outline"
                      className="ml-1 border-amber-400/40 bg-amber-50 text-[10px] text-amber-700 dark:bg-amber-950/30 dark:text-amber-300"
                      title="场景已勾选水印，但全局水印总开关处于关闭状态，实际不会嵌入"
                    >
                      全局未开
                    </Badge>
                  )}
                </div>
              )
            },
          },
          {
            id: "storage",
            header: "存储",
            cell: (s) => {
              const p = policyOf(s.code)
              if (!p) return <span className="text-muted-foreground">—</span>
              return (
                <span className="flex flex-col text-xs leading-tight">
                  <span className="font-medium">
                    {BACKEND_LABEL[p.backend]}
                  </span>
                  <span className="text-muted-foreground">
                    {DELIVERY_LABEL[p.delivery]}
                  </span>
                </span>
              )
            },
          },
          {
            id: "watermark_provider",
            header: "嵌入库",
            cell: (s) => {
              if (!s.watermark_blind_enabled || !wmGloballyEnabled) {
                return <span className="text-muted-foreground">—</span>
              }
              if (!activeProvider) {
                return (
                  <span className="text-xs text-amber-700">未生成密钥</span>
                )
              }
              return (
                <Badge variant="outline" className="font-mono text-[11px]">
                  {activeProvider}
                </Badge>
              )
            },
          },
          {
            id: "actions",
            header: "",
            width: 60,
            pin: "end",
            cell: (s) => (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm">
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onClick={() => handleEdit(s)}>
                      <PencilIcon /> 编辑
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                  {!s.is_system && (
                    <>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        onClick={() => handleDelete(s)}
                      >
                        <Trash2Icon /> 删除
                      </DropdownMenuItem>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            ),
          },
        ]}
      />
    </div>
  )
}

type SceneFormProps = {
  initial?: FileScene
  onDone: () => void
}

function SceneForm({ initial, onDone }: SceneFormProps) {
  const qc = useQueryClient()
  const [values, setValues] = React.useState<FileSceneInput & { code: string }>(
    () => ({
      code: initial?.code ?? "",
      name: initial?.name ?? "",
      allowed_mimes: initial?.allowed_mimes ?? "",
      allowed_exts: initial?.allowed_exts ?? "",
      max_bytes: initial?.max_bytes ?? 5 * 1024 * 1024,
      visibility: initial?.visibility ?? "authenticated",
      upload_perm: initial?.upload_perm ?? "",
      read_perm: initial?.read_perm ?? "",
      description: initial?.description ?? "",
      watermark_enabled: initial?.watermark_enabled ?? false,
      watermark_visible_enabled: initial?.watermark_visible_enabled ?? false,
      watermark_blind_enabled: initial?.watermark_blind_enabled ?? false,
      watermark_binary_enabled: initial?.watermark_binary_enabled ?? false,
      watermark_fixed_enabled: initial?.watermark_fixed_enabled ?? false,
      storage: initial?.storage ?? {},
    })
  )
  // 系统场景：只能改名称、说明与存储设置。
  const system = !!initial?.is_system
  const [error, setError] = React.useState<string | null>(null)

  const mutation = useMutation({
    mutationFn: (data: FileSceneInput) =>
      initial
        ? filesApi.updateScene(initial.id, data)
        : filesApi.createScene(data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.fileScenes.all })
      onDone()
    },
    onError: (e) => setError(e instanceof ApiError ? e.message : "保存失败"),
  })

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)
    if (!values.code.trim() || !values.name.trim()) {
      setError("代码与名称必填")
      return
    }
    if (!values.max_bytes || values.max_bytes <= 0) {
      setError("最大大小必须 > 0")
      return
    }
    mutation.mutate(values)
  }

  const set = <K extends keyof typeof values>(k: K, v: (typeof values)[K]) =>
    setValues((prev) => ({ ...prev, [k]: v }))

  return (
    <form id="scene-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="code">代码</FieldLabel>
          <Input
            id="code"
            value={values.code}
            onChange={(e) => set("code", e.target.value)}
            disabled={!!initial}
            required
          />
          <FieldDescription>不可重复，创建后不可修改</FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor="name">名称</FieldLabel>
          <Input
            id="name"
            value={values.name}
            onChange={(e) => set("name", e.target.value)}
            required
          />
        </Field>
        {system && (
          <p className="rounded-lg bg-muted/60 px-3 py-2 text-xs text-pretty text-muted-foreground">
            系统场景：保存{initial?.subsystem ? `「${initial.subsystem}」` : ""}
            这类内部文件的存储设置，只能修改名称、说明与存储设置。
          </p>
        )}
        <fieldset disabled={system} className="contents">
          <Field>
            <FieldLabel htmlFor="allowed_mimes">
              允许的 MIME（逗号分隔，可用 image/*）
            </FieldLabel>
            <Input
              id="allowed_mimes"
              value={values.allowed_mimes ?? ""}
              onChange={(e) => set("allowed_mimes", e.target.value)}
              placeholder="image/png,image/jpeg"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="allowed_exts">
              允许的扩展名（逗号分隔）
            </FieldLabel>
            <Input
              id="allowed_exts"
              value={values.allowed_exts ?? ""}
              onChange={(e) => set("allowed_exts", e.target.value)}
              placeholder=".png,.jpg,.jpeg"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="max_bytes">最大大小（字节）</FieldLabel>
            <Input
              id="max_bytes"
              type="number"
              min={1}
              value={values.max_bytes}
              onChange={(e) => set("max_bytes", Number(e.target.value))}
              required
            />
            <FieldDescription>
              当前 ≈ {humanSize(values.max_bytes || 0)}
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="visibility">可见性</FieldLabel>
            <Select
              value={values.visibility}
              onValueChange={(v) =>
                set("visibility", v as FileScene["visibility"])
              }
            >
              <SelectTrigger id="visibility">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="public">公开（任何人可读）</SelectItem>
                <SelectItem value="authenticated">登录可读</SelectItem>
                <SelectItem value="role">指定权限可读</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field>
            <FieldLabel htmlFor="upload_perm">上传所需权限码</FieldLabel>
            <Input
              id="upload_perm"
              value={values.upload_perm ?? ""}
              onChange={(e) => set("upload_perm", e.target.value)}
              placeholder="留空则任何登录用户可上传"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="read_perm">
              读取所需权限码（仅当可见性=role 生效）
            </FieldLabel>
            <Input
              id="read_perm"
              value={values.read_perm ?? ""}
              onChange={(e) => set("read_perm", e.target.value)}
              placeholder="如 file:read"
            />
          </Field>
        </fieldset>
        <Field>
          <FieldLabel htmlFor="description">描述</FieldLabel>
          <Input
            id="description"
            value={values.description ?? ""}
            onChange={(e) => set("description", e.target.value)}
          />
        </Field>
        {!system && (
          <Field>
            <WatermarkLayersCard
              fixed={!!values.watermark_fixed_enabled}
              visible={!!values.watermark_visible_enabled}
              blind={!!values.watermark_blind_enabled}
              binary={!!values.watermark_binary_enabled}
              onChange={(patch) => setValues((prev) => ({ ...prev, ...patch }))}
            />
          </Field>
        )}
        <SceneStorageCard
          sceneCode={initial?.code}
          visibility={values.visibility}
          value={values.storage ?? {}}
          onChange={(storage) => setValues((prev) => ({ ...prev, storage }))}
        />
      </FieldGroup>
      {error && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">
            {error}
          </FieldDescription>
        </Field>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={mutation.isPending}
        >
          取消
        </Button>
        <Button type="submit" form="scene-form" disabled={mutation.isPending}>
          {mutation.isPending ? "保存中..." : initial ? "保存" : "创建"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// ============================== 水印层 UI ==============================

type LayerTone = "fixed" | "visible" | "blind" | "binary"

const LAYER_META: Record<
  LayerTone,
  {
    label: string
    desc: string
    dotColor: string
    ringColor: string
    bgOn: string
  }
> = {
  fixed: {
    label: "固定文字水印",
    desc: "平铺固定文字（与访问者无关）。仅本层时产物字节一致，公开场景可被 CDN 缓存、节省带宽。后台「频域水印 → 固定文字水印」可调颜色/字号/字体/透明度/扭曲/阴影。",
    dotColor: "bg-teal-500",
    ringColor: "shadow-[0_0_0_3px_rgb(20_184_166/0.18)]",
    bgOn: "bg-teal-500/5",
  },
  visible: {
    label: "明水印",
    desc: "平铺文字贴图（用户名 / UID / 时间）。仅图片下载链路实时贴。因人而异，不可缓存。",
    dotColor: "bg-sky-500",
    ringColor: "shadow-[0_0_0_3px_rgb(14_165_233/0.18)]",
    bgOn: "bg-sky-500/5",
  },
  blind: {
    label: "暗水印",
    desc: "DCT 频域盲水印 + 视频 pHash audit；用户不可见，可在裁剪/转码后追溯。图片下载与虚拟礼物链路均生效。",
    dotColor: "bg-violet-500",
    ringColor: "shadow-[0_0_0_3px_rgb(139_92_246/0.18)]",
    bgOn: "bg-violet-500/5",
  },
  binary: {
    label: "文件水印",
    desc: "字节末尾追加 HMAC 签名 trailer。仅虚拟礼物打包链路生效；任意格式可写。",
    dotColor: "bg-amber-500",
    ringColor: "shadow-[0_0_0_3px_rgb(245_158_11/0.18)]",
    bgOn: "bg-amber-500/5",
  },
}

function LayerDot({ tone, on }: { tone: LayerTone; on: boolean }) {
  const meta = LAYER_META[tone]
  return (
    <span
      title={`${meta.label} · ${on ? "已启用" : "未启用"}`}
      className={cn(
        "inline-block size-2 rounded-full transition-[box-shadow,background-color] duration-200 ease-out",
        on
          ? cn(meta.dotColor, meta.ringColor)
          : "border border-muted-foreground/40 bg-transparent"
      )}
    />
  )
}

function WatermarkLayersCard({
  fixed,
  visible,
  blind,
  binary,
  onChange,
}: {
  fixed: boolean
  visible: boolean
  blind: boolean
  binary: boolean
  onChange: (patch: {
    watermark_fixed_enabled?: boolean
    watermark_visible_enabled?: boolean
    watermark_blind_enabled?: boolean
    watermark_binary_enabled?: boolean
  }) => void
}) {
  const enabledCount =
    (fixed ? 1 : 0) + (visible ? 1 : 0) + (blind ? 1 : 0) + (binary ? 1 : 0)
  // 仅固定层（无暗水印、无动态明水印）→ 产物与访问者无关，公开场景可被 CDN 缓存。
  const cdnReady = fixed && !visible && !blind
  return (
    <div className="rounded-lg border bg-card p-4">
      <div className="flex items-start justify-between gap-3">
        <div>
          <div className="text-sm font-medium">水印层级</div>
          <div className="text-xs text-muted-foreground">
            四层互相独立；任一开启都会进入对应链路。全局水印总开关关闭时，开关仍生效但不会真正嵌入。
          </div>
        </div>
        <Badge
          variant="outline"
          className={cn(
            "shrink-0 font-mono text-[10px] tabular-nums transition-colors duration-200",
            enabledCount === 0
              ? "text-muted-foreground"
              : "border-primary/40 text-primary"
          )}
        >
          {enabledCount}/4 启用
        </Badge>
      </div>
      <div className="mt-3 h-px bg-border" />
      <div className="mt-3 grid gap-2">
        <WatermarkSwitchRow
          tone="fixed"
          checked={fixed}
          onChange={(v) => onChange({ watermark_fixed_enabled: v })}
        />
        <WatermarkSwitchRow
          tone="visible"
          checked={visible}
          onChange={(v) => onChange({ watermark_visible_enabled: v })}
        />
        <WatermarkSwitchRow
          tone="blind"
          checked={blind}
          onChange={(v) => onChange({ watermark_blind_enabled: v })}
        />
        <WatermarkSwitchRow
          tone="binary"
          checked={binary}
          onChange={(v) => onChange({ watermark_binary_enabled: v })}
        />
      </div>
      <div
        className={cn(
          "mt-3 overflow-hidden rounded-md text-[11px] leading-relaxed transition-all duration-300 ease-out",
          cdnReady
            ? "max-h-24 bg-teal-500/5 px-3 py-2 text-teal-700 opacity-100 ring-1 ring-teal-400/30 dark:text-teal-300"
            : "max-h-0 px-3 py-0 opacity-0"
        )}
      >
        ✓ 仅启用「固定文字水印」：公开场景下产物对所有用户字节一致，CDN
        可缓存、显著节省带宽与回源渲染。
      </div>
    </div>
  )
}

function WatermarkSwitchRow({
  tone,
  checked,
  onChange,
}: {
  tone: LayerTone
  checked: boolean
  onChange: (v: boolean) => void
}) {
  const meta = LAYER_META[tone]
  return (
    <label
      className={cn(
        "flex cursor-pointer items-start gap-3 rounded-md border border-transparent px-3 py-2.5",
        "transition-[background-color,border-color] duration-200 ease-out",
        checked ? cn(meta.bgOn, "border-border/60") : "hover:bg-muted/40"
      )}
    >
      <span className="mt-1.5 flex size-2.5 shrink-0 items-center justify-center">
        <LayerDot tone={tone} on={checked} />
      </span>
      <div className="min-w-0 flex-1">
        <div
          className={cn(
            "text-sm font-medium transition-colors duration-200",
            checked ? "text-foreground" : "text-foreground/80"
          )}
        >
          {meta.label}
        </div>
        <div
          className={cn(
            "text-xs transition-colors duration-200",
            checked ? "text-muted-foreground" : "text-muted-foreground/60"
          )}
        >
          {meta.desc}
        </div>
      </div>
      <Switch checked={checked} onCheckedChange={(v) => onChange(!!v)} />
    </label>
  )
}
