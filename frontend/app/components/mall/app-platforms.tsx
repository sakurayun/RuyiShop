import * as React from "react"
import { gsap } from "gsap"
import { useGSAP } from "@gsap/react"
import { CheckIcon, MonitorIcon, LaptopIcon, TerminalIcon } from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { ReleaseNotes } from "~/components/release-notes"
import type { PublicAppRelease } from "~/lib/api/mall"
import {
  appPlatformLabel,
  parseAppPlatformKey,
} from "~/lib/app-platforms"
import { cn } from "~/lib/utils"

gsap.registerPlugin(useGSAP)

function platformIcon(target: string) {
  if (target === "darwin") return LaptopIcon
  if (target === "linux") return TerminalIcon
  return MonitorIcon
}

function uniquePlatforms(releases: PublicAppRelease[]): string[] {
  const set = new Set<string>()
  for (const row of releases) {
    for (const key of row.platforms ?? []) set.add(key)
  }
  return Array.from(set).sort()
}

export function AppPlatformStrip({
  releases,
  compact = false,
}: {
  releases: PublicAppRelease[]
  compact?: boolean
}) {
  const root = React.useRef<HTMLDivElement>(null)
  const keys = uniquePlatforms(releases)
  useGSAP(
    () => {
      if (typeof window === "undefined" || keys.length === 0) return
      if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return
      gsap.from("[data-app-platform]", {
        opacity: 0,
        y: 8,
        duration: 0.35,
        stagger: 0.09,
        ease: "power2.out",
      })
    },
    { scope: root, dependencies: [keys.join("|")], revertOnUpdate: true },
  )
  if (keys.length === 0) return null
  return (
    <div
      ref={root}
      className={cn("flex flex-wrap gap-2", compact && "mt-2")}
      aria-label="已提供的安装平台"
    >
      {keys.map((key) => {
        const { target, arch } = parseAppPlatformKey(key)
        const Icon = platformIcon(target)
        return (
          <div
            key={key}
            data-app-platform
            className={cn(
              "inline-flex items-center gap-1.5 rounded-2xl bg-surface px-2.5 py-1.5 ring-1 ring-foreground/8",
              compact ? "min-h-10 text-[12px]" : "min-h-10 text-sm",
            )}
          >
            <Icon className="size-3.5 text-muted-foreground" aria-hidden />
            <span className="text-balance">
              {appPlatformLabel(target, arch)} 已提供
            </span>
          </div>
        )
      })}
    </div>
  )
}

export function AppReleaseTimeline({
  releases,
}: {
  releases: PublicAppRelease[]
}) {
  const root = React.useRef<HTMLOListElement>(null)
  useGSAP(
    () => {
      if (typeof window === "undefined" || releases.length === 0) return
      if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return
      gsap.from("[data-app-release]", {
        opacity: 0,
        y: 10,
        duration: 0.4,
        stagger: 0.09,
        ease: "power2.out",
      })
    },
    {
      scope: root,
      dependencies: [releases.map((r) => r.version).join("|")],
      revertOnUpdate: true,
    },
  )
  if (releases.length === 0) return null
  return (
    <ol ref={root} className="flex flex-col gap-5">
      {releases.map((row) => (
        <li key={row.version} data-app-release className="flex flex-col gap-2">
          <div className="flex flex-wrap items-baseline gap-2">
            <span className="text-sm font-semibold tabular-nums text-balance">
              {row.version}
            </span>
            {row.is_latest ? <Badge variant="secondary">最新</Badge> : null}
            <span className="text-xs tabular-nums text-muted-foreground">
              {formatAppDate(row.pub_date)}
            </span>
          </div>
          {(row.platforms ?? []).length > 0 ? (
            <p className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
              <CheckIcon className="size-3" aria-hidden />
              {(row.platforms ?? [])
                .map((key) => {
                  const { target, arch } = parseAppPlatformKey(key)
                  return appPlatformLabel(target, arch)
                })
                .join(" · ")}
            </p>
          ) : null}
          {row.notes ? <ReleaseNotes body={row.notes} /> : null}
        </li>
      ))}
    </ol>
  )
}

function formatAppDate(raw: string) {
  const t = Date.parse(raw)
  if (Number.isNaN(t)) return raw
  return new Date(t).toLocaleString("zh-CN")
}
