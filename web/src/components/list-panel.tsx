import type { ComponentProps } from "react";

import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";

/** Fit short results; let the table viewport shrink first when the page is full. */
export function ListPanel({ className, ...props }: ComponentProps<"div">) {
  return (
    <Card
      data-slot="list-panel"
      className={cn("min-h-0 min-w-0 gap-0 overflow-hidden py-0", className)}
      {...props}
    />
  );
}

export function ListToolbar({ className, ...props }: ComponentProps<"div">) {
  return (
    <div
      data-slot="list-toolbar"
      className={cn("flex min-h-12 shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2 empty:hidden", className)}
      {...props}
    />
  );
}
