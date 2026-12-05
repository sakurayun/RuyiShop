import * as React from "react"

import { FileUploader } from "~/components/upload/file-uploader"
import { filesApi } from "~/lib/api/files"

// 用 URL 字符串保存的图片/附件字段，包装一层 FileUploader：
// - 接收 value: string（"/api/v1/files/123" 形式）
// - onChange: 回传新的 URL 字符串（或 ""）
//
// 之所以不直接改 mall 的存储为 file_id：
//   1) 已存在的字段都是 URL；
//   2) URL 也允许外链（迁移期）；
//   3) UI 层只需要"上传 → 写 URL"。

type Props = {
  scene: string
  value: string
  onChange: (url: string) => void
  mode?: "image" | "any"
  ownerType?: string
  className?: string
  disabled?: boolean
}

export function FileUploaderUrl({
  scene,
  value,
  onChange,
  mode = "any",
  ownerType,
  className,
  disabled,
}: Props) {
  // 字段本就是 URL 字符串；FileUploader 现在也以 URL 为受控值，直接透传即可。
  return (
    <FileUploader
      scene={scene}
      value={value || null}
      mode={mode}
      ownerType={ownerType}
      className={className}
      disabled={disabled}
      onChange={(nextURL) => onChange(nextURL ?? "")}
    />
  )
}

// 给 <img src> 用：把存储的内部 URL（/api/v1/files/{token}）或外链解析为可访问的绝对地址。
export function resolveFileUrl(value?: string | null): string | undefined {
  if (!value) return undefined
  return filesApi.resolveUrl(value) || undefined
}
