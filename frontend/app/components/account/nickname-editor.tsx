import * as React from "react"
import { CheckIcon, Loader2Icon, PencilIcon, XIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { cn } from "~/lib/utils"

export function NicknameEditor({
  nickname,
  username,
  busy = false,
  onSave,
  className,
}: {
  nickname: string
  username: string
  busy?: boolean
  onSave: (nickname: string) => Promise<void>
  className?: string
}) {
  const [editing, setEditing] = React.useState(false)
  const [draft, setDraft] = React.useState(nickname)
  const inputRef = React.useRef<HTMLInputElement>(null)
  const display = nickname.trim() || username

  React.useEffect(() => {
    if (!editing) setDraft(nickname)
  }, [nickname, editing])

  React.useEffect(() => {
    if (editing) inputRef.current?.focus()
  }, [editing])

  const commit = async () => {
    const next = draft.trim()
    if (next === nickname.trim()) {
      setEditing(false)
      return
    }
    try {
      await onSave(next)
      setEditing(false)
    } catch {
      // 失败时保持编辑，错误由调用方 toast
    }
  }

  if (!editing) {
    return (
      <span className="flex min-w-0 items-center gap-1">
        <span className={cn("min-w-0 truncate", className)}>{display}</span>
        <button
          type="button"
          aria-label="修改用户名"
          title="修改用户名"
          disabled={busy}
          onClick={() => setEditing(true)}
          className="grid size-8 shrink-0 place-items-center rounded-full text-muted-foreground transition-colors hover:bg-foreground/5 hover:text-foreground disabled:opacity-50"
        >
          <PencilIcon className="size-3.5" />
        </button>
      </span>
    )
  }

  return (
    <span className="flex min-w-0 items-center gap-1">
      <Input
        ref={inputRef}
        value={draft}
        maxLength={64}
        disabled={busy}
        aria-label="用户名"
        placeholder={username}
        autoComplete="nickname"
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault()
            void commit()
          }
          if (e.key === "Escape") {
            e.preventDefault()
            setDraft(nickname)
            setEditing(false)
          }
        }}
        className="h-9 min-w-0 flex-1"
      />
      <Button
        type="button"
        size="icon"
        variant="ghost"
        className="size-8 shrink-0"
        disabled={busy}
        aria-label="保存用户名"
        onClick={() => void commit()}
      >
        {busy ? <Loader2Icon className="animate-spin" /> : <CheckIcon />}
      </Button>
      <Button
        type="button"
        size="icon"
        variant="ghost"
        className="size-8 shrink-0"
        disabled={busy}
        aria-label="取消"
        onClick={() => {
          setDraft(nickname)
          setEditing(false)
        }}
      >
        <XIcon />
      </Button>
    </span>
  )
}
