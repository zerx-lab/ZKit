import { ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useMutation, useQuery, useTransport } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { UploadIcon } from "lucide-react";
import { type ChangeEvent, useRef, useState } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { listRoles } from "@/gen/zerx/v1/role-RoleService_connectquery";
import {
  getSiteSettings,
  updateSiteSettings,
} from "@/gen/zerx/v1/site-SiteSettingsService_connectquery";
import type { SiteSettings } from "@/gen/zerx/v1/site_pb";
import { useI18n } from "@/lib/i18n";
import { usePermissions } from "@/lib/permissions";
import { authedFetch } from "@/lib/transport";

export const Route = createFileRoute("/_authed/site-settings")({ component: SiteSettingsPage });

type SiteSection = "identity" | "registration";
type SiteIdentity = Pick<SiteSettings, "name" | "logo" | "domain">;
type SiteRegistration = Pick<SiteSettings, "registerEnabled" | "registerDefaultRole">;

function SiteSettingsPage() {
  const { t } = useI18n();
  const { can, isLoading: permissionsLoading } = usePermissions();
  const canUpdate = can("site:update");
  const queryClient = useQueryClient();
  const transport = useTransport();
  const { data, isPending } = useQuery(getSiteSettings, {});
  const { data: rolesData } = useQuery(listRoles);
  const mutation = useMutation(updateSiteSettings);

  const [identityDraft, setIdentityDraft] = useState<Partial<SiteIdentity>>({});
  const [registrationDraft, setRegistrationDraft] = useState<Partial<SiteRegistration>>({});
  const [savingSection, setSavingSection] = useState<SiteSection | null>(null);
  const [uploading, setUploading] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const name = identityDraft.name ?? data?.name ?? "";
  const logo = identityDraft.logo ?? data?.logo ?? "";
  const domain = identityDraft.domain ?? data?.domain ?? "";
  const registerEnabled = registrationDraft.registerEnabled ?? data?.registerEnabled ?? true;
  const savedRole = data?.registerDefaultRole || "user";
  const registerDefaultRole = registrationDraft.registerDefaultRole ?? savedRole;
  const identityReadOnly = !canUpdate || savingSection === "identity";
  const registrationReadOnly = !canUpdate || savingSection === "registration";

  const handleUpload = async (e: ChangeEvent<HTMLInputElement>) => {
    const input = e.currentTarget;
    const file = input.files?.[0];
    if (!file) return;
    input.value = "";
    setUploading(true);
    try {
      const fd = new FormData();
      fd.append("file", file);
      fd.append("visibility", "public");
      const res = await authedFetch("/api/upload", { method: "POST", body: fd });
      if (!res.ok) throw new Error(await res.text());
      const { url } = (await res.json()) as { url: string };
      setIdentityDraft((draft) => ({ ...draft, logo: url }));
    } catch (err) {
      toast.error((err instanceof Error && err.message) || t("sitePage.uploadFailed"));
    } finally {
      setUploading(false);
    }
  };

  const handleSave = async (section: SiteSection) => {
    if (!data || !canUpdate || savingSection || (section === "identity" && uploading)) return;

    // The RPC replaces all fields. Send saved values for the other section.
    const identity = section === "identity"
      ? { name, logo, domain }
      : { name: data.name, logo: data.logo, domain: data.domain };
    const registration = section === "registration"
      ? { registerEnabled, registerDefaultRole }
      : { registerEnabled: data.registerEnabled, registerDefaultRole: savedRole };

    setSavingSection(section);
    try {
      const saved = await mutation.mutateAsync({ ...identity, ...registration });
      const queryKey = createConnectQueryKey({ schema: getSiteSettings, input: {}, transport, cardinality: "finite" });
      await queryClient.cancelQueries({ queryKey, exact: true });
      queryClient.setQueryData(queryKey, saved);
      if (section === "identity") {
        setIdentityDraft({});
        toast.success(t("sitePage.identitySaved"));
      } else {
        setRegistrationDraft({});
        toast.success(t("sitePage.registrationSaved"));
      }
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("sitePage.saveFailed"));
    } finally {
      setSavingSection(null);
    }
  };

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col gap-4">
      <header className="space-y-1">
        <h1 id="site-settings-title" className="text-2xl font-semibold tracking-tight">{t("sitePage.title")}</h1>
        <p className="text-sm text-muted-foreground">{t("sitePage.subtitle")}</p>
      </header>

      <Tabs defaultValue="identity" className="min-h-0 flex-1">
        <TabsList aria-labelledby="site-settings-title">
          <TabsTrigger value="identity">{t("sitePage.identityTab")}</TabsTrigger>
          <TabsTrigger value="registration">{t("sitePage.registrationTab")}</TabsTrigger>
        </TabsList>
        {!canUpdate && !permissionsLoading && data && (
          <p className="shrink-0 text-sm text-muted-foreground">{t("sitePage.readOnly")}</p>
        )}
        <TabsContent value="identity" className="overflow-auto pb-1">
          {data ? (
            <Card className="max-w-2xl py-4">
              <CardContent className="px-4">
                <form className="flex flex-col gap-4" onSubmit={(e) => {
                  e.preventDefault();
                  void handleSave("identity");
                }}>
                  <div className="space-y-2">
                    <Label htmlFor="site-name">{t("sitePage.name")}</Label>
                    <Input
                      id="site-name"
                      value={name}
                      placeholder={t("sitePage.namePlaceholder")}
                      readOnly={identityReadOnly}
                      onChange={(e) => setIdentityDraft((draft) => ({ ...draft, name: e.target.value }))}
                    />
                  </div>

                  <div className="space-y-2">
                    <Label htmlFor="site-logo">{t("sitePage.logo")}</Label>
                    <div className="flex flex-wrap items-center gap-2">
                      {logo && <img src={logo} alt="" className="size-8 shrink-0 rounded-sm border object-contain" />}
                      <Input
                        id="site-logo"
                        value={logo}
                        placeholder={t("sitePage.logoPlaceholder")}
                        readOnly={identityReadOnly || uploading}
                        onChange={(e) => setIdentityDraft((draft) => ({ ...draft, logo: e.target.value }))}
                        className="w-auto min-w-28 flex-1"
                      />
                      {canUpdate && (
                        <>
                          <Button
                            type="button"
                            variant="outline"
                            disabled={identityReadOnly || uploading}
                            onClick={() => inputRef.current?.click()}
                          >
                            <UploadIcon className="size-4" />
                            {uploading ? t("sitePage.uploading") : t("sitePage.uploadLogo")}
                          </Button>
                          <input
                            ref={inputRef}
                            type="file"
                            accept="image/*"
                            aria-label={t("sitePage.uploadLogo")}
                            hidden
                            onChange={(e) => void handleUpload(e)}
                          />
                        </>
                      )}
                    </div>
                  </div>

                  <div className="space-y-2">
                    <Label htmlFor="site-domain">{t("sitePage.domain")}</Label>
                    <Input
                      id="site-domain"
                      value={domain}
                      placeholder={t("sitePage.domainPlaceholder")}
                      readOnly={identityReadOnly}
                      onChange={(e) => setIdentityDraft((draft) => ({ ...draft, domain: e.target.value }))}
                    />
                  </div>

                  {canUpdate && (
                    <div className="flex justify-end border-t pt-4">
                      <Button type="submit" disabled={!!savingSection || uploading}>
                        {savingSection === "identity" ? t("sitePage.saving") : t("sitePage.saveIdentity")}
                      </Button>
                    </div>
                  )}
                </form>
              </CardContent>
            </Card>
          ) : (
            <p role="status" className="text-sm text-muted-foreground">
              {isPending ? t("common.loading") : t("sitePage.loadFailed")}
            </p>
          )}
        </TabsContent>

        <TabsContent value="registration" className="overflow-auto pb-1">
          {data ? (
            <Card className="max-w-2xl py-4">
              <CardContent className="px-4">
                <form className="flex flex-col gap-4" onSubmit={(e) => {
                  e.preventDefault();
                  void handleSave("registration");
                }}>
                  <div className="flex flex-wrap items-start justify-between gap-3 rounded-sm border bg-muted p-3">
                    <div className="min-w-0 flex-1 basis-40 space-y-1">
                      <Label htmlFor="site-register">{t("sitePage.registerEnabled")}</Label>
                      <p id="site-register-hint" className="text-sm text-muted-foreground">{t("sitePage.registerEnabledHint")}</p>
                    </div>
                    <Switch
                      id="site-register"
                      aria-describedby="site-register-hint"
                      checked={registerEnabled}
                      disabled={registrationReadOnly}
                      onCheckedChange={(checked) => setRegistrationDraft((draft) => ({ ...draft, registerEnabled: checked }))}
                    />
                  </div>

                  <div className="space-y-2">
                    <Label htmlFor="site-register-role">{t("sitePage.registerDefaultRole")}</Label>
                    <p id="site-register-role-hint" className="text-sm text-muted-foreground">{t("sitePage.registerDefaultRoleHint")}</p>
                    <Select
                      value={registerDefaultRole}
                      onValueChange={(role) => setRegistrationDraft((draft) => ({ ...draft, registerDefaultRole: role }))}
                      disabled={registrationReadOnly}
                    >
                      <SelectTrigger id="site-register-role" aria-describedby="site-register-role-hint" className="w-full">
                        <SelectValue>{rolesData?.roles.find((role) => role.code === registerDefaultRole)?.name || registerDefaultRole}</SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        {rolesData?.roles.filter((role) => role.code !== "admin").map((role) => (
                          <SelectItem key={role.code} value={role.code}>
                            {role.name || role.code}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>

                  {canUpdate && (
                    <div className="flex justify-end border-t pt-4">
                      <Button type="submit" disabled={!!savingSection}>
                        {savingSection === "registration" ? t("sitePage.saving") : t("sitePage.saveRegistration")}
                      </Button>
                    </div>
                  )}
                </form>
              </CardContent>
            </Card>
          ) : (
            <p role="status" className="text-sm text-muted-foreground">
              {isPending ? t("common.loading") : t("sitePage.loadFailed")}
            </p>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
