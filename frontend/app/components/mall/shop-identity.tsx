import * as React from "react"
import { Link, useNavigate } from "react-router"

import { AuthImage } from "~/components/auth-image"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { storefrontPath } from "~/lib/shop-paths"
import { cn } from "~/lib/utils"

export type ShopIdentitySize = "sm" | "md" | "lg"

type Props = {
  name: string
  code?: string | null
  logoUrl?: string | null
  size?: ShopIdentitySize
  surface: "mall" | "shop"
  /** 嵌在另一个 <Link> 内时用 button + navigate，避免非法嵌套 a。 */
  embedded?: boolean
  /** 已在该店页：只展示，不跳转。 */
  static?: boolean
  className?: string
}

const SIZE = {
  sm: {
    avatar: "size-5",
    text: "text-[12px] font-medium",
    gap: "gap-1.5",
    shell: "p-1.5 pr-2",
  },
  md: {
    avatar: "size-6",
    text: "text-sm font-medium",
    gap: "gap-2",
    shell: "p-1.5 pr-2.5",
  },
  lg: {
    avatar: "size-16",
    text: "text-xl font-semibold tracking-tight",
    gap: "gap-3",
    shell: "p-0",
  },
} as const

export function shopInitial(name: string) {
  const t = name.trim()
  return t ? t.slice(0, 1).toUpperCase() : "?"
}

export function ShopIdentity({
  name,
  code,
  logoUrl,
  size = "md",
  surface,
  embedded = false,
  static: isStatic = false,
  className,
}: Props) {
  const navigate = useNavigate()
  const href = code ? storefrontPath(code) : undefined
  const interactive = Boolean(href) && !isStatic
  const s = SIZE[size]
  const label = interactive ? `进入店铺 ${name}` : name

  const inner = (
    <>
      <ShopAvatar name={name} logoUrl={logoUrl} className={s.avatar} />
      <span className={cn("min-w-0 truncate text-balance", s.text)}>{name}</span>
    </>
  )

  const shell = cn(
    "inline-flex min-w-0 max-w-full items-center rounded-full",
    s.shell,
    s.gap,
    interactive &&
      "cursor-pointer outline-none transition-transform duration-150 [touch-action:manipulation] hover:bg-foreground/5 active:scale-[0.96] focus-visible:ring-2 focus-visible:ring-foreground/40",
    className,
  )

  if (!interactive) {
    return (
      <span className={shell} title={name}>
        {inner}
      </span>
    )
  }

  if (embedded) {
    return (
      <button
        type="button"
        className={shell}
        aria-label={label}
        title={name}
        onClick={(e) => {
          e.preventDefault()
          e.stopPropagation()
          navigate(href!)
        }}
      >
        {inner}
      </button>
    )
  }

  return (
    <Link to={href!} className={shell} aria-label={label} title={name}>
      {inner}
    </Link>
  )
}

export function ShopAvatar({
  name,
  logoUrl,
  className,
}: {
  name: string
  logoUrl?: string | null
  className?: string
}) {
  const src = resolveFileUrl(logoUrl) ?? undefined
  const initial = shopInitial(name)
  return (
    <span
      className={cn(
        "relative inline-flex size-8 shrink-0 overflow-hidden rounded-full bg-muted outline outline-1 -outline-offset-1 outline-black/10 dark:outline-white/10",
        className,
      )}
    >
      {src ? (
        <AuthImage
          src={src}
          alt={name}
          className="size-full object-cover"
          wrapperClassName="size-full"
          fallback={
            <span className="flex size-full items-center justify-center text-[0.65em] font-semibold text-muted-foreground">
              {initial}
            </span>
          }
        />
      ) : (
        <span className="flex size-full items-center justify-center text-[0.65em] font-semibold text-muted-foreground">
          {initial}
        </span>
      )}
    </span>
  )
}
