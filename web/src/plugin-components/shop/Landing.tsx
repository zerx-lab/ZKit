import { Link } from "@tanstack/react-router";

import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

// Landing is the shop plugin's anonymous public page, served at /pub/shop via
// the public splat route (no login). It demonstrates a public-facing plugin
// front-end: a marketing/storefront page reachable without authentication.
export default function Landing() {
  const { t } = useI18n();
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-4 px-4 py-6 text-center sm:gap-6 sm:px-6">
      <h1 className="max-w-full text-3xl font-semibold tracking-tight wrap-anywhere sm:text-4xl">{t("plg.shop.landingTitle")}</h1>
      <p className="max-w-xl text-muted-foreground wrap-anywhere">{t("plg.shop.landingSubtitle")}</p>
      <div className="flex gap-3">
        <Button asChild>
          <Link to="/login">{t("plg.shop.landingCta")}</Link>
        </Button>
      </div>
    </div>
  );
}
