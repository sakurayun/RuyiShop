import * as React from "react"
import { Link } from "react-router"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronDownIcon,
  MoreHorizontalIcon,
  PlusIcon,
  ShieldIcon,
  PowerIcon,
  PowerOffIcon,
  PencilIcon,
  WalletIcon,
  CoinsIcon,
} from "lucide-react"

import { Avatar, AvatarFallback, AvatarImage } from "~/components/ui/avatar"
import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "~/components/ui/dropdown-menu"
import { Input } from "~/components/ui/input"
import { UserForm } from "~/components/owner/user-form"
import { UserRolesForm } from "~/components/owner/user-roles-form"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { ApiError } from "~/lib/api"
import {
  usersApi,
  type UserListRow,
} from "~/lib/api/users"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { formatAmount } from "~/lib/currency"

const PAGE_SIZE = 20

export default function UsersPage() {
  const [page, setPage] = React.useState(1)
  const [query, setQuery] = React.useState("")
  const [debouncedQuery, setDebouncedQuery] = React.useState("")
  const [status, setStatus] = React.useState<number | undefined>(undefined)
  const [selectedIds, setSelectedIds] = React.useState<number[]>([])
  const { open, close } = useRightPanel()
  const qc = useQueryClient()
  const ask = useConfirm()

  React.useEffect(() => {
    const id = window.setTimeout(() => {
      setDebouncedQuery(query.trim())
      setPage(1)
      setSelectedIds([])
    }, 300)
    return () => window.clearTimeout(id)
  }, [query])

  const listQuery = useQuery({
    queryKey: queryKeys.users.list({
      page,
      size: PAGE_SIZE,
      q: debouncedQuery || undefined,
      status,
    }),
    queryFn: () =>
      usersApi.list({
        page,
        size: PAGE_SIZE,
        q: debouncedQuery || undefined,
        status,
      }),
    placeholderData: (prev) => prev,
  })

  const toggleStatusMutation = useMutation({
    mutationFn: ({ id, status }: { id: number; status: number }) =>
      usersApi.setStatus(id, status),
    onSuccess: (_data, vars) => {
      qc.invalidateQueries({ queryKey: queryKeys.users.all })
      toast.success(vars.status === 1 ? "用户已启用" : "用户已禁用")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "操作失败"),
  })

  const resetMutation = useMutation({
    mutationFn: (id: number) =>
      usersApi.resetBalance(id, { currency_code: "POINTS" }),
    onSuccess: (rep) => {
      qc.invalidateQueries({ queryKey: queryKeys.users.all })
      qc.invalidateQueries({ queryKey: queryKeys.balances.all })
      if (rep.reset > 0) toast.success(`已清零 ${rep.reset} 个账户`)
      else if (rep.skipped > 0) toast.info("余额已为 0，无需清零")
      else toast.error("清零失败")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "清零失败"),
  })

  const batchResetMutation = useMutation({
    mutationFn: (ids: number[]) =>
      usersApi.batchResetBalance({ user_ids: ids, currency_code: "POINTS" }),
    onSuccess: (rep) => {
      qc.invalidateQueries({ queryKey: queryKeys.users.all })
      qc.invalidateQueries({ queryKey: queryKeys.balances.all })
      toast.success(
        `批量清零完成：${rep.reset} 个清零 · ${rep.skipped} 个跳过 · ${rep.failed} 个失败`
      )
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "批量清零失败"),
  })

  const total = listQuery.data?.total ?? 0
  const items = listQuery.data?.items
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  const handleCreate = () =>
    open({
      title: "新建用户",
      content: <UserForm onDone={close} />,
    })

  const handleEdit = (user: UserListRow) =>
    open({
      title: `编辑 ${user.username}`,
      content: <UserForm initial={user} onDone={close} />,
    })

  const handleAssignRoles = (user: UserListRow) =>
    open({
      title: `角色 · ${user.username}`,
      content: <UserRolesForm user={user} onDone={close} />,
    })

  const handleToggleStatus = async (user: UserListRow) => {
    const willDisable = user.status === 1
    const ok = await ask({
      title: willDisable
        ? `禁用用户 "${user.username}"？`
        : `启用用户 "${user.username}"？`,
      description: willDisable
        ? "禁用后该用户将被强制下线，且无法再次登录，直到再次启用。"
        : "启用后该用户将恢复登录权限。",
      confirmText: willDisable ? "禁用" : "启用",
      tone: willDisable ? "destructive" : "default",
    })
    if (ok)
      toggleStatusMutation.mutate({ id: user.id, status: willDisable ? 0 : 1 })
  }

  const handleResetPoints = async (user: UserListRow) => {
    const ok = await ask({
      title: `将 ${user.username} 的积分清零？`,
      description: `当前余额 ${formatAmount(user.points_balance ?? "0")} 积分将被清零，操作会写入流水。`,
      confirmText: "清零",
      tone: "destructive",
    })
    if (ok) resetMutation.mutate(user.id)
  }

  const handleBatchReset = async () => {
    if (selectedIds.length === 0) {
      toast.info("请先勾选需要清零的用户")
      return
    }
    const ok = await ask({
      title: `批量清零 ${selectedIds.length} 个用户的积分？`,
      description: "积分余额会立即扣到 0，每个账户都会留下流水。",
      confirmText: "全部清零",
      tone: "destructive",
    })
    if (ok) batchResetMutation.mutate(selectedIds)
  }

  return (
    <div className="@container/page flex min-w-0 flex-col gap-4 p-4 sm:gap-5 sm:p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">用户</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            管理个人资料与各币种钱包 · 共 {total} 个用户
          </p>
        </div>
        <Button onClick={handleCreate}>
          <PlusIcon />
          新建用户
        </Button>
      </header>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          aria-label="搜索用户"
          placeholder="搜索昵称、用户名、手机号或邮箱"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          className="w-full @xl/page:max-w-sm"
        />
        <div className="flex gap-1" aria-label="用户状态筛选">
          {(
            [
              { label: "全部", value: undefined },
              { label: "正常", value: 1 },
              { label: "已禁用", value: 0 },
            ] as const
          ).map((tab) => (
            <Button
              key={tab.label}
              size="sm"
              variant={status === tab.value ? "secondary" : "ghost"}
              aria-pressed={status === tab.value}
              onClick={() => {
                setStatus(tab.value)
                setPage(1)
                setSelectedIds([])
              }}
            >
              {tab.label}
            </Button>
          ))}
        </div>
        {listQuery.isFetching && (
          <span role="status" className="text-xs text-muted-foreground">
            更新中…
          </span>
        )}
      </div>
      <div className="flex min-h-8 flex-wrap items-center gap-3 text-sm">
        <SelectAllCheckbox
          items={
            listQuery.isPlaceholderData || listQuery.isError
              ? []
              : (items ?? [])
          }
          selectedIds={selectedIds}
          setSelectedIds={setSelectedIds}
        />
        <span className="text-muted-foreground">
          选择本页
          {selectedIds.length > 0 ? ` · 已选 ${selectedIds.length} 人` : ""}
        </span>
        {selectedIds.length > 0 && (
          <Button
            variant="outline"
            size="sm"
            onClick={handleBatchReset}
            disabled={batchResetMutation.isPending || listQuery.isFetching}
          >
            <CoinsIcon />
            批量清零积分
          </Button>
        )}
      </div>
      <div className="@container/list min-w-0" aria-busy={listQuery.isFetching}>
        {listQuery.isError ? (
          <div role="alert" className="rounded-2xl border p-8 text-center">
            <p>
              {listQuery.error instanceof ApiError
                ? listQuery.error.message
                : "用户加载失败"}
            </p>
            <Button
              variant="outline"
              className="mt-3"
              onClick={() => listQuery.refetch()}
            >
              重新加载
            </Button>
          </div>
        ) : listQuery.isPending ? (
          <div role="status" className="space-y-3" aria-label="正在加载用户">
            {[1, 2, 3].map((i) => (
              <div
                key={i}
                className="h-48 animate-pulse rounded-2xl border bg-muted/40"
              />
            ))}
          </div>
        ) : !items?.length ? (
          <div className="rounded-2xl border p-12 text-center text-sm text-muted-foreground">
            {debouncedQuery || status !== undefined
              ? "没有匹配的用户，请调整搜索或筛选条件。"
              : "暂无用户，点击新建用户开始添加。"}
          </div>
        ) : (
          <ul role="list" className="flex flex-col gap-3">
            {items.map((u) => (
              <li
                key={u.id}
                data-user-id={u.id}
                className="overflow-hidden rounded-2xl border border-border bg-card text-card-foreground"
              >
                <div className="flex flex-wrap items-center gap-2 border-b border-border bg-muted/40 px-3 py-2 @2xl/list:px-4">
                  <input
                    type="checkbox"
                    aria-label={`选择 ${u.username}`}
                    className="size-4 cursor-pointer accent-foreground"
                    disabled={listQuery.isPlaceholderData}
                    checked={selectedIds.includes(u.id)}
                    onChange={(e) =>
                      setSelectedIds((prev) =>
                        e.target.checked
                          ? [...new Set([...prev, u.id])]
                          : prev.filter((id) => id !== u.id)
                      )
                    }
                  />
                  <span className="text-xs font-medium tabular-nums">
                    用户 #{u.id}
                  </span>
                  {u.roles?.map((r) => (
                    <Badge key={r.id} variant="secondary">
                      {r.name}
                    </Badge>
                  ))}
                  <Badge
                    className="ml-auto"
                    variant={u.status === 1 ? "secondary" : "outline"}
                  >
                    {u.status === 1 ? "正常" : "已禁用"}
                  </Badge>
                </div>
                <div className="grid min-w-0 gap-5 p-3 @2xl/list:p-4 @4xl/list:grid-cols-2">
                  <div className="min-w-0 space-y-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <Avatar className="size-11 shrink-0">
                        <AvatarImage
                          src={resolveFileUrl(u.avatar) || undefined}
                          alt={u.nickname || u.username}
                        />
                        <AvatarFallback>
                          {(u.nickname || u.username || "?")
                            .slice(0, 1)
                            .toUpperCase()}
                        </AvatarFallback>
                      </Avatar>
                      <div className="min-w-0">
                        <p className="font-semibold break-words">
                          {u.nickname || "未设置昵称"}
                        </p>
                        <p className="text-xs break-all text-muted-foreground">
                          @{u.username}
                        </p>
                      </div>
                    </div>
                    <dl className="space-y-1.5 text-sm">
                      <UserField label="手机号" value={u.phone} />
                      <UserField label="邮箱" value={u.email} />
                      <UserField label="B站 UID" value={u.bili_uid} />
                      <UserField
                        label="用户组"
                        value={u.groups?.map((g) => g.name).join("、")}
                      />
                    </dl>
                  </div>
                  <div className="min-w-0">
                    <h2 className="mb-2 text-xs font-medium text-muted-foreground">
                      钱包余额
                    </h2>
                    <UserBalances user={u} />
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t px-3 py-2 @2xl/list:px-4">
                  <div className="flex flex-1 flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                    <span>注册 {userTime(u.created_at)}</span>
                    <span>上次登录 {userTime(u.last_login_at)}</span>
                    <span>上次下单 {userTime(u.last_order_at)}</span>
                  </div>
                  <div className="ml-auto flex items-center gap-1">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() =>
                        open({
                          title: `用户详情 · ${u.nickname || u.username}`,
                          content: <UserDetails user={u} />,
                        })
                      }
                    >
                      详情
                    </Button>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          aria-label={`管理 ${u.username}`}
                        >
                          <MoreHorizontalIcon />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuGroup>
                          <DropdownMenuItem onClick={() => handleEdit(u)}>
                            <PencilIcon /> 编辑
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            onClick={() => handleAssignRoles(u)}
                          >
                            <ShieldIcon /> 分配角色
                          </DropdownMenuItem>
                          <DropdownMenuItem asChild>
                            <Link to={`/owner/users/${u.id}/wallet`}>
                              <WalletIcon /> 查看钱包
                            </Link>
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            variant="destructive"
                            onClick={() => handleResetPoints(u)}
                          >
                            <CoinsIcon /> 清零积分
                          </DropdownMenuItem>
                        </DropdownMenuGroup>
                        <DropdownMenuSeparator />
                        {u.status === 1 ? (
                          <DropdownMenuItem
                            variant="destructive"
                            onClick={() => handleToggleStatus(u)}
                          >
                            <PowerOffIcon /> 禁用
                          </DropdownMenuItem>
                        ) : (
                          <DropdownMenuItem
                            onClick={() => handleToggleStatus(u)}
                          >
                            <PowerIcon /> 启用
                          </DropdownMenuItem>
                        )}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </div>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
      {!listQuery.isError && total > 0 && (
        <nav
          aria-label="用户分页"
          className="flex items-center justify-between gap-3 text-sm text-muted-foreground"
        >
          <span>
            共 {total} 人 · 第 {page} / {totalPages} 页
          </span>
          <div className="flex gap-1">
            <Button
              variant="outline"
              size="icon-sm"
              aria-label="上一页"
              disabled={page <= 1 || listQuery.isFetching}
              onClick={() => {
                setPage((p) => p - 1)
                setSelectedIds([])
              }}
            >
              <ChevronLeftIcon />
            </Button>
            <Button
              variant="outline"
              size="icon-sm"
              aria-label="下一页"
              disabled={page >= totalPages || listQuery.isFetching}
              onClick={() => {
                setPage((p) => p + 1)
                setSelectedIds([])
              }}
            >
              <ChevronRightIcon />
            </Button>
          </div>
        </nav>
      )}
    </div>
  )
}

function userTime(value?: string | null) {
  return value
    ? new Date(value).toLocaleString("zh-CN", { hour12: false })
    : "—"
}

function UserField({
  label,
  value,
}: {
  label: string
  value?: React.ReactNode
}) {
  return (
    <div className="grid min-w-0 grid-cols-[5rem_minmax(0,1fr)] gap-2">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-all">{value || "—"}</dd>
    </div>
  )
}

function UserBalances({ user }: { user: UserListRow }) {
  return user.balances?.length ? (
    <div className="grid min-w-0 gap-2">
      {user.balances.map((b) => (
        <div
          key={b.currency_id}
          className="min-w-0 rounded-lg bg-muted/40 px-3 py-2"
        >
          <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 text-sm">
            <span className="break-all">
              {b.currency_name}{" "}
              <span className="text-xs text-muted-foreground">
                {b.currency_code}
              </span>
            </span>
            <strong className="font-semibold break-all tabular-nums">
              {b.symbol} {formatAmount(b.balance)}
            </strong>
          </div>
          <p className="mt-0.5 text-xs break-all text-muted-foreground">
            冻结 {b.symbol} {formatAmount(b.frozen)}
          </p>
        </div>
      ))}
    </div>
  ) : (
    <p className="text-sm text-muted-foreground">暂无启用币种</p>
  )
}

function UserDetails({ user: u }: { user: UserListRow }) {
  return (
    <div className="min-w-0 space-y-6 p-1">
      <section>
        <h3 className="mb-3 font-semibold">个人资料</h3>
        <dl className="space-y-2 text-sm">
          <UserField label="用户 ID" value={u.id} />
          <UserField label="用户名" value={u.username} />
          <UserField label="昵称" value={u.nickname} />
          <UserField label="手机号" value={u.phone} />
          <UserField label="邮箱" value={u.email} />
          <UserField label="B站 UID" value={u.bili_uid} />
          <UserField
            label="角色"
            value={u.roles?.map((r) => r.name).join("、")}
          />
          <UserField
            label="用户组"
            value={u.groups?.map((g) => g.name).join("、")}
          />
          <UserField label="状态" value={u.status === 1 ? "正常" : "已禁用"} />
          <UserField
            label="密码设置"
            value={
              u.password_set === undefined
                ? "未记录"
                : u.password_set
                  ? "已设置"
                  : "未设置"
            }
          />
        </dl>
      </section>
      <section>
        <h3 className="mb-3 font-semibold">全部币种钱包</h3>
        <UserBalances user={u} />
      </section>
      <section>
        <h3 className="mb-3 font-semibold">账户记录</h3>
        <dl className="space-y-2 text-sm">
          <UserField label="注册时间" value={userTime(u.created_at)} />
          <UserField label="更新时间" value={userTime(u.updated_at)} />
          <UserField label="上次登录" value={userTime(u.last_login_at)} />
          <UserField label="上次下单" value={userTime(u.last_order_at)} />
          <UserField
            label="完成引导"
            value={userTime(u.profile_completed_at)}
          />
          <UserField label="协议版本" value={u.terms_version} />
          <UserField label="同意协议" value={userTime(u.terms_accepted_at)} />
        </dl>
      </section>
    </div>
  )
}

function SelectAllCheckbox({
  items,
  selectedIds,
  setSelectedIds,
}: {
  items: UserListRow[]
  selectedIds: number[]
  setSelectedIds: React.Dispatch<React.SetStateAction<number[]>>
}) {
  const ids = items.map((u) => u.id)
  const allChecked =
    ids.length > 0 && ids.every((id) => selectedIds.includes(id))
  const someChecked = ids.some((id) => selectedIds.includes(id))
  const ref = React.useRef<HTMLInputElement>(null)
  React.useEffect(() => {
    if (ref.current) ref.current.indeterminate = !allChecked && someChecked
  }, [allChecked, someChecked])
  return (
    <input
      ref={ref}
      type="checkbox"
      aria-label="全选"
      className="size-4 cursor-pointer accent-foreground"
      checked={allChecked}
      onChange={(e) =>
        setSelectedIds((prev) => {
          if (e.target.checked) return Array.from(new Set([...prev, ...ids]))
          return prev.filter((id) => !ids.includes(id))
        })
      }
    />
  )
}
