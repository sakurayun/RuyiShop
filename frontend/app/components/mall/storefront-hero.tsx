import * as React from "react"
import { Link } from "react-router"
import { gsap } from "gsap"
import { useGSAP } from "@gsap/react"

import { ShopAvatar } from "~/components/mall/shop-identity"
import type { Merchant } from "~/lib/api/mall"
import { storefrontPath } from "~/lib/shop-paths"
import { cn } from "~/lib/utils"

gsap.registerPlugin(useGSAP)

type Props = {
  shop: Merchant
  surface: "mall" | "shop"
  compact?: boolean
  className?: string
}

export function StorefrontHero({ shop, surface, compact = false, className }: Props) {
  const root = React.useRef<HTMLElement>(null)
  const allHref = storefrontPath()

  useGSAP(
    () => {
      if (typeof window === "undefined") return
      if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return
      gsap.from("[data-hero-part]", {
        opacity: 0,
        y: 8,
        duration: 0.4,
        stagger: 0.08,
        ease: "power2.out",
      })
    },
    { scope: root, dependencies: [shop.code], revertOnUpdate: true },
  )

  const desc = shop.description?.trim()

  if (compact) {
    return (
      <section
        ref={root}
        className={cn(
          "mx-1 mb-2 flex items-center gap-3 rounded-2xl bg-white px-3 py-3 shadow-[0_1px_2px_rgba(0,0,0,0.04)]",
          className,
        )}
      >
        <div data-hero-part>
          <ShopAvatar
            name={shop.name}
            logoUrl={shop.logo_url}
            className="size-14"
          />
        </div>
        <div className="min-w-0 flex-1">
          <h1
            data-hero-part
            className="truncate text-[16px] font-semibold tracking-tight text-balance"
          >
            {shop.name}
          </h1>
          {desc ? (
            <p
              data-hero-part
              className="mt-0.5 line-clamp-2 text-[12px] leading-snug text-muted-foreground text-pretty"
            >
              {desc}
            </p>
          ) : null}
          <Link
            data-hero-part
            to={allHref}
            className="mt-1 inline-flex min-h-10 items-center text-[12px] font-medium text-muted-foreground underline-offset-2 transition-colors hover:text-foreground hover:underline"
          >
            全部店铺
          </Link>
        </div>
      </section>
    )
  }

  return (
    <section
      ref={root}
      className={cn("flex items-start gap-4 px-1", className)}
    >
      <div data-hero-part>
        <ShopAvatar
          name={shop.name}
          logoUrl={shop.logo_url}
          className="size-[4.5rem]"
        />
      </div>
      <div className="min-w-0 flex-1 pt-0.5">
        <h1
          data-hero-part
          className="text-2xl font-semibold tracking-tight text-balance md:text-3xl"
        >
          {shop.name}
        </h1>
        {desc ? (
          <p
            data-hero-part
            className="mt-1 max-w-2xl line-clamp-2 text-sm text-muted-foreground text-pretty"
          >
            {desc}
          </p>
        ) : null}
        <Link
          data-hero-part
          to={allHref}
          className="mt-2 inline-flex min-h-10 items-center text-sm font-medium text-muted-foreground underline-offset-2 transition-colors hover:text-foreground hover:underline"
        >
          返回全部店铺
        </Link>
      </div>
    </section>
  )
}
