import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";

import { AuthService } from "@/gen/zerx/v1/auth_pb";
import { MenuService } from "@/gen/zerx/v1/menu_pb";
import { setTokens } from "@/lib/auth";
import { I18nProvider } from "@/lib/i18n";
import { PermissionProvider } from "@/lib/permissions";

import { Route } from "./sessions";

const current = {
  id: "a6e090fd-8a11-4e5b-8086-47248ec45f4a",
  userId: 12n,
  ip: "192.0.2.1",
  userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/136.0.0.0 Safari/537.36 Edg/136.0.0.0",
  createdAt: "2026-09-01T09:11:12Z",
  lastSeenAt: "2026-09-01T12:13:14Z",
};
const other = {
  ...current,
  id: "e92a4b41-9063-40c0-a254-586524429ba2",
  ip: "2001:db8::1",
  userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_2 like Mac OS X) AppleWebKit/605.1.15 FxiOS/135.0 Mobile/15E148 Safari/605.1.15",
};

function renderSessions({
  roles = ["user"],
  list,
  revoke = () => {},
}: {
  roles?: string[];
  list: (userId: bigint) => (typeof current)[];
  revoke?: (id: string) => void | Promise<void>;
}) {
  localStorage.setItem("zerx.locale", "en");
  setTokens("test-access", "test-refresh", current.id);
  const transport = createRouterTransport((router) => {
    router.service(AuthService, {
      me: () => ({ user: { id: current.userId, roles } }),
      listSessions: ({ userId }) => ({ sessions: list(userId) }),
      revokeSession: async ({ id }) => {
        await revoke(id);
        return {};
      },
    });
    router.service(MenuService, { getUserButtons: () => ({ codes: [] }) });
  });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const SessionsPage = Route.options.component!;
  return render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <I18nProvider><PermissionProvider><SessionsPage /></PermissionProvider></I18nProvider>
      </QueryClientProvider>
    </TransportProvider>,
  );
}

it("filters as admin without losing uint64 precision and resets to the caller", async () => {
  const requested: bigint[] = [];
  const max = 18446744073709551615n;
  renderSessions({
    roles: ["user", "admin"],
    list: (id) => {
      requested.push(id);
      return id === 0n ? [current] : id === max ? [{ ...other, userId: id }] : [];
    },
  });
  await screen.findByText(current.ip);
  expect(screen.getByText("My sessions")).toBeVisible();
  const filter = within(await screen.findByRole("search", { name: "Filter sessions" }));
  const id = filter.getByRole("textbox", { name: "User ID" }) as HTMLInputElement;
  const apply = filter.getByRole("button", { name: "Apply" });
  expect(id).toHaveAccessibleDescription("Leave blank or enter 0 to show your sessions.");

  fireEvent.change(id, { target: { value: " 0018446744073709551615 " } });
  // jsdom does not perform implicit keyboard submission. Submit through the form.
  fireEvent.submit(id.form!);
  expect(await screen.findByText(other.ip)).toBeVisible();
  expect(screen.getByText(`Sessions for user ${max}`)).toBeVisible();

  for (const value of ["0x10", "1e3", "+12", "-1", "12.5", "18446744073709551616"]) {
    fireEvent.change(id, { target: { value } });
    fireEvent.click(apply);
    expect(id).toHaveFocus();
    expect(id).toBeInvalid();
    expect(id).toHaveAccessibleDescription(/using digits only/);
    expect(screen.getByText(other.ip)).toBeVisible();
  }
  expect(requested).toEqual([0n, max]);

  const clear = filter.getByRole("button", { name: "Clear input" });
  expect(id.parentElement).toContainElement(clear);
  expect(filter.queryByRole("button", { name: "Reset filters" })).not.toBeInTheDocument();
  fireEvent.click(clear);
  expect(id).toHaveValue("");
  expect(id).toBeValid();
  expect(screen.getByText("My sessions")).toBeVisible();
  expect(await screen.findByText(current.ip)).toBeVisible();
  await waitFor(() => expect(requested).toEqual([0n, max, 0n]));

  fireEvent.change(id, { target: { value: String(max) } });
  fireEvent.click(apply);
  await screen.findByText(other.ip);
  fireEvent.change(id, { target: { value: "" } });
  expect(screen.getByText(`Sessions for user ${max}`)).toBeVisible();
  fireEvent.click(filter.getByRole("button", { name: "Clear input" }));
  expect(id).toHaveValue("");
  expect(await screen.findByText(current.ip)).toBeVisible();
  expect(screen.getByText("My sessions")).toBeVisible();

  fireEvent.change(id, { target: { value: String(max) } });
  fireEvent.click(apply);
  await screen.findByText(other.ip);
  fireEvent.change(id, { target: { value: "0" } });
  fireEvent.click(apply);
  expect(await screen.findByText(current.ip)).toBeVisible();
  expect(screen.getByText("My sessions")).toBeVisible();
});

it("keeps non-admins in their own scope and shows device summaries plus full session details", async () => {
  const agents = [
    ["Mozilla/5.0 (Linux; Android 14; Pixel 6) AppleWebKit/537.36 Chrome/136.0.0.0 Mobile Safari/537.36", "Chrome · Android"],
    ["Mozilla/5.0 (Linux; Android 14; Pixel 6; wv) AppleWebKit/537.36 Version/4.0 Chrome/136.0.0.0 Mobile Safari/537.36", "Android WebView · Android"],
    ["Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.2 Safari/605.1.15", "Safari · macOS"],
    ["Mozilla/5.0 (iPad; CPU OS 18_2 like Mac OS X) AppleWebKit/605.1.15 CriOS/136.0.0.0 Mobile/15E148 Safari/604.1", "Chrome · iOS"],
    ["Mozilla/5.0 (X11; CrOS x86_64 16033.61.0) AppleWebKit/537.36 Chromium/136.0.0.0 Safari/537.36", "Chromium · ChromeOS"],
    ["Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/136.0.0.0 Safari/537.36 OPR/120.0.0.0", "Opera · Linux"],
    ["Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 SamsungBrowser/28.0 Chrome/136.0.0.0 Mobile Safari/537.36", "Samsung Internet · Android"],
    ["Mozilla/5.0 (iPhone) AppleWebKit/605.1.15 Mobile/15E148", "Unknown browser · iOS"],
    ["Mozilla/5.0 (Linux; Android 4.0.3) AppleWebKit/534.30 Version/4.0 Mobile Safari/534.30", "Unknown browser · Android"],
    ["A custom HTTP client", "Unknown device"],
    ["", "Device not reported"],
  ] as const;
  const requested: bigint[] = [];
  renderSessions({ list: (id) => {
    requested.push(id);
    return [current, other, ...agents.map(([userAgent], index) => ({
      ...other, id: `session-${index}`, ip: `192.0.2.${index + 2}`, userAgent,
    }))];
  } });

  const currentDevice = await screen.findByText("Edge · Windows");
  expect(currentDevice.closest("td")).toContainElement(screen.getByText("Current session"));
  expect(screen.getByRole("cell", { name: "Firefox · iOS" })).toBeVisible();
  for (const [, label] of agents) expect(screen.getByRole("cell", { name: label })).toBeVisible();
  expect(screen.queryByText(current.userAgent)).not.toBeInTheDocument();

  const details = screen.getByRole("button", { name: /^Details for Edge · Windows/ });
  fireEvent.click(details);
  const dialog = within(await screen.findByRole("dialog", { name: "Session details" }));
  for (const value of [current.id, current.ip, current.userAgent, current.createdAt, current.lastSeenAt]) {
    expect(dialog.getByText(value)).toBeVisible();
  }
  fireEvent.click(dialog.getByRole("button", { name: "Close" }));
  await waitFor(() => expect(details).toHaveFocus());
  expect(screen.queryByRole("textbox", { name: "User ID" })).not.toBeInTheDocument();
  expect(screen.getByText("My sessions")).toBeVisible();
  expect(requested).toEqual([0n]);
});

it("cancels without a write and retries a failed revoke against the exact current session", async () => {
  let sessions = [current, other];
  const revoked: string[] = [];
  renderSessions({
    list: () => sessions,
    revoke: (id) => {
      revoked.push(id);
      if (revoked.length === 1) throw new ConnectError("Temporarily unavailable", Code.Unavailable);
      sessions = sessions.filter((session) => session.id !== id);
    },
  });

  const otherTrigger = await screen.findByRole("button", { name: /^Revoke for Firefox · iOS/ });
  fireEvent.click(otherTrigger);
  const otherDialog = await screen.findByRole("dialog", { name: "Revoke session on Firefox · iOS?" });
  expect(within(otherDialog).getByText(other.id)).toBeVisible();
  const cancel = within(otherDialog).getByRole("button", { name: "Cancel" });
  expect(cancel).toHaveFocus();
  fireEvent.click(cancel);
  await waitFor(() => expect(otherTrigger).toHaveFocus());
  expect(revoked).toEqual([]);

  fireEvent.click(screen.getByRole("button", { name: /^Revoke for Edge · Windows/ }));
  const currentDialog = await screen.findByRole("dialog", { name: "Revoke session on Edge · Windows?" });
  expect(currentDialog).toHaveAccessibleDescription(/current session.*sign in again.*access expires/i);
  const confirmation = within(currentDialog);
  expect(confirmation.getByText(current.id)).toBeVisible();
  fireEvent.click(confirmation.getByRole("button", { name: "Revoke session" }));
  expect(await confirmation.findByRole("alert")).toHaveTextContent("Couldn’t revoke this session. Try again.");
  expect(revoked).toEqual([current.id]);
  fireEvent.click(confirmation.getByRole("button", { name: "Revoke session" }));
  await waitFor(() => {
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByRole("cell", { name: /Edge · Windows/ })).not.toBeInTheDocument();
  });
  expect(screen.getByRole("cell", { name: "Firefox · iOS" })).toBeVisible();
  expect(revoked).toEqual([current.id, current.id]);
});

it("distinguishes a list failure from an empty result and retries the request", async () => {
  let failed = false;
  renderSessions({ list: () => {
    if (!failed) {
      failed = true;
      throw new ConnectError("Temporarily unavailable", Code.Unavailable);
    }
    return [];
  } });
  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn’t load sessions.");
  expect(screen.queryByText("No active sessions.")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByText("No active sessions.")).toBeVisible();
});
