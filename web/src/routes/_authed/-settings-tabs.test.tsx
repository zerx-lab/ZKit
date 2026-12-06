import { createRouterTransport, type Transport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";

import { AuthService } from "@/gen/zerx/v1/auth_pb";
import { MenuService } from "@/gen/zerx/v1/menu_pb";
import { RoleService } from "@/gen/zerx/v1/role_pb";
import { SiteSettingsService, SiteSettingsUpdateScope, type UpdateSiteSettingsRequest } from "@/gen/zerx/v1/site_pb";
import { I18nProvider } from "@/lib/i18n";
import { PermissionProvider } from "@/lib/permissions";
import { authedFetch } from "@/lib/transport";

import { Route as ProfileRoute } from "./profile";
import { Route as SiteSettingsRoute } from "./site-settings";

vi.mock("@/lib/transport", () => ({ authedFetch: vi.fn() }));

function renderPage(page: ReactNode, transport: Transport) {
  localStorage.setItem("zerx.locale", "en");
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <I18nProvider>{page}</I18nProvider>
      </QueryClientProvider>
    </TransportProvider>,
  );
}

function pressTabKey(tab: HTMLElement, key: "ArrowLeft" | "ArrowRight" | "Home" | "End") {
  act(() => tab.focus());
  fireEvent.keyDown(tab, { key });
}

it("keeps profile, password, and authenticator drafts when navigating by keyboard", async () => {
  const ProfilePage = ProfileRoute.options.component!;
  renderPage(<ProfilePage />, createRouterTransport((router) => {
    router.service(AuthService, {
      me: () => ({ user: { nickname: "Current name" } }),
      setupTotp: () => ({ secret: "EXAMPLE" }),
    });
  }));

  const tabList = await screen.findByRole("tablist", { name: "Profile" });
  const information = within(tabList).getByRole("tab", { name: "Personal information" });
  const password = within(tabList).getByRole("tab", { name: "Password" });
  const twoFactor = within(tabList).getByRole("tab", { name: "Two-factor authentication" });
  const personalPanel = screen.getByRole("tabpanel", { name: "Personal information" });
  fireEvent.change(within(personalPanel).getByRole("textbox", { name: "Nickname" }), {
    target: { value: "My draft" },
  });

  pressTabKey(information, "ArrowRight");
  const passwordPanel = await screen.findByRole("tabpanel", { name: "Password" });
  expect(password).toHaveFocus();
  expect(personalPanel).not.toBeVisible();
  fireEvent.change(within(passwordPanel).getByLabelText("New password"), { target: { value: "draft-password" } });
  fireEvent.change(within(passwordPanel).getByLabelText("Confirm new password"), { target: { value: "draft-password" } });

  pressTabKey(password, "End");
  const twoFactorPanel = await screen.findByRole("tabpanel", { name: "Two-factor authentication" });
  expect(twoFactor).toHaveFocus();
  fireEvent.click(within(twoFactorPanel).getByRole("button", { name: "Enable 2FA" }));
  const otp = await within(twoFactorPanel).findByRole("textbox");
  fireEvent.change(otp, { target: { value: "123" } });

  pressTabKey(twoFactor, "Home");
  expect(await screen.findByRole("tabpanel", { name: "Personal information" })).toBeVisible();
  expect(within(personalPanel).getByRole("textbox", { name: "Nickname" })).toHaveValue("My draft");
  expect(screen.getAllByRole("tabpanel")).toEqual([personalPanel]);

  pressTabKey(information, "ArrowRight");
  expect(await screen.findByRole("tabpanel", { name: "Password" })).toBeVisible();
  expect(within(passwordPanel).getByLabelText("New password")).toHaveValue("draft-password");
  expect(within(passwordPanel).getByLabelText("Confirm new password")).toHaveValue("draft-password");

  pressTabKey(password, "ArrowRight");
  expect(await screen.findByRole("tabpanel", { name: "Two-factor authentication" })).toBeVisible();
  expect(within(twoFactorPanel).getByRole("textbox")).toHaveValue("123");
});

it("previews uploaded avatars by URL and saves their object key", async () => {
  const ProfilePage = ProfileRoute.options.component!;
  const key = "2026/12/avatar.png";
  const uploadURL = "https://objects.example.com/avatars/2026/12/avatar.png?signature=upload";
  const savedURL = "https://objects.example.com/avatars/2026/12/avatar.png?signature=profile";
  let persistedURL = "";
  const update = vi.fn((request: { avatar: string }) => {
    persistedURL = request.avatar === key ? savedURL : request.avatar;
    return { nickname: "Current name", avatar: persistedURL };
  });
  vi.mocked(authedFetch).mockResolvedValueOnce(Response.json({ key, url: uploadURL }));
  const { container } = renderPage(<ProfilePage />, createRouterTransport((router) => {
    router.service(AuthService, {
      me: () => ({ user: { nickname: "Current name", avatar: persistedURL } }),
      updateProfile: update,
    });
  }));

  const fileInput = await screen.findByLabelText("Upload avatar", { selector: "input" });
  fireEvent.change(fileInput, { target: { files: [new File(["avatar"], "avatar.png", { type: "image/png" })] } });
  const field = screen.getByRole("textbox", { name: "Avatar URL" });
  await waitFor(() => expect(field).toHaveValue(uploadURL));
  expect(container.querySelector("img")).toHaveAttribute("src", uploadURL);

  const save = screen.getByRole("button", { name: "Save profile" });
  fireEvent.click(save);
  await waitFor(() => expect(field).toHaveValue(savedURL));
  expect(container.querySelector("img")).toHaveAttribute("src", savedURL);
  expect(update).toHaveBeenCalledWith(expect.objectContaining({ avatar: key }), expect.anything());

  const externalURL = "https://example.com/avatar.png";
  fireEvent.change(field, { target: { value: externalURL } });
  expect(container.querySelector("img")).toHaveAttribute("src", externalURL);
  await waitFor(() => expect(save).toBeEnabled());
  fireEvent.click(save);
  await waitFor(() => expect(update).toHaveBeenLastCalledWith(
    expect.objectContaining({ avatar: externalURL }), expect.anything(),
  ));
});

function siteTransport(canUpdate: boolean) {
  let saved = {
    name: "Current site",
    logo: "/old-logo.png",
    domain: "example.com",
    registerEnabled: true,
    registerDefaultRole: "user",
  };
  const update = vi.fn((request: UpdateSiteSettingsRequest) => {
    saved = request.scope === SiteSettingsUpdateScope.IDENTITY
      ? { ...saved, name: request.name, logo: request.logo, domain: request.domain }
      : { ...saved, registerEnabled: request.registerEnabled, registerDefaultRole: request.registerDefaultRole };
    return saved;
  });
  const transport = createRouterTransport((router) => {
    router.service(AuthService, { me: () => ({ user: { roles: ["user"] } }) });
    router.service(MenuService, { getUserButtons: () => ({ codes: canUpdate ? ["site:update"] : [] }) });
    router.service(RoleService, { listRoles: () => ({ roles: [{ code: "user", name: "User" }] }) });
    router.service(SiteSettingsService, { getSiteSettings: () => saved, updateSiteSettings: update });
  });
  return { transport, update };
}

it("keeps a logo upload draft when switching tabs and saves only the selected section", async () => {
  const SiteSettingsPage = SiteSettingsRoute.options.component!;
  const { transport, update } = siteTransport(true);
  let finishUpload!: (response: Response) => void;
  vi.mocked(authedFetch).mockReturnValueOnce(new Promise((resolve) => { finishUpload = resolve; }));
  renderPage(<PermissionProvider><SiteSettingsPage /></PermissionProvider>, transport);

  await screen.findByRole("button", { name: "Save site identity" });
  const tabList = screen.getByRole("tablist", { name: "Site Settings" });
  const identity = within(tabList).getByRole("tab", { name: "Site identity" });
  const registration = within(tabList).getByRole("tab", { name: "Registration" });
  fireEvent.change(screen.getByRole("textbox", { name: "Site Name" }), { target: { value: "Draft site" } });
  fireEvent.change(screen.getByLabelText("Upload logo", { selector: "input" }), {
    target: { files: [new File(["logo"], "logo.png", { type: "image/png" })] },
  });

  pressTabKey(identity, "ArrowRight");
  const registrationPanel = await screen.findByRole("tabpanel", { name: "Registration" });
  expect(registration).toHaveFocus();
  expect(screen.queryByRole("textbox", { name: "Site Name" })).not.toBeInTheDocument();
  await act(async () => { finishUpload(Response.json({ url: "/new-logo.png" })); });
  const open = within(registrationPanel).getByRole("switch", { name: "Public registration" });
  fireEvent.click(open);
  expect(open).not.toBeChecked();
  fireEvent.click(within(registrationPanel).getByRole("button", { name: "Save registration settings" }));
  await waitFor(() => expect(update).toHaveBeenNthCalledWith(1, expect.objectContaining({
    scope: SiteSettingsUpdateScope.REGISTRATION, name: "", logo: "", registerEnabled: false,
  }), expect.anything()));

  pressTabKey(registration, "ArrowLeft");
  const identityPanel = await screen.findByRole("tabpanel", { name: "Site identity" });
  expect(within(identityPanel).getByRole("textbox", { name: "Site Name" })).toHaveValue("Draft site");
  expect(within(identityPanel).getByRole("textbox", { name: "Logo URL" })).toHaveValue("/new-logo.png");
  const saveIdentity = within(identityPanel).getByRole("button", { name: "Save site identity" });
  await waitFor(() => expect(saveIdentity).toBeEnabled());
  fireEvent.click(saveIdentity);
  await waitFor(() => expect(update).toHaveBeenNthCalledWith(2, expect.objectContaining({
    scope: SiteSettingsUpdateScope.IDENTITY, name: "Draft site", logo: "/new-logo.png", registerDefaultRole: "",
  }), expect.anything()));
});

it("allows keyboard navigation through read-only site settings", async () => {
  const SiteSettingsPage = SiteSettingsRoute.options.component!;
  const { transport } = siteTransport(false);
  renderPage(<PermissionProvider><SiteSettingsPage /></PermissionProvider>, transport);

  const name = await screen.findByRole("textbox", { name: "Site Name" });
  expect(name).toHaveAttribute("readonly");
  expect(screen.queryByRole("button", { name: "Upload logo" })).not.toBeInTheDocument();
  pressTabKey(screen.getByRole("tab", { name: "Site identity" }), "ArrowRight");
  const panel = await screen.findByRole("tabpanel", { name: "Registration" });
  expect(within(panel).getByRole("switch", { name: "Public registration" })).toBeDisabled();
  expect(within(panel).getByRole("combobox")).toBeDisabled();
  expect(within(panel).queryByRole("button", { name: "Save registration settings" })).not.toBeInTheDocument();
});
