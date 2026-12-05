import { apiFetch, type TokenPair } from "~/lib/api"
import { obtainCaptchaParam } from "~/lib/aliyun-captcha"
import type { IdsPayload, Paginated, User } from "./types"
import type { BalanceView } from "./mall"

// 列表行：个人资料、启用币种余额。
export type UserListRow = User & {
  points_balance?: string
  last_order_at?: string | null
  created_at?: string
  last_login_at?: string | null
  updated_at?: string
  groups?: Array<{ id: number; name: string }>
  terms_version?: string
  terms_accepted_at?: string | null
  balances: BalanceView[]
}

/** 绑定 / 换绑手机号的请求体。 */
export type PhoneChangeInput = {
  phone: string
  code: string
  /** 换绑：发到当前绑定号码的验证码。 */
  old_code?: string
  /** 绑定（已设密码的账号）或换绑收不到旧号验证码时：当前登录密码。 */
  password?: string
}

/** 绑定 / 换绑成功：会话版本已更新，token 是当前这次登录的新令牌，需要换上。 */
export type PhoneChangeResult = {
  user: { phone?: string | null }
  token: TokenPair
}

export type UserListQuery = {
  page?: number
  size?: number
  q?: string
  status?: number
}

export type UserCreateInput = {
  username: string
  email: string
  password: string
  nickname?: string
  avatar?: string
  bili_uid?: string
  status?: number
}

export type UserUpdateInput = {
  email?: string
  nickname?: string
  avatar?: string
  bili_uid?: string
  status?: number
  password?: string
}

function toQuery(q: UserListQuery): string {
  const sp = new URLSearchParams()
  if (q.page) sp.set("page", String(q.page))
  if (q.size) sp.set("size", String(q.size))
  if (q.q) sp.set("q", q.q)
  if (q.status !== undefined) sp.set("status", String(q.status))
  const s = sp.toString()
  return s ? `?${s}` : ""
}

export type ChangePasswordInput = {
  old_password: string
  new_password: string
}

/** 完善资料引导的当前状态。 */
export type ProfileSetupState = {
  required: boolean
  username: string
  username_is_default: boolean
  nickname: string
  avatar: string
  password_set: boolean
}

export type ProfileSetupInput = {
  username: string
  nickname: string
  password: string
  avatar?: string
}

export const accountApi = {
  profileSetupStatus: () =>
    apiFetch<ProfileSetupState>("/api/v1/me/profile/status"),
  completeProfileSetup: (input: ProfileSetupInput) =>
    apiFetch<{
      id: number
      username: string
      nickname?: string
    }>("/api/v1/me/profile/setup", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  /** 当前登录用户主动修改密码（需校验旧密码） */
  changePassword(input: ChangePasswordInput) {
    return apiFetch<{ ok: boolean }>(`/api/v1/me/password`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  /** 当前登录用户修改展示名与头像（登录账号不可改） */
  updateProfile(input: { nickname?: string; avatar?: string }) {
    return apiFetch<{
      id: number
      username: string
      nickname?: string
      avatar?: string
    }>(`/api/v1/me/profile`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  /** rebind_old / unbind：验证码发到当前绑定的号码，不需要传 phone。 */
  async sendPhoneSms(input: {
    phone?: string
    scene: "bind" | "rebind" | "rebind_old" | "unbind"
  }) {
    const captcha_verify_param = await obtainCaptchaParam()
    return apiFetch<{ ok: boolean }>("/api/v1/me/phone/send", {
      method: "POST",
      body: JSON.stringify({ ...input, captcha_verify_param }),
    })
  },
  /** 绑定手机号：已设密码的账号还要带登录密码。成功后其它登录全部退出，返回给当前登录重新签发的令牌。 */
  bindPhone(input: PhoneChangeInput) {
    return apiFetch<PhoneChangeResult>("/api/v1/me/phone/bind", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  /**
   * 换绑手机号：新号码验证码 + 当前号码的验证码（old_code，场景 rebind_old），
   * 收不到旧号验证码时已设密码的账号可改用登录密码（password）。成功后其它登录全部退出。
   */
  rebindPhone(input: PhoneChangeInput) {
    return apiFetch<PhoneChangeResult>("/api/v1/me/phone/rebind", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  unbindPhone(code: string) {
    return apiFetch<{ phone?: string | null }>("/api/v1/me/phone/unbind", {
      method: "POST",
      body: JSON.stringify({ code }),
    })
  },
}

export const usersApi = {
  list(q: UserListQuery = {}) {
    return apiFetch<Paginated<UserListRow>>(`/api/v1/users${toQuery(q)}`)
  },
  get(id: number) {
    return apiFetch<User>(`/api/v1/users/${id}`)
  },
  create(input: UserCreateInput) {
    return apiFetch<User>("/api/v1/users", {
      method: "POST",
      body: JSON.stringify(input),
    })
  },
  update(id: number, input: UserUpdateInput) {
    return apiFetch<User>(`/api/v1/users/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    })
  },
  /** 切换启用 / 禁用（status: 1=正常, 0=禁用）。系统不允许删除用户。 */
  setStatus(id: number, status: number) {
    return apiFetch<User>(`/api/v1/users/${id}`, {
      method: "PUT",
      body: JSON.stringify({ status } satisfies UserUpdateInput),
    })
  },
  assignRoles(id: number, ids: number[]) {
    return apiFetch<User>(`/api/v1/users/${id}/roles`, {
      method: "POST",
      body: JSON.stringify({ ids } satisfies IdsPayload),
    })
  },
  /** 清零单用户余额；currency_code 省略 = 全部启用币种 */
  resetBalance(
    id: number,
    body: { currency_code?: string; memo?: string } = {}
  ) {
    return apiFetch<{
      total: number
      reset: number
      skipped: number
      failed: number
      items: Array<{
        user_id: number
        currency_id: number
        ok: boolean
        old_balance?: string
        skipped?: boolean
        error?: string
      }>
    }>(`/api/v1/admin/users/${id}/balances/reset`, {
      method: "POST",
      body: JSON.stringify(body),
    })
  },
  /** 批量清零余额 */
  batchResetBalance(body: {
    user_ids: number[]
    currency_code?: string
    memo?: string
  }) {
    return apiFetch<{
      total: number
      reset: number
      skipped: number
      failed: number
      items: Array<{
        user_id: number
        currency_id: number
        ok: boolean
        old_balance?: string
        skipped?: boolean
        error?: string
      }>
    }>(`/api/v1/admin/balances/reset`, {
      method: "POST",
      body: JSON.stringify(body),
    })
  },
}
