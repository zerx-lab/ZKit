import { createRouterTransport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ComponentType } from "react";
import { expect, it, vi } from "vitest";

import { AuthService } from "@/gen/zerx/v1/auth_pb";
import {
  LogService,
  LogType,
  type CleanLogsRequest,
  type ListErrorLogsRequest,
  type ListLoginLogsRequest,
  type ListOperationLogsRequest,
} from "@/gen/zerx/v1/log_pb";
import { MenuService } from "@/gen/zerx/v1/menu_pb";
import { I18nProvider } from "@/lib/i18n";
import { PermissionProvider } from "@/lib/permissions";

import { Route as ErrorLogs } from "./error-logs";
import { Route as LoginLogs } from "./login-logs";
import { Route as OperationLogs } from "./operation-logs";

type ListRequest = ListErrorLogsRequest | ListLoginLogsRequest | ListOperationLogsRequest;

function renderLogs(Page: ComponentType) {
  localStorage.setItem("zerx.locale", "en");
  const list = vi.fn<(request: ListRequest) => { total: bigint }>().mockReturnValue({ total: 90n });
  const clean = vi.fn<(request: CleanLogsRequest) => { removed: bigint }>().mockReturnValue({ removed: 3n });
  const transport = createRouterTransport((router) => {
    router.rpc(AuthService.method.me, () => ({ user: { id: 1n, roles: ["admin"] } }));
    router.rpc(MenuService.method.getUserButtons, () => ({ codes: [] }));
    router.service(LogService, {
      listErrorLogs: (request) => list(request),
      listLoginLogs: (request) => list(request),
      listOperationLogs: (request) => list(request),
      cleanLogs: (request) => clean(request),
    });
  });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <I18nProvider><PermissionProvider><Page /></PermissionProvider></I18nProvider>
      </QueryClientProvider>
    </TransportProvider>,
  );
  return { list, clean };
}

const routes = [
  { name: "error logs", Page: ErrorLogs.options.component!, submitted: true, type: LogType.OPERATION },
  { name: "login logs", Page: LoginLogs.options.component!, submitted: true, type: LogType.LOGIN },
  { name: "operation logs", Page: OperationLogs.options.component!, submitted: false, type: LogType.OPERATION },
];

it.each(routes)("resets $name filters and returns to page one at the chosen page size", async ({ Page, type, submitted }) => {
  const { list } = renderLogs(Page);
  const login = type === LogType.LOGIN;
  const filter = screen.getByRole("combobox", { name: login ? "All" : "All statuses" });
  const query = screen.getByRole("textbox", { name: "Search…" });
  const method = screen.queryByRole("textbox", { name: "e.g. POST" });
  const pageSize = screen.getByRole("combobox", { name: "Page size" });

  fireEvent.change(query, { target: { value: "applied" } });
  if (submitted) {
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    fireEvent.change(query, { target: { value: "unsubmitted" } });
  }
  fireEvent.keyDown(filter, { key: login ? "f" : "p" });
  if (method) fireEvent.change(method, { target: { value: "POST" } });
  fireEvent.click(screen.getByRole("button", { name: "Start date" }));
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Last 7 days" }));
  fireEvent.keyDown(pageSize, { key: "2" });
  expect(pageSize).toHaveTextContent("20 / page");
  await screen.findByText("90 total");
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({
    page: expect.objectContaining({ page: 2, pageSize: 20 }),
    keyword: "applied",
    startAt: expect.stringMatching(/T/),
    endAt: expect.stringMatching(/T/),
    ...(login ? { success: 2 } : { status: "permission_denied", method: "POST" }),
  })));

  const reset = screen.getByRole("button", { name: "Reset filters" });
  expect(query.parentElement).toContainElement(reset);
  fireEvent.click(reset);
  expect(query).toHaveValue("");
  expect(screen.queryByRole("button", { name: "Reset filters" })).not.toBeInTheDocument();
  if (method) expect(method).toHaveValue("");
  expect(filter).toHaveTextContent(login ? "All" : "All statuses");
  expect(screen.getByRole("button", { name: "Start date" })).toBeVisible();
  expect(screen.getByRole("button", { name: "End date" })).toBeVisible();
  await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({
    page: expect.objectContaining({ page: 1, pageSize: 20 }),
    keyword: "",
    startAt: "",
    endAt: "",
    ...(login ? { success: 0 } : { status: "", method: "" }),
  })));
});

it.each(routes)("resets the $name date range when the search field is already empty", async ({ Page }) => {
  const { list } = renderLogs(Page);
  const query = screen.getByRole("textbox", { name: "Search…" });
  expect(screen.queryByRole("button", { name: "Reset filters" })).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole("button", { name: "Start date" }));
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Last 7 days" }));
  await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({
    keyword: "", startAt: expect.stringMatching(/T/), endAt: expect.stringMatching(/T/),
  })));

  expect(query).toHaveValue("");
  fireEvent.click(screen.getByRole("button", { name: "Reset filters" }));
  expect(screen.getByRole("button", { name: "Start date" })).toBeVisible();
  expect(screen.getByRole("button", { name: "End date" })).toBeVisible();
  await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({
    keyword: "", startAt: "", endAt: "",
  })));
});

it.each(routes)("blocks cleanup of $name with invalid retention days", async ({ Page, type }) => {
  const { clean } = renderLogs(Page);
  fireEvent.click(await screen.findByRole("button", { name: "Clean" }));
  const dialog = within(screen.getByRole("dialog", { name: "Clean" }));
  const days = dialog.getByRole("spinbutton", { name: "Days to keep" });
  const confirm = dialog.getByRole("button", { name: "Confirm" });

  fireEvent.click(dialog.getByRole("button", { name: "Clear input" }));
  expect(days).toHaveValue(null);
  expect(confirm).toBeDisabled();
  for (const value of ["0", "1.5", "2147483648"]) {
    fireEvent.change(days, { target: { value } });
    expect(confirm).toBeDisabled();
  }
  expect(clean).not.toHaveBeenCalled();

  fireEvent.change(days, { target: { value: "7" } });
  fireEvent.click(confirm);
  await waitFor(() => expect(clean).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({ type, days: 7 }),
  ));
});
