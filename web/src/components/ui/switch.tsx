"use client"

import * as React from "react"
import { Switch as SwitchPrimitive } from "radix-ui"

import { cn } from "@/lib/utils"

function Switch({
  className,
  ...props
}: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      className={cn(
        "peer relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border border-transparent bg-input transition-colors before:absolute before:inset-x-0 before:-inset-y-1 disabled:cursor-not-allowed disabled:opacity-50 data-[state=checked]:bg-primary pointer-coarse:before:-inset-x-1 pointer-coarse:before:-inset-y-3 forced-colors:border-current",
        className,
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="pointer-events-none block size-4 rounded-full bg-card transition-transform data-[state=checked]:translate-x-4 data-[state=checked]:bg-primary-foreground forced-colors:border forced-colors:border-current"
      />
    </SwitchPrimitive.Root>
  )
}

export { Switch }
