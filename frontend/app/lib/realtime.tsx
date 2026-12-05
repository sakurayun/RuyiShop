import * as React from "react"
import { useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { API_BASE, refreshRejected, refreshSession, tokenStore } from "~/lib/api"
import { useAuth } from "~/lib/auth"
import { queryKeys } from "~/lib/query-keys"

// 与后端 internal/ws/codec.go 严格对齐：
const MAGIC = 0xa7
const KDF_SALT = "pointshop.realtime.kdf.v1"

// Event bytes — 仅枚举前端关心的
const EVT_HELLO = 0x10
const EVT_ANNOUNCEMENT_NEW = 0x40
const EVT_NOTIFICATION_NEW = 0x41

// 重连节奏：每次握手都算一次 CDN 请求（连上以后收发消息不算）。
// - 连上过又断开（服务重启、网络切换）：3 秒后重连；
// - 握手被拒（多半是令牌过期 / 失效）：按连续失败次数退避，最长 5 分钟；
// - 令牌已过期就先刷新再连；刷新被服务器拒绝就停下，等令牌变了（重新登录 / 别的标签页刷新）再连；
// - 页面在后台时不重连，切回前台再连。
const RETRY_AFTER_DROP_MS = 3_000
const RETRY_BACKOFF_MS = [5_000, 15_000, 30_000, 60_000, 120_000, 300_000]
const ACCESS_KEY = "ps_access_token"

/** JWT 的过期时刻（毫秒）；解析不了返回 0（当作不知道）。 */
function tokenExpiresAt(token: string): number {
  try {
    const part = token.split(".")[1] ?? ""
    const b64 = part.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(part.length / 4) * 4, "=")
    const exp = Number(JSON.parse(atob(b64)).exp)
    return Number.isFinite(exp) ? exp * 1000 : 0
  } catch {
    return 0
  }
}

/** 令牌已过期或 30 秒内过期。 */
function tokenExpiring(token: string): boolean {
  const at = tokenExpiresAt(token)
  return at > 0 && at - 30_000 < Date.now()
}

type RealtimeContextValue = {
  connected: boolean
}

const RealtimeContext = React.createContext<RealtimeContextValue>({ connected: false })

function wsUrlFromBase(base: string): string {
  // base 为空（同源部署）时基于当前页面 origin 构造 ws URL；否则用绝对 base
  const ref =
    base && /^https?:\/\//i.test(base)
      ? base
      : typeof window !== "undefined"
        ? window.location.origin
        : "http://localhost"
  const u = new URL(ref)
  u.protocol = u.protocol === "https:" ? "wss:" : "ws:"
  u.pathname = "/ws"
  u.search = ""
  return u.toString()
}

async function deriveKey(token: string): Promise<CryptoKey> {
  const enc = new TextEncoder()
  const hmacKey = await crypto.subtle.importKey(
    "raw",
    enc.encode(KDF_SALT),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  )
  const sig = await crypto.subtle.sign("HMAC", hmacKey, enc.encode(token))
  // 32B raw → AES-256 key for CTR
  return crypto.subtle.importKey("raw", sig, { name: "AES-CTR" }, false, ["decrypt"])
}

function decodeFrame(buf: ArrayBuffer): { evt: number; iv: Uint8Array; ct: Uint8Array } | null {
  const view = new DataView(buf)
  if (buf.byteLength < 4 + 16) return null
  if (view.getUint8(0) !== MAGIC) return null
  const evt = view.getUint8(1)
  const bodyLen = view.getUint16(2, false)
  if (buf.byteLength < 4 + bodyLen) return null
  const iv = new Uint8Array(buf, 4, 16)
  const ct = new Uint8Array(buf, 4 + 16, bodyLen - 16)
  return { evt, iv, ct }
}

async function decryptPayload(key: CryptoKey, iv: Uint8Array, ct: Uint8Array): Promise<unknown> {
  if (ct.byteLength === 0) return {}
  // Copy to fresh ArrayBuffer-backed Uint8Array for SubtleCrypto BufferSource typing.
  const ivBuf = new Uint8Array(iv)
  const ctBuf = new Uint8Array(ct)
  const plain = await crypto.subtle.decrypt(
    { name: "AES-CTR", counter: ivBuf, length: 64 },
    key,
    ctBuf,
  )
  const text = new TextDecoder().decode(plain)
  try {
    return JSON.parse(text)
  } catch {
    return {}
  }
}

export function RealtimeProvider({ children }: { children: React.ReactNode }) {
  const { user } = useAuth()
  const qc = useQueryClient()
  const [connected, setConnected] = React.useState(false)
  const wsRef = React.useRef<WebSocket | null>(null)
  const keyRef = React.useRef<CryptoKey | null>(null)
  const reconnectTimer = React.useRef<number | null>(null)

  React.useEffect(() => {
    if (!user) {
      // 未登录：关闭并清理
      wsRef.current?.close()
      wsRef.current = null
      setConnected(false)
      return
    }
    let cancelled = false
    let connecting = false
    let failures = 0 // 连续握手失败次数（连上一次就清零）
    let refreshedInStreak = false // 这一轮连续失败里已经主动刷新过一次令牌
    let stoppedToken: string | null = null // 刷新被拒时停下，记住当时的令牌；令牌变了才再连
    let lastAttempt = 0

    const clearTimer = () => {
      if (reconnectTimer.current) {
        window.clearTimeout(reconnectTimer.current)
        reconnectTimer.current = null
      }
    }

    const schedule = (ms: number) => {
      clearTimer()
      if (cancelled) return
      // 后台标签页不重连（切回前台时 visibilitychange 再连），不白白消耗请求
      if (document.visibilityState === "hidden") return
      reconnectTimer.current = window.setTimeout(
        () => void connect(),
        ms + Math.floor(Math.random() * 1_000),
      )
    }

    const backoff = () => RETRY_BACKOFF_MS[Math.min(Math.max(failures, 1) - 1, RETRY_BACKOFF_MS.length - 1)]

    // 拿一个能用的令牌：过期了先刷新；连续失败几次也主动刷新一次（令牌可能已被吊销）。
    // 返回 null = 这次不连（刷新被拒已停下，或暂时刷新不了，已安排重试）。
    const usableToken = async (): Promise<string | null> => {
      let token = tokenStore.getAccess()
      if (!token) return null
      if (stoppedToken !== null) {
        if (token === stoppedToken) return null
        stoppedToken = null // 令牌变了：重新开始
        failures = 0
        refreshedInStreak = false
      }
      const suspect = failures >= 2 && !refreshedInStreak
      if (tokenExpiring(token) || suspect) {
        if (suspect) refreshedInStreak = true
        try {
          token = await refreshSession()
        } catch (err) {
          if (refreshRejected(err)) {
            // 登录确实失效了：不再重连（登出交给下一次接口请求处理）
            stoppedToken = tokenStore.getAccess() ?? ""
            return null
          }
          failures += 1
          schedule(backoff())
          return null
        }
      }
      return token
    }

    const connect = async () => {
      clearTimer()
      if (cancelled || connecting || wsRef.current) return
      if (document.visibilityState === "hidden") return
      connecting = true
      lastAttempt = Date.now()
      try {
        const token = await usableToken()
        if (!token || cancelled) return
        keyRef.current = await deriveKey(token)
        if (cancelled) return
        const ws = new WebSocket(wsUrlFromBase(API_BASE), [
          "pointshop.realtime",
          `bearer.${token}`,
        ])
        ws.binaryType = "arraybuffer"
        wsRef.current = ws
        let opened = false

        ws.onopen = () => {
          if (cancelled) return
          opened = true
          failures = 0
          refreshedInStreak = false
          setConnected(true)
        }
        ws.onclose = () => {
          if (wsRef.current === ws) wsRef.current = null
          setConnected(false)
          if (cancelled) return
          if (opened) {
            schedule(RETRY_AFTER_DROP_MS)
            return
          }
          // 握手没成功（浏览器拿不到 HTTP 状态，401 / 403 / 网络都一样）：退避
          failures += 1
          schedule(backoff())
        }
        ws.onerror = () => {
          // 错误后会触发 onclose；这里不做额外处理
        }
        ws.onmessage = async (evt) => {
          if (!(evt.data instanceof ArrayBuffer)) return
          const frame = decodeFrame(evt.data)
          if (!frame || !keyRef.current) return
          try {
            const payload = (await decryptPayload(keyRef.current, frame.iv, frame.ct)) as Record<
              string,
              unknown
            >
            handleEvent(frame.evt, payload, qc)
          } catch {
            // ignore decrypt failure
          }
        }
      } catch {
        failures += 1
        schedule(backoff())
      } finally {
        connecting = false
      }
    }

    // 切回前台 / 网络恢复：没连着就马上连（失败中的话至少隔 5 秒，避免来回切标签页刷请求）
    const wake = () => {
      if (cancelled || wsRef.current || document.visibilityState === "hidden") return
      if (failures > 0 && Date.now() - lastAttempt < 5_000) return
      void connect()
    }
    // 别的标签页登录 / 刷新了令牌：停下的连接可以重新试
    const onStorage = (e: StorageEvent) => {
      if (e.key === ACCESS_KEY && !wsRef.current) wake()
    }
    document.addEventListener("visibilitychange", wake)
    window.addEventListener("online", wake)
    window.addEventListener("storage", onStorage)

    void connect()

    return () => {
      cancelled = true
      document.removeEventListener("visibilitychange", wake)
      window.removeEventListener("online", wake)
      window.removeEventListener("storage", onStorage)
      clearTimer()
      wsRef.current?.close()
      wsRef.current = null
      setConnected(false)
    }
    // 依赖 user.id 即可：登录态切换时重连
  }, [user?.id, qc])

  const value = React.useMemo(() => ({ connected }), [connected])
  return <RealtimeContext.Provider value={value}>{children}</RealtimeContext.Provider>
}

export function useRealtime() {
  return React.useContext(RealtimeContext)
}

function handleEvent(
  evt: number,
  payload: Record<string, unknown>,
  qc: ReturnType<typeof useQueryClient>,
) {
  switch (evt) {
    case EVT_HELLO:
      return
    case EVT_ANNOUNCEMENT_NEW: {
      qc.invalidateQueries({ queryKey: queryKeys.announcements.all })
      const title = String(payload.title ?? "新公告")
      const priority = Number(payload.priority ?? 0)
      const desc = priority >= 2 ? "🔴 紧急公告" : priority >= 1 ? "🟡 重要公告" : "📢 新公告"
      toast.message(title, { description: desc })
      return
    }
    case EVT_NOTIFICATION_NEW: {
      qc.invalidateQueries({ queryKey: queryKeys.notifications.all })
      // 订单类通知（如签收）：连带刷新我的订单列表与发货缓存
      const category = String(payload.category ?? "")
      if (category === "order") {
        qc.invalidateQueries({ queryKey: queryKeys.orders.all })
        qc.invalidateQueries({ queryKey: queryKeys.shipments.all })
      }
      if (category === "address_change") {
        qc.invalidateQueries({ queryKey: queryKeys.addressChanges.all })
        qc.invalidateQueries({ queryKey: queryKeys.orders.all })
      }
      const title = String(payload.title ?? "新通知")
      toast.message(title, { description: "🔔 新通知" })
      return
    }
    default:
      return
  }
}
