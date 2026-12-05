// 阿里云验证码 2.0（V3 架构）前端接入：发送短信验证码前先过人机验证。
//
// 流程：GET /auth/sms/config 拿到是否开启 + prefix/sceneId/region →
// 动态加载 AliyunCaptcha.js（文档要求必须动态加载，不能打包进来）→
// initAliyunCaptcha 弹窗模式 → 用户过验证后 success 回调给出 captchaVerifyParam →
// 随「发送验证码」请求一起提交，后端调 VerifyIntelligentCaptcha 校验。
//
// 每次发送都要重新验证：captchaVerifyParam 只能用一次（重复提交阿里云返回 F008）。
// 验证码实例也只能通过一次（V3 架构）：通过后再 show() 只会显示「验证通过」，不会再回调 success，
// 所以通过后丢掉实例，下一次发送前重新初始化。
import { apiFetch } from "~/lib/api"

export type SmsPublicConfig = {
  phone_login_enabled: boolean
  phone_register_enabled: boolean
  sms_ready: boolean
  daily_limit: number
  captcha: {
    enabled: boolean
    region: "cn" | "sgp" | string
    prefix: string
    scene_id: string
  }
}

type CaptchaInstance = { show: () => void; hide?: () => void }

declare global {
  interface Window {
    AliyunCaptchaConfig?: { region: string; prefix: string }
    initAliyunCaptcha?: (opts: Record<string, unknown>) => void
  }
}

const SCRIPT_URL =
  "https://o.alicdn.com/captcha-frontend/aliyunCaptcha/AliyunCaptcha.js"
const ELEMENT_ID = "aliyun-captcha-element"
const BUTTON_ID = "aliyun-captcha-trigger"

let configPromise: Promise<SmsPublicConfig> | null = null

/** 公开的短信配置，页面内缓存；后台改了配置刷新页面即可生效。 */
export function getSmsPublicConfig(force = false): Promise<SmsPublicConfig> {
  if (!configPromise || force) {
    configPromise = apiFetch<SmsPublicConfig>("/api/v1/auth/sms/config", {
      auth: false,
    }).catch((err) => {
      configPromise = null
      throw err
    })
  }
  return configPromise
}

let scriptPromise: Promise<void> | null = null

function loadScript(region: string, prefix: string): Promise<void> {
  if (window.initAliyunCaptcha) return Promise.resolve()
  if (!scriptPromise) {
    // 全局配置必须在脚本加载前设置。
    window.AliyunCaptchaConfig = { region, prefix }
    scriptPromise = new Promise<void>((resolve, reject) => {
      const el = document.createElement("script")
      el.src = SCRIPT_URL
      el.async = true
      el.onload = () => resolve()
      el.onerror = () => {
        scriptPromise = null
        el.remove()
        reject(new Error("人机验证组件加载失败，请检查网络后重试"))
      }
      document.head.appendChild(el)
    })
  }
  return scriptPromise
}

// 当前这一次验证的回调；弹窗是全局单例，同一时刻只会有一个待完成的验证。
let pending: {
  resolve: (param: string) => void
  reject: (err: Error) => void
} | null = null
let instance: CaptchaInstance | null = null
// 弹窗关闭后等待 success 的宽限期计时器，见 onClose。
let closeTimer: number | undefined

/**
 * 弹窗关闭 ≠ 用户取消：验证通过时弹窗也会关闭，而且 SDK 可能先触发关闭、稍后才回调
 * success（默认还有约 1 秒的 delayBeforeSuccess）。所以关闭后先等一会儿，这段时间内
 * success 到了就正常完成，没到才算用户取消。
 */
const CLOSE_GRACE_MS = 1500
/** 用户取消验证时抛出的错误信息（调用方据此区分「取消」和「失败」）。 */
export const CAPTCHA_CANCELLED = "已取消人机验证"
let initPromise: Promise<CaptchaInstance> | null = null

function ensureMount() {
  // SDK 需要容器元素和触发按钮；按钮隐藏，由代码调用 show() 拉起弹窗。
  if (!document.getElementById(ELEMENT_ID)) {
    const box = document.createElement("div")
    box.id = ELEMENT_ID
    document.body.appendChild(box)
  }
  if (!document.getElementById(BUTTON_ID)) {
    const btn = document.createElement("button")
    btn.id = BUTTON_ID
    btn.type = "button"
    btn.tabIndex = -1
    btn.setAttribute("aria-hidden", "true")
    btn.style.display = "none"
    document.body.appendChild(btn)
  }
}

function initCaptcha(
  cfg: SmsPublicConfig["captcha"]
): Promise<CaptchaInstance> {
  if (instance) return Promise.resolve(instance)
  if (!initPromise) {
    initPromise = loadScript(cfg.region, cfg.prefix)
      .then(
        () =>
          new Promise<CaptchaInstance>((resolve, reject) => {
            ensureMount()
            // 上一个（已用过的）实例的节点都在容器里，清掉再初始化。
            document.getElementById(ELEMENT_ID)!.innerHTML = ""
            if (!window.initAliyunCaptcha) {
              reject(new Error("人机验证组件加载失败"))
              return
            }
            window.initAliyunCaptcha({
              SceneId: cfg.scene_id,
              mode: "popup",
              element: `#${ELEMENT_ID}`,
              button: `#${BUTTON_ID}`,
              // 不要 SDK 在通过后再额外等 1 秒才回调，体验更快，也缩短与关闭事件的时间差。
              delayBeforeSuccess: false,
              success: (param: string) => {
                window.clearTimeout(closeTimer)
                // 这个实例已用过：下一次发送重新初始化（见文件头）。
                instance = null
                initPromise = null
                const p = pending
                pending = null
                p?.resolve(param)
              },
              fail: (result: unknown) => {
                // 单次失败 SDK 会自动刷新让用户重试，这里只记录。
                console.warn("aliyun captcha fail", result)
              },
              onClose: () => {
                window.clearTimeout(closeTimer)
                const p = pending
                if (!p) return
                closeTimer = window.setTimeout(() => {
                  // 宽限期内 success 已经到了（pending 被清空或换成了新一次），不算取消。
                  if (pending !== p) return
                  pending = null
                  p.reject(new Error(CAPTCHA_CANCELLED))
                }, CLOSE_GRACE_MS)
              },
              getInstance: (inst: CaptchaInstance) => {
                instance = inst
                resolve(inst)
              },
              slideStyle: { width: 320, height: 40 },
              language: "cn",
            })
          })
      )
      .catch((err) => {
        initPromise = null
        throw err
      })
  }
  return initPromise
}

/**
 * 发送短信验证码前调用：未开启人机验证时返回 undefined；
 * 开启时弹出验证，用户通过后返回 captchaVerifyParam，取消或失败时抛错。
 */
export async function obtainCaptchaParam(): Promise<string | undefined> {
  const cfg = await getSmsPublicConfig()
  if (!cfg.captcha.enabled) return undefined
  const inst = await initCaptcha(cfg.captcha)
  // 上一次还没完成（例如用户连点）：作废它，以本次为准。
  window.clearTimeout(closeTimer)
  pending?.reject(new Error(CAPTCHA_CANCELLED))
  return new Promise<string>((resolve, reject) => {
    // 兜底超时：个别情况下关闭弹窗可能不触发 onClose，避免按钮一直卡在「发送中」。
    const timer = window.setTimeout(
      () => {
        if (pending?.resolve === done) {
          pending = null
          reject(new Error("人机验证超时，请重试"))
        }
      },
      3 * 60 * 1000
    )
    const done = (param: string) => {
      window.clearTimeout(timer)
      resolve(param)
    }
    pending = {
      resolve: done,
      reject: (err) => {
        window.clearTimeout(timer)
        reject(err)
      },
    }
    inst.show()
  })
}
