import { Loader2 } from "lucide-react"

export const Loading = () => (
  <div className="absolute inset-0 m-auto flex h-8 w-8 items-center justify-center text-muted-foreground">
    <Loader2 className="h-8 w-8 animate-spin" />
  </div>
)
