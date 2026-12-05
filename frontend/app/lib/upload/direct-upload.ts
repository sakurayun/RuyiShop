import { ApiError, apiFetch, xhrUpload } from "~/lib/api"
import type { FileMeta } from "~/lib/api/files"

// 通用文件直传（后端 /api/v1/file-uploads，见 backend/internal/service/storage_upload.go）：
//   1. 初始化：小文件先算整文件 SHA-256，服务端给一个单次 PUT 的签名地址；大文件走分片。
//   2. 分片：每片算 SHA-256 后签名、直接 PUT 到 S3，并行 4 片；连不上 S3 时这一片改由服务端代传。
//   3. 完成：服务端以 S3 实际收到的分片为准合并、校验、判断类型；缺片时补传后再完成一次。
// 服务端说 proxy（场景存本地 / 关了直传）、或者老后端没有这个接口时返回 null，调用方改用原来的 POST /files。

const HASH_WHOLE_MAX = 64 << 20 // 不超过这个大小时先算整文件 SHA-256（服务端据此给单次上传）
const PART_CONCURRENCY = 4
const PART_RETRIES = 3
const POLL_INTERVAL = 1500

type UploadView = {
  upload_id?: string
  mode: "proxy" | "single" | "multipart"
  state?: string
  url?: string
  method?: string
  headers?: Record<string, string>
  part_size?: number
  part_count?: number
  received?: number[]
  expires_in?: number
  error?: string
  file?: FileMeta
}

type PartURL = {
  n: number
  url: string
  headers?: Record<string, string>
  expires_in?: number
}

export type DirectUploadOptions = {
  ownerType?: string
  onProgress?: (loaded: number, total: number) => void
  signal?: AbortSignal
  /**
   * 文件归属的店铺（X-Merchant-Id）。在商品里上传店铺交付文件时传商品所在店铺；
   * 不传则用后台当前选中的店铺。只在开始直传时需要（会话里记着），分片 / 完成不再带。
   */
  merchantId?: number
}

/** 外部地址（S3 / CDN）的 PUT：不带登录信息，只带签名要求的请求头。 */
function putExternal(
  url: string,
  headers: Record<string, string> | undefined,
  body: Blob,
  onProgress: (loaded: number) => void,
  signal?: AbortSignal
): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open("PUT", url, true)
    for (const [k, v] of Object.entries(headers ?? {}))
      xhr.setRequestHeader(k, v)
    xhr.upload.onprogress = (e) => onProgress(e.loaded)
    const onAbort = () => xhr.abort()
    signal?.addEventListener("abort", onAbort, { once: true })
    const done = () => signal?.removeEventListener("abort", onAbort)
    xhr.onerror = () => {
      done()
      reject(new ApiError("网络错误", 0))
    }
    xhr.onabort = () => {
      done()
      reject(new ApiError("已取消", 0))
    }
    xhr.onload = () => {
      done()
      if (xhr.status >= 200 && xhr.status < 300) resolve()
      else reject(new ApiError(`上传失败（${xhr.status}）`, xhr.status))
    }
    xhr.send(body)
  })
}

async function sha256Hex(blob: Blob): Promise<string> {
  const buf = await blob.arrayBuffer()
  const digest = await crypto.subtle.digest("SHA-256", buf)
  return Array.from(new Uint8Array(digest), (b) =>
    b.toString(16).padStart(2, "0")
  ).join("")
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

function checkAborted(signal?: AbortSignal) {
  if (signal?.aborted) throw new ApiError("已取消", 0)
}

/**
 * 直传一个文件。返回 null 表示这个场景 / 后端不支持直传，调用方应改用原来的上传接口。
 * 一旦开始往 S3 传数据就不再退回旧接口（失败直接报错），避免重复上传。
 */
export async function directUpload(
  scene: string,
  file: File,
  opts: DirectUploadOptions = {}
): Promise<FileMeta | null> {
  if (typeof crypto === "undefined" || !crypto.subtle) return null
  const total = file.size
  const report = (loaded: number) =>
    opts.onProgress?.(Math.min(loaded, total), total)

  const sha256 = total <= HASH_WHOLE_MAX ? await sha256Hex(file) : undefined
  checkAborted(opts.signal)

  let view: UploadView
  try {
    view = await apiFetch<UploadView>("/api/v1/file-uploads", {
      method: "POST",
      headers: opts.merchantId
        ? { "X-Merchant-Id": String(opts.merchantId) }
        : undefined,
      body: JSON.stringify({
        scene,
        filename: file.name,
        size: total,
        mime: file.type || "application/octet-stream",
        sha256,
        owner_type: opts.ownerType,
      }),
    })
  } catch (err) {
    // 老后端没有直传接口：退回旧接口。其余错误（类型 / 大小不符等）照常报给用户。
    if (err instanceof ApiError && (err.status === 404 || err.status === 405))
      return null
    throw err
  }
  if (view.mode === "proxy" || !view.upload_id) return null
  const id = view.upload_id

  const abort = () => {
    apiFetch(`/api/v1/file-uploads/${id}`, { method: "DELETE" }).catch(() => {})
  }
  opts.signal?.addEventListener("abort", abort, { once: true })
  try {
    if (view.mode === "single") {
      try {
        await putExternal(view.url!, view.headers, file, report, opts.signal)
      } catch (err) {
        checkAborted(opts.signal)
        // 连不上 S3 或地址过期：放弃这次会话，退回旧接口（小文件，旧接口能传）。
        abort()
        if (err instanceof ApiError && (err.status === 0 || err.status === 403))
          return null
        throw err
      }
    } else {
      await uploadParts(id, file, view, report, opts.signal)
    }
    report(total)
    return await finish(id, file, view, report, opts.signal)
  } catch (err) {
    if (opts.signal?.aborted) throw new ApiError("已取消", 0)
    throw err
  } finally {
    opts.signal?.removeEventListener("abort", abort)
  }
}

/** 并行上传还没收到的分片；连续连不上 S3 后改由服务端代传。 */
async function uploadParts(
  id: string,
  file: File,
  view: UploadView,
  report: (loaded: number) => void,
  signal?: AbortSignal,
  only?: number[]
) {
  const partSize = view.part_size!
  const count = view.part_count!
  const received = new Set(view.received ?? [])
  const todo: number[] = []
  for (let n = 1; n <= count; n++) {
    if (only ? only.includes(n) : !received.has(n)) todo.push(n)
  }
  const sliceOf = (n: number) =>
    file.slice((n - 1) * partSize, Math.min(n * partSize, file.size))
  // 进度：已完成的分片 + 正在传的分片各自的已发送字节。
  let doneBytes = 0
  for (let n = 1; n <= count; n++)
    if (!todo.includes(n)) doneBytes += sliceOf(n).size
  const inflight = new Map<number, number>()
  const tick = () => {
    let sum = doneBytes
    inflight.forEach((v) => (sum += v))
    report(sum)
  }
  tick()

  let viaServer = false // 连续直传失败后，后面的分片都由服务端代传
  let s3Failures = 0

  const sendPart = async (n: number) => {
    const body = sliceOf(n)
    const sum = await sha256Hex(body)
    for (let attempt = 0; ; attempt++) {
      checkAborted(signal)
      try {
        if (viaServer) {
          await xhrUpload(`/api/v1/file-uploads/${id}/parts/${n}`, body, {
            method: "PUT",
            headers: { "X-Chunk-Sha256": sum },
            onProgress: (loaded) => {
              inflight.set(n, loaded)
              tick()
            },
            signal,
          })
        } else {
          const res = await apiFetch<{ urls: PartURL[] }>(
            `/api/v1/file-uploads/${id}/parts`,
            {
              method: "POST",
              body: JSON.stringify({ parts: [{ n, sha256: sum }] }),
            }
          )
          const u = res.urls[0]
          await putExternal(
            u.url,
            u.headers,
            body,
            (loaded) => {
              inflight.set(n, loaded)
              tick()
            },
            signal
          )
          s3Failures = 0
        }
        inflight.delete(n)
        doneBytes += body.size
        tick()
        return
      } catch (err) {
        inflight.delete(n)
        tick()
        checkAborted(signal)
        const status = err instanceof ApiError ? err.status : 0
        // 400（校验不符等）、404（会话没了）、410（过期）不重试。
        if (status === 400 || status === 404 || status === 410) throw err
        if (!viaServer && status === 0 && ++s3Failures >= 2) viaServer = true
        if (attempt >= PART_RETRIES) throw err
        await sleep(800 * 2 ** attempt)
      }
    }
  }

  let next = 0
  const worker = async () => {
    while (next < todo.length) {
      const n = todo[next++]
      await sendPart(n)
    }
  }
  await Promise.all(
    Array.from({ length: Math.min(PART_CONCURRENCY, todo.length) }, worker)
  )
}

/** 完成上传：缺片时补传一次；大文件服务端异步合并，轮询到结果。 */
async function finish(
  id: string,
  file: File,
  view: UploadView,
  report: (loaded: number) => void,
  signal?: AbortSignal
): Promise<FileMeta> {
  for (let round = 0; ; round++) {
    checkAborted(signal)
    let res: UploadView
    try {
      res = await apiFetch<UploadView>(`/api/v1/file-uploads/${id}/complete`, {
        method: "POST",
      })
    } catch (err) {
      // 服务端没看到全部分片：查一下收到了哪些，补传缺的。
      if (
        view.mode === "multipart" &&
        round === 0 &&
        err instanceof ApiError &&
        err.status === 400
      ) {
        const cur = await apiFetch<UploadView>(`/api/v1/file-uploads/${id}`)
        if (cur.state === "uploading") {
          const got = new Set(cur.received ?? [])
          const missing: number[] = []
          for (let n = 1; n <= view.part_count!; n++)
            if (!got.has(n)) missing.push(n)
          if (missing.length > 0) {
            await uploadParts(id, file, view, report, signal, missing)
            continue
          }
        }
      }
      throw err
    }
    while (!res.file) {
      if (res.state === "failed")
        throw new ApiError(res.error || "上传失败", 400)
      if (res.state !== "completing" && res.state !== "done")
        throw new ApiError("上传失败", 500)
      await sleep(POLL_INTERVAL)
      checkAborted(signal)
      res = await apiFetch<UploadView>(`/api/v1/file-uploads/${id}`)
    }
    return res.file
  }
}
