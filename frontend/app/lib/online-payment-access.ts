import { useQuery } from "@tanstack/react-query"
import { useAuth } from "~/lib/auth"
import { onlinePaymentApi } from "~/lib/api/online-payment"

// 由服务端决定可见性，按账号隔离缓存；已有页面也会重新读取全局模式。
export function useOnlinePaymentAccess(enabled = true) {
  const { user, loading } = useAuth()
  const query = useQuery({
    queryKey: ["online-payment-access", user?.id],
    queryFn: onlinePaymentApi.access,
    enabled: enabled && !!user,
    staleTime: 0,
    refetchOnWindowFocus: true,
    refetchInterval: 15000,
  })
  return {
    allowed: !!user && !query.isError && query.data?.allowed === true,
    loading: loading || (!!user && query.isPending),
    userId: user?.id,
  }
}
