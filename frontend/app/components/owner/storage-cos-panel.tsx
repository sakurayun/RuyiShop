import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Field, FieldLabel } from "~/components/ui/field"
import { apiFetch } from "~/lib/api"
import { formatBytes } from "~/lib/api/storage"

type Settings = {
  enabled: boolean
  region: string
  bucket: string
  endpoint: string
  prefix: string
  path_style: boolean
  access_key_id: string
  secret_access_key: string
  gray_percent: number
  gray_users: number[] | null
}
type Status = {
  enabled: boolean
  caught_up: boolean
  scan_complete: boolean
  pending: number
  failed: number
  synced: number
  synced_bytes: number
  error?: string
  failures: { id: number; key: string; error: string; attempts: number }[]
}
type View = { settings: Settings; status: Status }
const key = ["storage", "cos-replication"] as const
const endpoint = "/api/v1/admin/storage/cos"

/** COS 副本与用户灰度；编辑中的表单不被后台进度轮询覆盖。 */
export function StorageCOSPanel() {
  const client = useQueryClient()
  const query = useQuery({
    queryKey: key,
    queryFn: () => apiFetch<View>(endpoint),
    refetchInterval: 5000,
  })
  const [draft, setDraft] = React.useState<Settings | null>(null)
  const [users, setUsers] = React.useState<string | null>(null)
  const cfg = draft ?? query.data?.settings
  const status = query.data?.status
  const save = useMutation({
    mutationFn: (settings: Settings) =>
      apiFetch<Settings>(endpoint, {
        method: "PUT",
        body: JSON.stringify(settings),
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: key })
      setDraft(null)
      setUsers(null)
      toast.success("COS 副本设置已保存")
    },
    onError: (error: Error) => toast.error(error.message),
  })
  const retry = useMutation({
    mutationFn: () => apiFetch(endpoint + "/retry", { method: "POST" }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: key })
      toast.success("失败任务将按当前并发设置重新处理")
    },
    onError: (error: Error) => toast.error(error.message),
  })
  function change<K extends keyof Settings>(field: K, value: Settings[K]) {
    if (cfg) setDraft({ ...cfg, [field]: value })
  }
  function submit() {
    if (!cfg) return
    const text = users ?? (cfg.gray_users ?? []).join(",")
    const ids = text.trim()
      ? text
          .split(/[,，\s]+/)
          .filter(Boolean)
          .map(Number)
      : []
    if (ids.some((id) => !Number.isSafeInteger(id) || id <= 0)) {
      toast.error("灰度用户 ID 必须为正整数，用逗号或空格分隔")
      return
    }
    save.mutate({ ...cfg, gray_users: [...new Set(ids)] })
  }
  return (
    <Card className="flex flex-col gap-5 p-5">
      <div>
        <h2 className="font-semibold">腾讯云 COS 副本</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          AWS S3
          保持主写。新文件自动排队复制，历史文件后台补齐；校验追平后可让部分用户从
          COS 下载。删除源文件后保留 COS 备份，但停止对外读取。
        </p>
      </div>
      {query.isPending && <p role="status">正在读取复制设置…</p>}
      {query.isError && (
        <div role="alert">
          <p>读取失败：{query.error.message}</p>
          <Button variant="outline" onClick={() => void query.refetch()}>
            重新加载
          </Button>
        </div>
      )}
      {cfg && (
        <>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={cfg.enabled}
              onChange={(e) => change("enabled", e.target.checked)}
            />
            启用后台复制
          </label>
          <div className="grid gap-4 md:grid-cols-2">
            {(
              [
                ["region", "COS 区域", "ap-hongkong"],
                ["bucket", "COS 存储桶", "bucket-1250000000"],
                ["access_key_id", "SecretId", ""],
                ["secret_access_key", "SecretKey", "保存后以掩码显示"],
                ["prefix", "目标根前缀", "留空使用桶根目录"],
                ["endpoint", "COS Endpoint（可选）", "留空按区域生成"],
              ] as const
            ).map(([field, label, placeholder]) => (
              <Field key={field}>
                <FieldLabel htmlFor={"cos-" + field}>{label}</FieldLabel>
                <Input
                  id={"cos-" + field}
                  type={field === "secret_access_key" ? "password" : "text"}
                  autoComplete="off"
                  value={cfg[field]}
                  placeholder={placeholder}
                  onChange={(e) => change(field, e.target.value)}
                />
              </Field>
            ))}
          </div>
          {status && (
            <div className="rounded-lg border p-4" aria-live="polite">
              <p className="font-medium">
                {!status.enabled
                  ? "复制已暂停"
                  : status.caught_up
                    ? "当前数据已追平"
                    : "正在补齐与校验"}
              </p>
              <dl className="mt-3 grid grid-cols-2 gap-3 text-sm md:grid-cols-4">
                <div>
                  <dt className="text-muted-foreground">已校验</dt>
                  <dd>
                    {status.synced} 个 / {formatBytes(status.synced_bytes)}
                  </dd>
                </div>
                <div>
                  <dt className="text-muted-foreground">待复制</dt>
                  <dd>{status.pending}</dd>
                </div>
                <div>
                  <dt className="text-muted-foreground">失败重试中</dt>
                  <dd>{status.failed}</dd>
                </div>
                <div>
                  <dt className="text-muted-foreground">历史扫描</dt>
                  <dd>{status.scan_complete ? "已完成" : "待完成"}</dd>
                </div>
              </dl>
              {status.error && (
                <p
                  role="alert"
                  className="mt-3 text-sm break-all text-destructive"
                >
                  {status.error}
                </p>
              )}
              {status.failures?.length > 0 && (
                <div className="mt-3 space-y-2 text-sm">
                  {status.failures.map((f) => (
                    <p key={f.id} className="break-all">
                      {f.key}：{f.error}（已尝试 {f.attempts} 次）
                    </p>
                  ))}
                </div>
              )}
              {status.failed > 0 && (
                <Button
                  className="mt-3"
                  variant="outline"
                  disabled={retry.isPending}
                  onClick={() => retry.mutate()}
                >
                  立即重试失败项
                </Button>
              )}
            </div>
          )}
          <div className="grid gap-4 md:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="cos-percent">
                COS 下载灰度比例（%）
              </FieldLabel>
              <Input
                id="cos-percent"
                type="number"
                min={0}
                max={100}
                step={1}
                value={cfg.gray_percent}
                onChange={(e) => change("gray_percent", Number(e.target.value))}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="cos-users">指定灰度用户 ID</FieldLabel>
              <Input
                id="cos-users"
                value={users ?? (cfg.gray_users ?? []).join(",")}
                onChange={(e) => setUsers(e.target.value)}
                placeholder="逗号分隔，可留空"
              />
            </Field>
          </div>
          <p className="text-sm text-muted-foreground">
            未追平时不能扩大灰度。新上传文件在副本校验前仍从 S3
            读取。回退时将比例设为 0 并清空指定用户；暂停复制前也需要清空灰度。
          </p>
          <div className="flex flex-wrap gap-2">
            <Button disabled={save.isPending} onClick={submit}>
              {save.isPending ? "正在保存…" : "保存副本设置"}
            </Button>
            <Button
              variant="outline"
              disabled={save.isPending}
              onClick={() => {
                setDraft({ ...cfg, gray_percent: 0, gray_users: [] })
                setUsers("")
              }}
            >
              将灰度设为 0
            </Button>
          </div>
        </>
      )}
    </Card>
  )
}
