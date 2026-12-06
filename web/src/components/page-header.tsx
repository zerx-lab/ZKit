import type { ComponentProps, ReactNode } from "react";

import { cn } from "@/lib/utils";

interface PageHeaderProps extends Omit<ComponentProps<"header">, "title"> {
  title: ReactNode;
  description?: ReactNode;
  /** Page-level actions, right-aligned (primary action last). */
  actions?: ReactNode;
  /** Extra props for the h1 (id for aria-labelledby, ref/tabIndex for focus management). */
  titleProps?: ComponentProps<"h1">;
}

/** Compact page lead: one title line, an optional muted description, and actions on the right. */
export function PageHeader({ title, description, actions, titleProps, className, ...props }: PageHeaderProps) {
  return (
    <header
      data-slot="page-header"
      className={cn("flex shrink-0 flex-wrap items-center justify-between gap-x-4 gap-y-2", className)}
      {...props}
    >
      <div className="min-w-0">
        <h1 {...titleProps} className={cn("text-lg leading-6 font-semibold tracking-tight outline-none", titleProps?.className)}>
          {title}
        </h1>
        {description ? <p className="mt-0.5 text-sm leading-5 text-muted-foreground">{description}</p> : null}
      </div>
      {actions ? <div className="flex max-w-full flex-wrap items-center justify-end gap-2">{actions}</div> : null}
    </header>
  );
}
