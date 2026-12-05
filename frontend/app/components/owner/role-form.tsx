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
import { ApiError } from "~/lib/api"
import { rolesApi } from "~/lib/api/roles"
import {
  roleCreateSchema,
  roleUpdateSchema,
  type RoleCreateForm,
  type RoleUpdateForm,
} from "~/lib/api/schemas"
import type { Role } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"
import { useZodForm } from "~/lib/use-zod-form"
import { AnimatedText } from "~/components/animated-text"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"

type Props = {
  initial?: Role
  onDone: () => void
}

export function RoleForm({ initial, onDone }: Props) {
  const qc = useQueryClient()
  const isEdit = !!initial

  const createForm = useZodForm({
    schema: roleCreateSchema,
    initial: {
      code: "",
      name: "",
      description: "",
      sensitive: false,
    },
  })

  const editForm = useZodForm({
    schema: roleUpdateSchema,
    initial: {
      name: initial?.name ?? "",
      description:
        (initial as { description?: string } | undefined)?.description ?? "",
      sensitive: initial?.sensitive ?? false,
    },
  })

  const form = isEdit ? editForm : createForm

  const createMutation = useMutation({
    mutationFn: (data: RoleCreateForm) => rolesApi.create(data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.roles.all })
      onDone()
    },
    onError: (e) =>
      createForm.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })

  const updateMutation = useMutation({
    mutationFn: (data: RoleUpdateForm) => rolesApi.update(initial!.id, data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.roles.all })
      onDone()
    },
    onError: (e) =>
      editForm.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })

  const submit = isEdit
    ? editForm.handleSubmit((data) => updateMutation.mutateAsync(data))
    : createForm.handleSubmit((data) => createMutation.mutateAsync(data))

  return (
    <form id="role-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        {!isEdit && (
          <Field data-invalid={createForm.errors.code ? "" : undefined}>
            <FieldLabel htmlFor="code">代码</FieldLabel>
            <Input
              id="code"
              value={createForm.values.code}
              onChange={(e) => createForm.set("code", e.target.value)}
              aria-invalid={createForm.errors.code ? true : undefined}
              placeholder="e.g. editor"
              required
            />
            {createForm.errors.code && (
              <FieldDescription className="text-destructive">
                {createForm.errors.code}
              </FieldDescription>
            )}
          </Field>
        )}
        {isEdit && (
          <Field>
            <FieldLabel htmlFor="code">代码</FieldLabel>
            <Input id="code" value={initial!.code} disabled />
            <FieldDescription>代码不可修改</FieldDescription>
          </Field>
        )}
        <Field
          data-invalid={
            (isEdit ? editForm.errors.name : createForm.errors.name)
              ? ""
              : undefined
          }
        >
          <FieldLabel htmlFor="name">名称</FieldLabel>
          <Input
            id="name"
            value={(form.values as { name?: string }).name ?? ""}
            onChange={(e) =>
              (form.set as (k: string, v: unknown) => void)(
                "name",
                e.target.value,
              )
            }
            aria-invalid={
              (isEdit ? editForm.errors.name : createForm.errors.name)
                ? true
                : undefined
            }
            required
          />
          {(isEdit ? editForm.errors.name : createForm.errors.name) && (
            <FieldDescription className="text-destructive">
              {isEdit ? editForm.errors.name : createForm.errors.name}
            </FieldDescription>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor="description">说明</FieldLabel>
          <Input
            id="description"
            value={(form.values as { description?: string }).description ?? ""}
            onChange={(e) =>
              (form.set as (k: string, v: unknown) => void)(
                "description",
                e.target.value,
              )
            }
          />
        </Field>
        <Field orientation="horizontal">
          <Checkbox
            id="sensitive"
            checked={
              (form.values as { sensitive?: boolean }).sensitive ?? false
            }
            onCheckedChange={(v) =>
              (form.set as (k: string, v: unknown) => void)(
                "sensitive",
                v === true,
              )
            }
          />
          <div>
            <FieldLabel htmlFor="sensitive">敏感</FieldLabel>
            <FieldDescription>
              敏感角色仅限超级管理员修改。
            </FieldDescription>
          </div>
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
        <Button type="submit" form="role-form" disabled={form.submitting}>
          <AnimatedText
            value={
              form.submitting
                ? "保存中..."
                : isEdit
                  ? "保存"
                  : "创建角色"
            }
          />
        </Button>
      </RightPanelFooter>
    </form>
  )
}
