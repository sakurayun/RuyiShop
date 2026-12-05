// page-watermark.ts
// 页面盲水印 API 客户端封装
// 对应后端路由：
//   POST /api/v1/watermark/page/register       — 登记 token（登录/匿名均可）
//   GET  /api/v1/admin/watermark/page/lookup   — 按 token 反查（需管理权限）
//   GET  /api/v1/admin/watermark/page/audits   — 最近登记列表（需管理权限）

import { apiFetch } from "~/lib/api"
import type { Paginated } from "./types"

// ==================== 类型 ====================

/** 登记接口的请求体 */
export type PageWatermarkRegisterInput = {
  /** 前端生成的溯源 token（16 位 hex）*/
  token: string
  /** 访客指纹（未登录时填入，登录用户可留空）*/
  guest_id?: string
  /** 当前页面路径 */
  page: string
}

/** 登记接口的响应 */
export type PageWatermarkRegisterResult = {
  ok: boolean
  token: string
}

/** 单条审计记录 */
export type PageWatermarkAudit = {
  id: number
  token: string
  user_id: number | null
  username: string | null
  guest_id: string | null
  is_guest: boolean
  access_ip: string | null
  user_agent: string | null
  page: string
  created_at: string
  updated_at: string
}

/** 反查接口响应中的用户信息 */
export type PageWatermarkUser = {
  id: number
  username: string
  nickname: string | null
  email: string | null
}

/** lookup 接口的完整响应 */
export type PageWatermarkLookupResult = {
  found: boolean
  audit: PageWatermarkAudit | null
  user: PageWatermarkUser | null
}

// ==================== API 方法 ====================

export const pageWatermarkApi = {
  /**
   * 登记页面盲水印 token。
   * 登录/未登录均可调用：后端用 OptionalAuth 中间件，有 JWT 则解析出用户、
   * 无 JWT 则退化为访客登记。
   *
   * 注意：这里**必须**带上 Authorization（即不能设 auth:false）——
   * 否则登录用户的请求不带 token，后端永远把他们记成访客。
   * apiFetch 默认 auth!==false，会在有 access token 时自动附加 header，
   * 访客无 token 时则自然不带，后端 OptionalAuth 不会拦截。
   */
  register(input: PageWatermarkRegisterInput) {
    return apiFetch<PageWatermarkRegisterResult>(
      "/api/v1/watermark/page/register",
      {
        method: "POST",
        body: JSON.stringify(input),
      },
    )
  },

  /**
   * 按 token 反查登记信息，需管理员权限。
   */
  lookup(token: string) {
    return apiFetch<PageWatermarkLookupResult>(
      `/api/v1/admin/watermark/page/lookup?token=${encodeURIComponent(token)}`,
      { method: "GET" },
    )
  },

  /**
   * 拉取最近登记列表，需管理员权限。
   */
  audits(page = 1, size = 20) {
    return apiFetch<Paginated<PageWatermarkAudit>>(
      `/api/v1/admin/watermark/page/audits?page=${page}&size=${size}`,
      { method: "GET" },
    )
  },
}
