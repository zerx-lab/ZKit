import { create } from "@bufbuild/protobuf";
import { ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useMutation, useQuery, useTransport } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { PlusIcon, ShieldCheckIcon } from "lucide-react";
import { useMemo, useState } from "react";
import { toast } from "sonner";

import { Can } from "@/components/can";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Callout } from "@/components/callout";
import { ListPanel } from "@/components/list-panel";
import { PageHeader } from "@/components/page-header";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { Api } from "@/gen/zerx/v1/api_pb";
import { listApis } from "@/gen/zerx/v1/api-ApiService_connectquery";
import type { Menu } from "@/gen/zerx/v1/menu_pb";
import { getUserButtons, getUserMenus, listMenus } from "@/gen/zerx/v1/menu-MenuService_connectquery";
import {
  GetRolePermissionsResponseSchema,
  type Role,
  type SetRolePermissionsRequest,
} from "@/gen/zerx/v1/role_pb";
import {
  createRole,
  deleteRole,
  getRolePermissions,
  listRoles,
  setRolePermissions,
  updateRole,
} from "@/gen/zerx/v1/role-RoleService_connectquery";
import { useI18n } from "@/lib/i18n";

export const Route = createFileRoute("/_authed/roles")({ component: RolesPage });

function errMsg(err: unknown, fallback: string) {
  return err instanceof ConnectError ? err.message : fallback;
}

function RolesPage() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const { data, isPending } = useQuery(listRoles);
  const roles = data?.roles ?? [];

  const invalidate = () =>
    qc.invalidateQueries({ queryKey: createConnectQueryKey({ schema: listRoles, cardinality: "finite" }) });

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader
        title={t("rolePage.title")}
        description={t("rolePage.subtitle")}
        actions={
          <Can code="role:create">
            <RoleDialog mode="create" onDone={invalidate} />
          </Can>
        }
      />

      <ListPanel>
        <Table>
          <TableHeader><TableRow>
            <TableHead className="w-1/5">{t("common.code")}</TableHead>
            <TableHead className="w-1/5">{t("common.name")}</TableHead>
            <TableHead>{t("common.description")}</TableHead>
            <TableHead className="w-16 text-end">{t("common.sort")}</TableHead>
            <TableHead className="w-px text-end">{t("common.actions")}</TableHead>
          </TableRow></TableHeader>
          <TableBody>
            {isPending ? (
              <TableRow>
                <TableCell colSpan={5} className="h-24 text-center text-muted-foreground">
                  {t("common.loading")}
                </TableCell>
              </TableRow>
            ) : (
              roles.map((r) => (
                <TableRow key={String(r.id)}>
                  <TableCell className="font-mono text-xs">
                    {r.code}
                    {r.builtin ? (
                      <Badge variant="secondary" className="ml-2">
                        {t("common.builtin")}
                      </Badge>
                    ) : null}
                  </TableCell>
                  <TableCell>{r.name}</TableCell>
                  <TableCell className="min-w-40 whitespace-normal wrap-anywhere text-muted-foreground">{r.description}</TableCell>
                  <TableCell className="text-end tabular-nums">{r.sort}</TableCell>
                  <TableCell className="text-right">
                    <div className="flex justify-end gap-2">
                      <Can code="role:update">
                        <PermissionsDialog role={r} />
                        <RoleDialog mode="edit" role={r} onDone={invalidate} />
                      </Can>
                      {!r.builtin ? (
                        <Can code="role:delete">
                          <DeleteRoleDialog role={r} onDone={invalidate} />
                        </Can>
                      ) : null}
                    </div>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </ListPanel>
    </div>
  );
}

function RoleDialog({ mode, role, onDone }: { mode: "create" | "edit"; role?: Role; onDone: () => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const createMut = useMutation(createRole);
  const updateMut = useMutation(updateRole);

  const [code, setCode] = useState(role?.code ?? "");
  const [name, setName] = useState(role?.name ?? "");
  const [description, setDescription] = useState(role?.description ?? "");
  const [sortDraft, setSortDraft] = useState(String(role?.sort ?? 0));

  const submit = async () => {
    try {
      const sort = Number(sortDraft);
      if (mode === "create") {
        await createMut.mutateAsync({ code, name, description, sort });
        toast.success(t("rolePage.createdToast"));
      } else if (role) {
        await updateMut.mutateAsync({ id: role.id, name, description, sort });
        toast.success(t("rolePage.updatedToast"));
      }
      onDone();
      setOpen(false);
    } catch (err) {
      toast.error(errMsg(err, t("register.failed")));
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        {mode === "create" ? (
          <Button>
            <PlusIcon className="size-4" />
            {t("common.add")}
          </Button>
        ) : (
          <Button variant="ghost" size="sm">
            {t("common.edit")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{mode === "create" ? t("common.add") : t("common.edit")}</DialogTitle>
          <DialogDescription>{t("rolePage.subtitle")}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <Label htmlFor="code">{t("common.code")}</Label>
            <Input id="code" value={code} disabled={mode === "edit"} onChange={(e) => setCode(e.target.value)} placeholder="editor" />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="name">{t("common.name")}</Label>
            <Input id="name" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="desc">{t("common.description")}</Label>
            <Input id="desc" value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="sort">{t("common.sort")}</Label>
            <Input id="sort" type="number" value={sortDraft} onChange={(e) => setSortDraft(e.target.value)} />
          </div>
        </div>
        <DialogFooter>
          <Button onClick={() => void submit()} disabled={createMut.isPending || updateMut.isPending}>
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DeleteRoleDialog({ role, onDone }: { role: Role; onDone: () => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const mut = useMutation(deleteRole);

  const handleDelete = async () => {
    try {
      await mut.mutateAsync({ id: role.id });
      toast.success(t("rolePage.deletedToast"));
      onDone();
      setOpen(false);
    } catch (err) {
      toast.error(errMsg(err, t("register.failed")));
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="danger-ghost" size="sm">
          {t("common.delete")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("common.delete")}</DialogTitle>
          <DialogDescription>{role.name}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            {t("common.cancel")}
          </Button>
          <Button variant="destructive" disabled={mut.isPending} onClick={() => void handleDelete()}>
            {t("common.delete")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

interface FlatMenu {
  menu: Menu;
  depth: number;
  isGroup: boolean;
}

function flattenMenus(menus: Menu[], depth = 0, out: FlatMenu[] = []): FlatMenu[] {
  for (const m of menus) {
    out.push({ menu: m, depth, isGroup: m.children.length > 0 });
    flattenMenus(m.children, depth + 1, out);
  }
  return out;
}

type PermissionGrants = Pick<SetRolePermissionsRequest, "menuIds" | "buttonIds" | "procedures">;

function PermissionsDialog({ role }: { role: Role }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const transport = useTransport();
  const [open, setOpen] = useState(false);
  const setMut = useMutation(setRolePermissions, {
    onSuccess: async (_, { roleCode, menuIds, buttonIds, procedures }) => {
      const queryKey = createConnectQueryKey({
        schema: getRolePermissions,
        input: { roleCode },
        transport,
        cardinality: "finite",
      });
      await qc.cancelQueries({ queryKey, exact: true });
      qc.setQueryData(queryKey, create(GetRolePermissionsResponseSchema, { menuIds, buttonIds, procedures }));
      void qc.invalidateQueries({ queryKey: createConnectQueryKey({ schema: getUserMenus, cardinality: "finite" }) });
      void qc.invalidateQueries({ queryKey: createConnectQueryKey({ schema: getUserButtons, cardinality: "finite" }) });
    },
  });

  const save = async (grants: PermissionGrants) => {
    try {
      await setMut.mutateAsync({ roleCode: role.code, ...grants });
      toast.success(t("rolePage.savedToast"));
      setOpen(false);
    } catch (err) {
      toast.error(errMsg(err, t("rolePage.saveFailed")));
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!setMut.isPending) setOpen(nextOpen);
      }}
    >
      <DialogTrigger asChild>
        <Button variant="ghost" size="sm">
          {t("rolePage.assign")}
        </Button>
      </DialogTrigger>
      <DialogContent
        className="flex min-h-0 flex-col gap-0 p-0 sm:max-w-[44rem]"
        showCloseButton={!setMut.isPending}
      >
        <DialogHeader className="shrink-0 border-b px-4 py-3 pr-12 sm:px-6 sm:pr-14">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <DialogTitle>{t("rolePage.assignTitle")}</DialogTitle>
            <Badge variant="secondary" className="font-normal">
              {role.name}
            </Badge>
          </div>
          <DialogDescription>{t("rolePage.permissionsDescription")}</DialogDescription>
        </DialogHeader>
        {open ? (
          <PermissionsForm role={role} onClose={() => setOpen(false)} onSave={save} isSaving={setMut.isPending} />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

function applyPermissionEdits<T>(saved: T[] | undefined, edits: ReadonlyMap<T, boolean>) {
  const selection = new Set(saved);
  for (const [value, checked] of edits) {
    if (checked) selection.add(value);
    else selection.delete(value);
  }
  return selection;
}

function PermissionsForm({ role, onClose, onSave, isSaving }: {
  role: Role;
  onClose: () => void;
  onSave: (grants: PermissionGrants) => Promise<void>;
  isSaving: boolean;
}) {
  const { t } = useI18n();
  const permissionsQuery = useQuery(getRolePermissions, { roleCode: role.code });
  const menusQuery = useQuery(listMenus);
  const apisQuery = useQuery(listApis);
  const { data: perms } = permissionsQuery;
  const { data: menuData } = menusQuery;
  const { data: apiData } = apisQuery;
  const queries = [permissionsQuery, menusQuery, apisQuery];
  const hasData = !!(perms && menuData && apiData);
  const loadError = queries.some((query) => query.isError);
  const loading = queries.some((query) => query.fetchStatus !== "idle");
  const canRetry = queries.some((query) => query.isError && query.fetchStatus === "idle");
  const retry = () => {
    for (const query of queries) {
      if (query.isError && query.fetchStatus === "idle") void query.refetch();
    }
  };

  const canSave = hasData && !loadError && !loading && !isSaving;

  const flatMenus = useMemo(() => flattenMenus(menuData?.menus ?? []), [menuData]);
  const apisByGroup = useMemo(() => {
    const m = new Map<string, Api[]>();
    for (const a of apiData?.apis ?? []) {
      const g = a.group || "default";
      const arr = m.get(g) ?? [];
      arr.push(a);
      m.set(g, arr);
    }
    return m;
  }, [apiData]);

  // Keep edits by permission so a refetch can update untouched grants without discarding the draft.
  const [menuEdits, setMenuEdits] = useState(() => new Map<bigint, boolean>());
  const [buttonEdits, setButtonEdits] = useState(() => new Map<bigint, boolean>());
  const [procedureEdits, setProcedureEdits] = useState(() => new Map<string, boolean>());
  const menuIds = useMemo(() => applyPermissionEdits(perms?.menuIds, menuEdits), [perms?.menuIds, menuEdits]);
  const buttonIds = useMemo(() => applyPermissionEdits(perms?.buttonIds, buttonEdits), [perms?.buttonIds, buttonEdits]);
  const procedures = useMemo(() => applyPermissionEdits(perms?.procedures, procedureEdits), [perms?.procedures, procedureEdits]);
  const isAdmin = role.code === "admin";
  const effectiveProcedureCount = isAdmin ? (apiData?.apis.length ?? 0) : procedures.size;

  const save = () => {
    if (canSave) void onSave({ menuIds: [...menuIds], procedures: [...procedures], buttonIds: [...buttonIds] });
  };

  return (
    <div className="flex h-[min(68dvh,34rem)] min-h-64 min-w-0 shrink-0 flex-col">
      {loadError ? (
        <div className="space-y-2 px-4 py-3 sm:px-6">
          <Callout role="alert" variant="danger">{t("rolePage.loadError")}</Callout>
          <Button variant="outline" disabled={!canRetry} onClick={retry}>{t("errorPage.retry")}</Button>
        </div>
      ) : null}
      {hasData ? <Tabs defaultValue="menus" className="min-h-0 flex-1 gap-0">
        <div className="px-4 sm:px-6">
          <TabsList aria-label={t("rolePage.permissions")}>
            <TabsTrigger value="menus">
              <span>{t("rolePage.tabMenus")}</span>
              <Badge variant="secondary" className="tabular-nums">
                {menuIds.size}
              </Badge>
            </TabsTrigger>
            <TabsTrigger value="apis">
              <span>{t("rolePage.tabApis")}</span>
              <Badge variant="secondary" className="tabular-nums">
                {effectiveProcedureCount}
              </Badge>
            </TabsTrigger>
            <TabsTrigger value="buttons">
              <span>{t("rolePage.tabButtons")}</span>
              <Badge variant="secondary" className="tabular-nums">
                {buttonIds.size}
              </Badge>
            </TabsTrigger>
          </TabsList>
        </div>

        <TabsContent
          value="menus"
          className="mx-4 overflow-auto [scrollbar-gutter:stable] sm:mx-6"
        >
          <div className="flex flex-col gap-0.5 py-4">
            {flatMenus.map(({ menu, depth, isGroup }) => (
              <label
                key={String(menu.id)}
                className={`flex min-h-8 cursor-pointer items-start gap-2 rounded-md px-2 py-1.5 transition-colors hover:bg-accent pointer-coarse:min-h-11 ${
                  isGroup ? "mt-2 bg-muted/50 first:mt-0" : ""
                }`}
                style={{ paddingLeft: depth * 22 + 8 }}
              >
                <Checkbox
                  checked={menuIds.has(menu.id)}
                  disabled={!canSave}
                  onCheckedChange={(checked) => setMenuEdits((prev) => new Map(prev).set(menu.id, checked === true))}
                />
                <span
                  className={
                    isGroup ? "min-w-0 text-sm font-medium wrap-anywhere" : "min-w-0 text-sm wrap-anywhere"
                  }
                >
                  {t(menu.title)}
                </span>
              </label>
            ))}
          </div>
        </TabsContent>

        <TabsContent
          value="apis"
          className="mx-4 overflow-auto [scrollbar-gutter:stable] sm:mx-6"
        >
          <div className="flex flex-col gap-5 py-4">
            {isAdmin ? (
              <Callout role="status">
                <p className="font-medium">{t("rolePage.adminApiAccessTitle")}</p>
                <p className="mt-0.5 text-xs text-muted-foreground">
                  {t("rolePage.adminApiAccessDescription")}
                </p>
              </Callout>
            ) : null}
            {[...apisByGroup.entries()].map(([group, groupApis]) => {
              const allChecked = isAdmin || groupApis.every((a) => procedures.has(a.procedure));
              return (
                <div key={group} className="flex flex-col gap-1">
                  <div className="flex min-h-8 flex-wrap items-center justify-between gap-2 rounded-md bg-muted px-3 py-1.5">
                    <span className="min-w-0 text-sm font-medium wrap-anywhere">{group}</span>
                    {isAdmin ? (
                      <span className="flex items-center gap-1.5 text-xs font-medium text-primary">
                        <ShieldCheckIcon className="size-3.5" />
                        {t("rolePage.allApisAccessible")}
                      </span>
                    ) : (
                      <label className="flex items-center gap-2 text-xs">
                        <Checkbox
                          checked={allChecked}
                          disabled={!canSave}
                          onCheckedChange={(checked) => setProcedureEdits((prev) => {
                            const next = new Map(prev);
                            for (const api of groupApis) next.set(api.procedure, checked === true);
                            return next;
                          })}
                        />
                        {t("rolePage.selectAllGroup")}
                      </label>
                    )}
                  </div>
                  {groupApis.map((a) => (
                    <label
                      key={String(a.id)}
                      className="flex min-h-8 cursor-pointer items-start gap-2 rounded-md px-3 py-1.5 transition-colors hover:bg-accent pointer-coarse:min-h-11"
                    >
                      <Checkbox
                        checked={isAdmin || procedures.has(a.procedure)}
                        disabled={isAdmin || !canSave}
                        onCheckedChange={(checked) => setProcedureEdits((prev) => new Map(prev).set(a.procedure, checked === true))}
                      />
                      <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 text-sm wrap-anywhere">
                        <span className="font-mono text-xs">{a.method}</span>
                        <span className="text-muted-foreground">{a.description}</span>
                      </span>
                    </label>
                  ))}
                </div>
              );
            })}
          </div>
        </TabsContent>

        <TabsContent
          value="buttons"
          className="mx-4 overflow-auto [scrollbar-gutter:stable] sm:mx-6"
        >
          <div className="flex flex-col gap-5 py-4">
            {flatMenus
              .filter(({ menu }) => menu.buttons.length > 0)
              .map(({ menu }) => (
                <div key={String(menu.id)} className="flex flex-col gap-1">
                  <span className="flex min-h-8 items-center rounded-md bg-muted px-3 py-1.5 text-sm font-medium wrap-anywhere">
                    {t(menu.title)}
                  </span>
                  {menu.buttons.map((b) => (
                    <label
                      key={String(b.id)}
                      className="flex min-h-8 cursor-pointer items-start gap-2 rounded-md px-3 py-1.5 transition-colors hover:bg-accent pointer-coarse:min-h-11"
                    >
                      <Checkbox
                        checked={buttonIds.has(b.id)}
                        disabled={!canSave}
                        onCheckedChange={(checked) => setButtonEdits((prev) => new Map(prev).set(b.id, checked === true))}
                      />
                      <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 text-sm wrap-anywhere">
                        <span className="font-mono text-xs">{b.code}</span>
                        <span className="text-muted-foreground">{b.name}</span>
                      </span>
                    </label>
                  ))}
                </div>
              ))}
          </div>
        </TabsContent>
      </Tabs> : (
        <div className="flex-1 px-4 py-3 text-sm text-muted-foreground sm:px-6">
          {!loadError ? t("common.loading") : null}
        </div>
      )}

      <DialogFooter className="shrink-0 border-t px-4 py-3 sm:px-6">
        {hasData && loading && !loadError ? (
          <p className="me-auto self-center text-sm text-muted-foreground">{t("common.loading")}</p>
        ) : null}
        <Button
          variant="outline"
          className="min-w-20"
          onClick={onClose}
          disabled={isSaving}
        >
          {t("common.cancel")}
        </Button>
        <Button
          className="min-w-20"
          onClick={save}
          disabled={!canSave}
        >
          {t("rolePage.savePermissions")}
        </Button>
      </DialogFooter>
    </div>
  );
}
