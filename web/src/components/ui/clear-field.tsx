import { XIcon } from "lucide-react"
import { useCallback, useLayoutEffect, useRef, useState, type Ref } from "react"

import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/utils"

type FieldElement = HTMLInputElement | HTMLTextAreaElement

function hasFieldValue(field: FieldElement) {
  if (field.type === "file" && "files" in field) return !!field.files?.length
  return field.value !== "" || field.validity.badInput
}

export function useClearField<T extends FieldElement>(
  forwardedRef: Ref<T> | undefined,
  enabled: boolean,
  { value, defaultValue, form }: Pick<React.ComponentProps<"input">, "value" | "defaultValue" | "form">,
  type?: string,
  resetActive = false,
) {
  const field = useRef<T>(null)
  const [hasValue, setHasValue] = useState(false)

  const ref = useCallback((node: T | null) => {
    field.current = node
    if (typeof forwardedRef === "function") {
      const cleanup = forwardedRef(node)
      if (cleanup) return () => {
        field.current = null
        cleanup()
      }
    } else if (forwardedRef) {
      forwardedRef.current = node
    }
  }, [forwardedRef])

  const sync = useCallback(() => {
    setHasValue(enabled && !!field.current && hasFieldValue(field.current))
  }, [enabled])

  // Reflect external updates after the browser normalizes the new value or type.
  useLayoutEffect(() => { sync() }, [sync, value, defaultValue, type])

  useLayoutEffect(() => {
    if (!enabled) return
    const ownerForm = field.current?.form
    if (!ownerForm) return
    // The reset event runs before the form restores its fields.
    const onReset = () => queueMicrotask(sync)
    ownerForm.addEventListener("reset", onReset)
    return () => ownerForm.removeEventListener("reset", onReset)
  }, [enabled, form, sync])

  function syncFromEvent() {
    // A controlled field can restore its previous value when its handler rejects an edit.
    if (value != null) queueMicrotask(sync)
    else sync()
  }

  function clear(onClear?: () => void) {
    const node = field.current
    if (!node || !enabled || node.matches(":disabled")) return
    const hasValue = hasFieldValue(node)
    if (!hasValue && !resetActive) return

    if (hasValue) {
      // Bypass React's instance value setter so it detects the change from the input event.
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(node), "value")?.set?.call(node, "")
    }
    node.focus()
    if (hasValue) {
      node.dispatchEvent(new Event("input", { bubbles: true, composed: true }))
      if (node.type === "file") node.dispatchEvent(new Event("change", { bubbles: true }))
    }
    onClear?.()
  }

  return { ref, showClear: enabled && (hasValue || resetActive), syncFromEvent, clear }
}

export function ClearFieldButton({ fieldId, multiline, clearLabel, onClick }: { fieldId?: string; multiline?: boolean; clearLabel?: string; onClick: () => void }) {
  const { t } = useI18n()
  const label = clearLabel ?? t("common.clearInput")

  return (
    <button
      type="button"
      aria-label={label}
      aria-controls={fieldId}
      title={label}
      className={cn(
        "absolute grid size-6 cursor-pointer place-items-center rounded-sm text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:-outline-offset-1 peer-disabled:hidden pointer-coarse:size-9",
        multiline ? "end-5 top-1" : "inset-y-0 end-1 my-auto",
      )}
      onMouseDown={(event) => event.preventDefault()}
      onClick={onClick}
    >
      <XIcon aria-hidden="true" className="size-4" />
    </button>
  )
}
