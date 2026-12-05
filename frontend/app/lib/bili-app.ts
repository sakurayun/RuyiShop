/**
 * 直接拉起B站 App 打开会员购（工坊 / 小店）商品页。
 *
 * 协议与B站会员购网页自己的「打开App」相同：bilibili://mall/web?url=<会员购网页地址>
 * （mall.bilibili.com 详情页的脚本里就是这样拼的），App 会在自己的会员购页面里打开这个商品。
 */

/** B站 App 里打开会员购网页的协议地址。 */
export function biliAppMallUrl(webUrl: string): string {
  return "bilibili://mall/web?url=" + encodeURIComponent(webUrl)
}

/** 已经在B站 App 的内置浏览器里（直接跳会员购网页就是 App 内的页面）。 */
export function inBiliApp(): boolean {
  return typeof navigator !== "undefined" && /BiliApp|bili-universal|bili-inter|bili-hd/i.test(navigator.userAgent)
}

/** 微信、QQ、微博等内置浏览器会拦截 bilibili:// 协议，只能先用网页或换浏览器打开。 */
export function appSchemeBlocked(): boolean {
  return typeof navigator !== "undefined" && /MicroMessenger|\bQQ\/|Weibo|DingTalk|AlipayClient/i.test(navigator.userAgent)
}

/**
 * 拉起B站 App。结果：true = 页面切到了后台（多半已经打开 App）；false = 等了 timeoutMs 页面还在前台
 * （没装 App、浏览器拦截、或者用户在系统确认框里取消），调用方据此给出网页 / 二维码等其它办法。
 * 不会自动跳到网页：iOS / 部分安卓浏览器会先弹「是否打开」确认框，确认前页面一直在前台。
 */
export function openInBiliApp(webUrl: string, timeoutMs = 2500): Promise<boolean> {
  if (typeof window === "undefined") return Promise.resolve(false)
  if (inBiliApp()) {
    window.location.href = webUrl
    return Promise.resolve(true)
  }
  if (appSchemeBlocked()) return Promise.resolve(false)
  return new Promise((resolve) => {
    let settled = false
    const finish = (opened: boolean) => {
      if (settled) return
      settled = true
      window.clearTimeout(timer)
      document.removeEventListener("visibilitychange", onVisibility)
      window.removeEventListener("pagehide", onPageHide)
      resolve(opened)
    }
    const onVisibility = () => {
      if (document.visibilityState === "hidden") finish(true)
    }
    const onPageHide = () => finish(true)
    document.addEventListener("visibilitychange", onVisibility)
    window.addEventListener("pagehide", onPageHide)
    const timer = window.setTimeout(() => finish(document.visibilityState === "hidden"), timeoutMs)
    window.location.href = biliAppMallUrl(webUrl)
  })
}
