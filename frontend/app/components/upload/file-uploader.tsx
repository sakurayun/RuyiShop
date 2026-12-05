import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { Loader2Icon, UploadIcon, XIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { Progress } from "~/components/ui/progress"
import { ApiError } from "~/lib/api"
import { filesApi, type FileMeta, type FileUploadRules } from "~/lib/api/files"
import { AuthImage } from "~/components/auth-image"
import { cn } from "~/lib/utils"

type FileUploaderProps = {
  scene: string
  /** 当前已上传文件的对外引用地址（/api/v1/files/{token}，受控） */
  value?: string | null
  onChange?: (url: string | null, meta?: FileMeta) => void
  /** "image" 显示缩略图；"any" 显示文件名 */
  mode?: "image" | "any"
  /** 业务关联，例如 "user.avatar" */
  ownerType?: string
  className?: string
  disabled?: boolean
}

function humanSize(bytes: number): string {
  if (!Number.isFinite(bytes)) return ""
  const u = ["B", "KB", "MB", "GB"]
  let i = 0
  let n = bytes
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(n >= 10 || i === 0 ? 0 : 1)} ${u[i]}`
}

function clientValidate(scene: Pick<FileUploadRules, "max_bytes" | "allowed_mimes">, file: File): string | null {
  if (file.size > scene.max_bytes) {
    return `文件超出大小限制（${humanSize(scene.max_bytes)}）`
  }
  const mimes = (scene.allowed_mimes || "")
    .split(",")
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)
  if (mimes.length > 0) {
    const m = file.type.toLowerCase()
    const ok = mimes.some((p) =>
      p.endsWith("/*") ? m.startsWith(p.slice(0, -1)) : p === m,
    )
    if (!ok && m) return `不支持的文件类型：${m}`
  }
  return null
}

export function FileUploader({
  scene,
  value,
  onChange,
  mode = "any",
  ownerType,
  className,
  disabled,
}: FileUploaderProps) {
  const inputRef = React.useRef<HTMLInputElement>(null)
  const [uploading, setUploading] = React.useState(false)
  const [progress, setProgress] = React.useState<{
    loaded: number
    total: number
  } | null>(null)
  const [error, setError] = React.useState<string | null>(null)
  const [dragOver, setDragOver] = React.useState(false)

  // 只读上传规则：场景配置列表要「文件场景」管理权限，店铺成员读不到（以前每次打开都 403）。
  const sceneQuery = useQuery({
    queryKey: ["file-upload-rules", scene],
    queryFn: () => filesApi.uploadRules(scene).catch(() => null),
    staleTime: 300_000,
  })

  const token = value ? filesApi.tokenFromUrl(value) : ""
  const metaQuery = useQuery({
    queryKey: ["file-meta", token],
    queryFn: () => (token ? filesApi.meta(token) : Promise.resolve(null)),
    enabled: !!token,
  })

  const accept = React.useMemo(() => {
    const s = sceneQuery.data
    if (!s) return undefined
    return [s.allowed_mimes, s.allowed_exts].filter(Boolean).join(",") || undefined
  }, [sceneQuery.data])

  const upload = React.useCallback(
    async (file: File) => {
      setError(null)
      const s = sceneQuery.data
      if (s) {
        const msg = clientValidate(s, file)
        if (msg) {
          setError(msg)
          return
        }
      }
      setUploading(true)
      setProgress({ loaded: 0, total: file.size })
      try {
        const meta = await filesApi.uploadWithProgress(scene, file, {
          ownerType,
          onProgress: (loaded, total) => {
            setProgress({ loaded, total: total || file.size })
          },
        })
        onChange?.(meta.url ?? null, meta)
      } catch (e) {
        setError(e instanceof ApiError ? e.message : "上传失败")
      } finally {
        setUploading(false)
        setProgress(null)
      }
    },
    [scene, ownerType, onChange, sceneQuery.data],
  )

  const onPick = (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    e.target.value = "" // 允许同名重复选择
    if (f) upload(f)
  }

  const onDrop = (e: React.DragEvent) => {
    e.preventDefault()
    setDragOver(false)
    const f = e.dataTransfer.files?.[0]
    if (f) upload(f)
  }

  const clear = () => onChange?.(null)
  const previewUrl = value ? filesApi.resolveUrl(value) : null

  return (
    <div className={cn("flex flex-col gap-2", className)}>
      <div
        onClick={() => !disabled && inputRef.current?.click()}
        onDragOver={(e) => {
          e.preventDefault()
          setDragOver(true)
        }}
        onDragLeave={() => setDragOver(false)}
        onDrop={onDrop}
        className={cn(
          "relative flex cursor-pointer items-center gap-3 rounded-md border border-dashed bg-muted/30 p-3 text-sm transition-colors",
          dragOver && "border-primary bg-primary/5",
          disabled && "pointer-events-none opacity-60",
        )}
      >
        {mode === "image" && value && previewUrl ? (
          <AuthImage
            src={previewUrl}
            alt="preview"
            className="size-14 rounded-md object-cover"
            wrapperClassName="size-14 rounded-md"
          />
        ) : (
          <div className="flex size-14 items-center justify-center rounded-md bg-background">
            <UploadIcon className="size-5 text-muted-foreground" />
          </div>
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          {value && metaQuery.data ? (
            <>
              <span className="truncate font-medium">{metaQuery.data.filename}</span>
              <span className="text-xs text-muted-foreground">
                {metaQuery.data.mime} · {humanSize(metaQuery.data.size)}
              </span>
            </>
          ) : (
            <>
              <span className="font-medium">点击或拖拽上传</span>
              {sceneQuery.data && (
                <span className="text-xs text-muted-foreground">
                  {(sceneQuery.data.allowed_mimes || "任意类型").replace(/,/g, "、")} ·
                  ≤ {humanSize(sceneQuery.data.max_bytes)}
                </span>
              )}
            </>
          )}
        </div>
        {uploading && (
          <div className="flex shrink-0 items-center gap-2 text-xs tabular-nums text-muted-foreground">
            <Loader2Icon className="size-4 animate-spin" />
            {progress && progress.total > 0 ? (
              <span>{Math.round((progress.loaded / progress.total) * 100)}%</span>
            ) : null}
          </div>
        )}
        {value && !uploading && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            onClick={(e) => {
              e.stopPropagation()
              clear()
            }}
            aria-label="清除"
          >
            <XIcon />
          </Button>
        )}
        <input
          ref={inputRef}
          type="file"
          accept={accept}
          className="hidden"
          onChange={onPick}
          disabled={disabled || uploading}
        />
      </div>
      {uploading && (
        <Progress
          value={
            progress && progress.total > 0
              ? (progress.loaded / progress.total) * 100
              : 0
          }
          indeterminate={!progress || progress.total === 0}
          aria-label="上传进度"
        />
      )}
      {error && <p className="text-xs text-destructive">{error}</p>}
    </div>
  )
}
