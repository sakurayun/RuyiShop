import { cn } from "~/lib/utils"
import { SHIPMENT_STATUS_LABEL } from "~/lib/api/logistics"
import type { ShipmentStatusValue } from "~/lib/api/mall"

const TONE: Record<ShipmentStatusValue, string> = {
  pending:
    "bg-muted text-muted-foreground ring-1 ring-inset ring-foreground/10",
  dispatched:
    "bg-sky-50 text-sky-700 ring-1 ring-inset ring-sky-600/15 dark:bg-sky-500/10 dark:text-sky-300",
  in_transit:
    "bg-sky-50 text-sky-700 ring-1 ring-inset ring-sky-600/15 dark:bg-sky-500/10 dark:text-sky-300",
  delivering:
    "bg-amber-50 text-amber-800 ring-1 ring-inset ring-amber-600/20 dark:bg-amber-500/10 dark:text-amber-300",
  delivered:
    "bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-600/20 dark:bg-emerald-500/10 dark:text-emerald-300",
  exception:
    "bg-rose-50 text-rose-700 ring-1 ring-inset ring-rose-600/20 dark:bg-rose-500/10 dark:text-rose-300",
}

export function ShipmentStatusBadge({
  status,
  className,
}: {
  status: ShipmentStatusValue
  className?: string
}) {
  const label = SHIPMENT_STATUS_LABEL[status] ?? status
  return (
    <span
      className={cn(
        "inline-flex h-6 items-center rounded-full px-2.5 text-[11px] font-medium tracking-tight",
        "transition-colors duration-200",
        TONE[status],
        className,
      )}
      data-status={status}
    >
      {label}
    </span>
  )
}
