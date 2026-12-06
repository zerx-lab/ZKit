import { once } from "node:events";

import { Code, ConnectError, createRouterTransport, type ConnectRouter } from "@connectrpc/connect";
import { createConnectQueryKey, TransportProvider } from "@connectrpc/connect-query";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";

import { ApiService } from "@/gen/zerx/v1/api_pb";
import { AuthService } from "@/gen/zerx/v1/auth_pb";
import { DictService } from "@/gen/zerx/v1/dict_pb";
import { FileService } from "@/gen/zerx/v1/file_pb";
import { MenuService } from "@/gen/zerx/v1/menu_pb";
import { getRolePermissions } from "@/gen/zerx/v1/role-RoleService_connectquery";
import { RoleService, type SetRolePermissionsRequest } from "@/gen/zerx/v1/role_pb";
import { UserService } from "@/gen/zerx/v1/user_pb";
import { I18nProvider } from "@/lib/i18n";
import { PermissionProvider } from "@/lib/permissions";

import { Route as ApisRoute } from "./apis";
import { Route as DictsRoute } from "./dicts";
import { Route as FilesRoute } from "./files";
import { Route as RolesRoute } from "./roles";
import { Route as UsersRoute } from "./users";

function renderAdminPage(page: ReactNode, register: (router: ConnectRouter) => void) {
  localStorage.setItem("zerx.locale", "en");
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 30_000 } } });
  const transport = createRouterTransport((router) => {
    router.rpc(AuthService.method.me, () => ({ user: { id: 1n, roles: ["admin"] } }));
    router.rpc(MenuService.method.getUserButtons, () => ({ codes: [] }));
    register(router);
  });
  render(
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <I18nProvider><PermissionProvider>{page}</PermissionProvider></I18nProvider>
      </QueryClientProvider>
    </TransportProvider>,
  );
  return queryClient;
}

const ApisPage = ApisRoute.options.component!;
const FilesPage = FilesRoute.options.component!;
const RolesPage = RolesRoute.options.component!;
const DictsPage = DictsRoute.options.component!;
const UsersPage = UsersRoute.options.component!;
const role = { id: 2n, code: "editor", name: "Editor" };
const menuCatalog = {
  menus: [
    { id: 10n, title: "Reports", buttons: [{ id: 30n, code: "report:edit", name: "Edit report" }] },
    { id: 20n, title: "Billing" },
  ],
};
const apiCatalog = {
  apis: [{ id: 1n, procedure: "/reports/List", method: "List", description: "List reports", group: "Reports" }],
};
const grants = { menuIds: [10n], buttonIds: [30n], procedures: ["/reports/List"] };

async function openPermissions() {
  fireEvent.click(await screen.findByRole("button", { name: "Assign permissions" }));
  return within(await screen.findByRole("dialog", { name: "Assign permissions" }));
}

it.each(["permissions", "menus", "apis"] as const)("blocks permission writes while %s load or fail, then retries", async (source) => {
  const initialLoad = new EventTarget();
  const attempts = { permissions: 0, menus: 0, apis: 0 };
  const load = async <T,>(key: typeof source, data: T) => {
    attempts[key] += 1;
    if (key === source && attempts[key] === 1) {
      await once(initialLoad, "finish");
      throw new ConnectError("Unavailable", Code.Unavailable);
    }
    return data;
  };
  const loadedGrants = source === "permissions" ? { menuIds: [], buttonIds: [], procedures: [] } : grants;
  const savePermissions = vi.fn<(request: SetRolePermissionsRequest) => Record<string, never>>().mockReturnValue({});
  renderAdminPage(<RolesPage />, (router) => {
    router.service(RoleService, {
      listRoles: () => ({ roles: [role] }),
      getRolePermissions: () => load("permissions", loadedGrants),
      setRolePermissions: savePermissions,
    });
    router.rpc(MenuService.method.listMenus, () => load("menus", menuCatalog));
    router.rpc(ApiService.method.listApis, () => load("apis", apiCatalog));
  });

  const dialog = await openPermissions();
  const save = dialog.getByRole("button", { name: "Save permissions" });
  await waitFor(() => expect(attempts).toEqual({ permissions: 1, menus: 1, apis: 1 }));
  expect(dialog.getByText("Loading…")).toBeVisible();
  expect(save).toBeDisabled();
  fireEvent.click(save);
  expect(savePermissions).not.toHaveBeenCalled();

  initialLoad.dispatchEvent(new Event("finish"));
  expect(await dialog.findByRole("alert")).toHaveTextContent(/couldn’t load role permissions/i);
  expect(save).toBeDisabled();
  fireEvent.click(save);
  expect(savePermissions).not.toHaveBeenCalled();

  fireEvent.click(dialog.getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(save).toBeEnabled());
  expect(dialog.getByRole("checkbox", { name: "Reports" })).toHaveAttribute(
    "aria-checked", String(loadedGrants.menuIds.includes(10n)),
  );
  fireEvent.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(savePermissions.mock.calls.map(([request]) => request)).toEqual([
    expect.objectContaining({ roleCode: role.code, ...loadedGrants }),
  ]);
});

it("preserves permission edits through a failed refresh and write, then reopens with saved grants", async () => {
  let available = true;
  const failedRefresh = new EventTarget();
  const finishRefresh = once(failedRefresh, "finish");
  const failedWrite = new EventTarget();
  const finishWrite = once(failedWrite, "finish");
  let rejectWrite = true;
  let savedGrants = grants;
  const savePermissions = vi.fn(async ({ menuIds, buttonIds, procedures }: SetRolePermissionsRequest) => {
    if (rejectWrite) {
      rejectWrite = false;
      await finishWrite;
      throw new ConnectError("Try again", Code.Unavailable);
    }
    savedGrants = { menuIds, buttonIds, procedures };
    return {};
  });
  const queryClient = renderAdminPage(<RolesPage />, (router) => {
    router.service(RoleService, {
      listRoles: () => ({ roles: [role] }),
      getRolePermissions: async () => {
        if (!available) {
          await finishRefresh;
          throw new ConnectError("Unavailable", Code.Unavailable);
        }
        return savedGrants;
      },
      setRolePermissions: savePermissions,
    });
    router.rpc(MenuService.method.listMenus, () => menuCatalog);
    router.rpc(ApiService.method.listApis, () => apiCatalog);
  });

  const dialog = await openPermissions();
  const save = dialog.getByRole("button", { name: "Save permissions" });
  await waitFor(() => expect(save).toBeEnabled());
  fireEvent.click(dialog.getByRole("checkbox", { name: "Reports" }));
  expect(dialog.getByRole("checkbox", { name: "Reports" })).not.toBeChecked();
  available = false;
  act(() => {
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({ schema: getRolePermissions, cardinality: "finite" }),
    });
  });
  await waitFor(() => expect(save).toBeDisabled());
  expect(dialog.getByText("Loading…")).toBeVisible();
  fireEvent.click(save);
  expect(savePermissions).not.toHaveBeenCalled();
  failedRefresh.dispatchEvent(new Event("finish"));
  expect(await dialog.findByRole("alert")).toBeVisible();
  expect(save).toBeDisabled();
  expect(dialog.getByRole("checkbox", { name: "Reports" })).toBeDisabled();

  available = true;
  savedGrants = { ...grants, menuIds: [10n, 20n] };
  fireEvent.click(dialog.getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(save).toBeEnabled());
  expect(dialog.getByRole("checkbox", { name: "Reports" })).not.toBeChecked();
  expect(dialog.getByRole("checkbox", { name: "Billing" })).toBeChecked();

  fireEvent.click(save);
  await waitFor(() => expect(save).toBeDisabled());
  const cancel = dialog.getByRole("button", { name: "Cancel" });
  expect(cancel).toBeDisabled();
  fireEvent.keyDown(cancel, { key: "Escape" });
  expect(screen.getByRole("dialog", { name: "Assign permissions" })).toBeVisible();
  failedWrite.dispatchEvent(new Event("finish"));
  await waitFor(() => expect(save).toBeEnabled());
  expect(dialog.getByRole("checkbox", { name: "Reports" })).not.toBeChecked();
  fireEvent.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(savePermissions.mock.calls.map(([request]) => request.menuIds)).toEqual([[20n], [20n]]);

  const reopened = await openPermissions();
  expect(reopened.getByRole("checkbox", { name: "Reports" })).not.toBeChecked();
  expect(reopened.getByRole("checkbox", { name: "Billing" })).toBeChecked();
});

async function openRowDelete(buttonOrCell: HTMLElement) {
  const row = buttonOrCell.closest("tr")!;
  fireEvent.click(within(row).getByRole("button", { name: "Delete" }));
  const dialog = within(await screen.findByRole("dialog", { name: /^Delete/ }));
  fireEvent.click(dialog.getByRole("button", { name: "Delete" }));
}

it("clears deleted dictionary details before the list refresh and preserves an unrelated selection", async () => {
  let dicts = [
    { id: 11n, type: "color", name: "Colors" },
    { id: 12n, type: "size", name: "Sizes" },
  ];
  const refreshList = new EventTarget();
  const finishRefresh = once(refreshList, "finish");
  renderAdminPage(<DictsPage />, (router) => {
    router.service(DictService, {
      listDicts: async () => {
        if (dicts.length === 0) await finishRefresh;
        return { dicts, total: BigInt(dicts.length) };
      },
      listDictItems: ({ dictId }) => ({ items: dictId === 11n ? [{ id: 1n, label: "Red", value: "red" }] : [] }),
      deleteDict: ({ id }) => {
        dicts = dicts.filter((dict) => dict.id !== id);
        return {};
      },
    });
  });

  fireEvent.click(await screen.findByRole("button", { name: "color" }));
  expect(await screen.findByRole("cell", { name: "Red" })).toBeVisible();
  await openRowDelete(screen.getByRole("button", { name: "size" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(screen.getByRole("button", { name: "color" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByRole("cell", { name: "Red" })).toBeVisible();

  await openRowDelete(screen.getByRole("button", { name: "color" }));
  try {
    await waitFor(() => {
      expect(screen.getByText("Select a dictionary to view its items.")).toBeVisible();
      expect(screen.queryByRole("button", { name: "Add item" })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "color" })).not.toBeInTheDocument();
      expect(screen.queryByRole("cell", { name: "Red" })).not.toBeInTheDocument();
    });
  } finally {
    refreshList.dispatchEvent(new Event("finish"));
  }
});

it("manages dictionary 101 on page two and returns to page one when that page disappears", async () => {
  let dicts = Array.from({ length: 101 }, (_, index) => ({
    id: BigInt(index + 1), type: `type-${index + 1}`, name: `Dictionary ${index + 1}`,
  }));
  renderAdminPage(<DictsPage />, (router) => {
    router.service(DictService, {
      listDicts: ({ page }) => {
        const size = page?.pageSize ?? 20;
        const start = ((page?.page ?? 1) - 1) * size;
        return { dicts: dicts.slice(start, start + size), total: BigInt(dicts.length) };
      },
      listDictItems: ({ dictId }) => ({ items: [{ id: dictId, label: `Item ${dictId}`, value: String(dictId) }] }),
      deleteDict: ({ id }) => {
        dicts = dicts.filter((dict) => dict.id !== id);
        return {};
      },
    });
  });

  fireEvent.click(await screen.findByRole("button", { name: "type-1" }));
  expect(await screen.findByRole("cell", { name: "Item 1" })).toBeVisible();
  expect(screen.queryByRole("button", { name: "type-101" })).not.toBeInTheDocument();
  const pagination = within(screen.getByRole("navigation", { name: "pagination" }));
  fireEvent.click(pagination.getByRole("button", { name: "2" }));
  const lastDict = await screen.findByRole("button", { name: "type-101" });
  expect(pagination.getByRole("button", { name: "2" })).toHaveAttribute("aria-current", "page");
  expect(screen.queryByRole("cell", { name: "Item 1" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Add item" })).not.toBeInTheDocument();
  fireEvent.click(lastDict);
  expect(lastDict).toHaveAttribute("aria-pressed", "true");
  expect(await screen.findByRole("cell", { name: "Item 101" })).toBeVisible();

  await openRowDelete(lastDict);
  expect(await screen.findByRole("button", { name: "type-100" })).toBeVisible();
  expect(await screen.findByText("100 total")).toBeVisible();
  expect(pagination.getByRole("button", { name: "1" })).toHaveAttribute("aria-current", "page");
  expect(pagination.getByRole("button", { name: "Next" })).toBeDisabled();
  expect(screen.queryByRole("button", { name: "Add item" })).not.toBeInTheDocument();
  expect(screen.queryByRole("cell", { name: "Item 101" })).not.toBeInTheDocument();
});

it("distinguishes a failed users page from an empty result and retries the same page", async () => {
  let secondPageAttempts = 0;
  renderAdminPage(<UsersPage />, (router) => {
    router.rpc(UserService.method.listUsers, ({ keyword, page }) => {
      if (keyword === "No match") return { users: [], total: 0n };
      if (page?.page === 2 && ++secondPageAttempts === 1) {
        throw new ConnectError("Unavailable", Code.Unavailable);
      }
      const id = page?.page === 2 ? 11 : 1;
      return { users: [{ id: BigInt(id), email: `user${id}@example.test` }], total: 11n };
    });
    router.rpc(RoleService.method.listRoles, () => ({ roles: [] }));
  });

  await screen.findByRole("cell", { name: "user1@example.test" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "pagination" })).getByRole("button", { name: "2" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn’t load users.");
  expect(screen.queryByText("No users found.")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("cell", { name: "user11@example.test" })).toBeVisible();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();

  fireEvent.change(screen.getByRole("textbox", { name: "Search by name…" }), { target: { value: "No match" } });
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
  expect(await screen.findByText("No users found.")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
});

it.each([
  { name: "a pending draft", draft: "unsubmitted" },
  { name: "an empty draft", draft: "" },
])("clears the applied users search with $name and returns to page one", async ({ draft }) => {
  const users = [
    { id: 100n, name: "Outside team", email: "outside@example.test" },
    ...Array.from({ length: 11 }, (_, index) => ({
      id: BigInt(index + 1), name: `Team member ${index + 1}`, email: `member${index + 1}@example.test`,
    })),
  ];
  renderAdminPage(<UsersPage />, (router) => {
    router.rpc(UserService.method.listUsers, ({ keyword, page }) => {
      const matching = users.filter((user) => user.name.includes(keyword));
      const pageSize = page?.pageSize ?? 10;
      const start = ((page?.page ?? 1) - 1) * pageSize;
      return { total: BigInt(matching.length), users: matching.slice(start, start + pageSize) };
    });
    router.rpc(RoleService.method.listRoles, () => ({ roles: [] }));
  });

  await screen.findByRole("cell", { name: "outside@example.test" });
  const search = screen.getByRole("textbox", { name: "Search by name…" });
  fireEvent.change(search, { target: { value: "Team member" } });
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
  await screen.findByText("11 total");

  const pagination = within(screen.getByRole("navigation", { name: "pagination" }));
  fireEvent.click(pagination.getByRole("button", { name: "2" }));
  const secondPageUser = await screen.findByRole("cell", { name: "member11@example.test" });
  fireEvent.change(search, { target: { value: draft } });
  expect(secondPageUser).toBeVisible();
  expect(pagination.getByRole("button", { name: "2" })).toHaveAttribute("aria-current", "page");

  const clear = screen.getByRole("button", { name: "Clear input" });
  expect(search.parentElement).toContainElement(clear);
  expect(screen.queryByRole("button", { name: "Reset filters" })).not.toBeInTheDocument();
  fireEvent.click(clear);

  expect(search).toHaveValue("");
  expect(await screen.findByRole("cell", { name: "outside@example.test" })).toBeVisible();
  expect(pagination.getByRole("button", { name: "1" })).toHaveAttribute("aria-current", "page");
  expect(clear).not.toBeInTheDocument();
});

it("clears the applied files search with an empty draft", async () => {
  renderAdminPage(<FilesPage />, (router) => {
    router.rpc(FileService.method.listFiles, ({ keyword }) => {
      const files = [
        { id: 1n, name: "report.pdf" },
        { id: 2n, name: "photo.jpg" },
      ].filter((file) => file.name.includes(keyword));
      return { files, total: BigInt(files.length) };
    });
  });

  const search = screen.getByRole("textbox", { name: "Search by name…" });
  await screen.findByRole("cell", { name: "photo.jpg" });
  fireEvent.change(search, { target: { value: "report" } });
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
  await waitFor(() => expect(screen.queryByRole("cell", { name: "photo.jpg" })).not.toBeInTheDocument());
  expect(await screen.findByRole("cell", { name: "report.pdf" })).toBeVisible();
  fireEvent.change(search, { target: { value: "" } });
  expect(screen.queryByRole("cell", { name: "photo.jpg" })).not.toBeInTheDocument();

  const clear = screen.getByRole("button", { name: "Clear input" });
  expect(search.parentElement).toContainElement(clear);
  expect(screen.queryByRole("button", { name: "Reset filters" })).not.toBeInTheDocument();
  fireEvent.click(clear);

  expect(await screen.findByRole("cell", { name: "photo.jpg" })).toBeVisible();
  expect(clear).not.toBeInTheDocument();
});

it.each(["", "reports"])("resets the API group and keyword (%j) from the search field", async (keyword) => {
  renderAdminPage(<ApisPage />, (router) => {
    router.rpc(ApiService.method.listApis, () => ({
      apis: [...apiCatalog.apis, { id: 2n, procedure: "/users/List", method: "List", group: "Users" }],
    }));
  });

  const search = screen.getByRole("textbox", { name: "Search procedure / method / description" });
  const group = screen.getByRole("combobox", { name: "Group" });
  await screen.findByRole("cell", { name: "/users/List" });
  fireEvent.keyDown(group, { key: "r" });
  expect(group).toHaveTextContent("Reports");
  expect(screen.queryByRole("cell", { name: "/users/List" })).not.toBeInTheDocument();
  fireEvent.change(search, { target: { value: keyword } });

  const clear = screen.getByRole("button", { name: "Reset filters" });
  expect(search.parentElement).toContainElement(clear);
  expect(screen.queryByRole("button", { name: "Clear input" })).not.toBeInTheDocument();
  fireEvent.click(clear);

  expect(search).toHaveValue("");
  expect(group).toHaveTextContent("All groups");
  expect(screen.getByRole("cell", { name: "/users/List" })).toBeVisible();
  expect(clear).not.toBeInTheDocument();
});

it("moves to the last valid filtered user page only when deletion invalidates the current page", async () => {
  let users = [
    { id: 100n, name: "Outside team", email: "outside@example.test" },
    ...Array.from({ length: 21 }, (_, index) => ({
      id: BigInt(index + 1), name: `Team member ${index + 1}`, email: `member${index + 1}@example.test`,
    })),
  ];
  renderAdminPage(<UsersPage />, (router) => {
    router.service(UserService, {
      listUsers: ({ keyword, page }) => {
        const matching = users.filter((user) => user.name.includes(keyword));
        const pageSize = page?.pageSize ?? 10;
        const start = ((page?.page ?? 1) - 1) * pageSize;
        return { total: BigInt(matching.length), users: matching.slice(start, start + pageSize) };
      },
      deleteUser: ({ id }) => {
        users = users.filter((user) => user.id !== id);
        return {};
      },
    });
    router.rpc(RoleService.method.listRoles, () => ({ roles: [] }));
  });

  await screen.findByRole("cell", { name: "outside@example.test" });
  fireEvent.change(screen.getByRole("textbox", { name: "Search by name…" }), { target: { value: "Team member" } });
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
  await screen.findByText("21 total");
  const pagination = within(screen.getByRole("navigation", { name: "pagination" }));
  fireEvent.click(pagination.getByRole("button", { name: "3" }));
  await openRowDelete(await screen.findByRole("cell", { name: "member21@example.test" }));

  expect(await screen.findByRole("cell", { name: "member11@example.test" })).toBeVisible();
  expect(pagination.getByRole("button", { name: "2" })).toHaveAttribute("aria-current", "page");
  expect(pagination.getByRole("button", { name: "Next" })).toBeDisabled();
  expect(screen.getByText("20 total")).toBeVisible();

  await openRowDelete(screen.getByRole("cell", { name: "member20@example.test" }));
  expect(await screen.findByText("19 total")).toBeVisible();
  expect(screen.getByRole("cell", { name: "member11@example.test" })).toBeVisible();
  expect(pagination.getByRole("button", { name: "2" })).toHaveAttribute("aria-current", "page");
});
