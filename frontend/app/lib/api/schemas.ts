import { z } from "zod"

// Backend constraints (see backend/internal/service/*).
// Keep these aligned with Go validators so we don't ship inputs the server will reject.

const trimmed = (max?: number) =>
  z
    .string()
    .trim()
    .pipe(max ? z.string().max(max) : z.string())

const codeSchema = z
  .string()
  .trim()
  .min(2, "代码至少 2 个字符")
  .max(64, "代码过长")
  .regex(/^[a-z0-9][a-z0-9._:-]*$/i, "仅支持字母、数字与 . _ : -")

const optionalString = (max = 255) =>
  z
    .string()
    .max(max)
    .optional()
    .transform((v) => (v && v.trim() ? v.trim() : undefined))

// ---------- Users ----------

const biliUidSchema = z
  .string()
  .max(32)
  .optional()
  .transform((v) => (v && v.trim() ? v.trim() : undefined))
  .refine((v) => v === undefined || /^\d+$/.test(v), "B 站 UID 必须是数字")

export const userCreateSchema = z.object({
  username: z
    .string()
    .trim()
    .min(3, "至少 3 个字符")
    .max(32, "最多 32 个字符"),
  email: z.string().trim().email("邮箱格式不正确"),
  password: z
    .string()
    .min(6, "至少 6 个字符")
    .max(64, "最多 64 个字符"),
  nickname: optionalString(64),
  avatar: optionalString(512),
  bili_uid: biliUidSchema,
  status: z.union([z.literal(0), z.literal(1)]).default(1),
})

export const userUpdateSchema = z.object({
  email: z.string().trim().email("邮箱格式不正确").optional(),
  nickname: optionalString(64),
  avatar: optionalString(512),
  bili_uid: biliUidSchema,
  password: z
    .string()
    .min(6, "至少 6 个字符")
    .max(64, "最多 64 个字符")
    .optional()
    .or(z.literal("").transform(() => undefined)),
  status: z.union([z.literal(0), z.literal(1)]).optional(),
})

export type UserCreateForm = z.infer<typeof userCreateSchema>
export type UserUpdateForm = z.infer<typeof userUpdateSchema>

// ---------- Roles ----------

export const roleCreateSchema = z.object({
  code: codeSchema,
  name: trimmed(64).pipe(z.string().min(1, "请填写名称")),
  description: optionalString(255),
  sensitive: z.boolean().default(false),
})

export const roleUpdateSchema = roleCreateSchema.omit({ code: true }).partial({
  description: true,
  sensitive: true,
})

export type RoleCreateForm = z.infer<typeof roleCreateSchema>
export type RoleUpdateForm = z.infer<typeof roleUpdateSchema>

// ---------- Groups ----------

export const groupCreateSchema = z.object({
  code: codeSchema,
  name: trimmed(64).pipe(z.string().min(1, "请填写名称")),
  description: optionalString(255),
})

export const groupUpdateSchema = groupCreateSchema
  .omit({ code: true })
  .partial({ description: true })

export type GroupCreateForm = z.infer<typeof groupCreateSchema>
export type GroupUpdateForm = z.infer<typeof groupUpdateSchema>

// ---------- Menus ----------

export const menuCreateSchema = z.object({
  code: codeSchema,
  title: trimmed(64).pipe(z.string().min(1, "请填写标题")),
  parent_id: z.number().int().positive().nullable().default(null),
  path: optionalString(255),
  icon: optionalString(64),
  /** 侧栏顶层分区；仅根菜单有效，如「管理」 */
  section: optionalString(32),
  /** label=纯文本分组注释；folder=可折叠；空=自动 */
  nav_kind: optionalString(16),
  perm_code: optionalString(64),
  sort: z.number().int().default(0),
  hidden: z.boolean().default(false),
})

export const menuUpdateSchema = menuCreateSchema.omit({ code: true })

export type MenuCreateForm = z.infer<typeof menuCreateSchema>
export type MenuUpdateForm = z.infer<typeof menuUpdateSchema>
