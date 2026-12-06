import * as React from "react"

import { cn } from "@/lib/utils"

import { ClearFieldButton, useClearField } from "./clear-field"

type TextareaProps = React.ComponentProps<"textarea"> & { wrapperClassName?: string }

function Textarea({ className, wrapperClassName, ref, disabled, readOnly, onInput, onChange, ...props }: TextareaProps) {
  const controlled = props.value != null
  const enabled = !props.hidden && !disabled && !readOnly && (!controlled || !!(onChange || onInput))
  const field = useClearField(ref, enabled, props)

  return (
    <span hidden={props.hidden} className={cn("relative block w-full min-w-0", wrapperClassName)}>
      <textarea
        ref={field.ref}
        disabled={disabled}
        readOnly={readOnly}
        data-slot="textarea"
        className={cn(
          "console-field peer block min-h-16 w-full min-w-0 resize-y px-2.5 py-2 pointer-coarse:text-[1rem]",
          className,
          enabled && "pe-12 pointer-coarse:pe-16",
        )}
        {...props}
        onInput={enabled ? (event) => {
          field.syncFromEvent()
          onInput?.(event)
        } : onInput}
        onChange={enabled ? (event) => {
          if (event.nativeEvent.type !== "input") field.syncFromEvent()
          onChange?.(event)
        } : onChange}
      />
      {field.showClear && <ClearFieldButton fieldId={props.id} multiline onClick={() => field.clear()} />}
    </span>
  )
}

export { Textarea }
