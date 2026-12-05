import * as React from "react"
import { CameraIcon, Loader2Icon } from "lucide-react"

import { filesApi } from "~/lib/api/files"
import { cn } from "~/lib/utils"

/** 与 seed 场景 `avatar` 对齐；买家无 file-scenes 读权限，不能走 FileUploader。 */
export const AVATAR_MAX_BYTES = 2 * 1024 * 1024
export const AVATAR_ACCEPT = "image/png,image/jpeg,image/webp,image/gif"

const ALLOWED_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/webp",
  "image/gif",
])

export function validateAvatarFile(file: File): string | null {
  if (file.size > AVATAR_MAX_BYTES) return "图片不能超过 2MB"
  if (file.type && !ALLOWED_TYPES.has(file.type.toLowerCase())) {
    return "请选择 PNG / JPEG / WebP / GIF 图片"
  }
  return null
}

export async function uploadAccountAvatar(file: File): Promise<string> {
  const msg = validateAvatarFile(file)
  if (msg) throw new Error(msg)
  const meta = await filesApi.uploadWithProgress("avatar", file, {
    ownerType: "user.avatar",
  })
  const url = meta.url?.trim()
  if (!url) throw new Error("上传失败")
  return url
}

export function AvatarEditButton({
  children,
  busy = false,
  disabled = false,
  onFile,
  className,
}: {
  children: React.ReactNode
  busy?: boolean
  disabled?: boolean
  onFile: (file: File) => void
  className?: string
}) {
  const inputRef = React.useRef<HTMLInputElement>(null)
  const blocked = busy || disabled

  return (
    <span className={cn("relative inline-flex shrink-0", className)}>
      {children}
      <input
        ref={inputRef}
        type="file"
        accept={AVATAR_ACCEPT}
        className="sr-only"
        tabIndex={-1}
        onChange={(e) => {
          const f = e.target.files?.[0]
          e.target.value = ""
          if (f) onFile(f)
        }}
      />
      <button
        type="button"
        disabled={blocked}
        aria-label="更换头像"
        title="更换头像"
        onClick={() => inputRef.current?.click()}
        className={cn(
          "absolute inset-0 z-[1] rounded-full outline-none",
          "focus-visible:ring-2 focus-visible:ring-foreground/40",
          "disabled:pointer-events-none",
        )}
      />
      <span
        aria-hidden
        className={cn(
          "pointer-events-none absolute bottom-0 right-0 z-[2] grid size-6 place-items-center rounded-full",
          "bg-foreground text-background shadow-sm ring-2 ring-background",
        )}
      >
        {busy ? (
          <Loader2Icon className="size-3 animate-spin" />
        ) : (
          <CameraIcon className="size-3" />
        )}
      </span>
    </span>
  )
}
