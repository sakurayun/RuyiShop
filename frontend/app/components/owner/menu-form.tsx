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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"
import { ApiError } from "~/lib/api"
import { menusApi } from "~/lib/api/menus"
import {
  menuCreateSchema,
  menuUpdateSchema,
  type MenuCreateForm,
  type MenuUpdateForm,
} from "~/lib/api/schemas"
import type { Menu } from "~/lib/api/types"
import { queryKeys } from "~/lib/query-keys"
import { useZodForm } from "~/lib/use-zod-form"
import { AnimatedText } from "~/components/animated-text"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"

type Props = {
  initial?: Menu
  allMenus: Menu[]
  onDone: () => void
}

const NO_PARENT = "__none__"

export function MenuForm({ initial, allMenus, onDone }: Props) {
  return initial ? (
    <EditForm initial={initial} allMenus={allMenus} onDone={onDone} />
  ) : (
    <CreateForm allMenus={allMenus} onDone={onDone} />
  )
}

function parentOptions(allMenus: Menu[], excludeId?: number): Menu[] {
  if (excludeId == null) return allMenus
  const blocked = new Set<number>([excludeId])
  let changed = true
  while (changed) {
    changed = false
    for (const m of allMenus) {
      if (
        m.parent_id != null &&
        blocked.has(m.parent_id) &&
        !blocked.has(m.id)
      ) {
        blocked.add(m.id)
        changed = true
      }
    }
  }
  return allMenus.filter((m) => !blocked.has(m.id))
}

function CreateForm({
  allMenus,
  onDone,
}: {
  allMenus: Menu[]
  onDone: () => void
}) {
  const qc = useQueryClient()
  const form = useZodForm({
    schema: menuCreateSchema,
    initial: {
      code: "",
      title: "",
      parent_id: null as number | null,
      path: "",
      icon: "",
      section: "",
      nav_kind: "",
      perm_code: "",
      sort: 0,
      hidden: false,
    },
  })
  const mutation = useMutation({
    mutationFn: (data: MenuCreateForm) => menusApi.create(data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.menus.all })
      onDone()
    },
    onError: (e) =>
      form.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })
  const submit = form.handleSubmit((data) => mutation.mutateAsync(data))

  const options = parentOptions(allMenus)

  return (
    <form id="menu-create-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field data-invalid={form.errors.code ? "" : undefined}>
          <FieldLabel htmlFor="code">代码</FieldLabel>
          <Input
            id="code"
            value={form.values.code}
            onChange={(e) => form.set("code", e.target.value)}
            aria-invalid={form.errors.code ? true : undefined}
            placeholder="例如 owner.users"
            required
          />
          {form.errors.code && (
            <FieldDescription className="text-destructive">
              {form.errors.code}
            </FieldDescription>
          )}
        </Field>
        <SharedFields
          form={form}
          options={options}
          parentValue={
            form.values.parent_id == null
              ? NO_PARENT
              : String(form.values.parent_id)
          }
          onParentChange={(v) =>
            form.set("parent_id", v === NO_PARENT ? null : Number(v))
          }
        />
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
        <Button type="submit" form="menu-create-form" disabled={form.submitting}>
          <AnimatedText value={form.submitting ? "保存中..." : "创建菜单"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function EditForm({
  initial,
  allMenus,
  onDone,
}: {
  initial: Menu
  allMenus: Menu[]
  onDone: () => void
}) {
  const qc = useQueryClient()
  const form = useZodForm({
    schema: menuUpdateSchema,
    initial: {
      title: initial.title,
      parent_id: initial.parent_id ?? null,
      path: initial.path ?? "",
      icon: initial.icon ?? "",
      section: initial.section ?? "",
      nav_kind: initial.nav_kind ?? "",
      perm_code: initial.perm_code ?? "",
      sort: initial.sort ?? 0,
      hidden: initial.hidden ?? false,
    },
  })
  const mutation = useMutation({
    mutationFn: (data: MenuUpdateForm) => menusApi.update(initial.id, data),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.menus.all })
      onDone()
    },
    onError: (e) =>
      form.setSubmitError(
        e instanceof ApiError ? e.message : "保存失败",
      ),
  })
  const submit = form.handleSubmit((data) => mutation.mutateAsync(data))
  const options = parentOptions(allMenus, initial.id)

  return (
    <form id="menu-edit-form" className="flex flex-col gap-6" onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="code">代码</FieldLabel>
          <Input id="code" value={initial.code} disabled />
        </Field>
        <SharedFields
          form={form}
          options={options}
          parentValue={
            form.values.parent_id == null
              ? NO_PARENT
              : String(form.values.parent_id)
          }
          onParentChange={(v) =>
            form.set("parent_id", v === NO_PARENT ? null : Number(v))
          }
        />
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
        <Button type="submit" form="menu-edit-form" disabled={form.submitting}>
          <AnimatedText value={form.submitting ? "保存中..." : "保存"} />
        </Button>
      </RightPanelFooter>
    </form>
  )
}

type FormShape = {
  values: {
    title: string
    path?: string
    icon?: string
    section?: string
    nav_kind?: string
    perm_code?: string
    sort?: number
    hidden?: boolean
  }
  errors: Partial<
    Record<
      | "title"
      | "path"
      | "icon"
      | "section"
      | "nav_kind"
      | "perm_code"
      | "sort"
      | "hidden",
      string
    >
  >
  // The two callers each pass a narrower keyed setter (`set<K extends keyof Input>`).
  // We type-erase here; runtime keys are valid for whichever shape is being edited.
  set: (key: never, value: never) => void
}

function SharedFields({
  form,
  options,
  parentValue,
  onParentChange,
}: {
  form: FormShape
  options: Menu[]
  parentValue: string
  onParentChange: (v: string) => void
}) {
  const set = form.set as unknown as (key: string, value: unknown) => void
  return (
    <>
      <Field data-invalid={form.errors.title ? "" : undefined}>
        <FieldLabel htmlFor="title">标题</FieldLabel>
        <Input
          id="title"
          value={form.values.title}
          onChange={(e) => set("title", e.target.value)}
          aria-invalid={form.errors.title ? true : undefined}
          required
        />
        {form.errors.title && (
          <FieldDescription className="text-destructive">
            {form.errors.title}
          </FieldDescription>
        )}
      </Field>
      <Field>
        <FieldLabel>父级菜单</FieldLabel>
        <Select value={parentValue} onValueChange={onParentChange}>
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value={NO_PARENT}>（顶级）</SelectItem>
              {options.map((m) => (
                <SelectItem key={m.id} value={String(m.id)}>
                  {m.title}{" "}
                  <span className="text-muted-foreground">({m.code})</span>
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </Field>
      <Field>
        <FieldLabel htmlFor="path">路径</FieldLabel>
        <Input
          id="path"
          value={form.values.path ?? ""}
          onChange={(e) => set("path", e.target.value)}
          placeholder="/owner/users"
        />
      </Field>
      <Field>
        <FieldLabel htmlFor="icon">图标</FieldLabel>
        <Input
          id="icon"
          value={form.values.icon ?? ""}
          onChange={(e) => set("icon", e.target.value)}
          placeholder="lucide 图标名，例如 UsersIcon"
        />
      </Field>
      <Field>
        <FieldLabel htmlFor="section">侧栏分区</FieldLabel>
        <Input
          id="section"
          value={form.values.section ?? ""}
          onChange={(e) => set("section", e.target.value)}
          placeholder="仅顶级菜单有效，如：管理（留空=业务区）"
        />
        <FieldDescription>
          相同分区名的顶级菜单会归入同一组并显示分区标题
        </FieldDescription>
      </Field>
      <Field>
        <FieldLabel htmlFor="nav_kind">展示形态</FieldLabel>
        <Select
          value={form.values.nav_kind || "__auto__"}
          onValueChange={(v) => set("nav_kind", v === "__auto__" ? "" : v)}
        >
          <SelectTrigger id="nav_kind">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="__auto__">自动（有路径=链接 / 无路径有子=折叠）</SelectItem>
              <SelectItem value="label">纯文本分组注释（不折叠）</SelectItem>
              <SelectItem value="folder">可折叠分组</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
        <FieldDescription>
          「商城运营」「B站业务」用纯文本注释；其下子分组用可折叠
        </FieldDescription>
      </Field>
      <Field>
        <FieldLabel htmlFor="perm">权限代码</FieldLabel>
        <Input
          id="perm"
          value={form.values.perm_code ?? ""}
          onChange={(e) => set("perm_code", e.target.value)}
          placeholder="例如 user:read（可选附加过滤）"
        />
      </Field>
      <Field>
        <FieldLabel htmlFor="sort">排序</FieldLabel>
        <Input
          id="sort"
          type="number"
          value={form.values.sort ?? 0}
          onChange={(e) => set("sort", Number(e.target.value) || 0)}
        />
      </Field>
      <Field orientation="horizontal">
        <Checkbox
          id="hidden"
          checked={form.values.hidden ?? false}
          onCheckedChange={(v) => set("hidden", v === true)}
        />
        <FieldLabel htmlFor="hidden">在导航中隐藏</FieldLabel>
      </Field>
    </>
  )
}
