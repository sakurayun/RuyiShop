import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  BookOpenIcon,
  CheckIcon,
  ChevronDownIcon,
  CopyIcon,
  FlaskConicalIcon,
  LaptopIcon,
  PackageIcon,
  Loader2Icon,
  MonitorIcon,
  PinIcon,
  PinOffIcon,
  PlusIcon,
  TerminalIcon,
  Trash2Icon,
  UploadCloudIcon,
  ZapIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Checkbox } from "~/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog"
import { Field, FieldDescription, FieldLabel } from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { Progress } from "~/components/ui/progress"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import { filesApi } from "~/lib/api/files"
import { useProductMerchantId } from "~/components/owner/product/product-merchant"
import {
  appReleaseApi,
  type AppAsset,
  type AppAssetKind,
  type AppManifest,
  type AppPruneItem,
  type AppRelease,
  type AppReleaseChannel,
} from "~/lib/api/mall"
import {
  APP_ARCH_EXTRA,
  APP_PLATFORM_CELLS,
  appPlatformKey,
  appPlatformLabel,
  appVariantLabel,
  type AppPlatformCell,
} from "~/lib/app-platforms"
import { formatBytes } from "~/lib/format"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

function osIcon(target: string) {
  if (target === "darwin") return LaptopIcon
  if (target === "linux") return TerminalIcon
  return MonitorIcon
}

function cellAssets(rel: AppRelease, cell: AppPlatformCell) {
  const rows = rel.assets ?? []
  return {
    installers: rows.filter(
      (a) => a.target === cell.target && a.arch === cell.arch && a.kind === "installer",
    ),
    updaters: rows.filter(
      (a) => a.target === cell.target && a.arch === cell.arch && a.kind === "updater",
    ),
  }
}

function releaseGaps(rel: AppRelease): string[] {
  // 按增量补丁清单发布的版本（Unity 桌面端）不需要 Tauri 更新包
  if ((rel.manifests ?? []).length > 0) return []
  const gaps: string[] = []
  for (const cell of APP_PLATFORM_CELLS) {
    const { updaters } = cellAssets(rel, cell)
    if (updaters.length === 0) gaps.push(`${cell.os} ${cell.archLabel} 更新包`)
  }
  return gaps
}

type UploadJob = {
  label: string
  pct: number
}

type UpdaterDraft = {
  releaseId: number
  cell: AppPlatformCell
}

export function MallApplicationPanel({
  productID,
  onOpenDocs,
}: {
  productID: number
  onOpenDocs?: () => void
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  // 安装包记到商品所在的店铺（不是后台当前选中的店铺）
  const merchantID = useProductMerchantId(productID)
  const [openId, setOpenId] = React.useState<number | null>(null)
  const [createOpen, setCreateOpen] = React.useState(false)
  const [version, setVersion] = React.useState("")
  const [notes, setNotes] = React.useState("")
  const [channel, setChannel] = React.useState<AppReleaseChannel>("stable")
  const [upload, setUpload] = React.useState<UploadJob | null>(null)
  const [copied, setCopied] = React.useState<"endpoint" | "snippet" | null>(null)
  const [updaterDraft, setUpdaterDraft] = React.useState<UpdaterDraft | null>(null)
  const [updaterFile, setUpdaterFile] = React.useState<File | null>(null)
  const [signature, setSignature] = React.useState("")
  const installerInputRef = React.useRef<HTMLInputElement>(null)
  const installerTarget = React.useRef<{ releaseId: number; cell: AppPlatformCell } | null>(
    null,
  )

  const query = useQuery({
    queryKey: queryKeys.content.application(productID),
    queryFn: () => appReleaseApi.list(productID),
  })

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: queryKeys.content.application(productID) })
    qc.invalidateQueries({ queryKey: queryKeys.products.detail(productID) })
    qc.invalidateQueries({ queryKey: queryKeys.products.all })
  }

  const create = useMutation({
    mutationFn: () =>
      appReleaseApi.create(productID, {
        version: version.trim(),
        notes: notes.trim(),
        status: "draft",
        channel,
      }),
    onSuccess: (data) => {
      toast.success("已创建草稿版本")
      setCreateOpen(false)
      setVersion("")
      setNotes("")
      setChannel("stable")
      const created = data.items.find(
        (row) => row.version.replace(/^v/i, "") === version.trim().replace(/^v/i, ""),
      )
      if (created) setOpenId(created.id)
      invalidate()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "创建失败"),
  })

  const patch = useMutation({
    mutationFn: (input: {
      releaseId: number
      status?: "draft" | "published"
      notes?: string
      channel?: AppReleaseChannel
      pinned?: boolean
    }) =>
      appReleaseApi.update(productID, input.releaseId, {
        status: input.status,
        notes: input.notes,
        channel: input.channel,
        pinned: input.pinned,
      }),
    onSuccess: () => {
      toast.success("已更新版本")
      invalidate()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "更新失败"),
  })

  const removeRelease = useMutation({
    mutationFn: (releaseId: number) => appReleaseApi.remove(productID, releaseId),
    onSuccess: () => {
      toast.success("已删除版本")
      invalidate()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const removeAsset = useMutation({
    mutationFn: (assetId: number) => appReleaseApi.removeAsset(productID, assetId),
    onSuccess: () => {
      toast.success("已删除文件")
      invalidate()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const items = query.data?.items ?? []
  const endpoint = query.data?.endpoint ?? ""
  const snippet = `check({\n  headers: { Authorization: "Bearer " + license }\n})`
  const busy = !!upload || create.isPending || patch.isPending

  const copyText = async (kind: "endpoint" | "snippet", text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(kind)
      toast.success("已复制")
      window.setTimeout(() => setCopied(null), 1400)
    } catch {
      toast.error("复制失败")
    }
  }

  /**
   * 从文件名认出这是哪代显卡的完整包（`FaceCapture-portable-rtx50-win64.zip`）。
   * 认不出就是增量包（只有主程序，不含 NVIDIA SDK）。
   * 客户端按本机有没有 SDK 决定要哪一个，见 shop/update.rs。
   */
  const variantOf = (filename: string) =>
    /-rtx(30|40|50)/i.exec(filename)?.[0]?.slice(1).toLowerCase() ?? ""

  const attach = async (
    releaseId: number,
    cell: AppPlatformCell,
    kind: AppAssetKind,
    file: File,
    sig?: string,
  ) => {
    setUpload({ label: file.name, pct: 0 })
    try {
      const meta = await filesApi.uploadWithProgress("mall-application", file, {
        ownerType: "mall.product.application",
        merchantId: merchantID,
        onProgress: (loaded, total) => {
          const pct = total > 0 ? Math.round((loaded / total) * 100) : 15
          setUpload({ label: file.name, pct })
        },
      })
      const variant = variantOf(file.name)
      await appReleaseApi.addAsset(productID, releaseId, {
        file_id: meta.id,
        target: cell.target,
        arch: cell.arch,
        kind,
        variant,
        signature: sig,
      })
      toast.success(
        `${kind === "updater" ? "已保存更新包" : "已保存安装包"} · ${appVariantLabel(variant)}`,
      )
      invalidate()
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "上传失败")
    } finally {
      setUpload(null)
    }
  }

  const pickInstaller = (releaseId: number, cell: AppPlatformCell) => {
    installerTarget.current = { releaseId, cell }
    installerInputRef.current?.click()
  }

  const confirmDeleteRelease = async (row: AppRelease) => {
    const ok = await ask({
      title: `删除版本 ${row.version}？`,
      description: row.is_latest
        ? "这是当前最新版。删除后会把上一已发布版本标为最新。"
        : "删除这一条发行记录及其平台文件记录；不再被引用的文件 24 小时后会从存储中删除。",
      tone: "destructive",
      confirmText: "删除",
    })
    if (ok) removeRelease.mutate(row.id)
  }

  const confirmDeleteAsset = async (asset: AppAsset) => {
    const ok = await ask({
      title: `删除 ${asset.original_filename}？`,
      description: "解除版本绑定；这个文件不再被任何版本引用时，24 小时后会从存储中删除。",
      tone: "destructive",
      confirmText: "删除",
    })
    if (ok) removeAsset.mutate(asset.id)
  }

  const submitUpdater = async () => {
    if (!updaterDraft || !updaterFile) return
    const sig = signature.trim()
    if (!sig) {
      toast.error("更新包必须提供 .sig 签名全文")
      return
    }
    const draft = updaterDraft
    const file = updaterFile
    setUpdaterDraft(null)
    setUpdaterFile(null)
    setSignature("")
    await attach(draft.releaseId, draft.cell, "updater", file, sig)
  }

  return (
    <Card className="p-6">
      <input
        ref={installerInputRef}
        type="file"
        className="sr-only"
        onChange={(e) => {
          const file = e.target.files?.[0]
          const target = installerTarget.current
          e.target.value = ""
          if (!file || !target) return
          void attach(target.releaseId, target.cell, "installer", file)
        }}
      />

      <div className="mb-4 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-lg font-semibold tracking-tight text-balance">
            应用程序安装包
          </h2>
          <p className="text-muted-foreground mt-1 text-sm text-pretty">
            每个 semver 版本可挂多平台安装包，以及一份 Tauri 更新包。检查更新必须带订单许可证，不能匿名拉取。
          </p>
        </div>
        <div className="flex shrink-0 flex-wrap gap-2">
          {onOpenDocs ? (
            <Button
              type="button"
              variant="outline"
              className="min-h-10 active:scale-[0.96]"
              onClick={onOpenDocs}
            >
              <BookOpenIcon />
              接入文档
            </Button>
          ) : null}
          <Button
            type="button"
            className="min-h-10 shrink-0 active:scale-[0.96]"
            disabled={busy}
            onClick={() => setCreateOpen(true)}
          >
            <PlusIcon />
            新建版本
          </Button>
        </div>
      </div>

      {endpoint ? (
        <div className="mb-4 rounded-xl bg-muted/50 p-3 ring-1 ring-foreground/6">
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0">
              <p className="text-xs font-medium text-muted-foreground">动态更新端点</p>
              <code className="mt-1 block break-all text-xs tabular-nums">{endpoint}</code>
            </div>
            <CopySwapButton
              done={copied === "endpoint"}
              onClick={() => copyText("endpoint", endpoint)}
              label="复制端点"
            />
          </div>
          <div className="mt-3 flex items-start justify-between gap-2">
            <pre className="min-w-0 flex-1 overflow-x-auto text-xs text-muted-foreground">
              {snippet}
            </pre>
            <CopySwapButton
              done={copied === "snippet"}
              onClick={() => copyText("snippet", snippet)}
              label="复制示例"
            />
          </div>
        </div>
      ) : null}

      <RetentionBox productID={productID} onPruned={invalidate} />

      {upload ? (
        <div className="mb-4 flex flex-col gap-1.5">
          <p className="text-xs text-muted-foreground truncate">{upload.label}</p>
          <Progress value={upload.pct} />
        </div>
      ) : null}

      {query.isPending ? (
        <p className="text-sm text-muted-foreground">加载版本列表…</p>
      ) : items.length === 0 ? (
        <p className="text-sm text-muted-foreground">还没有版本。先建一条草稿再上传安装包，上架前至少要发布一个带安装包的版本。</p>
      ) : (
        <ul className="flex flex-col gap-2">
          {items.map((row) => {
            const open = openId === row.id
            const gaps = row.status === "published" ? releaseGaps(row) : []
            return (
              <li
                key={row.id}
                className="rounded-2xl bg-muted/40 p-2 ring-1 ring-foreground/6"
              >
                <button
                  type="button"
                  className="flex min-h-10 w-full items-center gap-2 rounded-xl px-2 py-1.5 text-left active:scale-[0.99]"
                  onClick={() => setOpenId(open ? null : row.id)}
                  aria-expanded={open}
                >
                  <span className="min-w-0 flex-1">
                    <span className="font-medium tabular-nums">{row.version}</span>
                    <span className="ml-2 inline-flex flex-wrap items-center gap-1 align-middle">
                      {row.is_latest ? <Badge variant="secondary">最新</Badge> : null}
                      {row.pinned ? (
                        <Badge variant="outline">
                          <PinIcon />
                          永久保留
                        </Badge>
                      ) : null}
                      {row.channel === "beta" ? (
                        <Badge variant="outline">
                          <FlaskConicalIcon />
                          测试版
                        </Badge>
                      ) : null}
                      <Badge variant={row.status === "published" ? "default" : "outline"}>
                        {row.status === "published" ? "已发布" : "草稿"}
                      </Badge>
                    </span>
                    {gaps.length > 0 ? (
                      <span className="mt-1 block text-xs text-muted-foreground">
                        缺 {gaps.slice(0, 2).join("、")}
                        {gaps.length > 2 ? ` 等 ${gaps.length} 项` : ""}
                      </span>
                    ) : null}
                  </span>
                  <ChevronDownIcon
                    className={cn(
                      "size-4 shrink-0 text-muted-foreground transition-transform duration-[var(--resize-dur)] ease-[var(--resize-ease)] motion-reduce:transition-none",
                      open && "rotate-180",
                    )}
                  />
                </button>
                <div
                  className={cn(
                    "grid transition-[grid-template-rows] motion-reduce:transition-none",
                    open ? "grid-rows-[1fr]" : "grid-rows-[0fr]",
                  )}
                  style={{
                    transitionDuration: "var(--resize-dur)",
                    transitionTimingFunction: "var(--resize-ease)",
                  }}
                >
                  <div className="min-h-0 overflow-hidden">
                    <div
                      className="t-panel-slide px-2 pb-2 pt-1"
                      data-open={open ? "true" : "false"}
                    >
                      <div className="mb-3 flex flex-wrap gap-2">
                        {row.status === "draft" ? (
                          <Button
                            type="button"
                            size="sm"
                            className="min-h-10 active:scale-[0.96]"
                            disabled={busy}
                            onClick={() =>
                              patch.mutate({ releaseId: row.id, status: "published" })
                            }
                          >
                            发布此版本
                          </Button>
                        ) : (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            className="min-h-10 active:scale-[0.96]"
                            disabled={busy}
                            onClick={() =>
                              patch.mutate({ releaseId: row.id, status: "draft" })
                            }
                          >
                            撤回为草稿
                          </Button>
                        )}
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          className="min-h-10 active:scale-[0.96]"
                          disabled={busy}
                          onClick={() =>
                            patch.mutate({
                              releaseId: row.id,
                              channel: row.channel === "beta" ? "stable" : "beta",
                            })
                          }
                        >
                          {row.channel === "beta" ? "转为正式版" : "改为测试版"}
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          className="min-h-10 active:scale-[0.96]"
                          disabled={busy}
                          onClick={() => patch.mutate({ releaseId: row.id, pinned: !row.pinned })}
                        >
                          {row.pinned ? <PinOffIcon /> : <PinIcon />}
                          {row.pinned ? "取消永久保留" : "永久保留"}
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="destructive"
                          className="min-h-10 active:scale-[0.96]"
                          disabled={busy}
                          onClick={() => void confirmDeleteRelease(row)}
                        >
                          <Trash2Icon />
                          删除版本
                        </Button>
                      </div>
                      <ManifestList manifests={row.manifests ?? []} />
                      <PlatformMatrix
                        release={row}
                        disabled={busy}
                        onPickInstaller={(cell) => pickInstaller(row.id, cell)}
                        onPickUpdater={(cell) => {
                          setUpdaterDraft({ releaseId: row.id, cell })
                          setUpdaterFile(null)
                          setSignature("")
                        }}
                        onDeleteAsset={(asset) => void confirmDeleteAsset(asset)}
                      />
                    </div>
                  </div>
                </div>
              </li>
            )
          })}
        </ul>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="t-modal is-open">
          <DialogHeader>
            <DialogTitle>新建应用版本</DialogTitle>
            <DialogDescription>
              版本号使用 semver（如 1.2.0，可带 v 前缀）。创建后默认为草稿，上传安装包并发布后才能上架。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel>版本号</FieldLabel>
            <Input
              value={version}
              onChange={(e) => setVersion(e.target.value)}
              placeholder="1.0.0"
              className="tabular-nums"
            />
          </Field>
          <Field>
            <FieldLabel>通道</FieldLabel>
            <div className="flex gap-2">
              {(["stable", "beta"] as const).map((ch) => (
                <Button
                  key={ch}
                  type="button"
                  size="sm"
                  variant={channel === ch ? "default" : "outline"}
                  className="min-h-10 active:scale-[0.96]"
                  aria-pressed={channel === ch}
                  onClick={() => setChannel(ch)}
                >
                  {ch === "stable" ? "正式版" : "测试版"}
                </Button>
              ))}
            </div>
            <FieldDescription>
              测试版只推送给在软件里选了测试版通道的用户；确认没问题后可以一键转为正式版。
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel>更新说明</FieldLabel>
            <textarea
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              rows={5}
              className="min-h-24 w-full rounded-2xl border border-transparent bg-input/50 px-3 py-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
              placeholder="可选，支持 Markdown"
            />
          </Field>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button
              type="button"
              className="active:scale-[0.96]"
              disabled={!version.trim() || create.isPending}
              onClick={() => create.mutate()}
            >
              {create.isPending ? <Loader2Icon className="animate-spin" /> : null}
              创建草稿
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={!!updaterDraft}
        onOpenChange={(next) => {
          if (!next) {
            setUpdaterDraft(null)
            setUpdaterFile(null)
            setSignature("")
          }
        }}
      >
        <DialogContent className="t-modal is-open">
          <DialogHeader>
            <DialogTitle>上传 Tauri 更新包</DialogTitle>
            <DialogDescription>
              {updaterDraft
                ? `${appPlatformLabel(updaterDraft.cell.target, updaterDraft.cell.arch)} 每个版本、每个平台、每种变体各一份 updater，必须附带 .sig 全文。文件名带 -rtx50 之类会自动归到对应显卡的完整包。`
                : null}
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel>更新包文件</FieldLabel>
            <Input
              type="file"
              onChange={(e) => setUpdaterFile(e.target.files?.[0] ?? null)}
            />
            <FieldDescription>
              {updaterFile ? updaterFile.name : "选择 .exe / .nsis.zip / .app.tar.gz 等"}
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel>签名全文</FieldLabel>
            <textarea
              value={signature}
              onChange={(e) => setSignature(e.target.value)}
              rows={4}
              className="min-h-24 w-full rounded-2xl border border-transparent bg-input/50 px-3 py-2 font-mono text-xs outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
              placeholder="粘贴 .sig 文件内容"
            />
            <Input
              type="file"
              accept=".sig,text/plain"
              onChange={async (e) => {
                const file = e.target.files?.[0]
                e.target.value = ""
                if (!file) return
                setSignature(await file.text())
              }}
            />
            <FieldDescription>也可直接选择 .sig 文件填入。</FieldDescription>
          </Field>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                setUpdaterDraft(null)
                setUpdaterFile(null)
                setSignature("")
              }}
            >
              取消
            </Button>
            <Button
              type="button"
              className="active:scale-[0.96]"
              disabled={!updaterFile || !signature.trim() || busy}
              onClick={() => void submitUpdater()}
            >
              保存更新包
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  )
}

function CopySwapButton({
  done,
  onClick,
  label,
}: {
  done: boolean
  onClick: () => void
  label: string
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      className="inline-flex size-10 shrink-0 items-center justify-center rounded-xl text-muted-foreground hover:bg-muted hover:text-foreground active:scale-[0.96]"
    >
      <span className="t-icon-swap" data-state={done ? "b" : "a"}>
        <CopyIcon className="t-icon size-4" data-icon="a" />
        <CheckIcon className="t-icon size-4 text-emerald-600" data-icon="b" />
      </span>
    </button>
  )
}

function PlatformMatrix({
  release,
  disabled,
  onPickInstaller,
  onPickUpdater,
  onDeleteAsset,
}: {
  release: AppRelease
  disabled: boolean
  onPickInstaller: (cell: AppPlatformCell) => void
  onPickUpdater: (cell: AppPlatformCell) => void
  onDeleteAsset: (asset: AppAsset) => void
}) {
  const known = new Set(
    [...APP_PLATFORM_CELLS, ...APP_ARCH_EXTRA].map((c) => appPlatformKey(c.target, c.arch)),
  )
  const extra = (release.assets ?? []).filter(
    (a) => !known.has(appPlatformKey(a.target, a.arch)),
  )
  const groups = [
    { os: "Windows", target: "windows" as const },
    { os: "macOS", target: "darwin" as const },
    { os: "Linux", target: "linux" as const },
  ]
  return (
    <div className="flex flex-col gap-3">
      {groups.map((g) => {
        const cells = APP_PLATFORM_CELLS.filter((c) => c.target === g.target)
        const Icon = osIcon(g.target)
        return (
          <section key={g.target} className="rounded-xl bg-background/80 p-3 ring-1 ring-foreground/6">
            <h3 className="mb-2 flex items-center gap-1.5 text-sm font-medium">
              <span className="t-icon-swap" data-state="a">
                <Icon className="t-icon size-4" data-icon="a" />
                <Icon className="t-icon size-4" data-icon="b" />
              </span>
              {g.os}
            </h3>
            <div className="grid gap-2 sm:grid-cols-2">
              {cells.map((cell) => {
                const { installers, updaters } = cellAssets(release, cell)
                return (
                  <div
                    key={appPlatformKey(cell.target, cell.arch)}
                    className="flex flex-col gap-2 rounded-lg bg-muted/40 p-2.5"
                  >
                    <p className="text-xs font-medium tabular-nums">{cell.archLabel}</p>
                    {installers.map((asset) => (
                      <AssetChip
                        key={asset.id}
                        asset={asset}
                        disabled={disabled}
                        onDelete={() => onDeleteAsset(asset)}
                      />
                    ))}
                    <EmptySlot
                      label="添加安装包"
                      disabled={disabled}
                      onClick={() => onPickInstaller(cell)}
                    />
                    {updaters.map((asset) => (
                      <AssetChip
                        key={asset.id}
                        asset={asset}
                        disabled={disabled}
                        onDelete={() => onDeleteAsset(asset)}
                      />
                    ))}
                    <EmptySlot
                      label="上传更新包 + .sig"
                      disabled={disabled}
                      onClick={() => onPickUpdater(cell)}
                    />
                  </div>
                )
              })}
            </div>
          </section>
        )
      })}
      {extra.length > 0 ? (
        <section className="rounded-xl bg-background/80 p-3 ring-1 ring-foreground/6">
          <h3 className="mb-2 text-sm font-medium">其他架构</h3>
          <div className="flex flex-col gap-2">
            {extra.map((asset) => (
              <AssetChip
                key={asset.id}
                asset={asset}
                disabled={disabled}
                onDelete={() => onDeleteAsset(asset)}
              />
            ))}
          </div>
        </section>
      ) : null}
    </div>
  )
}

function AssetChip({
  asset,
  disabled,
  onDelete,
}: {
  asset: AppAsset
  disabled: boolean
  onDelete: () => void
}) {
  return (
    <div className="flex min-h-10 items-center gap-2 rounded-lg bg-background px-2 py-1.5 text-xs">
      <div className="min-w-0 flex-1">
        <p className="truncate font-medium" title={asset.original_filename}>
          {asset.original_filename || asset.kind}
        </p>
        <p className="tabular-nums text-muted-foreground">
          {asset.kind === "updater" ? "更新包 · " : "安装包 · "}
          {appVariantLabel(asset.variant)} · {formatBytes(asset.size)}
        </p>
      </div>
      <Button
        type="button"
        size="icon-sm"
        variant="ghost"
        className="size-10 active:scale-[0.96]"
        disabled={disabled}
        aria-label="删除文件"
        onClick={onDelete}
      >
        <Trash2Icon />
      </Button>
    </div>
  )
}

function EmptySlot({
  label,
  disabled,
  onClick,
}: {
  label: string
  disabled: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "flex min-h-10 items-center justify-center gap-1.5 rounded-lg border border-dashed border-foreground/20 px-2 py-2 text-xs text-muted-foreground",
        "hover:border-foreground/40 hover:text-foreground active:scale-[0.96]",
        "disabled:pointer-events-none disabled:opacity-50",
      )}
    >
      <UploadCloudIcon className="size-3.5" />
      {label}
    </button>
  )
}

/** 增量补丁清单（Unity 发布工具上传）：每个平台一行，显示文件数、大小，以及是否只需热更。 */
/** 包的中文名：安装包 / 增量包 / 某代显卡的完整包 / 热更清单。 */
function pruneItemLabel(it: AppPruneItem): string {
  if (it.type === "manifest") return "热更清单"
  if (it.kind === "installer") return it.variant ? `安装包 · ${appVariantLabel(it.variant)}` : "安装包"
  return appVariantLabel(it.variant)
}

/**
 * 旧包清理：每个平台、每种包保留最近几个已发布版本，发布新版本 / 上传包时自动清理；
 * 可预览会删哪些，再立即清理。草稿和永久保留的版本不受影响。
 */
function RetentionBox({ productID, onPruned }: { productID: number; onPruned: () => void }) {
  const qc = useQueryClient()
  const key = [...queryKeys.content.application(productID), "retention"] as const
  const previewKey = [...key, "preview"] as const
  const q = useQuery({ queryKey: key, queryFn: () => appReleaseApi.retention(productID) })
  const [keep, setKeep] = React.useState("")
  const [auto, setAuto] = React.useState(true)
  const [previewOpen, setPreviewOpen] = React.useState(false)
  React.useEffect(() => {
    if (!q.data) return
    setKeep(String(q.data.keep_releases))
    setAuto(q.data.auto_prune)
  }, [q.data])

  const keepN = Number(keep)
  const keepValid = Number.isInteger(keepN) && keepN >= 1 && keepN <= 20
  const dirty = !!q.data && (String(q.data.keep_releases) !== keep || q.data.auto_prune !== auto)

  const save = useMutation({
    mutationFn: () => appReleaseApi.updateRetention(productID, { keep_releases: keepN, auto_prune: auto }),
    onSuccess: (v) => {
      qc.setQueryData(key, v)
      qc.invalidateQueries({ queryKey: previewKey })
      toast.success(v.auto_prune ? "已保存，并按新设置清理了旧包" : "已保存")
      onPruned()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "保存失败"),
  })
  const preview = useQuery({
    queryKey: previewKey,
    queryFn: () => appReleaseApi.prunePreview(productID),
    enabled: previewOpen,
  })
  const prune = useMutation({
    mutationFn: () => appReleaseApi.pruneNow(productID),
    onSuccess: (r) => {
      toast.success(
        `已清理 ${r.assets} 个包${r.manifests > 0 ? `、${r.manifests} 份热更清单` : ""}，释放 ${formatBytes(r.bytes)}`,
      )
      setPreviewOpen(false)
      qc.invalidateQueries({ queryKey: previewKey })
      onPruned()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "清理失败"),
  })
  const items = preview.data?.items ?? []

  return (
    <div className="mb-4 rounded-xl bg-muted/50 p-3 ring-1 ring-foreground/6">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <label className="flex min-h-10 items-center gap-2 text-sm">
          每种包保留最近
          <Input
            type="number"
            inputMode="numeric"
            min={1}
            max={20}
            value={keep}
            onChange={(e) => setKeep(e.target.value)}
            className="h-10 w-16 tabular-nums"
            aria-label="保留版本数"
          />
          个版本
        </label>
        <label className="flex min-h-10 items-center gap-2 text-sm">
          <Checkbox checked={auto} onCheckedChange={(v) => setAuto(v === true)} />
          自动清理
        </label>
        <div className="flex gap-2 sm:ml-auto">
          <Button
            type="button"
            size="sm"
            className="min-h-10 active:scale-[0.96]"
            disabled={!dirty || !keepValid || save.isPending}
            onClick={() => save.mutate()}
          >
            {save.isPending ? <Loader2Icon className="animate-spin" /> : null}
            保存
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="min-h-10 active:scale-[0.96]"
            onClick={() => setPreviewOpen(true)}
          >
            预览清理
          </Button>
        </div>
      </div>
      <p className="mt-2 text-xs text-muted-foreground text-pretty">
        按平台、架构、包类型和显卡版本分别计算，正式版和测试版分开。开着自动清理时，发布新版本或上传包后会删除更旧版本的安装包、更新包和热更清单以节省存储，版本号和更新说明保留；草稿和标了「永久保留」的版本不受影响。
      </p>

      <Dialog open={previewOpen} onOpenChange={setPreviewOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>清理旧版本的包</DialogTitle>
            <DialogDescription>
              按「每种包保留最近 {q.data?.keep_releases ?? "…"} 个版本」，会删除下面这些包，删除后无法恢复。
            </DialogDescription>
          </DialogHeader>
          {preview.isPending ? (
            <p className="text-sm text-muted-foreground">正在统计…</p>
          ) : items.length === 0 || !preview.data ? (
            <p className="text-sm text-muted-foreground">没有需要清理的旧包。</p>
          ) : (
            <div className="flex min-w-0 flex-col gap-2">
              <p className="text-sm">
                {preview.data.assets} 个安装包 / 更新包，共 {formatBytes(preview.data.bytes)}
                {preview.data.manifests > 0 ? `；${preview.data.manifests} 份热更清单` : ""}
              </p>
              <ul className="max-h-72 overflow-y-auto rounded-lg ring-1 ring-foreground/6">
                {items.map((it) => (
                  <li
                    key={`${it.type}-${it.id}`}
                    className="flex items-center justify-between gap-3 px-3 py-2 text-sm odd:bg-muted/40"
                  >
                    <span className="min-w-0 truncate">
                      <span className="tabular-nums">{it.version}</span>
                      {it.channel === "beta" ? "（测试版）" : ""} · {appPlatformLabel(it.target, it.arch)} ·{" "}
                      {pruneItemLabel(it)}
                    </span>
                    {it.type === "asset" ? (
                      <span className="shrink-0 tabular-nums text-muted-foreground">{formatBytes(it.size)}</span>
                    ) : null}
                  </li>
                ))}
              </ul>
            </div>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" className="min-h-10" onClick={() => setPreviewOpen(false)}>
              取消
            </Button>
            <Button
              type="button"
              variant="destructive"
              className="min-h-10 active:scale-[0.96]"
              disabled={items.length === 0 || prune.isPending}
              onClick={() => prune.mutate()}
            >
              {prune.isPending ? <Loader2Icon className="animate-spin" /> : <Trash2Icon />}
              立即清理
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function ManifestList({ manifests }: { manifests: AppManifest[] }) {
  if (manifests.length === 0) return null
  return (
    <div className="mb-3 flex flex-col gap-1.5">
      <p className="text-xs font-medium text-muted-foreground">增量补丁清单</p>
      <ul className="flex flex-col gap-1.5">
        {manifests.map((m) => (
          <li
            key={m.id}
            className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl bg-background/60 px-3 py-2 text-sm ring-1 ring-foreground/6"
          >
            <span className="inline-flex items-center gap-1.5 font-medium">
              <PackageIcon className="size-4 text-muted-foreground" />
              {appPlatformLabel(m.target, m.arch)}
            </span>
            {m.hot_only ? (
              <Badge variant="secondary">
                <ZapIcon />
                仅热更 · {formatBytes(m.hot_size)}
              </Badge>
            ) : (
              <Badge variant="outline">完整更新</Badge>
            )}
            <span className="text-xs text-muted-foreground tabular-nums">
              {m.file_count} 个文件 · 共 {formatBytes(m.total_size)}
              {m.hot_count > 0 ? ` · 热更 ${m.hot_count} 个` : ""}
            </span>
            {m.aot_id ? (
              <code
                className="text-xs text-muted-foreground tabular-nums"
                title={`AOT 标识 ${m.aot_id}`}
              >
                AOT {m.aot_id.slice(0, 8)}
              </code>
            ) : null}
          </li>
        ))}
      </ul>
    </div>
  )
}
