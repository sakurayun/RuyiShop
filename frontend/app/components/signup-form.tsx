import * as React from "react"
import { Link } from "react-router"
import { CrownIcon } from "lucide-react"
import { motion, AnimatePresence } from "motion/react"
import { cn } from "~/lib/utils"
import { Button } from "~/components/ui/button"
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"

export type SignupValues = {
  username: string
  email: string
  password: string
}

export type SignupFormProps = Omit<React.ComponentProps<"div">, "onSubmit"> & {
  onSubmit?: (values: SignupValues) => void | Promise<void>
  loading?: boolean
  error?: string | null
  /** 当前库为空 → 该次注册将自动获得超级管理员权限 */
  firstUserHint?: boolean
  /** 卡片内顶部品牌区（logo + 站点名），由调用方提供 */
  brand?: React.ReactNode
}

export function SignupForm({
  className,
  onSubmit,
  loading,
  error,
  firstUserHint,
  brand,
  ...props
}: SignupFormProps) {
  const [username, setUsername] = React.useState("")
  const [email, setEmail] = React.useState("")
  const [password, setPassword] = React.useState("")
  const [confirm, setConfirm] = React.useState("")
  const [localError, setLocalError] = React.useState<string | null>(null)

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    setLocalError(null)
    if (password !== confirm) {
      setLocalError("两次密码不一致")
      return
    }
    if (password.length < 6) {
      setLocalError("密码至少 6 位")
      return
    }
    if (onSubmit) await onSubmit({ username, email, password })
  }

  const displayError = localError || error

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <AnimatePresence initial={false}>
        {firstUserHint && (
          <motion.div
            key="first-user-hint"
            initial={{ opacity: 0, y: -8, scale: 0.98 }}
            animate={{ opacity: 1, y: 0, scale: 1 }}
            exit={{ opacity: 0, y: -8, scale: 0.98 }}
            transition={{ duration: 0.28, ease: "easeOut" }}
            className="relative overflow-hidden rounded-xl border border-amber-500/30 bg-gradient-to-br from-amber-500/10 via-amber-500/5 to-transparent p-4 shadow-sm"
          >
            <div className="flex items-start gap-3">
              <div className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-full bg-amber-500/15 text-amber-600 dark:text-amber-300">
                <CrownIcon className="size-5" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-semibold text-amber-700 dark:text-amber-200">
                  你将成为站点超级管理员
                </div>
                <p className="mt-0.5 text-xs leading-relaxed text-amber-700/80 dark:text-amber-200/80">
                  当前还没有任何账号。注册成功后此账号将自动获得全部权限（用户/角色/菜单/商城/系统更新等），并被设为默认商家所有者。请使用强密码。
                </p>
              </div>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
      <Card>
        <CardHeader className="text-center">
          {brand ? (
            <div className="mb-2 flex justify-center">{brand}</div>
          ) : null}
          <CardTitle className="text-xl">创建账号</CardTitle>
          <CardDescription>
            {firstUserHint ? "首位注册者，将自动获得超级管理员权限" : "填写以下信息以创建账号"}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleSubmit}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="username">用户名</FieldLabel>
                <Input
                  id="username"
                  type="text"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="email">邮箱</FieldLabel>
                <Input
                  id="email"
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  required
                />
              </Field>
              <Field>
                <Field className="grid grid-cols-2 gap-4">
                  <Field>
                    <FieldLabel htmlFor="password">密码</FieldLabel>
                    <Input
                      id="password"
                      type="password"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      required
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="confirm-password">
                      确认密码
                    </FieldLabel>
                    <Input
                      id="confirm-password"
                      type="password"
                      value={confirm}
                      onChange={(e) => setConfirm(e.target.value)}
                      required
                    />
                  </Field>
                </Field>
                <FieldDescription>
                  密码至少 6 位
                </FieldDescription>
              </Field>
              {displayError ? (
                <FieldDescription className="text-center text-destructive">
                  {displayError}
                </FieldDescription>
              ) : null}
              <Field>
                <Button type="submit" disabled={loading}>
                  {loading ? "创建中..." : "创建账号"}
                </Button>
                <FieldDescription className="text-center">
                  已有账号？ <Link to="/login">登录</Link>
                </FieldDescription>
              </Field>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
      <FieldDescription className="w-full rounded-full bg-card px-5 py-2 text-center text-card-foreground">
        点击继续即表示您同意我们的<a href="/legal/terms">用户协议</a>和
        <a href="/legal/privacy">隐私政策</a>。
      </FieldDescription>
    </div>
  )
}
