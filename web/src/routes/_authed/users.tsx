import { ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { type AnyFieldApi, useForm } from "@tanstack/react-form";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import {
  createColumnHelper,
  flexRender,
  tableFeatures,
  useTable,
} from "@tanstack/react-table";
import { DownloadIcon, PlusIcon, SearchIcon, UploadIcon } from "lucide-react";
import { type FormEvent, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { z } from "zod";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Pagination } from "@/components/pagination";
import { Can } from "@/components/can";
import { ListPanel, ListToolbar } from "@/components/list-panel";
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
import type { User } from "@/gen/zerx/v1/user_pb";
import { listRoles } from "@/gen/zerx/v1/role-RoleService_connectquery";
import {
  createUser,
  deleteUser,
  disableUserTotp,
  listUsers,
  resetPassword,
  updateUser,
} from "@/gen/zerx/v1/user-UserService_connectquery";
import { Switch } from "@/components/ui/switch";
import { firstErrorMessage } from "@/lib/form";
import { useI18n, type TranslateFn } from "@/lib/i18n";
import { authedFetch } from "@/lib/transport";

const PAGE_SIZE = 10;

export const Route = createFileRoute("/_authed/users")({ component: UsersPage });

function useInvalidateUsers() {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({ schema: listUsers, cardinality: "finite" }),
    });
}

function TextField({
  field,
  label,
  type = "text",
  autoComplete,
}: {
  field: AnyFieldApi;
  label: string;
  type?: string;
  autoComplete?: string;
}) {
  const error = firstErrorMessage(field.state.meta.errors);
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={field.name}>{label}</Label>
      <Input
        id={field.name}
        type={type}
        autoComplete={autoComplete}
        value={field.state.value as string}
        onBlur={field.handleBlur}
        onChange={(e) => field.handleChange(e.target.value)}
      />
      {error && <p className="text-destructive text-sm">{error}</p>}
    </div>
  );
}

function RolesField({ field }: { field: AnyFieldApi }) {
  const { t } = useI18n();
  const error = firstErrorMessage(field.state.meta.errors);
  const { data } = useQuery(listRoles);
  const allRoles = data?.roles ?? [];
  const selected: string[] = (field.state.value as string[]) ?? [];

  const toggle = (code: string) => {
    const next = selected.includes(code)
      ? selected.filter((r) => r !== code)
      : [...selected, code];
    field.handleChange(next);
  };

  return (
    <fieldset className="min-w-0 space-y-2">
      <legend className="mb-2 text-sm font-medium">{t("users.rolesLabel")}</legend>
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        {allRoles.map((r) => (
          <label key={r.code} className="flex min-h-8 max-w-full cursor-pointer items-center gap-2 text-sm wrap-anywhere select-none pointer-coarse:min-h-11">
            <Checkbox
              checked={selected.includes(r.code)}
              onCheckedChange={() => toggle(r.code)}
            />
            {r.name}
          </label>
        ))}
      </div>
      {error && <p className="text-destructive text-sm">{error}</p>}
    </fieldset>
  );
}

const features = tableFeatures({});
const columnHelper = createColumnHelper<typeof features, User>();

function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

function UsersPage() {
  const { t } = useI18n();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(PAGE_SIZE);
  const [keywordInput, setKeywordInput] = useState("");
  const [keyword, setKeyword] = useState("");

  const { data, isError, isPending, isSuccess, isFetching, refetch } = useQuery(listUsers, {
    page: { page, pageSize },
    keyword,
  });

  const users = data?.users ?? [];
  const total = data ? Number(data.total) : 0;
  const lastPage = Math.max(1, Math.ceil(total / pageSize));
  // Cached results for an out-of-range page may predate a mutation or filter change.
  if (isSuccess && !isFetching && page > lastPage) setPage(lastPage);

  const { data: rolesData } = useQuery(listRoles);
  const roleNames = useMemo(() => {
    const m = new Map<string, string>();
    for (const r of rolesData?.roles ?? []) {
      m.set(r.code, r.name);
    }
    return m;
  }, [rolesData]);

  const columns = useMemo(
    () => columnHelper.columns([
      columnHelper.accessor("id", {
        header: t("common.id"),
        cell: (info) => <span className="font-mono text-xs">{String(info.getValue())}</span>,
      }),
      columnHelper.accessor("email", { header: t("common.email") }),
      columnHelper.accessor("name", { header: t("common.name") }),
      columnHelper.accessor("roles", {
        header: t("common.roles"),
        cell: (info) => (
          <div className="flex flex-wrap gap-1">
            {info.getValue().map((r) => (
              <Badge key={r} variant={r === "admin" ? "default" : "secondary"}>
                {roleNames.get(r) ?? r}
              </Badge>
            ))}
          </div>
        ),
      }),
      columnHelper.accessor("status", {
        header: t("common.status"),
        cell: (info) => (
          <Badge variant={info.getValue() ? "success" : "secondary"}>{info.getValue() ? t("common.enabled") : t("common.disabled")}</Badge>
        ),
      }),
      columnHelper.accessor("createdAt", {
        header: t("common.created"),
        cell: (info) => (
          <span className="text-xs tabular-nums text-muted-foreground">{new Date(info.getValue()).toLocaleString()}</span>
        ),
      }),
      columnHelper.display({
        id: "actions",
        header: () => <span className="sr-only">{t("common.actions")}</span>,
        cell: (info) => <UserRowActions user={info.row.original} />,
      }),
    ]),
    [t, roleNames],
  );

  const table = useTable({ features, data: users, columns });

  const applySearch = (e: FormEvent) => {
    e.preventDefault();
    setPage(1);
    setKeyword(keywordInput.trim());
  };

  const clearAppliedSearch = () => {
    setKeyword("");
    setPage(1);
  };

  const handleExport = async () => {
    toast.info(t("users.exportToast"));
    const params = new URLSearchParams();
    if (keyword) params.set("keyword", keyword);
    const res = await authedFetch(`/api/export/users?${params.toString()}`);
    if (!res.ok) { toast.error("Export failed"); return; }
    const blob = await res.blob();
    downloadBlob(blob, "users.xlsx");
  };

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <PageHeader title={t("users.title")} description={t("users.subtitle")} />

      <ListPanel>
        <ListToolbar>
          <form className="me-auto flex min-w-0 flex-1 basis-52 items-center gap-2" onSubmit={applySearch}>
            <div className="relative min-w-0 flex-1 sm:max-w-xs">
              <SearchIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 z-10 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                aria-label={t("users.searchPlaceholder")}
                placeholder={t("users.searchPlaceholder")}
                value={keywordInput}
                onChange={(e) => setKeywordInput(e.target.value)}
                onClear={clearAppliedSearch}
                resetActive={!!keyword}
                className="pl-8"
              />
            </div>
            <Button type="submit" variant="outline">
              {t("common.search")}
            </Button>
          </form>
          <Can code="user:export">
            <Button variant="outline" onClick={() => void handleExport()}>
              <DownloadIcon className="size-4" />
              {t("common.export")}
            </Button>
          </Can>
          <Can code="user:import">
            <ImportUsersDialog />
          </Can>
          <Can code="user:create">
            <CreateUserDialog />
          </Can>
        </ListToolbar>

        <Table>
          <TableHeader>{table.getHeaderGroups().map((headerGroup) => (
            <TableRow key={headerGroup.id}>
              {headerGroup.headers.map((header) => (
                <TableHead key={header.id}>
                  {header.isPlaceholder
                    ? null
                    : flexRender(header.column.columnDef.header, header.getContext())}
                </TableHead>
              ))}
            </TableRow>
          ))}</TableHeader>
          <TableBody>
            {isPending || (isFetching && page > lastPage) ? (
              <TableRow>
                <TableCell colSpan={columns.length} className="h-24 text-center text-muted-foreground">
                  {t("common.loading")}
                </TableCell>
              </TableRow>
            ) : isError ? (
              <TableRow>
                <TableCell colSpan={columns.length} className="h-24 whitespace-normal text-center text-muted-foreground">
                  <div className="flex flex-wrap items-center justify-center gap-2">
                    <p role="alert">{t("users.loadError")}</p>
                    <Button size="sm" variant="outline" disabled={isFetching} onClick={() => void refetch()}>
                      {t("errorPage.retry")}
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            ) : table.getRowModel().rows.length === 0 ? (
              <TableRow>
                <TableCell colSpan={columns.length} className="h-24 text-center text-muted-foreground">
                  {t("users.noUsers")}
                </TableCell>
              </TableRow>
            ) : (
              table.getRowModel().rows.map((row) => (
                <TableRow key={row.id}>
                  {row.getAllCells().map((cell) => (
                    <TableCell key={cell.id}>
                      {flexRender(cell.column.columnDef.cell, cell.getContext())}
                    </TableCell>
                  ))}
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>

        {(!isError || data) && (
          <Pagination
            className="border-t px-3 py-2"
            page={page}
            pageSize={pageSize}
            total={total}
            onChange={(p, ps) => {
              setPage(p);
              setPageSize(ps);
            }}
          />
        )}
      </ListPanel>
    </div>
  );
}

function createUserSchema(t: TranslateFn) {
  return z.object({
    email: z.email(t("validation.email")),
    name: z.string().min(1, t("validation.nameRequired")),
    password: z.string().min(8, t("validation.passwordMin")),
    roles: z.array(z.string()).min(1, t("validation.rolesRequired")),
    nickname: z.string(),
    phone: z.string(),
  });
}

function CreateUserDialog() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const invalidate = useInvalidateUsers();
  const mutation = useMutation(createUser);

  const form = useForm({
    defaultValues: {
      email: "",
      name: "",
      password: "",
      roles: ["user"] as string[],
      nickname: "",
      phone: "",
    },
    validators: { onChange: createUserSchema(t) },
    onSubmit: async ({ value }) => {
      try {
        await mutation.mutateAsync(value);
        toast.success(t("users.createdToast"));
        await invalidate();
        form.reset();
        setOpen(false);
      } catch (err) {
        toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
      }
    },
  });

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button>
          <PlusIcon className="size-4" />
          {t("users.add")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("users.addTitle")}</DialogTitle>
          <DialogDescription>{t("users.addDesc")}</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void form.handleSubmit();
          }}
        >
          <form.Field name="email">
            {(field) => <TextField field={field} label={t("common.email")} type="email" />}
          </form.Field>
          <form.Field name="name">
            {(field) => <TextField field={field} label={t("common.name")} />}
          </form.Field>
          <form.Field name="nickname">
            {(field) => <TextField field={field} label={t("common.nickname")} />}
          </form.Field>
          <form.Field name="phone">
            {(field) => <TextField field={field} label={t("common.phone")} />}
          </form.Field>
          <form.Field name="password">
            {(field) => (
              <TextField
                field={field}
                label={t("common.password")}
                type="password"
                autoComplete="new-password"
              />
            )}
          </form.Field>
          <form.Field name="roles">{(field) => <RolesField field={field} />}</form.Field>
          <DialogFooter>
            <Button type="submit" disabled={mutation.isPending}>
              {t("common.create")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function UserRowActions({ user }: { user: User }) {
  return (
    <div className="flex justify-end gap-1 flex-wrap">
      <Can code="user:update">
        <EditUserDialog user={user} />
      </Can>
      <Can code="user:reset">
        <ResetPasswordDialog user={user} />
      </Can>
      {user.totpEnabled && (
        <Can code="user:update">
          <DisableTotpDialog user={user} />
        </Can>
      )}
      <Can code="user:delete">
        <DeleteUserDialog user={user} />
      </Can>
    </div>
  );
}

function DisableTotpDialog({ user }: { user: User }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const invalidate = useInvalidateUsers();
  const mutation = useMutation(disableUserTotp);

  const handleDisable = async () => {
    try {
      await mutation.mutateAsync({ id: user.id });
      toast.success(t("users.disableTotpToast"));
      setOpen(false);
      await invalidate();
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="danger-ghost" size="sm" disabled={mutation.isPending}>
          {t("users.disableTotp")}
        </Button>
      </DialogTrigger>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t("users.disableTotp")}</DialogTitle>
          <DialogDescription>{t("users.disableTotpDesc", { email: user.email })}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            {t("common.cancel")}
          </Button>
          <Button variant="destructive" disabled={mutation.isPending} onClick={() => void handleDisable()}>
            {t("users.disableTotp")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function EditUserDialog({ user }: { user: User }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const invalidate = useInvalidateUsers();
  const mutation = useMutation(updateUser);

  const form = useForm({
    defaultValues: {
      name: user.name,
      roles: user.roles,
      nickname: user.nickname,
      phone: user.phone,
      status: user.status,
    },
    validators: {
      onChange: z.object({
        name: z.string().min(1, t("validation.nameRequired")),
        roles: z.array(z.string()).min(1, t("validation.rolesRequired")),
        nickname: z.string(),
        phone: z.string(),
        status: z.boolean(),
      }),
    },
    onSubmit: async ({ value }) => {
      try {
        await mutation.mutateAsync({
          id: user.id,
          name: value.name,
          roles: value.roles,
          nickname: value.nickname,
          phone: value.phone,
          status: value.status,
        });
        toast.success(t("users.updatedToast"));
        await invalidate();
        setOpen(false);
      } catch (err) {
        toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
      }
    },
  });

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="ghost" size="sm">
          {t("common.edit")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("users.editTitle")}</DialogTitle>
          <DialogDescription>{user.email}</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void form.handleSubmit();
          }}
        >
          <form.Field name="name">
            {(field) => <TextField field={field} label={t("common.name")} />}
          </form.Field>
          <form.Field name="nickname">
            {(field) => <TextField field={field} label={t("common.nickname")} />}
          </form.Field>
          <form.Field name="phone">
            {(field) => <TextField field={field} label={t("common.phone")} />}
          </form.Field>
          <form.Field name="roles">{(field) => <RolesField field={field} />}</form.Field>
          <form.Field name="status">
            {(field) => (
              <div className="flex items-center justify-between">
                <Label htmlFor={field.name}>{t("common.status")}</Label>
                <Switch
                  id={field.name}
                  checked={field.state.value as boolean}
                  onCheckedChange={(v) => field.handleChange(v)}
                />
              </div>
            )}
          </form.Field>
          <DialogFooter>
            <Button type="submit" disabled={mutation.isPending}>
              {t("common.save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DeleteUserDialog({ user }: { user: User }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const invalidate = useInvalidateUsers();
  const mutation = useMutation(deleteUser);

  const handleDelete = async () => {
    try {
      await mutation.mutateAsync({ id: user.id });
      toast.success(t("users.deletedToast"));
      await invalidate();
      setOpen(false);
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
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
          <DialogTitle>{t("users.deleteTitle")}</DialogTitle>
          <DialogDescription>{t("users.deleteDesc", { email: user.email })}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            {t("common.cancel")}
          </Button>
          <Button variant="destructive" disabled={mutation.isPending} onClick={() => void handleDelete()}>
            {t("common.delete")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ResetPasswordDialog({ user }: { user: User }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState("");
  const mutation = useMutation(resetPassword);

  const handleReset = async () => {
    try {
      await mutation.mutateAsync({ id: user.id, password });
      toast.success(t("users.resetToast"));
      setPassword("");
      setOpen(false);
    } catch (err) {
      toast.error(err instanceof ConnectError ? err.message : t("register.failed"));
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="ghost" size="sm">
          {t("users.reset")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("users.resetTitle")}</DialogTitle>
          <DialogDescription>{t("users.resetDesc", { email: user.email })}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2">
          <Label htmlFor="newpw">{t("users.newPassword")}</Label>
          <Input
            id="newpw"
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)}>
            {t("common.cancel")}
          </Button>
          <Button disabled={mutation.isPending || password.length < 8} onClick={() => void handleReset()}>
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

interface ImportResult {
  created: number;
  failed: { row: number; reason: string }[];
}

function ImportUsersDialog() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<ImportResult | null>(null);
  const [loading, setLoading] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const invalidate = useInvalidateUsers();

  const handleImport = async () => {
    const file = fileRef.current?.files?.[0];
    if (!file) return;
    setLoading(true);
    try {
      const fd = new FormData();
      fd.append("file", file);
      const res = await authedFetch("/api/import/users", { method: "POST", body: fd });
      const json = (await res.json()) as ImportResult;
      setResult(json);
      await invalidate();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("register.failed"));
    } finally {
      setLoading(false);
    }
  };

  const handleTemplateDownload = async () => {
    const res = await authedFetch("/api/import/users/template");
    if (!res.ok) return;
    const blob = await res.blob();
    downloadBlob(blob, "users-template.xlsx");
  };

  return (
    <Dialog open={open} onOpenChange={(v) => { setOpen(v); if (!v) { setResult(null); } }}>
      <DialogTrigger asChild>
        <Button variant="outline">
          <UploadIcon className="size-4" />
          {t("common.import")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("users.importTitle")}</DialogTitle>
          <DialogDescription>{t("users.importDesc")}</DialogDescription>
        </DialogHeader>

        {result ? (
          <div className="flex flex-col gap-3">
            <p className="text-sm">{t("users.importSuccess", { created: result.created })}</p>
            {result.failed.length > 0 && (
              <div>
                <p className="text-sm text-destructive">{t("users.importFailures", { count: result.failed.length })}</p>
                <ul className="mt-1 max-h-40 overflow-auto text-xs text-muted-foreground space-y-0.5">
                  {result.failed.map((f, i) => (
                    <li key={i}>Row {f.row}: {f.reason}</li>
                  ))}
                </ul>
              </div>
            )}
            <DialogFooter>
              <Button onClick={() => { setResult(null); setOpen(false); }}>{t("common.confirm")}</Button>
            </DialogFooter>
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            <div className="flex flex-col gap-2">
              <Label htmlFor="import-file">{t("users.importSelect")}</Label>
              <Input id="import-file" type="file" accept=".xlsx" ref={fileRef} />
            </div>
            <button
              type="button"
              onClick={() => void handleTemplateDownload()}
              className="min-h-8 w-fit rounded-sm text-left text-sm text-primary underline-offset-4 hover:underline"
            >
              {t("users.importTemplate")}
            </button>
            <DialogFooter>
              <Button variant="outline" onClick={() => setOpen(false)}>{t("common.cancel")}</Button>
              <Button disabled={loading} onClick={() => void handleImport()}>
                {loading ? t("filePage.uploading") : t("users.importBtn")}
              </Button>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
