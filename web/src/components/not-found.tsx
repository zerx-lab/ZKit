import { Link } from "@tanstack/react-router";

import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

// NotFound is the router-wide fallback for unmatched paths and thrown
// notFound() errors. Rendered inside whichever layout Outlet caught it, so
// under /_authed it appears within the shell.
export function NotFound() {
  const { t } = useI18n();

  return (
    <div className="flex min-h-[60svh] min-w-0 flex-1 flex-col items-center justify-center gap-4 px-4 py-6 text-center sm:px-6">
      <p className="text-4xl font-semibold tracking-tight text-faint-foreground tabular-nums sm:text-5xl">404</p>
      <div className="min-w-0 space-y-1 wrap-anywhere">
        <h1 className="text-base font-semibold text-foreground">{t("notFound.title")}</h1>
        <p className="text-sm text-muted-foreground">{t("notFound.description")}</p>
      </div>
      <Button asChild>
        <Link to="/">{t("notFound.home")}</Link>
      </Button>
    </div>
  );
}
