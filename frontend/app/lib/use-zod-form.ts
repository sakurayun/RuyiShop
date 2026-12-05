import * as React from "react"
import type { z, ZodType } from "zod"

type Errors<T> = Partial<Record<keyof T, string>>

type UseZodFormOptions<TSchema extends ZodType> = {
  schema: TSchema
  initial: z.input<TSchema>
}

/**
 * Tiny controlled-form helper around a zod schema. Keeps a string-keyed
 * draft, exposes a `set(field, value)` setter, and on submit either runs the
 * provided callback with the parsed (typed!) output or surfaces field errors.
 */
export function useZodForm<TSchema extends ZodType>({
  schema,
  initial,
}: UseZodFormOptions<TSchema>) {
  type Input = z.input<TSchema>
  type Output = z.output<TSchema>

  const [values, setValues] = React.useState<Input>(initial)
  const [errors, setErrors] = React.useState<Errors<Input>>({})
  const [submitError, setSubmitError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  const set = <K extends keyof Input>(key: K, value: Input[K]) => {
    setValues((prev) => ({ ...(prev as object), [key]: value }) as Input)
    if (errors[key]) {
      setErrors((prev) => {
        const next = { ...prev }
        delete next[key]
        return next
      })
    }
  }

  const validate = (): Output | null => {
    const result = schema.safeParse(values)
    if (!result.success) {
      const fieldErrors: Errors<Input> = {}
      for (const issue of result.error.issues) {
        const key = issue.path[0] as keyof Input | undefined
        if (key && !fieldErrors[key]) {
          fieldErrors[key] = issue.message
        }
      }
      setErrors(fieldErrors)
      return null
    }
    setErrors({})
    return result.data as Output
  }

  const handleSubmit =
    (onValid: (data: Output) => unknown | Promise<unknown>) =>
    async (e: React.FormEvent) => {
      e.preventDefault()
      setSubmitError(null)
      const data = validate()
      if (data === null) return
      setSubmitting(true)
      try {
        await onValid(data)
      } catch (err) {
        setSubmitError(
          err instanceof Error ? err.message : "操作失败",
        )
      } finally {
        setSubmitting(false)
      }
    }

  return {
    values,
    errors,
    submitError,
    submitting,
    set,
    setSubmitError,
    handleSubmit,
  }
}
