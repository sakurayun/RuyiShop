import DOMPurify from "dompurify"

// sanitizeRichHTML 是渲染富文本前的「纵深防御」清洗层。
//
// 后端在写入时已用 bluemonday(UGCPolicy) 做白名单净化（主要防线）；这里在渲染侧
// 再清一次，避免将来新增某个富文本字段忘记在后端调用 SanitizeHTML 时，前端直接把
// 恶意 HTML 用 dangerouslySetInnerHTML 渲染成存储型 XSS。
//
// SSR 阶段没有 DOM，DOMPurify 无法工作；此时直接返回原串（服务端渲染的内容会在
// 客户端 hydration 时重新经过本函数清洗，且后端已净化，安全）。
export function sanitizeRichHTML(html: string): string {
  if (!html) return html
  if (typeof window === "undefined") return html
  return DOMPurify.sanitize(html, {
    // 保留编辑器产出的相对/同源资源链接（如 /api/v1/files/:id），
    // 同时剥离 script、on* 事件属性、javascript: 协议等危险内容。
    USE_PROFILES: { html: true },
    ADD_ATTR: ["target", "download"],
  })
}
