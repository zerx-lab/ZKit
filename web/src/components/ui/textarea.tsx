import * as React from "react"

import { cn } from "@/lib/utils"

function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        "console-field block min-h-16 w-full min-w-0 resize-y px-2.5 py-2 pointer-coarse:text-[1rem]",
        className,
      )}
      {...props}
    />
  )
}

export { Textarea }
