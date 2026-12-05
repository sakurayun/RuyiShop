import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CalculatorIcon,
  DatabaseIcon,
  HardDriveUploadIcon,
  Loader2Icon,
  PauseIcon,
  PlayIcon,
  RotateCcwIcon,
  SquareIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react"
import { toast } from "sonner"

import { useConfirm } from "~/components/confirm-dialog"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Checkbox } from "~/components/ui/checkbox"
import { Input } from "~/components/ui/input"
import { Progress } from "~/components/ui/progress"
import {
  SUBSYSTEM_LABEL,
  formatBytes,
  migrationApi,
  type MigrationJob,
  type MigrationOverview,
} from "~/lib/api/storage"
import { cn } from "~/lib/utils"

const KEY = ["storage", "migration"] as const

const STATE_LABEL: Record<MigrationJob["state"], string> = {
  pending: "等待中",
  running: "进行中",
  paused: "已暂停",
  done: "已完成",
  failed: "失败",
  cancelled: "已取消",
}

const KIND_LABEL: Record<MigrationJob["kind"], string> = {
  local_to_s3: "迁移到 S3",
  delete_local: "删除本地副本",
}

const SOURCE_LABEL: Record<string, string> = {
  product_app_manifests: "应用补丁清单",
}

/**
 * 一键迁移（存储与 CDN 页）：统计待迁移的内容、开始 / 暂停 / 继续 / 取消、重试失败项、删除本地副本。
 * 只迁存储策略是 S3 的子系统 / 场景；本地副本保留到手动删除，便于回滚。
 */
export function StorageMigrationPanel() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const q = useQuery({
    queryKey: KEY,
    queryFn: migrationApi.migration,
    refetchInterval: (query) => {
      const cur = query.state.data?.current
      return cur && cur.state === "running" ? 2000 : false
    },
  })
  const [estimateOn, setEstimateOn] = React.useState(false)
  const est = useQuery({
    queryKey: ["storage", "migration", "estimate"],
    queryFn: migrationApi.estimate,
    enabled: estimateOn,
    staleTime: 30_000,
  })
  const orphans = useQuery({
    queryKey: ["storage", "orphans"],
    queryFn: migrationApi.orphans,
  })
  // 删掉应用版本 / 制品后留下、没有任何引用的安装包 / 更新包
  const appOrphans = useQuery({
    queryKey: ["storage", "app-orphans"],
    queryFn: migrationApi.appOrphans,
  })
  const pruneAppOrphans = useMutation({
    mutationFn: migrationApi.pruneAppOrphans,
    onSuccess: (r) => {
      toast.success(`已清理 ${r.files} 个文件，释放 ${formatBytes(r.bytes)}`)
      qc.invalidateQueries({ queryKey: ["storage", "app-orphans"] })
    },
    onError: (e) => toast.error(e instanceof Error ? e.message : "清理失败"),
  })
  const onPruneAppOrphans = async () => {
    const st = appOrphans.data
    const ok = await ask({
      title: "清理应用孤儿文件？",
      description: `删除应用版本 / 安装包后留下、已经没有任何版本引用的文件${
        st ? `（${st.count} 个，${formatBytes(st.bytes)}）` : ""
      }会从存储中永久删除，无法恢复。`,
      confirmText: "立即清理",
      tone: "destructive",
    })
    if (ok) pruneAppOrphans.mutate()
  }
  const [sources, setSources] = React.useState<("local" | "db")[]>([
    "local",
    "db",
  ])
  const [mbps, setMbps] = React.useState("0")
  const [conc, setConc] = React.useState("4")

  const done = (v: MigrationOverview) => {
    qc.setQueryData(KEY, v)
    qc.invalidateQueries({ queryKey: ["storage", "migration", "estimate"] })
  }
  const start = useMutation({
    mutationFn: (kind: MigrationJob["kind"]) =>
      migrationApi.startMigration(kind, {
        sources: kind === "local_to_s3" ? sources : undefined,
        max_mbps: Number(mbps) || 0,
        concurrency: Number(conc) || 4,
      }),
    onSuccess: () => {
      toast.success("任务已开始")
      qc.invalidateQueries({ queryKey: KEY })
    },
    onError: (e: Error) => toast.error(e.message),
  })
  const act = useMutation({
    mutationFn: ({
      id,
      action,
    }: {
      id: number
      action: "pause" | "resume" | "cancel" | "retry"
    }) => migrationApi.migrationAction(id, action),
    onSuccess: done,
    onError: (e: Error) => toast.error(e.message),
  })

  const cur = q.data?.current ?? null
  const busy = !!cur

  const onDeleteLocal = async () => {
    const copies = est.data?.local_copies
    const ok = await ask({
      title: "删除已迁移文件的本地副本？",
      description: (
        <>
          只删除已经登记到 S3、且 S3 上大小核对一致的文件
          {copies
            ? `（约 ${copies.count} 个，${formatBytes(copies.bytes)}）`
            : ""}
          。删除后无法再回滚到本地存储，请确认 S3 上的数据已经可以正常访问。
        </>
      ),
      confirmText: "删除本地副本",
      tone: "destructive",
    })
    if (ok) start.mutate("delete_local")
  }

  return (
    <div className="flex flex-col gap-4">
      {cur && <CurrentJob job={cur} act={act.mutate} pending={act.isPending} />}
      {q.data?.vacuum_hint && (
        <p className="flex items-start gap-2 rounded-xl bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
          <TriangleAlertIcon className="mt-px size-3.5 shrink-0" />
          数据库里的内容已经迁走，表空间要执行 VACUUM（或在维护窗口执行 VACUUM
          FULL）后才会回收。
        </p>
      )}

      <Card className="gap-0 rounded-2xl border-0 p-5 shadow-none">
        <header className="mb-3 flex flex-wrap items-center gap-2">
          <HardDriveUploadIcon className="size-4 text-muted-foreground" />
          <h2 className="text-[15px] font-semibold tracking-tight">
            迁移到 S3
          </h2>
          <span className="text-xs text-muted-foreground">
            只迁存储策略是 S3 的内容；可随时暂停，重复执行不会重复上传
          </span>
        </header>
        <div className="flex flex-wrap items-end gap-4">
          <label className="flex items-center gap-2 text-sm">
            <Checkbox
              checked={sources.includes("local")}
              onCheckedChange={(v) =>
                setSources((s) =>
                  v
                    ? [...new Set([...s, "local" as const])]
                    : s.filter((x) => x !== "local")
                )
              }
            />
            本地磁盘上的文件
          </label>
          <label className="flex items-center gap-2 text-sm">
            <Checkbox
              checked={sources.includes("db")}
              onCheckedChange={(v) =>
                setSources((s) =>
                  v
                    ? [...new Set([...s, "db" as const])]
                    : s.filter((x) => x !== "db")
                )
              }
            />
            数据库里的内容
          </label>
          <label className="flex flex-col gap-1 text-xs text-muted-foreground">
            限速（MB/s，0 = 不限）
            <Input
              inputMode="numeric"
              className="h-8 w-28"
              value={mbps}
              onChange={(e) => setMbps(e.target.value.replace(/\D/g, ""))}
            />
          </label>
          <label className="flex flex-col gap-1 text-xs text-muted-foreground">
            并行文件数
            <Input
              inputMode="numeric"
              className="h-8 w-20"
              value={conc}
              onChange={(e) => setConc(e.target.value.replace(/\D/g, ""))}
            />
          </label>
          <div className="ml-auto flex flex-wrap gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => (estimateOn ? est.refetch() : setEstimateOn(true))}
              disabled={est.isFetching}
            >
              {est.isFetching ? (
                <Loader2Icon className="size-4 animate-spin" />
              ) : (
                <CalculatorIcon className="size-4" />
              )}
              统计待迁移
            </Button>
            <Button
              size="sm"
              onClick={() => start.mutate("local_to_s3")}
              disabled={busy || start.isPending || sources.length === 0}
            >
              <PlayIcon className="size-4" />
              开始迁移
            </Button>
          </div>
        </div>
        {est.error && (
          <p className="mt-3 text-sm text-destructive">{est.error.message}</p>
        )}
        {est.data && (
          <div className="mt-4 grid gap-4 lg:grid-cols-2">
            <EstimateTable
              title="本地文件（没登记的旧文件）"
              rows={est.data.local.map((e) => ({
                label: SUBSYSTEM_LABEL[e.subsystem] ?? e.subsystem,
                ...e,
              }))}
              note={
                est.data.truncated ? "文件太多，只统计了前 200 万个" : undefined
              }
            />
            <EstimateTable
              title="数据库里的内容"
              icon={<DatabaseIcon className="size-3.5" />}
              rows={est.data.db.map((e) => ({
                label: SOURCE_LABEL[e.source] ?? e.source,
                ...e,
              }))}
            />
          </div>
        )}
      </Card>

      <Card className="gap-0 rounded-2xl border-0 p-5 shadow-none">
        <header className="mb-3 flex flex-wrap items-center gap-2">
          <Trash2Icon className="size-4 text-muted-foreground" />
          <h2 className="text-[15px] font-semibold tracking-tight">
            本地副本与对账
          </h2>
        </header>
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <span className="text-muted-foreground">
            已迁到 S3、本地还留着副本：
            {est.data
              ? `${est.data.local_copies.count} 个，${formatBytes(est.data.local_copies.bytes)}`
              : "点「统计待迁移」后显示"}
          </span>
          <Button
            variant="outline"
            size="sm"
            className="ml-auto text-destructive"
            onClick={onDeleteLocal}
            disabled={busy || start.isPending}
          >
            <Trash2Icon className="size-4" />
            删除本地副本
          </Button>
        </div>
        <div className="mt-3 text-xs text-muted-foreground">
          没有引用、等待清理的对象（超过 {orphans.data?.grace_days ?? 7}{" "}
          天没人引用时每天自动清理）：
          {orphans.data
            ? orphans.data.items.filter((o) => o.count > 0).length === 0
              ? " 没有"
              : orphans.data.items
                  .filter((o) => o.count > 0)
                  .map(
                    (o) =>
                      ` ${SUBSYSTEM_LABEL[o.subsystem] ?? o.subsystem} ${o.count} 个（${formatBytes(o.bytes)}）`
                  )
                  .join("；")
            : " …"}
        </div>
        <div className="mt-2 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span className="min-w-0 text-pretty">
            删除应用版本后留下、没有引用的安装包 / 更新包（超过{" "}
            {appOrphans.data?.grace_hours ?? 24} 小时后每小时自动清理）：
            {appOrphans.data
              ? appOrphans.data.count === 0
                ? " 没有"
                : ` ${appOrphans.data.count} 个（${formatBytes(appOrphans.data.bytes)}）`
              : " …"}
          </span>
          {appOrphans.data && appOrphans.data.count > 0 ? (
            <Button
              variant="outline"
              size="sm"
              className="ml-auto text-destructive"
              onClick={() => void onPruneAppOrphans()}
              disabled={pruneAppOrphans.isPending}
            >
              <Trash2Icon className="size-4" />
              立即清理
            </Button>
          ) : null}
        </div>
      </Card>

      <Card className="gap-0 rounded-2xl border-0 p-5 shadow-none">
        <h2 className="mb-3 text-[15px] font-semibold tracking-tight">
          最近的任务
        </h2>
        {q.data && q.data.recent.length === 0 && (
          <p className="text-sm text-muted-foreground">还没有迁移过</p>
        )}
        <ul className="flex flex-col divide-y divide-border/60">
          {q.data?.recent.map((j) => (
            <JobRow key={j.id} job={j} act={act.mutate} />
          ))}
        </ul>
      </Card>
    </div>
  )
}

function EstimateTable({
  title,
  rows,
  icon,
  note,
}: {
  title: string
  rows: { label: string; count: number; bytes: number; to_s3: boolean }[]
  icon?: React.ReactNode
  note?: string
}) {
  const total = rows.filter((r) => r.to_s3)
  return (
    <div className="rounded-xl bg-muted/40 p-3">
      <h3 className="mb-2 flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
        {icon}
        {title}
      </h3>
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">没有待迁移的内容</p>
      ) : (
        <table className="w-full text-sm">
          <tbody>
            {rows.map((r) => (
              <tr
                key={r.label}
                className={cn(!r.to_s3 && "text-muted-foreground")}
              >
                <td className="py-1">
                  {r.label}
                  {!r.to_s3 && (
                    <Badge
                      variant="outline"
                      className="ml-2 h-4 px-1 text-[10px]"
                    >
                      策略不是 S3，不迁
                    </Badge>
                  )}
                </td>
                <td className="py-1 text-right tabular-nums">{r.count}</td>
                <td className="w-24 py-1 text-right tabular-nums">
                  {formatBytes(r.bytes)}
                </td>
              </tr>
            ))}
          </tbody>
          <tfoot>
            <tr className="border-t border-border/60 font-medium">
              <td className="pt-1.5">会迁移</td>
              <td className="pt-1.5 text-right tabular-nums">
                {total.reduce((a, r) => a + r.count, 0)}
              </td>
              <td className="pt-1.5 text-right tabular-nums">
                {formatBytes(total.reduce((a, r) => a + r.bytes, 0))}
              </td>
            </tr>
          </tfoot>
        </table>
      )}
      {note && <p className="mt-2 text-[11px] text-muted-foreground">{note}</p>}
    </div>
  )
}

type Act = (v: {
  id: number
  action: "pause" | "resume" | "cancel" | "retry"
}) => void

function CurrentJob({
  job,
  act,
  pending,
}: {
  job: MigrationJob
  act: Act
  pending: boolean
}) {
  const pct =
    job.total > 0
      ? ((job.done + job.skipped + job.failed) / job.total) * 100
      : 0
  return (
    <Card className="gap-0 rounded-2xl border-0 bg-primary/5 p-5 shadow-none">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-[15px] font-semibold tracking-tight">
          任务 #{job.id} · {KIND_LABEL[job.kind]}
        </h2>
        <Badge variant={job.state === "running" ? "default" : "secondary"}>
          {job.state === "running" && (
            <Loader2Icon className="size-3 animate-spin" />
          )}
          {STATE_LABEL[job.state]}
        </Badge>
        <div className="ml-auto flex gap-2">
          {job.state === "running" ? (
            <Button
              size="sm"
              variant="outline"
              disabled={pending}
              onClick={() => act({ id: job.id, action: "pause" })}
            >
              <PauseIcon className="size-4" />
              暂停
            </Button>
          ) : (
            <Button
              size="sm"
              disabled={pending}
              onClick={() => act({ id: job.id, action: "resume" })}
            >
              <PlayIcon className="size-4" />
              继续
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={pending}
            onClick={() => act({ id: job.id, action: "cancel" })}
          >
            <SquareIcon className="size-4" />
            取消
          </Button>
        </div>
      </div>
      <Progress
        className="mt-4"
        value={pct}
        indeterminate={job.total === 0 && job.state === "running"}
      />
      <div className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted-foreground tabular-nums">
        <span>
          进度 {job.done + job.skipped + job.failed} / {job.total || "统计中"}
        </span>
        <span>
          已传 {formatBytes(job.done_bytes)} / {formatBytes(job.total_bytes)}
        </span>
        <span>完成 {job.done}</span>
        <span>跳过 {job.skipped}</span>
        <span className={cn(job.failed > 0 && "text-destructive")}>
          失败 {job.failed}
        </span>
      </div>
    </Card>
  )
}

function JobRow({ job, act }: { job: MigrationJob; act: Act }) {
  const [open, setOpen] = React.useState(false)
  const failures = useQuery({
    queryKey: ["storage", "migration", job.id, "failures"],
    queryFn: () => migrationApi.failures(job.id),
    enabled: open,
  })
  const finished = ["done", "failed", "cancelled", "paused"].includes(job.state)
  return (
    <li className="py-2.5 text-sm">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="font-medium">#{job.id}</span>
        <span>{KIND_LABEL[job.kind]}</span>
        <Badge variant="outline" className="h-5 text-[11px]">
          {STATE_LABEL[job.state]}
        </Badge>
        <span className="text-xs text-muted-foreground tabular-nums">
          完成 {job.done} · 跳过 {job.skipped} · 失败 {job.failed} ·{" "}
          {formatBytes(job.done_bytes)}
        </span>
        <span className="ml-auto text-xs text-muted-foreground">
          {new Date(job.created_at).toLocaleString()}
        </span>
        {job.failed > 0 && (
          <>
            <Button
              size="xs"
              variant="ghost"
              onClick={() => setOpen((v) => !v)}
            >
              {open ? "收起失败项" : "查看失败项"}
            </Button>
            {finished && (
              <Button
                size="xs"
                variant="outline"
                onClick={() => act({ id: job.id, action: "retry" })}
              >
                <RotateCcwIcon className="size-3.5" />
                重试失败项
              </Button>
            )}
          </>
        )}
      </div>
      {job.error && (
        <p className="mt-1 text-xs text-destructive">{job.error}</p>
      )}
      {open && (
        <div className="mt-2 max-h-64 overflow-auto rounded-lg bg-muted/40 p-2 text-xs">
          {failures.isPending && (
            <p className="text-muted-foreground">读取中…</p>
          )}
          {failures.data?.items.map((f) => (
            <div
              key={f.id}
              className="grid grid-cols-[minmax(0,1fr)_auto] gap-2 py-1"
            >
              <span className="truncate font-mono" title={f.ref}>
                {f.ref}
              </span>
              <span className="text-muted-foreground">
                尝试 {f.attempts} 次
              </span>
              <span className="col-span-2 text-destructive">{f.error}</span>
            </div>
          ))}
        </div>
      )}
    </li>
  )
}
