import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "~/components/ui/button"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { FileUploader } from "~/components/upload/file-uploader"
import { ApiError } from "~/lib/api"
import { usersApi } from "~/lib/api/users"
import {
  userCreateSchema,
  userUpdateSchema,
  type UserCreateForm,
  type UserUpdateForm,
} from "~/lib/api/schemas"
import type { User } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"
import { useZodForm } from "~/lib/use-zod-form"
import { AnimatedText } from "~/components/animated-text"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"

type UserFormProps = {
  initial?: User
  onDone: () => void
}

export function UserForm({ initial, onDone }: UserFormProps) {
  return initial ? (
    <EditForm initial={initial} onDone={onDone} />
  ) : (
    <CreateForm onDone={onDone} />
  )
}

function CreateForm({ onDone }: { onDone: () => void }) {
  const qc = useQueryClient()
  const form = useZodForm({
    schema: userCreateSchema,
    initial: {
      username: "",
      email: "",
      password: "",
      nickname: "",
      avatar: "",
      bili_uid: "",
      status: 1 as 0 | 1,
    },
  })
  const mutation = useMutation({
    mutationFn: (data: UserCreateForm) => usersApi.create(data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.users.all })
      onDone()
    },
    onError: (e) =>
      form.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })

  const submit = form.handleSubmit(async (data) => {
    await mutation.mutateAsync(data)
  })

  return (
    <form id="user-create-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field data-invalid={form.errors.username ? "" : undefined}>
          <FieldLabel htmlFor="username">用户名</FieldLabel>
          <Input
            id="username"
            value={form.values.username}
            onChange={(e) => form.set("username", e.target.value)}
            aria-invalid={form.errors.username ? true : undefined}
            required
          />
          {form.errors.username && (
            <FieldDescription className="text-destructive">
              {form.errors.username}
            </FieldDescription>
          )}
        </Field>
        <Field data-invalid={form.errors.email ? "" : undefined}>
          <FieldLabel htmlFor="email">邮箱</FieldLabel>
          <Input
            id="email"
            type="email"
            value={form.values.email}
            onChange={(e) => form.set("email", e.target.value)}
            aria-invalid={form.errors.email ? true : undefined}
            required
          />
          {form.errors.email && (
            <FieldDescription className="text-destructive">
              {form.errors.email}
            </FieldDescription>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor="nickname">昵称</FieldLabel>
          <Input
            id="nickname"
            value={form.values.nickname ?? ""}
            onChange={(e) => form.set("nickname", e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="avatar">头像</FieldLabel>
          <FileUploader
            scene="avatar"
            mode="image"
            ownerType="user.avatar"
            value={form.values.avatar || null}
            onChange={(url) => form.set("avatar", url ?? "")}
          />
          <FieldDescription>留空则使用默认头像</FieldDescription>
        </Field>
        <Field data-invalid={form.errors.bili_uid ? "" : undefined}>
          <FieldLabel htmlFor="bili_uid">B 站 UID</FieldLabel>
          <Input
            id="bili_uid"
            value={form.values.bili_uid ?? ""}
            onChange={(e) => form.set("bili_uid", e.target.value)}
            inputMode="numeric"
            placeholder="纯数字"
            aria-invalid={form.errors.bili_uid ? true : undefined}
          />
          {form.errors.bili_uid && (
            <FieldDescription className="text-destructive">
              {form.errors.bili_uid}
            </FieldDescription>
          )}
        </Field>
        <Field data-invalid={form.errors.password ? "" : undefined}>
          <FieldLabel htmlFor="password">密码</FieldLabel>
          <Input
            id="password"
            type="password"
            value={form.values.password}
            onChange={(e) => form.set("password", e.target.value)}
            aria-invalid={form.errors.password ? true : undefined}
            required
          />
          {form.errors.password && (
            <FieldDescription className="text-destructive">
              {form.errors.password}
            </FieldDescription>
          )}
        </Field>
        <Field orientation="horizontal">
          <Checkbox
            id="active"
            checked={form.values.status === 1}
            onCheckedChange={(v) => form.set("status", v === true ? 1 : 0)}
          />
          <FieldLabel htmlFor="active">启用</FieldLabel>
        </Field>
      </FieldGroup>
      {form.submitError && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">
            {form.submitError}
          </FieldDescription>
        </Field>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={form.submitting}
        >
          取消
        </Button>
        <Button type="submit" form="user-create-form" disabled={form.submitting}>
          <AnimatedText value={form.submitting ? "保存中..." : "创建用户"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function EditForm({ initial, onDone }: { initial: User; onDone: () => void }) {
  const qc = useQueryClient()
  const form = useZodForm({
    schema: userUpdateSchema,
    initial: {
      email: initial.email ?? "",
      nickname: initial.nickname ?? "",
      avatar: initial.avatar ?? "",
      bili_uid: initial.bili_uid ?? "",
      password: "",
      status: (initial.status === 1 ? 1 : 0) as 0 | 1,
    },
  })
  const mutation = useMutation({
    mutationFn: (data: UserUpdateForm) => usersApi.update(initial.id, data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.users.all })
      onDone()
    },
    onError: (e) =>
      form.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })

  const submit = form.handleSubmit(async (data) => {
    await mutation.mutateAsync(data)
  })

  return (
    <form id="user-edit-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="username">用户名</FieldLabel>
          <Input id="username" value={initial.username} disabled />
          <FieldDescription>用户名不可修改</FieldDescription>
        </Field>
        <Field data-invalid={form.errors.email ? "" : undefined}>
          <FieldLabel htmlFor="email">邮箱</FieldLabel>
          <Input
            id="email"
            type="email"
            value={form.values.email ?? ""}
            onChange={(e) => form.set("email", e.target.value)}
            aria-invalid={form.errors.email ? true : undefined}
          />
          {form.errors.email && (
            <FieldDescription className="text-destructive">
              {form.errors.email}
            </FieldDescription>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor="nickname">昵称</FieldLabel>
          <Input
            id="nickname"
            value={form.values.nickname ?? ""}
            onChange={(e) => form.set("nickname", e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="avatar">头像</FieldLabel>
          <FileUploader
            scene="avatar"
            mode="image"
            ownerType="user.avatar"
            value={form.values.avatar || null}
            onChange={(url) => form.set("avatar", url ?? "")}
          />
          <FieldDescription>留空则使用默认头像</FieldDescription>
        </Field>
        <Field data-invalid={form.errors.bili_uid ? "" : undefined}>
          <FieldLabel htmlFor="bili_uid">B 站 UID</FieldLabel>
          <Input
            id="bili_uid"
            value={form.values.bili_uid ?? ""}
            onChange={(e) => form.set("bili_uid", e.target.value)}
            inputMode="numeric"
            placeholder="纯数字"
            aria-invalid={form.errors.bili_uid ? true : undefined}
          />
          {form.errors.bili_uid && (
            <FieldDescription className="text-destructive">
              {form.errors.bili_uid}
            </FieldDescription>
          )}
        </Field>
        <Field data-invalid={form.errors.password ? "" : undefined}>
          <FieldLabel htmlFor="password">新密码</FieldLabel>
          <Input
            id="password"
            type="password"
            value={form.values.password ?? ""}
            onChange={(e) => form.set("password", e.target.value)}
            aria-invalid={form.errors.password ? true : undefined}
            placeholder="留空则保持原密码"
          />
          {form.errors.password && (
            <FieldDescription className="text-destructive">
              {form.errors.password}
            </FieldDescription>
          )}
        </Field>
        <Field orientation="horizontal">
          <Checkbox
            id="active"
            checked={form.values.status === 1}
            onCheckedChange={(v) => form.set("status", v === true ? 1 : 0)}
          />
          <FieldLabel htmlFor="active">启用</FieldLabel>
        </Field>
      </FieldGroup>
      {form.submitError && (
        <Field data-invalid>
          <FieldDescription className="text-destructive">
            {form.submitError}
          </FieldDescription>
        </Field>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={form.submitting}
        >
          取消
        </Button>
        <Button type="submit" form="user-edit-form" disabled={form.submitting}>
          <AnimatedText value={form.submitting ? "保存中..." : "保存"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}
