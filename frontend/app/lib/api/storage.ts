import { apiFetch } from "~/lib/api"

/** 密钥掩码：回传它表示沿用已保存的值；SECRET_CLEAR 表示清空。 */
export const SECRET_MASK = "********"
export const SECRET_CLEAR = "__clear__"

export type StorageBackend = "local" | "s3"
export type StorageDelivery =
  | "cdn_signed"
  | "cdn_public"
  | "s3_presigned"
  | "proxy"

export type StorageS3Settings = {
  enabled: boolean
  region: string
  bucket: string
  endpoint: string
  public_endpoint: string
  path_style: boolean
  access_key_id: string
  secret_access_key: string
  prefix: string
  storage_class: string
  sse: string
  kms_key_id: string
}

export type StorageCloudFrontSettings = {
  enabled: boolean
  domain: string
  key_pair_id: string
  private_key: string
  path_prefix: string
  distribution_id: string
}

export type StorageDefaults = {
  backend: StorageBackend
  delivery: StorageDelivery
  upload_url_ttl: number
  download_url_ttl: number
  url_quantize: number | null
  direct_upload: boolean | null
  single_put_max: number
  part_size: number
  cache_control: string
}

export type StorageSettings = {
  s3: StorageS3Settings
  cloudfront: StorageCloudFrontSettings
  defaults: StorageDefaults
  cors_origins: string[]
}

export type StorageStatus = {
  s3_active: boolean
  cloudfront_active: boolean
  cdn_provider?: string
  cdn_domain?: string
  error?: string
  reloaded_at: string
}

/**
 * 当前生效的 S3 设置有没有经「测试连接」确认存储会校验 SHA-256（决定单次直传完成时服务端是否回读）：
 * inactive = S3 没生效；untested = 没测过；stale = 最近一次测的是另一组设置（或之后改过设置）；
 * enforcing = 确认会校验，不回读；not_enforcing = 测过，不校验（或测试出错），回读。
 */
export type StorageChecksumTrustState =
  | "inactive"
  | "untested"
  | "stale"
  | "enforcing"
  | "not_enforcing"

export type StorageChecksumTrust = {
  state: StorageChecksumTrustState
  /** 测试时间（只有 enforcing / not_enforcing 带） */
  tested_at?: string
}

export type StorageSettingsView = {
  settings: StorageSettings
  /** 由配置文件 / 环境变量提供、页面不能改的部分 */
  file_managed: ("s3" | "cloudfront")[]
  status: StorageStatus
  checksum_trust: StorageChecksumTrust
}

export type StorageTestResult = {
  check: string
  level: "ok" | "warn" | "fail" | "skip"
  ms: number
  detail: string
}

export type StorageTemplate = {
  key: string
  title: string
  where: string
  body: string
  notes?: string
}

/** 某个场景（含 sys-* 系统场景）实际生效的存储策略。 */
export type StoragePolicy = {
  scene: string
  subsystem: string
  visibility: string
  backend: StorageBackend
  delivery: StorageDelivery
  key_prefix: string
  storage_class: string
  sse: string
  kms_key_id: string
  direct_upload: boolean
  single_put_max: number
  part_size: number
  cache_control: string
  content_disposition: string
  expire_days: number
  upload_url_ttl: number
  download_url_ttl: number
  url_quantize: number
  notes?: string[]
}

export const storageApi = {
  get: () => apiFetch<StorageSettingsView>("/api/v1/admin/storage/settings"),
  save: (s: StorageSettings) =>
    apiFetch<StorageSettingsView>("/api/v1/admin/storage/settings", {
      method: "PUT",
      body: JSON.stringify(s),
    }),
  /** checksum_trust：测试后「当前生效的」S3 设置的校验信任状态（测的是没保存的设置时，保存后才对得上） */
  test: (s: StorageSettings) =>
    apiFetch<{
      results: StorageTestResult[]
      checksum_trust: StorageChecksumTrust
    }>("/api/v1/admin/storage/settings/test", {
      method: "POST",
      body: JSON.stringify(s),
    }),
  templates: () =>
    apiFetch<{ templates: StorageTemplate[] }>(
      "/api/v1/admin/storage/settings/templates"
    ),
  policies: () =>
    apiFetch<{ policies: StoragePolicy[] }>("/api/v1/admin/storage/policies"),
}

export const BACKEND_LABEL: Record<StorageBackend, string> = {
  local: "本地磁盘",
  s3: "S3",
}

export const DELIVERY_LABEL: Record<StorageDelivery, string> = {
  cdn_signed: "CDN 签名地址",
  cdn_public: "CDN 长期地址",
  s3_presigned: "S3 预签名地址",
  proxy: "服务端转发",
}

export const STORAGE_CLASSES = [
  ["STANDARD", "标准 STANDARD"],
  ["INTELLIGENT_TIERING", "智能分层 INTELLIGENT_TIERING"],
  ["STANDARD_IA", "低频 STANDARD_IA"],
  ["ONEZONE_IA", "单区低频 ONEZONE_IA"],
  ["GLACIER_IR", "即时检索归档 GLACIER_IR"],
] as const

export const SUBSYSTEM_LABEL: Record<string, string> = {
  files: "通用文件",
  "app-blob": "应用补丁文件",
  "app-manifest": "应用补丁清单",
  "gift-archive": "虚拟礼物打包",
  tmp: "临时文件",
}

export function formatBytes(n: number) {
  if (!Number.isFinite(n) || n <= 0) return "0 B"
  const units = ["B", "KB", "MB", "GB", "TB", "PB"]
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

// ==================== 迁移与对账 ====================

export type MigrationSourceEstimate = {
  source: string
  subsystem: string
  count: number
  bytes: number
  to_s3: boolean
}

export type MigrationJob = {
  id: number
  kind: "local_to_s3" | "delete_local"
  state: "pending" | "running" | "paused" | "done" | "failed" | "cancelled"
  options: string
  cursor: string
  total: number
  done: number
  skipped: number
  failed: number
  total_bytes: number
  done_bytes: number
  error: string
  created_by: number
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export type MigrationOverview = {
  current: MigrationJob | null
  recent: MigrationJob[]
  vacuum_hint: boolean
}

export type MigrationEstimate = {
  local: MigrationSourceEstimate[]
  db: MigrationSourceEstimate[]
  local_copies: MigrationSourceEstimate
  truncated?: boolean
}

export type MigrationFailure = {
  id: number
  job_id: number
  source: string
  ref: string
  error: string
  attempts: number
  created_at: string
}

export type OrphanSweep = { subsystem: string; count: number; bytes: number }

export type MigrationStartOptions = {
  sources?: ("local" | "db")[]
  max_mbps?: number
  concurrency?: number
}

const M = "/api/v1/admin/storage"

export const migrationApi = {
  migration: () => apiFetch<MigrationOverview>(`${M}/migration`),
  estimate: () => apiFetch<MigrationEstimate>(`${M}/migration/estimate`),
  startMigration: (
    kind: MigrationJob["kind"],
    options: MigrationStartOptions = {}
  ) =>
    apiFetch<MigrationJob>(`${M}/migration`, {
      method: "POST",
      body: JSON.stringify({ kind, options }),
    }),
  migrationAction: (
    id: number,
    action: "pause" | "resume" | "cancel" | "retry"
  ) =>
    apiFetch<MigrationOverview>(`${M}/migration/${id}/${action}`, {
      method: "POST",
    }),
  failures: (id: number, page = 1) =>
    apiFetch<{ items: MigrationFailure[]; total: number }>(
      `${M}/migration/${id}/failures?page=${page}&size=50`
    ),
  orphans: () =>
    apiFetch<{ items: OrphanSweep[]; grace_days: number }>(`${M}/orphans`),
  /** 删掉应用版本 / 制品后留下、没有任何引用的安装包 / 更新包（超过 grace_hours 才算）。 */
  appOrphans: () =>
    apiFetch<{ count: number; bytes: number; grace_hours: number }>(
      `${M}/app-orphans`
    ),
  pruneAppOrphans: () =>
    apiFetch<{ files: number; bytes: number }>(`${M}/app-orphans/prune`, {
      method: "POST",
    }),
}
