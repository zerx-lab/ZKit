import { ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useForm } from "@tanstack/react-form";
import { createFileRoute, Link, useRouter } from "@tanstack/react-router";
import { RefreshCwIcon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { z } from "zod";

import { BrandLogo } from "@/components/brand-logo";
import { LanguageSwitcher } from "@/components/language-switcher";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { getCaptcha, login } from "@/gen/zerx/v1/auth-AuthService_connectquery";
import { getSiteSettings } from "@/gen/zerx/v1/site-SiteSettingsService_connectquery";
import { auth } from "@/lib/auth";
import { firstErrorMessage } from "@/lib/form";
import { queryClient } from "@/lib/query-client";
import { useI18n } from "@/lib/i18n";

export const Route = createFileRoute("/login")({
  validateSearch: (search: Record<string, unknown>): { redirect?: string } =>
    typeof search.redirect === "string" ? { redirect: search.redirect } : {},
  component: LoginPage,
});

function LoginPage() {
  const { t } = useI18n();
  const router = useRouter();
  const search = Route.useSearch();
  const loginMutation = useMutation(login);
  const [showCaptcha, setShowCaptcha] = useState(false);
  const [captchaCode, setCaptchaCode] = useState("");
  const [totpCode, setTotpCode] = useState("");
  // Store email/password for the second TOTP step
  const [pendingCreds, setPendingCreds] = useState<{ email: string; password: string } | null>(null);

  const captchaQuery = useQuery(getCaptcha, undefined, { enabled: showCaptcha, staleTime: Infinity, gcTime: 0 });
  const captchaId = showCaptcha && !captchaQuery.isError ? captchaQuery.data?.captchaId : undefined;
  const captchaReady = !!captchaId && !captchaQuery.isFetching;
  const submitPending = loginMutation.isPending || (showCaptcha && !captchaReady);
  const siteQuery = useQuery(getSiteSettings, {});
  const registerOpen = siteQuery.data?.registerOpen ?? false;

  const emailSchema = z.email(t("validation.email"));
  const passwordSchema = z.string().min(8, t("validation.passwordMin"));

  const refreshCaptcha = () => {
    setCaptchaCode("");
    if (showCaptcha) {
      void captchaQuery.refetch();
    } else {
      setShowCaptcha(true);
    }
  };

  const loginFailed = (err: unknown) => {
    refreshCaptcha();
    toast.error(err instanceof ConnectError ? err.message : t("login.failed"));
  };

  const doLogin = async (email: string, password: string, totp: string) => {
    if (submitPending) return;
    const res = await loginMutation.mutateAsync({
      email,
      password,
      captchaId,
      captchaCode,
      totpCode: totp,
    });
    if (res.totpRequired) {
      setPendingCreds({ email, password });
      // The password step consumed its challenge. The next request needs its own.
      if (showCaptcha) refreshCaptcha();
      return;
    }
    auth.setTokens(res.accessToken, res.refreshToken, res.sessionId);
    queryClient.clear();
    router.history.push(search.redirect ?? "/dashboard");
  };

  const form = useForm({
    defaultValues: { email: "", password: "" },
    onSubmit: async ({ value }) => {
      try {
        await doLogin(value.email, value.password, "");
      } catch (err) {
        loginFailed(err);
      }
    },
  });

  const handleTotpSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pendingCreds) return;
    try {
      await doLogin(pendingCreds.email, pendingCreds.password, totpCode);
    } catch (err) {
      loginFailed(err);
    }
  };

  const captchaField = showCaptcha && (
    <div className="flex flex-col gap-2">
      <Label htmlFor="captcha">{t("login.captchaLabel")}</Label>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          id="captcha"
          name="captcha"
          wrapperClassName="flex-1 basis-28"
          autoComplete="off"
          inputMode="numeric"
          placeholder={t("login.captchaPlaceholder")}
          required
          disabled={!captchaReady || loginMutation.isPending}
          value={captchaCode}
          onChange={(e) => setCaptchaCode(e.target.value)}
        />
        {captchaReady && captchaQuery.data?.imageBase64 && (
          <img src={captchaQuery.data.imageBase64} alt="" className="h-8 rounded-sm border object-contain" />
        )}
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={t("login.captchaRefresh")}
          disabled={captchaQuery.isFetching || loginMutation.isPending}
          onClick={refreshCaptcha}
        >
          <RefreshCwIcon className="size-4" />
        </Button>
      </div>
    </div>
  );

  return (
    <div className="flex min-h-svh flex-col items-center gap-4 bg-background p-4">
      <div className="flex items-center gap-1 self-end">
        <ThemeToggle />
        <LanguageSwitcher />
      </div>

      <Card className="my-auto w-full max-w-sm py-6">
        <CardHeader className="px-6">
          <div className="mb-1 flex items-center gap-2.5">
            <BrandLogo className="size-7" />
            <span className="min-w-0 text-base font-semibold wrap-anywhere">{t("app.name")}</span>
          </div>
          <CardTitle className="text-lg">{t("login.title")}</CardTitle>
          <CardDescription>{t("login.subtitle")}</CardDescription>
        </CardHeader>
        <CardContent className="px-6">
          {pendingCreds ? (
            /* TOTP step */
            <form method="post" className="flex flex-col gap-4" onSubmit={handleTotpSubmit}>
              <p className="text-sm text-muted-foreground">{t("login.totpPrompt")}</p>
              <div className="flex flex-col gap-2">
                <Label htmlFor="totp">{t("login.totpLabel")}</Label>
                <Input
                  id="totp"
                  name="totp"
                  autoFocus
                  autoComplete="one-time-code"
                  autoCapitalize="none"
                  spellCheck={false}
                  required
                  minLength={6}
                  placeholder={t("login.totpPlaceholder")}
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                />
              </div>
              {captchaField}
              <Button type="submit" className="mt-1 w-full" disabled={submitPending}>
                {loginMutation.isPending ? t("login.submitting") : t("common.signIn")}
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={loginMutation.isPending}
                onClick={() => {
                  setPendingCreds(null);
                  setTotpCode("");
                }}
              >
                {t("common.cancel")}
              </Button>
            </form>
          ) : (
            /* Normal login step */
            <form
              method="post"
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                void form.handleSubmit();
              }}
            >
              <form.Field name="email" validators={{ onChange: emailSchema }}>
                {(field) => {
                  const error = firstErrorMessage(field.state.meta.errors);
                  return (
                    <div className="flex flex-col gap-2">
                      <Label htmlFor={field.name}>{t("common.email")}</Label>
                      <Input
                        id={field.name}
                        name={field.name}
                        type="email"
                        autoComplete="username"
                        placeholder="you@example.com"
                        value={field.state.value}
                        onBlur={field.handleBlur}
                        onChange={(e) => field.handleChange(e.target.value)}
                      />
                      {error && <p className="text-destructive text-sm">{error}</p>}
                    </div>
                  );
                }}
              </form.Field>

              <form.Field name="password" validators={{ onChange: passwordSchema }}>
                {(field) => {
                  const error = firstErrorMessage(field.state.meta.errors);
                  return (
                    <div className="flex flex-col gap-2">
                      <Label htmlFor={field.name}>{t("common.password")}</Label>
                      <Input
                        id={field.name}
                        name={field.name}
                        type="password"
                        autoComplete="current-password"
                        value={field.state.value}
                        onBlur={field.handleBlur}
                        onChange={(e) => field.handleChange(e.target.value)}
                      />
                      {error && <p className="text-destructive text-sm">{error}</p>}
                    </div>
                  );
                }}
              </form.Field>

              {captchaField}

              <Button type="submit" className="mt-1 w-full" disabled={submitPending}>
                {loginMutation.isPending ? t("login.submitting") : t("common.signIn")}
              </Button>
              <Link to="/forgot-password" className="self-center text-sm text-primary underline-offset-4 hover:underline">
                {t("login.forgotPassword")}
              </Link>
            </form>
          )}

          {registerOpen ? (
            <p className="mt-4 text-center text-sm text-muted-foreground">
              {t("login.noAccount")}{" "}
              <Link to="/register" className="font-medium text-primary hover:underline">
                {t("login.registerLink")}
              </Link>
            </p>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
