import * as React from "react"

import { cn } from "@/lib/utils"

import { ClearFieldButton, useClearField } from "./clear-field"

const nonClearableTypes = {
  button: true,
  checkbox: true,
  color: true,
  hidden: true,
  image: true,
  radio: true,
  range: true,
  reset: true,
  submit: true,
}

type InputProps = React.ComponentProps<"input"> & {
  wrapperClassName?: string
  onClear?: () => void
  resetActive?: boolean
  clearLabel?: string
}

function Input({ className, wrapperClassName, type, ref, disabled, readOnly, onInput, onChange, onClear, resetActive, clearLabel, ...props }: InputProps) {
  const inputType = type?.toLowerCase() ?? "text"
  const clearable = !props.hidden && !Object.hasOwn(nonClearableTypes, inputType)
  const controlled = props.value != null
  const enabled = clearable && !disabled && !readOnly && (!controlled || !!(onChange || onInput || onClear))
  const field = useClearField(ref, enabled, props, inputType, resetActive)

  const input = (
    <input
      type={type}
      ref={field.ref}
      disabled={disabled}
      readOnly={readOnly}
      data-slot="input"
      className={cn(
        "console-field min-h-8 w-full min-w-0 px-2.5 py-1 file:me-2 file:inline-flex file:h-5 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground pointer-coarse:min-h-10 pointer-coarse:text-[1rem]",
        clearable && "peer block",
        className,
        enabled && "pe-8 pointer-coarse:pe-11",
        enabled && inputType === "search" && "[&::-webkit-search-cancel-button]:appearance-none",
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
  )

  if (props.hidden || (!clearable && !wrapperClassName)) return input

  return (
    <span className={cn("relative block w-full min-w-0", wrapperClassName)}>
      {input}
      {field.showClear && <ClearFieldButton fieldId={props.id} clearLabel={clearLabel} onClick={() => field.clear(onClear)} />}
    </span>
  )
}

export { Input }
