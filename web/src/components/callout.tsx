import { cva, type VariantProps } from "class-variance-authority";
import { CircleAlertIcon, CircleCheckIcon, InfoIcon, TriangleAlertIcon } from "lucide-react";
import type { ComponentProps } from "react";

import { cn } from "@/lib/utils";

const calloutVariants = cva(
  "flex items-start gap-2.5 rounded-md border px-3 py-2.5 text-sm leading-5 text-foreground [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0",
  {
    variants: {
      variant: {
        info: "border-primary/20 bg-primary/6 [&>svg]:text-primary",
        success: "border-success/25 bg-success-surface [&>svg]:text-success",
        warning: "border-warning/30 bg-warning-surface [&>svg]:text-warning",
        danger: "border-destructive/25 bg-danger-surface [&>svg]:text-destructive",
      },
    },
    defaultVariants: { variant: "info" },
  },
);

const icons = {
  info: InfoIcon,
  success: CircleCheckIcon,
  warning: TriangleAlertIcon,
  danger: CircleAlertIcon,
} as const;

/** Tinted inline notice (10% hue fill, hairline border); state colour only, never decoration. */
export function Callout({
  variant,
  className,
  children,
  ...props
}: ComponentProps<"div"> & VariantProps<typeof calloutVariants>) {
  const Icon = icons[variant ?? "info"];
  return (
    <div data-slot="callout" className={cn(calloutVariants({ variant }), className)} {...props}>
      <Icon aria-hidden="true" />
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  );
}
