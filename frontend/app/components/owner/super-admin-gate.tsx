import * as React from "react"
import { Navigate } from "react-router"

import { Skeleton } from "~/components/ui/skeleton"
import { useAuth } from "~/lib/auth"

/** 超管专属页：未就绪时占位，非超管回店铺设置。 */
export function SuperAdminGate({ children }: { children: React.ReactNode }) {
  const { isSuperAdmin, loading } = useAuth()
  if (loading) {
    return (
      <div className="flex flex-col gap-6 p-6">
        <Skeleton className="h-10 w-48 rounded-xl" />
        <Skeleton className="h-72 w-full rounded-2xl" />
      </div>
    )
  }
  if (!isSuperAdmin) return <Navigate to="/owner/mall/shop" replace />
  return <>{children}</>
}
