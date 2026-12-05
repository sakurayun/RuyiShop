import {
  API_BASE,
  ApiError,
  apiFetch,
  xhrUpload,
  type XhrUploadOptions,
} from "~/lib/api"
import { readStoredMerchantId } from "~/lib/current-merchant"
import { directUpload } from "~/lib/upload/direct-upload"
import type { Paginated } from "./types"

export type FileUploadRules = {
  code: string
  name: string
  allowed_mimes?: string
  allowed_exts?: string
  max_bytes: number
  /** 当前用户能不能往这个场景上传 */
  can_upload: boolean
}

export type FileScene = {
  id: number
  code: string
  name: string
  allowed_mimes?: string
  allowed_exts?: string
  max_bytes: number
  visibility: "public" | "authenticated" | "role"
  upload_perm?: string
  read_perm?: string
  description?: string
  /** @deprecated 已拆分为下面三层；后端仍返回供老前端读取，新代码请用三个布尔位 */
  watermark_enabled?: boolean
  /** 明水印（平铺文字贴图，仅图片下载链路） */
  watermark_visible_enabled?: boolean
  /** 暗水印（DCT 频域 + 视频 pHash，图片下载与虚拟礼物均生效） */
  watermark_blind_enabled?: boolean
  /** 文件水印（HMAC trailer，仅虚拟礼物打包链路） */
  watermark_binary_enabled?: boolean
  /** 固定文字水印（与访问者无关，公开场景可被 CDN 缓存） */
  watermark_fixed_enabled?: boolean
  /** 系统场景（sys-*）：内部子系统的存储设置，只能改名称、说明与存储设置，不能删除 */
  is_system?: boolean
  subsystem?: string
  /** 存储与 CDN 设置（空字段继承「存储与 CDN」页的默认值） */
  storage?: SceneStorage
  created_at?: string
  updated_at?: string
}

/** 文件场景的存储与 CDN 设置。所有字段空 / 0 = 继承全局默认。 */
export type SceneStorage = {
  backend?: "" | "local" | "s3"
  delivery?: "" | "cdn_signed" | "cdn_public" | "s3_presigned" | "proxy"
  key_prefix?: string
  storage_class?: string
  sse?: "" | "AES256" | "aws:kms"
  kms_key_id?: string
  upload_url_ttl?: number
  download_url_ttl?: number
  url_quantize?: number
  direct_upload?: boolean | null
  single_put_max?: number
  part_size?: number
  cache_control?: string
  content_disposition?: "" | "inline" | "attachment"
  expire_days?: number
}

export type FileMeta = {
  id: number
  /** 不可枚举 public_id token：对外引用键，取代数值 id 防顺序遍历 */
  public_id: string
  /** 后端计算的对外引用地址 /api/v1/files/{public_id}；前端直接用，勿从数值 id 拼接 */
  url?: string
  scene_code: string
  filename: string
  mime: string
  size: number
  sha256?: string
  owner_id?: number
  owner_type?: string
  created_at?: string
  updated_at?: string
}

export type FileSceneInput = {
  code?: string
  name: string
  allowed_mimes?: string
  allowed_exts?: string
  max_bytes: number
  visibility: FileScene["visibility"]
  upload_perm?: string
  read_perm?: string
  description?: string
  /** @deprecated 见 FileScene.watermark_enabled */
  watermark_enabled?: boolean
  watermark_visible_enabled?: boolean
  watermark_blind_enabled?: boolean
  watermark_binary_enabled?: boolean
  watermark_fixed_enabled?: boolean
  storage?: SceneStorage
}

export type FileListQuery = {
  page?: number
  size?: number
  scene?: string
  owner?: number
}

function toQuery(q: Record<string, unknown>): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(q)) {
    if (v === undefined || v === null || v === "") continue
    sp.set(k, String(v))
  }
  const s = sp.toString()
  return s ? `?${s}` : ""
}

export const filesApi = {
  // ---- Scenes
  /** 上传组件的预检规则：类型、大小、能否上传（不需要「文件场景」管理权限）。 */
  uploadRules(scene: string) {
    return apiFetch<FileUploadRules>(`/api/v1/file-upload-rules/${encodeURIComponent(scene)}`)
  },
  listScenes() {
    return apiFetch<FileScene[]>("/api/v1/file-scenes")
  },
  getScene(id: number) {
    return apiFetch<FileScene>(`/api/v1/file-scenes/${id}`)
  },
  createScene(input: FileSceneInput) {
    return apiFetch<FileScene>("/api/v1/file-scenes", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  updateScene(id: number, input: FileSceneInput) {
    return apiFetch<FileScene>(`/api/v1/file-scenes/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  deleteScene(id: number) {
    return apiFetch<{ ok: boolean }>(`/api/v1/file-scenes/${id}`, {
      method: "DELETE",
    })
  },

  // ---- Files
  list(q: FileListQuery = {}) {
    return apiFetch<Paginated<FileMeta>>(`/api/v1/files${toQuery(q)}`)
  },
  meta(publicId: string) {
    return apiFetch<FileMeta>(`/api/v1/files/${publicId}/meta`)
  },
  remove(publicId: string) {
    return apiFetch<{ ok: boolean }>(`/api/v1/files/${publicId}`, {
      method: "DELETE",
    })
  },
  upload(scene: string, file: File, ownerType?: string): Promise<FileMeta> {
    const fd = new FormData()
    fd.set("scene", scene)
    fd.set("file", file)
    if (ownerType) fd.set("owner_type", ownerType)
    return apiFetch<FileMeta>("/api/v1/files", { method: "POST", body: fd })
  },
  /**
   * uploadWithProgress 带进度的上传；调用方可订阅 onProgress 显示百分比 / 进度条。
   * 场景存 S3 时直传到 S3（大文件分片），否则 / 老后端走原来的 POST /files（XHR）。
   *
   * merchantId：文件归属的店铺（X-Merchant-Id）。在商品里上传店铺交付文件（附件、安装包、虚拟礼物素材）
   * 时传商品所在的店铺，文件记到那家店；不传则用后台当前选中的店铺。服务端只对店铺交付场景看它，
   * 并校验你是那家店的管理员。
   */
  async uploadWithProgress(
    scene: string,
    file: File,
    opts: {
      ownerType?: string
      onProgress?: XhrUploadOptions["onProgress"]
      signal?: AbortSignal
      merchantId?: number
    } = {}
  ): Promise<FileMeta> {
    const direct = await directUpload(scene, file, opts)
    if (direct) return direct
    const fd = new FormData()
    fd.set("scene", scene)
    fd.set("file", file)
    if (opts.ownerType) fd.set("owner_type", opts.ownerType)
    const stored = readStoredMerchantId()
    if (opts.merchantId && stored && opts.merchantId !== stored) {
      // xhrUpload 总会带上后台当前店铺的 X-Merchant-Id，再设一次同名请求头会被浏览器合并成「a, b」。
      // 商品不在当前店铺时改走 apiFetch（可以按请求指定 X-Merchant-Id），这种情况下没有逐字节进度。
      opts.onProgress?.(0, file.size)
      const meta = await apiFetch<FileMeta>("/api/v1/files", {
        method: "POST",
        body: fd,
        headers: { "X-Merchant-Id": String(opts.merchantId) },
        signal: opts.signal,
      })
      opts.onProgress?.(file.size, file.size)
      return meta
    }
    return xhrUpload<FileMeta>("/api/v1/files", fd, {
      onProgress: opts.onProgress,
      signal: opts.signal,
      // 没有当前店铺时 xhrUpload 不带 X-Merchant-Id，这里补上；与当前店铺相同时不用再带。
      headers:
        opts.merchantId && !stored
          ? { "X-Merchant-Id": String(opts.merchantId) }
          : undefined,
    })
  },
  // 直链 URL：不拼接访问令牌，避免 token 进入日志、浏览器历史或 Referer。
  // 受保护资源需要通过带 Authorization header 的接口访问，不再用 query token 兜底。
  // 入参是不可枚举 public_id token（非数值 id）。
  urlFor(publicId: string, opts?: { download?: boolean }): string {
    const sp = new URLSearchParams()
    if (opts?.download) sp.set("download", "1")
    const qs = sp.toString()
    return `${API_BASE}/api/v1/files/${publicId}${qs ? `?${qs}` : ""}`
  },
  // resolveUrl 把后端给的引用地址（相对 /api/v1/files/{token} 或外链 http）解析为可直接用的绝对地址。
  // 显示组件优先用实体上的 url 字段走这里，而不是从数值 id 拼。
  resolveUrl(url?: string | null, opts?: { download?: boolean }): string {
    if (!url) return ""
    let abs = url
    if (url.startsWith("/")) abs = `${API_BASE}${url}`
    if (opts?.download && abs.startsWith(`${API_BASE}/api/v1/files/`)) {
      abs += (abs.includes("?") ? "&" : "?") + "download=1"
    }
    return abs
  },
  // tokenFromUrl 从内部 file URL 提取 32 位 public_id token；非内部地址返回空串。
  tokenFromUrl(url?: string | null): string {
    if (!url) return ""
    const m = url.match(/\/api\/v1\/files\/([0-9A-Za-z]{32})/)
    return m ? m[1] : ""
  },
}

// ==================== 签名下载地址 ====================

/** POST /api/v1/files/urls 的一项：direct = url 可以直接放进 <img> / 下载；proxy = 走 /api/v1/files/{ref}。 */
export type SignedFile = {
  ref: string
  mode: "direct" | "proxy" | "error"
  url?: string
  expires_in?: number
  status?: number
  mime?: string
  size?: number
  width?: number
  height?: number
}

type SignWaiter = {
  resolve: (v: SignedFile) => void
  reject: (e: unknown) => void
}

const signCache = new Map<string, { value: SignedFile; until: number }>()
let signQueue = new Map<string, SignWaiter[]>()
let signTimer: number | undefined
let signUnsupported = false

async function flushSignQueue() {
  const batch = signQueue
  signQueue = new Map()
  signTimer = undefined
  const refs = [...batch.keys()]
  for (let i = 0; i < refs.length; i += 200) {
    const chunk = refs.slice(i, i + 200)
    try {
      const res = await apiFetch<{ items: SignedFile[] }>(
        "/api/v1/files/urls",
        {
          method: "POST",
          body: JSON.stringify({ refs: chunk }),
        }
      )
      const byRef = new Map(res.items.map((it) => [it.ref, it]))
      for (const ref of chunk) {
        const item = byRef.get(ref) ?? { ref, mode: "proxy" as const }
        if (item.mode === "direct" && item.expires_in) {
          // 提前一分钟过期，避免拿到快失效的地址。
          signCache.set(ref, {
            value: item,
            until: Date.now() + (item.expires_in - 60) * 1000,
          })
        }
        batch.get(ref)?.forEach((w) => w.resolve(item))
      }
    } catch (e) {
      // 旧版后端没有这个接口：之后都走原来的授权 fetch。
      if (e instanceof ApiError && (e.status === 404 || e.status === 405))
        signUnsupported = true
      for (const ref of chunk)
        batch.get(ref)?.forEach((w) => w.resolve({ ref, mode: "proxy" }))
    }
  }
}

/**
 * signFileRef 把文件 token 换成可以直接用的签名地址（CloudFront / S3）。同一时刻的请求合并成一次批量调用；
 * 文件需要服务端处理（本地存储、加水印）或后端不支持时返回 mode=proxy。
 */
export function signFileRef(ref: string): Promise<SignedFile> {
  const cached = signCache.get(ref)
  if (cached && cached.until > Date.now()) return Promise.resolve(cached.value)
  if (signUnsupported) return Promise.resolve({ ref, mode: "proxy" })
  return new Promise((resolve, reject) => {
    const waiters = signQueue.get(ref) ?? []
    waiters.push({ resolve, reject })
    signQueue.set(ref, waiters)
    if (signTimer === undefined)
      signTimer = window.setTimeout(flushSignQueue, 8)
  })
}
