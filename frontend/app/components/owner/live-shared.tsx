import * as React from "react"

import { Input } from "~/components/ui/input"
import { Field, FieldDescription, FieldLabel } from "~/components/ui/field"

// 直播日历模块共享：HEX 颜色选择器（不引入新依赖，复用 input[type=color]）。
export function ColorPickerField({
  label,
  value,
  onChange,
  description,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  description?: React.ReactNode
}) {
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      <div className="flex items-center gap-2">
        <Input
          type="color"
          value={value || "#7C7CFF"}
          onChange={(e) => onChange(e.target.value)}
          className="h-9 w-16 p-1"
        />
        <Input
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder="#FF66AA"
          className="font-mono"
        />
      </div>
      {description && <FieldDescription>{description}</FieldDescription>}
    </Field>
  )
}
