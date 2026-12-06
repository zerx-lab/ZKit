import { Code, ConnectError, createRouterTransport, type Transport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";

import { AuthService } from "@/gen/zerx/v1/auth_pb";
import { SiteSettingsService } from "@/gen/zerx/v1/site_pb";
import { getAccessToken } from "@/lib/auth";
import { I18nProvider } from "@/lib/i18n";

import { Route as ProfileRoute } from "./_authed/profile";
import { Route as LoginRoute } from "./login";

vi.mock("@/components/theme-toggle", () => ({ ThemeToggle: () => null }));

function renderPage(page: ReactNode, transport: Transport) {
  localStorage.setItem("zerx.locale", "en");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={client}>
        <I18nProvider>{page}</I18nProvider>
      </QueryClientProvider>
    </TransportProvider>,
  );
  return client;
}

it("uses a fresh captcha for the authenticator step and after a rejected code", async () => {
  const transport = createRouterTransport((router) => {
    let challenge = 0;
    let consumed = 0;
    router.service(AuthService, {
      getCaptcha: () => {
        challenge += 1;
        return { captchaId: String(challenge), imageBase64: "data:image/png;base64,AA==" };
      },
      login: ({ email, password, captchaId, captchaCode, totpCode }) => {
        if (email !== "person@example.com" || password !== "password12") {
          throw new ConnectError("Incorrect credentials", Code.Unauthenticated);
        }
        if (captchaId !== String(challenge) || captchaCode !== String(challenge).repeat(5) || challenge <= consumed) {
          throw new ConnectError("Captcha required", Code.InvalidArgument);
        }
        consumed = challenge;
        if (totpCode === "") return { totpRequired: true };
        if (totpCode !== "abcdef123456") throw new ConnectError("Incorrect code", Code.Unauthenticated);
        return { accessToken: "signed-in", refreshToken: "refresh", sessionId: "session" };
      },
    });
    router.service(SiteSettingsService, { getSiteSettings: () => ({ registerOpen: false }) });
  });
  const root = createRootRoute();
  const login = createRoute({ getParentRoute: () => root, path: "/login", component: LoginRoute.options.component });
  const dashboard = createRoute({ getParentRoute: () => root, path: "/dashboard", component: () => <h1>Dashboard</h1> });
  const forgot = createRoute({ getParentRoute: () => root, path: "/forgot-password", component: () => null });
  const router = createRouter({ routeTree: root.addChildren([login, dashboard, forgot]), history: createMemoryHistory({ initialEntries: ["/login"] }) });
  renderPage(<RouterProvider router={router} />, transport);
  const submit = () => fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
  const captcha = async (value: string) => {
    const input = await screen.findByLabelText("Captcha");
    await waitFor(() => {
      expect(input).toBeEnabled();
      expect(input).toHaveValue("");
    });
    fireEvent.change(input, { target: { value } });
  };

  fireEvent.change(await screen.findByLabelText("Email"), { target: { value: "person@example.com" } });
  fireEvent.change(screen.getByLabelText("Password"), { target: { value: "password12" } });
  submit();
  await captcha("11111");
  submit();

  const totp = await screen.findByLabelText("Authenticator code");
  expect(totp).toHaveFocus();
  expect(getAccessToken()).toBeNull();
  await captcha("22222");
  fireEvent.change(totp, { target: { value: "000000" } });
  submit();

  await captcha("33333");
  fireEvent.change(totp, { target: { value: "abcdef123456" } });
  submit();
  expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
  expect(getAccessToken()).toBe("signed-in");
});

it("keeps recovery codes visible after profile refresh until confirmation", async () => {
  const ProfilePage = ProfileRoute.options.component!;
  let enabled = false;
  const transport = createRouterTransport((router) => {
    router.service(AuthService, {
      me: () => ({ user: { nickname: "Example", totpEnabled: enabled } }),
      setupTotp: () => ({ secret: "EXAMPLE" }),
      activateTotp: () => {
        enabled = true;
        return { recoveryCodes: ["abcdef123456", "789abcdef012"] };
      },
    });
  });
  const client = renderPage(<ProfilePage />, transport);
  const information = await screen.findByRole("tab", { name: "Personal information" });
  act(() => information.focus());
  fireEvent.keyDown(information, { key: "End" });
  fireEvent.click(await screen.findByRole("button", { name: "Enable 2FA" }));
  const code = await screen.findByLabelText("Enter the 6-digit code to verify and activate.");
  fireEvent.change(code, { target: { value: "123456" } });
  fireEvent.click(screen.getByRole("button", { name: "Activate" }));

  expect(await screen.findByText("abcdef123456")).toBeVisible();
  await act(() => client.invalidateQueries());
  expect(screen.getByText("789abcdef012")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Disable 2FA" })).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
  expect(screen.queryByText("abcdef123456")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Disable 2FA" })).toBeVisible();
});
