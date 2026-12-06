"use client"

import * as React from "react"
import { Tabs as TabsPrimitive } from "radix-ui"

import { cn } from "@/lib/utils"

function Tabs({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Root>) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      className={cn("flex min-w-0 flex-col gap-4", className)}
      {...props}
    />
  )
}

/**
 * `line`: primary page/section tabs, underline indicator on a hairline.
 * `segment`: compact toggle group (view switches, filters) inside toolbars.
 */
function TabsList({
  className,
  variant = "line",
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List> & { variant?: "line" | "segment" }) {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      data-variant={variant}
      className={cn(
        "group/tabs-list flex min-w-0 shrink-0 items-stretch text-muted-foreground",
        variant === "line"
          ? "w-full gap-5 overflow-x-auto border-b border-border [scrollbar-width:none]"
          : "h-8 w-fit gap-0.5 rounded-sm border border-border bg-muted p-0.5",
        className,
      )}
      {...props}
    />
  )
}

function TabsTrigger({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Trigger>) {
  return (
    <TabsPrimitive.Trigger
      data-slot="tabs-trigger"
      className={cn(
        "relative inline-flex flex-none items-center justify-center gap-1.5 text-sm font-medium whitespace-nowrap transition-colors duration-150 hover:text-foreground group-data-[variant=line]/tabs-list:aria-selected:text-primary group-data-[variant=segment]/tabs-list:aria-selected:text-foreground disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        // line: hover pill behind the label, 2px underline that takes no space.
        "group-data-[variant=line]/tabs-list:h-9 group-data-[variant=line]/tabs-list:px-0.5 group-data-[variant=line]/tabs-list:before:absolute group-data-[variant=line]/tabs-list:before:inset-x-[-0.375rem] group-data-[variant=line]/tabs-list:before:inset-y-1 group-data-[variant=line]/tabs-list:before:-z-10 group-data-[variant=line]/tabs-list:before:rounded-sm group-data-[variant=line]/tabs-list:before:bg-foreground/6 group-data-[variant=line]/tabs-list:before:opacity-0 group-data-[variant=line]/tabs-list:before:transition-opacity group-data-[variant=line]/tabs-list:hover:before:opacity-100 group-data-[variant=line]/tabs-list:aria-selected:after:absolute group-data-[variant=line]/tabs-list:aria-selected:after:inset-x-0 group-data-[variant=line]/tabs-list:aria-selected:after:bottom-0 group-data-[variant=line]/tabs-list:aria-selected:after:border-b-2 group-data-[variant=line]/tabs-list:aria-selected:after:border-primary group-data-[variant=line]/tabs-list:focus-visible:-outline-offset-4 pointer-coarse:group-data-[variant=line]/tabs-list:h-11",
        // segment: pressed item lifts onto the panel surface.
        "group-data-[variant=segment]/tabs-list:min-w-7 group-data-[variant=segment]/tabs-list:rounded-xs group-data-[variant=segment]/tabs-list:px-2 group-data-[variant=segment]/tabs-list:aria-selected:bg-card group-data-[variant=segment]/tabs-list:aria-selected:shadow-[0_1px_2px_0_rgb(0_0_0/0.08)] group-data-[variant=segment]/tabs-list:focus-visible:-outline-offset-1 forced-colors:aria-selected:outline-1 forced-colors:aria-selected:outline",
        "isolate",
        className,
      )}
      {...props}
    />
  )
}

function TabsContent({
  className,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Content>) {
  return (
    <TabsPrimitive.Content
      data-slot="tabs-content"
      className={cn("min-h-0 min-w-0 flex-1 focus-visible:outline-1 focus-visible:-outline-offset-2 focus-visible:outline-ring", className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent }
