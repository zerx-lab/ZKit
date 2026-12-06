import { ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { ListPanel, ListToolbar } from "@/components/list-panel";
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
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  createCategory,
  deleteCategory,
  listCategories,
} from "@/gen/zerx/v1/shop-ShopCategoryService_connectquery";
import { usePermissions } from "@/lib/permissions";
import { useI18n } from "@/lib/i18n";

function errMsg(err: unknown, fallback: string) {
  return err instanceof ConnectError ? err.message : fallback;
}

// Categories is the second sub-page of the grouped "shop" plugin, loaded by the
// /p/$ splat route from the menu component id "shop/Categories".
export default function Categories() {
  const { t } = useI18n();
  const { can } = usePermissions();
  const qc = useQueryClient();
  const [name, setName] = useState("");
  const [deletingId, setDeletingId] = useState<bigint | null>(null);

  const { data, isPending } = useQuery(listCategories, { page: { page: 1, pageSize: 50 } });
  const categories = data?.categories ?? [];

  const invalidate = () =>
    qc.invalidateQueries({
      queryKey: createConnectQueryKey({ schema: listCategories, cardinality: "finite" }),
    });

  const create = useMutation(createCategory, {
    onSuccess: () => {
      setName("");
      void invalidate();
      toast.success(t("plg.shop.savedToast"));
    },
    onError: (err) => toast.error(errMsg(err, t("common.error"))),
  });
  const remove = useMutation(deleteCategory, {
    onSuccess: () => {
      setDeletingId(null);
      void invalidate();
      toast.success(t("plg.shop.deletedToast"));
    },
    onError: (err) => toast.error(errMsg(err, t("common.error"))),
  });

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <div>
        <h1 className="text-lg leading-tight font-semibold tracking-tight">{t("plg.shop.categories")}</h1>
        <p className="text-sm text-muted-foreground">{t("plg.shop.categoriesSubtitle")}</p>
      </div>

      <ListPanel>
        {can("plg_shop_category:create") && (
          <ListToolbar>
            <form
              className="flex min-w-0 flex-1 flex-wrap items-center gap-2"
              onSubmit={(event) => {
                event.preventDefault();
                if (name.trim() && !create.isPending) create.mutate({ name: name.trim() });
              }}
            >
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                aria-label={t("plg.shop.name")}
                placeholder={t("plg.shop.name")}
                className="min-w-0 max-w-xs flex-1 basis-40"
              />
              <Button type="submit" disabled={create.isPending}>
                {t("common.add")}
              </Button>
            </form>
          </ListToolbar>
        )}
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>ID</TableHead>
              <TableHead>{t("plg.shop.name")}</TableHead>
              <TableHead className="text-right">{t("common.actions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {isPending ? (
              <TableRow>
                <TableCell colSpan={3}>
                  <Skeleton className="h-8 w-full" />
                </TableCell>
              </TableRow>
            ) : categories.length === 0 ? (
              <TableRow>
                <TableCell colSpan={3} className="text-center text-muted-foreground">
                  {t("plg.shop.empty")}
                </TableCell>
              </TableRow>
            ) : (
              categories.map((c) => (
                <TableRow key={String(c.id)}>
                  <TableCell>{String(c.id)}</TableCell>
                  <TableCell>{c.name}</TableCell>
                  <TableCell className="text-right">
                    {can("plg_shop_category:delete") && (
                      <Dialog open={deletingId === c.id} onOpenChange={(open) => setDeletingId(open ? c.id : null)}>
                        <DialogTrigger asChild>
                          <Button variant="danger-ghost" size="sm" disabled={remove.isPending}>
                            {t("common.delete")}
                          </Button>
                        </DialogTrigger>
                        <DialogContent showCloseButton={false}>
                          <DialogHeader>
                            <DialogTitle>{t("plg.shop.deleteCategory", { name: c.name })}</DialogTitle>
                            <DialogDescription>{t("plg.shop.deleteDesc")}</DialogDescription>
                          </DialogHeader>
                          <DialogFooter>
                            <Button variant="outline" onClick={() => setDeletingId(null)}>
                              {t("common.cancel")}
                            </Button>
                            <Button variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate({ id: c.id })}>
                              {t("common.delete")}
                            </Button>
                          </DialogFooter>
                        </DialogContent>
                      </Dialog>
                    )}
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
