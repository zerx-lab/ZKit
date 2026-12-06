import * as React from "react"

import { cn } from "@/lib/utils"

function Input({ className, type, ...props }: React.ComponentProps<"input">) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        "console-field min-h-8 w-full min-w-0 px-2.5 py-1 file:me-2 file:inline-flex file:h-5 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground pointer-coarse:min-h-10 pointer-coarse:text-[1rem]",
        className
      )}
      {...props}
    />
  )
}

export { Input }
