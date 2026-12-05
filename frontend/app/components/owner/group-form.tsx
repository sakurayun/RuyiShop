import * as React from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "~/components/ui/button"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Input } from "~/components/ui/input"
import { ApiError } from "~/lib/api"
import { groupsApi } from "~/lib/api/groups"
import {
  groupCreateSchema,
  groupUpdateSchema,
  type GroupCreateForm,
  type GroupUpdateForm,
} from "~/lib/api/schemas"
import type { Group } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"
import { useZodForm } from "~/lib/use-zod-form"
import { AnimatedText } from "~/components/animated-text"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"

type Props = {
  initial?: Group
  onDone: () => void
}

export function GroupForm({ initial, onDone }: Props) {
  return initial ? (
    <EditForm initial={initial} onDone={onDone} />
  ) : (
    <CreateForm onDone={onDone} />
  )
}

function CreateForm({ onDone }: { onDone: () => void }) {
  const qc = useQueryClient()
  const form = useZodForm({
    schema: groupCreateSchema,
    initial: { code: "", name: "", description: "" },
  })
  const mutation = useMutation({
    mutationFn: (data: GroupCreateForm) => groupsApi.create(data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.groups.all })
      onDone()
    },
    onError: (e) =>
      form.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })

  const submit = form.handleSubmit((data) => mutation.mutateAsync(data))

  return (
    <form id="group-create-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field data-invalid={form.errors.code ? "" : undefined}>
          <FieldLabel htmlFor="code">代码</FieldLabel>
          <Input
            id="code"
            value={form.values.code}
            onChange={(e) => form.set("code", e.target.value)}
            aria-invalid={form.errors.code ? true : undefined}
            placeholder="e.g. ops-team"
            required
          />
          {form.errors.code && (
            <FieldDescription className="text-destructive">
              {form.errors.code}
            </FieldDescription>
          )}
        </Field>
        <Field data-invalid={form.errors.name ? "" : undefined}>
          <FieldLabel htmlFor="name">名称</FieldLabel>
          <Input
            id="name"
            value={form.values.name}
            onChange={(e) => form.set("name", e.target.value)}
            aria-invalid={form.errors.name ? true : undefined}
            required
          />
          {form.errors.name && (
            <FieldDescription className="text-destructive">
              {form.errors.name}
            </FieldDescription>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor="description">说明</FieldLabel>
          <Input
            id="description"
            value={form.values.description ?? ""}
            onChange={(e) => form.set("description", e.target.value)}
          />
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
        <Button type="submit" form="group-create-form" disabled={form.submitting}>
          <AnimatedText value={form.submitting ? "保存中..." : "创建用户组"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function EditForm({ initial, onDone }: { initial: Group; onDone: () => void }) {
  const qc = useQueryClient()
  const form = useZodForm({
    schema: groupUpdateSchema,
    initial: {
      name: initial.name,
      description: initial.description ?? "",
    },
  })
  const mutation = useMutation({
    mutationFn: (data: GroupUpdateForm) => groupsApi.update(initial.id, data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.groups.all })
      onDone()
    },
    onError: (e) =>
      form.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })

  const submit = form.handleSubmit((data) => mutation.mutateAsync(data))

  return (
    <form id="group-edit-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="code">代码</FieldLabel>
          <Input id="code" value={initial.code} disabled />
        </Field>
        <Field data-invalid={form.errors.name ? "" : undefined}>
          <FieldLabel htmlFor="name">名称</FieldLabel>
          <Input
            id="name"
            value={form.values.name ?? ""}
            onChange={(e) => form.set("name", e.target.value)}
            aria-invalid={form.errors.name ? true : undefined}
            required
          />
          {form.errors.name && (
            <FieldDescription className="text-destructive">
              {form.errors.name}
            </FieldDescription>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor="description">说明</FieldLabel>
          <Input
            id="description"
            value={form.values.description ?? ""}
            onChange={(e) => form.set("description", e.target.value)}
          />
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
        <Button type="submit" form="group-edit-form" disabled={form.submitting}>
          <AnimatedText value={form.submitting ? "保存中..." : "保存"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}
