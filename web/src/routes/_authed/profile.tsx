import { ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useMutation, useQuery, useTransport } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useForm } from "@tanstack/react-form";
import { createFileRoute } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { toast } from "sonner";
import { z } from "zod";

import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  activateTotp,
  changePassword,
  disableTotp,
  me,
  setupTotp,
  updateProfile,
} from "@/gen/zerx/v1/auth-AuthService_connectquery";
import type { MeResponse } from "@/gen/zerx/v1/auth_pb";
import { firstErrorMessage } from "@/lib/form";
import { useI18n } from "@/lib/i18n";
import { authedFetch } from "@/lib/transport";

export const Route = createFileRoute("/_authed/profile")({
  component: ProfilePage,
});

function ProfilePage() {
  const { t } = useI18n();
  const { data: meData, isPending } = useQuery(me);
  const user = meData?.user;
  const [section, setSection] = useState("information");

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col gap-4">
      <PageHeader
        title={t("profile.title")}
        description={t("profile.subtitle")}
        titleProps={{ id: "profile-title" }}
      />

      {user ? (
        <Tabs value={section} onValueChange={setSection} className="min-h-0 flex-1">
          <TabsList aria-labelledby="profile-title">
            <TabsTrigger value="information">{t("profile.profileSection")}</TabsTrigger>
            <TabsTrigger value="password">{t("profile.passwordTab")}</TabsTrigger>
            <TabsTrigger value="two-factor">{t("profile.twoFactorSection")}</TabsTrigger>
          </TabsList>
          <TabsContent value="information" forceMount hidden={section !== "information"} className="overflow-auto">
            <ProfileForm user={user} />
          </TabsContent>
          <TabsContent value="password" forceMount hidden={section !== "password"} className="overflow-auto">
            <ChangePasswordForm />
          </TabsContent>
          <TabsContent value="two-factor" forceMount hidden={section !== "two-factor"} className="overflow-auto">
            <TwoFactorSection totpEnabled={user.totpEnabled} />
          </TabsContent>
        </Tabs>
      ) : (
        <p role="status" className="text-sm text-muted-foreground">
          {isPending ? t("common.loading") : t("profile.loadFailed")}
        </p>
      )}
    </div>
  );
}

function ProfileForm({ user }: { user: { nickname: string; avatar: string; phone: string } }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const mutation = useMutation(updateProfile);
  const [avatarDraft, setAvatarDraft] = useState<{ value: string; preview: string }>();
  const avatarUrl = avatarDraft?.preview ?? user.avatar;
  const [uploading, setUploading] = useState(false);
  const avatarInput = useRef<HTMLInputElement>(null);

  const form = useForm({
    defaultValues: {
      nickname: user.nickname,
      phone: user.phone,
    },
    validators: {
      onChange: z.object({
        nickname: z.string(),
        phone: z.string(),
      }),
    },
    onSubmit: async ({ value }) => {
      try {
        const saved = await mutation.mutateAsync({
          nickname: value.nickname,
          avatar: avatarDraft?.value ?? user.avatar,
          phone: value.phone,
        });
        const queryKey = createConnectQueryKey({ schema: me, transport, cardinality: "finite" });
        queryClient.setQueriesData<MeResponse>({ queryKey }, (data) => data && { ...data, user: saved });
        setAvatarDraft(undefined);
        await queryClient.invalidateQueries();
        toast.success(t("profile.savedToast"));
      } catch (err) {
        toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
      }
    },
  });

  const handleAvatarUpload = async (file: File) => {
    if (uploading || mutation.isPending) return;
    setUploading(true);
    try {
      const fd = new FormData();
      fd.append("file", file);
      fd.append("visibility", "authenticated");
      const res = await authedFetch("/api/upload", { method: "POST", body: fd });
      if (!res.ok) throw new Error(await res.text());
      const { key, url } = (await res.json()) as { key: string; url: string };
      setAvatarDraft({ value: key, preview: url });
    } catch (err) {
      toast.error((err instanceof Error && err.message) || t("profile.avatarUploadFailed"));
    } finally {
      setUploading(false);
    }
  };

  return (
    <Card className="max-w-2xl py-4">
      <CardContent className="px-4">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!uploading && !mutation.isPending) void form.handleSubmit();
          }}
        >
          <div className="flex flex-col gap-2">
            <Label htmlFor="profile-avatar">{t("profile.avatarLabel")}</Label>
            <div className="flex flex-wrap items-center gap-2">
              {avatarUrl && <img src={avatarUrl} alt="" className="size-8 shrink-0 rounded-full border object-cover" />}
              <Input
                id="profile-avatar"
                name="avatar"
                value={avatarUrl}
                onChange={(e) => setAvatarDraft({ value: e.target.value, preview: e.target.value })}
                placeholder="https://…"
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
                readOnly={uploading || mutation.isPending}
                wrapperClassName="w-auto min-w-28 flex-1"
              />
              <Button type="button" variant="outline" disabled={uploading || mutation.isPending} onClick={() => avatarInput.current?.click()}>
                {uploading ? t("filePage.uploading") : t("profile.avatarUpload")}
              </Button>
              <input
                ref={avatarInput}
                type="file"
                accept=".png,.jpg,.jpeg,.gif,.webp"
                aria-label={t("profile.avatarUpload")}
                hidden
                onChange={(e) => {
                  const input = e.currentTarget;
                  const file = input.files?.[0];
                  if (file) {
                    input.value = "";
                    void handleAvatarUpload(file);
                  }
                }}
              />
            </div>
          </div>

          <form.Field name="nickname">
            {(field) => {
              const error = firstErrorMessage(field.state.meta.errors);
              return (
                <div className="flex flex-col gap-2">
                  <Label htmlFor={field.name}>{t("common.nickname")}</Label>
                  <Input
                    id={field.name}
                    autoComplete="nickname"
                    value={field.state.value}
                    onBlur={field.handleBlur}
                    onChange={(e) => field.handleChange(e.target.value)}
                  />
                  {error && <p className="text-destructive text-sm">{error}</p>}
                </div>
              );
            }}
          </form.Field>

          <form.Field name="phone">
            {(field) => {
              const error = firstErrorMessage(field.state.meta.errors);
              return (
                <div className="flex flex-col gap-2">
                  <Label htmlFor={field.name}>{t("common.phone")}</Label>
                  <Input
                    id={field.name}
                    type="tel"
                    autoComplete="tel"
                    value={field.state.value}
                    onBlur={field.handleBlur}
                    onChange={(e) => field.handleChange(e.target.value)}
                  />
                  {error && <p className="text-destructive text-sm">{error}</p>}
                </div>
              );
            }}
          </form.Field>

          <div className="flex justify-end border-t pt-4">
            <Button type="submit" disabled={mutation.isPending || uploading}>
              {t("profile.saveProfile")}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

function ChangePasswordForm() {
  const { t } = useI18n();
  const mutation = useMutation(changePassword);
  const [confirm, setConfirm] = useState("");

  const form = useForm({
    defaultValues: { oldPassword: "", newPassword: "" },
    validators: {
      onChange: z.object({
        oldPassword: z.string().min(1, t("validation.required")),
        newPassword: z.string().min(8, t("validation.passwordMin")),
      }),
    },
    onSubmit: async ({ value }) => {
      if (value.newPassword !== confirm) {
        toast.error(t("profile.passwordMismatch"));
        return;
      }
      try {
        await mutation.mutateAsync({
          oldPassword: value.oldPassword,
          newPassword: value.newPassword,
        });
        toast.success(t("profile.passwordChanged"));
        form.reset();
        setConfirm("");
      } catch (err) {
        toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
      }
    },
  });

  return (
    <Card className="max-w-2xl gap-4 py-4">
      <CardHeader className="px-4">
        <h2 className="text-sm font-semibold">{t("profile.passwordSection")}</h2>
        <CardDescription>{t("profile.passwordDesc")}</CardDescription>
      </CardHeader>
      <CardContent className="px-4">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void form.handleSubmit();
          }}
        >
          <form.Field name="oldPassword">
            {(field) => {
              const error = firstErrorMessage(field.state.meta.errors);
              return (
                <div className="flex flex-col gap-2">
                  <Label htmlFor={field.name}>{t("profile.oldPassword")}</Label>
                  <Input
                    id={field.name}
                    type="password"
                    autoComplete="current-password"
                    aria-invalid={!!error}
                    aria-describedby={error ? "oldPassword-error" : undefined}
                    value={field.state.value}
                    onBlur={field.handleBlur}
                    onChange={(e) => field.handleChange(e.target.value)}
                  />
                  {error && <p id="oldPassword-error" className="text-destructive text-sm">{error}</p>}
                </div>
              );
            }}
          </form.Field>

          <form.Field name="newPassword">
            {(field) => {
              const error = firstErrorMessage(field.state.meta.errors);
              return (
                <div className="flex flex-col gap-2">
                  <Label htmlFor={field.name}>{t("profile.newPassword")}</Label>
                  <Input
                    id={field.name}
                    type="password"
                    autoComplete="new-password"
                    aria-invalid={!!error}
                    aria-describedby={error ? "newPassword-error" : undefined}
                    value={field.state.value}
                    onBlur={field.handleBlur}
                    onChange={(e) => field.handleChange(e.target.value)}
                  />
                  {error && <p id="newPassword-error" className="text-destructive text-sm">{error}</p>}
                </div>
              );
            }}
          </form.Field>

          <div className="flex flex-col gap-2">
            <Label htmlFor="confirm-pw">{t("profile.confirmPassword")}</Label>
            <Input
              id="confirm-pw"
              type="password"
              autoComplete="new-password"
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </div>

          <div className="flex justify-end border-t pt-4">
            <Button type="submit" disabled={mutation.isPending}>
              {t("profile.passwordSection")}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

type TotpStep = "idle" | "setup" | "activated";

function TwoFactorSection({ totpEnabled }: { totpEnabled: boolean }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const setupMutation = useMutation(setupTotp, { gcTime: 0 });
  const activateMutation = useMutation(activateTotp, { gcTime: 0 });
  const disableMutation = useMutation(disableTotp);

  const [step, setStep] = useState<TotpStep>("idle");
  const [qrBase64, setQrBase64] = useState("");
  const [secret, setSecret] = useState("");
  const [code, setCode] = useState("");
  const [disableCode, setDisableCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [showDisable, setShowDisable] = useState(false);

  const updateTotpStatus = (totpEnabled: boolean) => {
    const queryKey = createConnectQueryKey({ schema: me, transport, cardinality: "finite" });
    queryClient.setQueriesData<MeResponse>({ queryKey }, (data) =>
      data?.user ? { ...data, user: { ...data.user, totpEnabled } } : data,
    );
  };

  const handleSetup = async () => {
    try {
      const res = await setupMutation.mutateAsync({});
      setQrBase64(res.qrImageBase64);
      setSecret(res.secret);
      setStep("setup");
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
    }
  };

  const handleActivate = async () => {
    try {
      const res = await activateMutation.mutateAsync({ code });
      setRecoveryCodes(res.recoveryCodes);
      setStep("activated");
      setSecret("");
      setQrBase64("");
      setCode("");
      setupMutation.reset();
      updateTotpStatus(true);
      toast.success(t("profile.activatedToast"));
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
    }
  };

  const handleDisable = async () => {
    try {
      await disableMutation.mutateAsync({ code: disableCode });
      setShowDisable(false);
      setDisableCode("");
      updateTotpStatus(false);
      toast.success(t("profile.disabledToast"));
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
    }
  };

  return (
    <Card className="max-w-2xl gap-4 py-4">
      <CardHeader className="px-4">
        <CardDescription>{t("profile.twoFactorDesc")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 px-4">
        {step === "activated" ? (
          <div className="flex flex-col gap-3">
            <p className="font-medium">{t("profile.recoveryCodes")}</p>
            <p className="text-sm text-muted-foreground">{t("profile.recoveryCodesDesc")}</p>
            <div className="grid grid-cols-2 gap-1 rounded-sm border bg-muted p-3 font-mono text-sm">
              {recoveryCodes.map((c) => (
                <span key={c} className="wrap-anywhere">{c}</span>
              ))}
            </div>
            <Button
              type="button"
              size="sm"
              className="w-fit"
              onClick={() => {
                setRecoveryCodes([]);
                activateMutation.reset();
                setStep("idle");
              }}
            >
              {t("common.confirm")}
            </Button>
          </div>
        ) : totpEnabled ? (
          /* Already enabled */
          <>
            <p className="text-sm font-medium">{t("profile.twoFactorEnabled")}</p>
            {!showDisable ? (
              <Button
                variant="destructive"
                size="sm"
                onClick={() => setShowDisable(true)}
                className="w-fit"
              >
                {t("profile.disableBtn")}
              </Button>
            ) : (
              <div className="flex flex-col gap-3 max-w-sm">
                <Label htmlFor="disable-code">{t("profile.disableCodeLabel")}</Label>
                <Input
                  id="disable-code"
                  autoComplete="one-time-code"
                  inputMode="numeric"
                  value={disableCode}
                  onChange={(e) => setDisableCode(e.target.value)}
                  placeholder="123456"
                />
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="destructive"
                    size="sm"
                    onClick={() => void handleDisable()}
                    disabled={disableMutation.isPending || !disableCode}
                  >
                    {t("common.confirm")}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => { setShowDisable(false); setDisableCode(""); }}
                  >
                    {t("common.cancel")}
                  </Button>
                </div>
              </div>
            )}
          </>
        ) : step === "idle" ? (
          /* Not enabled */
          <>
            <p className="text-sm text-muted-foreground">{t("profile.twoFactorDisabled")}</p>
            <Button size="sm" onClick={() => void handleSetup()} disabled={setupMutation.isPending} className="w-fit">
              {t("profile.enableBtn")}
            </Button>
          </>
        ) : (
          /* QR step */
          <div className="flex flex-col gap-4 max-w-sm">
            <p className="text-sm text-muted-foreground">{t("profile.setupStep1")}</p>
            {qrBase64 && (
              <img src={qrBase64} alt={t("profile.qrLabel")} className="aspect-square w-48 max-w-full rounded-sm border object-contain" />
            )}
            <details className="text-sm">
              <summary className="min-h-8 cursor-pointer rounded-sm py-1.5 text-foreground hover:text-primary">{t("profile.secretLabel")}</summary>
              <code className="mt-1 block break-all rounded-sm bg-muted px-2 py-1 font-mono text-xs">{secret}</code>
            </details>
            <Separator />
            <Label htmlFor="activate-code">{t("profile.setupStep2")}</Label>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                id="activate-code"
                autoComplete="one-time-code"
                inputMode="numeric"
                placeholder="123456"
                value={code}
                onChange={(e) => setCode(e.target.value)}
                wrapperClassName="max-w-48"
              />
              <Button
                size="sm"
                onClick={() => void handleActivate()}
                disabled={activateMutation.isPending || code.length < 6}
              >
                {t("profile.activateBtn")}
              </Button>
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
