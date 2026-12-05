import { CalendarX } from "lucide-react"

export const Empty = () => (
  <div className="flex h-full w-full flex-col items-center justify-center gap-3 text-muted-foreground">
    <CalendarX className="h-10 w-10" strokeWidth={1.5} />
    <p className="text-center text-sm">该范围内没有日程，请尝试调整筛选条件</p>
  </div>
)
