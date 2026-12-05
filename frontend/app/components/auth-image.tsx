// AuthImage：通过授权 fetch 拉取 /api/v1/files/:id（受保护场景），
// 转成 blob URL 后挂到 <img>。
//
// 浏览器原生 <img> 无法附带 Authorization header，因此当 file_scene.visibility
// 为 authenticated/role 时，直接 <img src=...> 会拿到 401。这是给那些场景用的替代品。
//
// 用法：
//   <AuthImage src={resolveFileUrl(product.cover_url)} alt="..." className="..." />
//   const url = useAuthImageUrl(rawUrl)  // 拿到 blob URL 自己用
//
// 失败/加载中时：
//   - 默认渲染一个柔和的占位 div（与原 <img> 保持同样尺寸，只要外层给了固定宽高）
//   - 可以传 fallback 自定义占位内容
import * as React from "react"

import { apiPathOf, fetchAuthorized } from "~/lib/api"
import { filesApi, signFileRef } from "~/lib/api/files"
import { cn } from "~/lib/utils"

// 进程内缓存：同一个 URL 只拉取一次，跨组件实例共享。
//   key = src 字符串
// 文件在 S3 上时拿 CloudFront / S3 签名地址直接给 <img>（浏览器自己缓存，不占内存、不走 CORS）；
// 需要服务端处理的（本地存储、加水印）仍然授权 fetch 成 blob URL。
// 组件卸载时不立即吊销 blob，避免另一个实例正在用它而被吊销。
// 我们采用引用计数：每个组件挂载 +1，卸载 -1；归零再 revokeObjectURL（延迟 5s 防抖）。
type CacheEntry = {
  promise: Promise<string>
  url?: string
  refs: number
  revokeTimer?: number
  /** 签名地址的过期时间（毫秒时间戳）；blob URL 没有 */
  expiresAt?: number
}

const cache = new Map<string, CacheEntry>()

type Loaded = { url: string; expiresAt?: number }

async function loadImageUrl(src: string): Promise<Loaded> {
  const token = filesApi.tokenFromUrl(src)
  if (token) {
    const signed = await signFileRef(token)
    if (signed.mode === "direct" && signed.url) {
      return {
        url: signed.url,
        expiresAt:
          Date.now() + Math.max(0, (signed.expires_in ?? 0) - 60) * 1000,
      }
    }
  }
  return { url: await loadBlobUrl(src) }
}

async function loadBlobUrl(src: string): Promise<string> {
  const res = await fetchAuthorized(src)
  if (!res.ok) {
    throw new Error(`load image ${res.status}`)
  }
  const buf = await res.arrayBuffer()
  const header = new TextDecoder("utf-8", { fatal: false })
    .decode(buf.slice(0, 256))
    .trimStart()
    .toLowerCase()
  let mime = (res.headers.get("content-type") || "")
    .split(";")[0]
    .trim()
    .toLowerCase()
  if (header.includes("<svg")) {
    mime = "image/svg+xml"
  }
  const blob = new Blob([buf], { type: mime || "application/octet-stream" })
  return URL.createObjectURL(blob)
}

/** 附件 blob 的固定类型：只能下载，不会作为文档渲染。 */
export const DOWNLOAD_ONLY_MIME = "application/octet-stream"

// 附件链接（<a href>）专用：签名直链（S3 / CDN，跨源）原样返回；需要走本站代理的，
// 拉下来包成 application/octet-stream 的 blob——这种 blob 只能下载，浏览器不会把它当成
// 同源的 HTML / SVG / XML 文档打开（同源 blob 文档里的脚本能读到本站登录令牌）。
// 只处理本站文件地址；外站地址直接拒绝，不去拉取。
async function loadFileLinkUrl(src: string): Promise<Loaded> {
  if (/^[a-z][a-z0-9+.-]*:/i.test(src) && apiPathOf(src) === null) {
    throw new Error("not an app file url")
  }
  const token = filesApi.tokenFromUrl(src)
  if (token) {
    const signed = await signFileRef(token)
    if (signed.mode === "direct" && signed.url) {
      return {
        url: signed.url,
        expiresAt:
          Date.now() + Math.max(0, (signed.expires_in ?? 0) - 60) * 1000,
      }
    }
  }
  const res = await fetchAuthorized(src)
  if (!res.ok) {
    throw new Error(`load file ${res.status}`)
  }
  const buf = await res.arrayBuffer()
  return {
    url: URL.createObjectURL(new Blob([buf], { type: DOWNLOAD_ONLY_MIME })),
  }
}

type LoadKind = "media" | "link"

// link 与 media 分开缓存：同一个文件既作为 <img> 显示（blob 带真实图片类型），
// 又作为附件链接（blob 固定 octet-stream）时互不影响。
function cacheKey(src: string, kind: LoadKind): string {
  return kind === "link" ? `link:${src}` : src
}

export function acquireAuthBlobUrl(src: string): Promise<string> {
  return acquire(src)
}

export function releaseAuthBlobUrl(src: string) {
  release(src)
}

/** 附件链接地址：签名直链，或只能下载的 octet-stream blob（见 loadFileLinkUrl）。 */
export function acquireAuthFileLinkUrl(src: string): Promise<string> {
  return acquire(src, "link")
}

export function releaseAuthFileLinkUrl(src: string) {
  release(src, "link")
}

function acquire(src: string, kind: LoadKind = "media"): Promise<string> {
  const key = cacheKey(src, kind)
  let entry = cache.get(key)
  // 签名地址快过期了：换一个新的（已经显示出来的图片不受影响）。
  if (entry?.expiresAt && Date.now() > entry.expiresAt) {
    cache.delete(key)
    entry = undefined
  }
  if (!entry) {
    const created: CacheEntry = { promise: Promise.resolve(""), refs: 0 }
    const load = kind === "link" ? loadFileLinkUrl : loadImageUrl
    created.promise = load(src).then((loaded) => {
      created.url = loaded.url
      created.expiresAt = loaded.expiresAt
      return loaded.url
    })
    entry = created
    cache.set(key, entry)
  }
  entry.refs += 1
  if (entry.revokeTimer) {
    window.clearTimeout(entry.revokeTimer)
    entry.revokeTimer = undefined
  }
  return entry.promise
}

function release(src: string, kind: LoadKind = "media") {
  const key = cacheKey(src, kind)
  const entry = cache.get(key)
  if (!entry) return
  entry.refs -= 1
  if (entry.refs > 0) return
  // 归零：延迟吊销，避免快速切换页面时反复 fetch
  entry.revokeTimer = window.setTimeout(() => {
    if (entry.refs === 0) {
      if (entry.url?.startsWith("blob:")) URL.revokeObjectURL(entry.url)
      if (cache.get(key) === entry) cache.delete(key)
    }
  }, 5000)
}

/**
 * useAuthImageUrl：把一个受保护资源的 URL 解析成 blob URL。
 * src 为 falsy 时返回空串，不会发起请求。
 */
export function useAuthImageUrl(src?: string | null): {
  url: string
  loading: boolean
  error: string | null
} {
  const [url, setUrl] = React.useState("")
  const [loading, setLoading] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  React.useEffect(() => {
    if (!src) {
      setUrl("")
      setLoading(false)
      setError(null)
      return
    }
    let cancelled = false
    setLoading(true)
    setError(null)
    setUrl("")
    acquire(src)
      .then((u) => {
        if (cancelled) return
        setUrl(u)
        setLoading(false)
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setError(err instanceof Error ? err.message : "load failed")
        setLoading(false)
      })
    return () => {
      cancelled = true
      release(src)
    }
  }, [src])

  return { url, loading, error }
}

type AuthImageProps = Omit<React.ImgHTMLAttributes<HTMLImageElement>, "src"> & {
  src?: string | null
  fallback?: React.ReactNode
  // wrapperClassName 应用于占位 / 加载中 / 错误时的容器（与 <img> 保持同样尺寸）
  wrapperClassName?: string
}

export function AuthImage({
  src,
  fallback,
  className,
  wrapperClassName,
  alt = "",
  ...rest
}: AuthImageProps) {
  const { url, loading, error } = useAuthImageUrl(src)

  if (!src) {
    return (
      <div
        aria-hidden
        className={cn(
          "flex items-center justify-center bg-muted/40 text-[11px] text-muted-foreground",
          wrapperClassName ?? className
        )}
      >
        {fallback ?? null}
      </div>
    )
  }
  if (!error && (loading || !url)) {
    return (
      <div
        aria-hidden
        className={cn(
          "animate-pulse bg-muted/50",
          wrapperClassName ?? className
        )}
      />
    )
  }
  if (error) {
    return (
      <div
        aria-hidden
        className={cn(
          "flex items-center justify-center bg-muted/40 text-[11px] text-muted-foreground/70",
          wrapperClassName ?? className
        )}
      >
        {fallback ?? "无法加载"}
      </div>
    )
  }
  // eslint-disable-next-line @next/next/no-img-element
  return <img src={url} alt={alt} className={className} {...rest} />
}
