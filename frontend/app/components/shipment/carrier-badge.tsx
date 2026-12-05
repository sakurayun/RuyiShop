import * as React from "react"
import { CopyIcon, CheckIcon } from "lucide-react"
import { cn } from "~/lib/utils"
import { Button } from "~/components/ui/button"
import { toast } from "sonner"

type Props = {
  logo?: string
  carrierName?: string
  carrierCode?: string
  trackingNumber: string
  className?: string
}

export function CarrierBadge({
  logo,
  carrierName,
  carrierCode,
  trackingNumber,
  className,
}: Props) {
  const [copied, setCopied] = React.useState(false)

  const onCopy = async () => {
    try {
      await navigator.clipboard.writeText(trackingNumber)
      setCopied(true)
      toast.success("已复制单号")
      window.setTimeout(() => setCopied(false), 1200)
    } catch {
      toast.error("复制失败")
    }
  }

  const display = carrierName || carrierCode || "未知快递"

  return (
    <div
      className={cn(
        "flex items-center gap-3 rounded-xl bg-background/60 px-3.5 py-2.5",
        className,
      )}
    >
      <CarrierLogo logo={logo} alt={display} />
      <div className="min-w-0 flex-1">
        <div className="text-sm font-medium leading-tight tracking-tight">
          {display}
        </div>
        <div className="mt-0.5 flex items-center gap-1.5">
          <code className="truncate font-mono text-xs tabular-nums text-muted-foreground">
            {trackingNumber}
          </code>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-6 shrink-0"
            onClick={onCopy}
            aria-label="复制单号"
          >
            <span className="relative inline-flex size-3.5">
              <CopyIcon
                className={cn(
                  "absolute inset-0 size-3.5 transition-all duration-200",
                  copied
                    ? "scale-50 opacity-0"
                    : "scale-100 opacity-100",
                )}
              />
              <CheckIcon
                className={cn(
                  "absolute inset-0 size-3.5 text-emerald-600 transition-all dark:text-emerald-400 duration-200",
                  copied
                    ? "scale-100 opacity-100"
                    : "scale-50 opacity-0",
                )}
              />
            </span>
          </Button>
        </div>
      </div>
    </div>
  )
}

function CarrierLogo({ logo, alt }: { logo?: string; alt: string }) {
  if (!logo) {
    return (
      <div
        className={cn(
          "flex size-9 shrink-0 items-center justify-center rounded-lg",
          "bg-gradient-to-br from-muted to-muted/40",
          "text-[10px] font-medium text-muted-foreground",
          "ring-1 ring-inset ring-foreground/10",
        )}
        aria-hidden
      >
        {alt.slice(0, 2)}
      </div>
    )
  }
  return (
    <img
      src={logo}
      alt={alt}
      className={cn(
        "h-12 w-auto shrink-0 object-contain",
      )}
    />
  )
}
