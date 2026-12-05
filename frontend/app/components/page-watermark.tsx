// page-watermark.tsx
// 全站页面盲水印组件（防截图溯源）。
//
// 逻辑：
//   1. 仅在客户端 useEffect 内运行（SSR 安全）。
//   2. 判定身份：登录用户嵌入 uid+username；未登录访客用 guest-id 指纹。
//   3. 每浏览器会话生成一个 token（16 位 hex）存 sessionStorage 复用；
//      身份变化（登录/登出）时重新生成新 token。
//   4. POST /api/v1/watermark/page/register 登记 token。
//   5. 成功后用 BlindWatermark 对整页视口叠加盲水印，content 嵌入 token。
//
// 注意：decode 是浏览器 canvas 算法，本组件不涉及 decode，decode 只在后台解析页运行。

import * as React from "react"
import { BlindWatermark } from "watermark-js-plus"
import { useAuth } from "~/lib/auth-context"
import { getGuestId } from "~/lib/guest-fingerprint"
import { pageWatermarkApi } from "~/lib/api/page-watermark"

const SESSION_TOKEN_KEY = "ps_page_wm_token"
const SESSION_IDENTITY_KEY = "ps_page_wm_identity"

/** 生成 16 位 hex token */
function generateToken(): string {
  if (typeof crypto !== "undefined" && crypto.getRandomValues) {
    const buf = new Uint8Array(8)
    crypto.getRandomValues(buf)
    return Array.from(buf)
      .map((b) => b.toString(16).padStart(2, "0"))
      .join("")
  }
  return Array.from({ length: 8 }, () =>
    Math.floor(Math.random() * 256)
      .toString(16)
      .padStart(2, "0"),
  ).join("")
}

/** 从当前认证状态派生出身份标识字符串，用于检测身份变化 */
function identityKey(
  userId: number | null,
  username: string | null,
  guestId: string,
): string {
  if (userId) return `user:${userId}`
  return `guest:${guestId}`
}

/**
 * PageWatermark 组件：在整页视口叠加不可见盲水印。
 * 挂载在 root.tsx 的 AuthProvider 内部，可安全读取登录态。
 */
export function PageWatermark() {
  const { user, loading } = useAuth()
  // 保存当前活跃的 BlindWatermark 实例，方便在清理时 destroy
  const wmRef = React.useRef<InstanceType<typeof BlindWatermark> | null>(null)

  React.useEffect(() => {
    // SSR 守卫：不在 Node 环境执行
    if (typeof window === "undefined") return
    // 等待鉴权状态确定后再处理，避免登录状态闪烁导致 token 重建
    if (loading) return

    const guestId = getGuestId()
    const uid = user?.id ?? null
    const username = user?.username ?? null
    const currentIdentity = identityKey(uid, username, guestId)

    // 检查 sessionStorage 中是否已有为本次身份生成的 token，避免重复登记
    const storedIdentity = window.sessionStorage.getItem(SESSION_IDENTITY_KEY)
    const storedToken = window.sessionStorage.getItem(SESSION_TOKEN_KEY)

    let token: string
    if (storedToken && storedIdentity === currentIdentity) {
      // 同一会话且身份未变化，复用已有 token
      token = storedToken
    } else {
      // 身份变化（登录/登出）或首次加载，生成新 token
      token = generateToken()
      window.sessionStorage.setItem(SESSION_TOKEN_KEY, token)
      window.sessionStorage.setItem(SESSION_IDENTITY_KEY, currentIdentity)
    }

    // 水印内容：嵌入 token，后台解析时通过 token 反查访问者
    const wmContent = token

    let destroyed = false

    // 先销毁旧水印实例（身份变化时）
    if (wmRef.current) {
      try {
        wmRef.current.destroy()
      } catch {
        // ignore
      }
      wmRef.current = null
    }

    // POST 登记，登记成功后叠加盲水印
    pageWatermarkApi
      .register({
        token,
        guest_id: guestId || undefined,
        page: window.location.pathname,
      })
      .then(() => {
        if (destroyed) return

        // 创建 BlindWatermark 实例，对整页视口叠加隐形水印
        const wm = new BlindWatermark({
          content: wmContent,
          // 水印内容类型
          contentType: "multi-line-text",
          // 单个水印块尺寸（px），足够覆盖典型屏幕宽度
          width: 300,
          height: 300,
          // 字体设小，减少 canvas 噪声影响视觉效果
          fontSize: "14px",
          // 字体必须不透明实色：隐形由构造器强制的 globalAlpha:0.005 保证，
          // 若设为透明则水印文字画布全空，什么都嵌不进去
          fontColor: "#000000",
          // 挂载到 body，覆盖全站
          // （BlindWatermark 内部会把 canvas 以 fixed 定位叠加到页面上）
        })

        wmRef.current = wm
        wm.create()
      })
      .catch(() => {
        // 登记失败时静默忽略：不影响正常页面使用，只是溯源能力降级
      })

    return () => {
      destroyed = true
      if (wmRef.current) {
        try {
          wmRef.current.destroy()
        } catch {
          // ignore
        }
        wmRef.current = null
      }
    }
    // user?.id / user?.username 变化（登录/登出）触发重建；loading 变化触发检测
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [user?.id, user?.username, loading])

  // 纯副作用组件，不渲染任何 DOM
  return null
}
