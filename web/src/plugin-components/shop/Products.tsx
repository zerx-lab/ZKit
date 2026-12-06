import { ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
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
import { Label } from "@/components/ui/label";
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
  createProduct,
  deleteProduct,
  listProducts,
  updateProduct,
} from "@/gen/zerx/v1/shop-ShopProductService_connectquery";
import type { ShopProduct } from "@/gen/zerx/v1/shop_pb";
import { usePermissions } from "@/lib/permissions";
import { useI18n } from "@/lib/i18n";

function errMsg(err: unknown, fallback: string) {
  return err instanceof ConnectError ? err.message : fallback;
}

// Products is the example grouped plugin's product sub-page, loaded dynamically
// by the /p/$ splat route via import.meta.glob keyed on the menu's component
// field ("shop/Products").
export default function Products() {
  const { t } = useI18n();
  const { can } = usePermissions();
  const qc = useQueryClient();
  const [keyword, setKeyword] = useState("");
  const [editing, setEditing] = useState<ShopProduct | null>(null);
  const [creating, setCreating] = useState(false);
  const [deletingId, setDeletingId] = useState<bigint | null>(null);

  const { data, isPending } = useQuery(listProducts, {
    page: { page: 1, pageSize: 50 },
    keyword,
  });
  const products = data?.products ?? [];

  const invalidate = () =>
    qc.invalidateQueries({
      queryKey: createConnectQueryKey({ schema: listProducts, cardinality: "finite" }),
    });

  const remove = useMutation(deleteProduct, {
    onSuccess: () => {
      setDeletingId(null);
      void invalidate();
      toast.success(t("plg.shop.deletedToast"));
    },
    onError: (err) => toast.error(errMsg(err, t("common.error"))),
  });

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div>
          <h1 className="text-lg leading-tight font-semibold tracking-tight">{t("plg.shop.title")}</h1>
          <p className="text-sm text-muted-foreground">{t("plg.shop.subtitle")}</p>
        </div>
      </header>

      <ListPanel>
        <ListToolbar className="justify-between">
          <Input
            type="search"
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            aria-label={t("plg.shop.searchProducts")}
            placeholder={t("plg.shop.searchProducts")}
            wrapperClassName="min-w-0 max-w-xs flex-1 basis-40"
          />
          {can("plg_shop_product:create") && (
            <Button onClick={() => setCreating(true)}>{t("plg.shop.add")}</Button>
          )}
        </ListToolbar>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>ID</TableHead>
              <TableHead>{t("plg.shop.name")}</TableHead>
              <TableHead>{t("plg.shop.price")}</TableHead>
              <TableHead>{t("plg.shop.description")}</TableHead>
              <TableHead className="text-right">{t("common.actions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {isPending ? (
              <TableRow>
                <TableCell colSpan={5}>
                  <Skeleton className="h-8 w-full" />
                </TableCell>
              </TableRow>
            ) : products.length === 0 ? (
              <TableRow>
                <TableCell colSpan={5} className="text-center text-muted-foreground">
                  {t("plg.shop.empty")}
                </TableCell>
              </TableRow>
            ) : (
              products.map((p) => (
                <TableRow key={String(p.id)}>
                  <TableCell>{String(p.id)}</TableCell>
                  <TableCell>{p.name}</TableCell>
                  <TableCell>{String(p.price)}</TableCell>
                  <TableCell className="max-w-xs truncate">{p.description}</TableCell>
                  <TableCell className="text-right">
                    {can("plg_shop_product:update") && (
                      <Button variant="ghost" size="sm" onClick={() => setEditing(p)}>
                        {t("common.edit")}
                      </Button>
                    )}
                    {can("plg_shop_product:delete") && (
                      <Dialog open={deletingId === p.id} onOpenChange={(open) => setDeletingId(open ? p.id : null)}>
                        <DialogTrigger asChild>
                          <Button variant="danger-ghost" size="sm" disabled={remove.isPending}>
                            {t("common.delete")}
                          </Button>
                        </DialogTrigger>
                        <DialogContent showCloseButton={false}>
                          <DialogHeader>
                            <DialogTitle>{t("plg.shop.deleteProduct", { name: p.name })}</DialogTitle>
                            <DialogDescription>{t("plg.shop.deleteDesc")}</DialogDescription>
                          </DialogHeader>
                          <DialogFooter>
                            <Button variant="outline" onClick={() => setDeletingId(null)}>
                              {t("common.cancel")}
                            </Button>
                            <Button variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate({ id: p.id })}>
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

      {creating && (
        <ProductDialog
          title={t("plg.shop.add")}
          onClose={() => setCreating(false)}
          onDone={() => {
            setCreating(false);
            void invalidate();
          }}
        />
      )}
      {editing && (
        <ProductDialog
          title={t("plg.shop.edit")}
          product={editing}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            void invalidate();
          }}
        />
      )}
    </div>
  );
}

function ProductDialog({
  title,
  product,
  onClose,
  onDone,
}: {
  title: string;
  product?: ShopProduct;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const id = useId();
  const [name, setName] = useState(product?.name ?? "");
  const [price, setPrice] = useState(String(product?.price ?? 0n));
  const [description, setDescription] = useState(product?.description ?? "");

  const create = useMutation(createProduct, {
    onSuccess: () => {
      toast.success(t("plg.shop.savedToast"));
      onDone();
    },
    onError: (err) => toast.error(errMsg(err, t("plg.shop.savedToast"))),
  });
  const update = useMutation(updateProduct, {
    onSuccess: () => {
      toast.success(t("plg.shop.savedToast"));
      onDone();
    },
    onError: (err) => toast.error(errMsg(err, t("plg.shop.savedToast"))),
  });

  function submit() {
    const priceNum = /^\d+$/.test(price.trim()) ? BigInt(price.trim()) : 0n;
    if (product) {
      update.mutate({ id: product.id, name, price: priceNum, description });
    } else {
      create.mutate({ name, price: priceNum, description });
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <Label htmlFor={`${id}-name`}>{t("plg.shop.name")}</Label>
            <Input id={`${id}-name`} value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor={`${id}-price`}>{t("plg.shop.price")}</Label>
            <Input
              id={`${id}-price`}
              type="number"
              value={price}
              onChange={(e) => setPrice(e.target.value)}
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor={`${id}-description`}>{t("plg.shop.description")}</Label>
            <Input id={`${id}-description`} value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button onClick={submit} disabled={create.isPending || update.isPending}>
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
