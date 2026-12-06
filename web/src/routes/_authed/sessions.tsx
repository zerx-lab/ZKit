import { createConnectQueryKey, useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useId, useMemo, useRef, useState, type FormEvent } from "react";
import { toast } from "sonner";

import { ListPanel, ListToolbar } from "@/components/list-panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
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
import { listSessions, revokeSession } from "@/gen/zerx/v1/auth-AuthService_connectquery";
import type { Session } from "@/gen/zerx/v1/auth_pb";
import { getSessionId } from "@/lib/auth";
import { useI18n, type TranslateFn } from "@/lib/i18n";
import { usePermissions } from "@/lib/permissions";

export const Route = createFileRoute("/_authed/sessions")({ component: SessionsPage });

const maxUserId = (1n << 64n) - 1n;

function parseUserId(input: string) {
  const value = input.trim();
  if (value === "") return 0n;
  if (!/^\d+$/.test(value)) return null;

  const digits = value.replace(/^0+/, "");
  if (digits.length > 20) return null;
  const id = BigInt(digits || "0");
  return id <= maxUserId ? id : null;
}

// Match more specific products first. Chromium browsers and webviews can also
// include Chrome and Safari tokens, and mobile OSes may include desktop tokens.
const browsers: readonly (readonly [RegExp, string])[] = [
  [/\bEdg(?:e|A|iOS)?\//i, "Edge"],
  [/\b(?:OPR|OPT|OPiOS)\/|\bOpera(?:[ /])/i, "Opera"],
  [/\bSamsungBrowser\//i, "Samsung Internet"],
  [/\b(?:Firefox|FxiOS)\//i, "Firefox"],
  [/\bAndroid\b.*;\s*wv[;)]/i, "Android WebView"],
  [/\bChromium\//i, "Chromium"],
  [/\b(?:Chrome|CriOS)\//i, "Chrome"],
  [/\b(?:Macintosh|iPhone|iPad|iPod)\b.*\bVersion\/[\d.]+.*\bSafari\//i, "Safari"],
];

const operatingSystems: readonly (readonly [RegExp, string])[] = [
  [/\bWindows Phone\b/i, "Windows Phone"],
  [/\bAndroid\b/i, "Android"],
  [/\b(?:iPhone|iPad|iPod)\b/i, "iOS"],
  [/\bCrOS\b/i, "ChromeOS"],
  [/\bWindows NT\b/i, "Windows"],
  [/\bMacintosh\b/i, "macOS"],
  [/\bLinux\b/i, "Linux"],
];

function deviceLabel(userAgent: string, t: TranslateFn) {
  if (userAgent.trim() === "") return t("sessionPage.deviceNotReported");
  const browser = browsers.find(([pattern]) => pattern.test(userAgent))?.[1];
  const os = operatingSystems.find(([pattern]) => pattern.test(userAgent))?.[1];
  if (!browser && !os) return t("sessionPage.unknownDevice");
  return `${browser ?? t("sessionPage.unknownBrowser")} · ${os ?? t("sessionPage.unknownOs")}`;
}

type SessionDialog = { kind: "details" | "revoke"; session: Session };

function SessionsPage() {
  const { t, locale } = useI18n();
  const { roles } = usePermissions();
  const canFilter = roles.includes("admin");
  const filterId = useId();
  const filterInput = useRef<HTMLInputElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const dialogTrigger = useRef<HTMLButtonElement>(null);
  const [userIdInput, setUserIdInput] = useState("");
  const [appliedUserId, setAppliedUserId] = useState(0n);
  const [invalidUserId, setInvalidUserId] = useState(false);
  const [selection, setSelection] = useState<SessionDialog | null>(null);
  const currentSessionId = getSessionId();
  const shortTime = useMemo(() => new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeStyle: "short",
  }), [locale]);

  const userId = canFilter ? appliedUserId : 0n;
  const { data, isPending, isError, refetch } = useQuery(listSessions, { userId });
  const scope = userId === 0n ? t("sessionPage.mySessions") : t("sessionPage.userSessions", { id: String(userId) });
  const queryClient = useQueryClient();
  const revoke = useMutation(revokeSession, {
    onSuccess: () => {
      dialogTrigger.current = null;
      setSelection(null);
      toast.success(t("sessionPage.revokedToast"));
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({ schema: listSessions, cardinality: "finite" }),
      });
    },
  });

  function applyFilter(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const id = parseUserId(userIdInput);
    if (id === null) {
      setInvalidUserId(true);
      filterInput.current?.focus();
      return;
    }
    setInvalidUserId(false);
    setAppliedUserId(id);
  }

  function resetFilter(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setUserIdInput("");
    setInvalidUserId(false);
    setAppliedUserId(0n);
  }

  function openDialog(kind: SessionDialog["kind"], session: Session, trigger: HTMLButtonElement) {
    dialogTrigger.current = trigger;
    revoke.reset();
    setSelection({ kind, session });
  }

  const selectedDevice = selection ? deviceLabel(selection.session.userAgent, t) : "";

  return (
    <div className="flex h-full min-h-0 flex-col gap-4">
      <header className="shrink-0 space-y-1">
        <h1 ref={title} tabIndex={-1} className="text-lg leading-tight font-semibold tracking-tight">
          {t("sessionPage.title")}
        </h1>
        <p className="text-sm text-muted-foreground">{t("sessionPage.subtitle")}</p>
      </header>

      <ListPanel>
        <ListToolbar className="items-start justify-between">
          {canFilter && (
            <form role="search" aria-label={t("sessionPage.filterTitle")} noValidate onSubmit={applyFilter} onReset={resetFilter} className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                    <Label htmlFor={filterId}>{t("sessionPage.userIdLabel")}</Label>
                    <Input
                      id={filterId}
                      ref={filterInput}
                      name="userId"
                      type="text"
                      inputMode="numeric"
                      enterKeyHint="search"
                      autoComplete="off"
                      autoCorrect="off"
                      spellCheck={false}
                      aria-invalid={invalidUserId}
                      aria-describedby={invalidUserId ? `${filterId}-help ${filterId}-error` : `${filterId}-help`}
                      value={userIdInput}
                      onChange={(event) => {
                        setUserIdInput(event.target.value);
                        setInvalidUserId(false);
                      }}
                      className="w-44 max-w-full"
                      placeholder={t("sessionPage.mySessions")}
                    />
                  <Button type="submit" variant="outline">{t("sessionPage.apply")}</Button>
                  <Button type="reset" variant="ghost">{t("sessionPage.reset")}</Button>
                </div>
                <p id={`${filterId}-help`} className="sr-only">{t("sessionPage.filterHint")}</p>
                {invalidUserId && <p id={`${filterId}-error`} role="alert" className="mt-1 text-sm text-destructive">{t("sessionPage.invalidUserId")}</p>}
            </form>
          )}
          <p role="status" className="self-center text-sm font-medium">{scope}</p>
        </ListToolbar>

        <Table>
          <caption className="sr-only">{t("sessionPage.title")}</caption>
          <TableHeader>
            <TableRow>
              <TableHead scope="col">{t("sessionPage.device")}</TableHead>
              <TableHead scope="col">{t("sessionPage.ip")}</TableHead>
              <TableHead scope="col">{t("sessionPage.lastSeen")}</TableHead>
              <TableHead scope="col" className="text-right">{t("common.actions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody aria-busy={isPending}>
            {isPending || isError || !data?.sessions.length ? (
              <TableRow>
                <TableCell colSpan={4} className="h-24 whitespace-normal text-center text-muted-foreground">
                  {isPending ? t("common.loading") : isError ? (
                    <div className="flex flex-wrap items-center justify-center gap-2">
                      <p role="alert">{t("sessionPage.loadError")}</p>
                      <Button size="sm" variant="outline" onClick={() => void refetch()}>{t("sessionPage.retry")}</Button>
                    </div>
                  ) : t("sessionPage.empty")}
                </TableCell>
              </TableRow>
            ) : data.sessions.map((session) => {
              const device = deviceLabel(session.userAgent, t);
              const target = t("sessionPage.sessionTarget", { device, id: session.id.slice(-8) });
              return (
                <TableRow key={session.id}>
                  <TableCell className="font-medium">
                    <div className="flex flex-wrap items-center gap-2">
                      <span>{device}</span>
                      {session.id === currentSessionId && (
                        <Badge variant="secondary">{t("sessionPage.current")}</Badge>
                      )}
                    </div>
                  </TableCell>
                  <TableCell className="text-muted-foreground">{session.ip || "—"}</TableCell>
                  <TableCell className="text-muted-foreground">
                    {session.lastSeenAt ? (
                      <time dateTime={session.lastSeenAt}>{shortTime.format(new Date(session.lastSeenAt))}</time>
                    ) : "—"}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap justify-end gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        aria-label={`${t("sessionPage.details")} ${target}`}
                        onClick={(event) => openDialog("details", session, event.currentTarget)}
                      >
                        {t("sessionPage.details")}
                      </Button>
                      <Button
                        variant="danger-ghost"
                        size="sm"
                        aria-label={`${t("sessionPage.revoke")} ${target}`}
                        onClick={(event) => openDialog("revoke", session, event.currentTarget)}
                      >
                        {t("sessionPage.revoke")}
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </ListPanel>

      <Dialog open={selection !== null} onOpenChange={(open) => {
        if (!open && !revoke.isPending) setSelection(null);
      }}>
        {selection && (
          <DialogContent
            showCloseButton={false}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              const trigger = dialogTrigger.current;
              (trigger?.isConnected ? trigger : title.current)?.focus();
            }}
            onInteractOutside={(event) => {
              if (selection.kind === "revoke") event.preventDefault();
            }}
          >
            {selection.kind === "details" ? (
              <>
                <DialogHeader>
                  <DialogTitle>{t("sessionPage.detailsTitle")}</DialogTitle>
                  <DialogDescription>{selectedDevice}</DialogDescription>
                </DialogHeader>
                <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
                  <dt className="text-muted-foreground">{t("sessionPage.sessionId")}</dt>
                  <dd className="mb-2 font-mono wrap-anywhere sm:mb-0">{selection.session.id}</dd>
                  <dt className="text-muted-foreground">{t("sessionPage.userIdLabel")}</dt>
                  <dd className="mb-2 sm:mb-0">{String(selection.session.userId)}</dd>
                  <dt className="text-muted-foreground">{t("sessionPage.ip")}</dt>
                  <dd className="mb-2 wrap-anywhere sm:mb-0">{selection.session.ip || "—"}</dd>
                  <dt className="text-muted-foreground">{t("common.created")}</dt>
                  <dd className="mb-2 wrap-anywhere sm:mb-0">
                    {selection.session.createdAt ? <time dateTime={selection.session.createdAt}>{selection.session.createdAt}</time> : "—"}
                  </dd>
                  <dt className="text-muted-foreground">{t("sessionPage.lastSeen")}</dt>
                  <dd className="mb-2 wrap-anywhere sm:mb-0">
                    {selection.session.lastSeenAt ? <time dateTime={selection.session.lastSeenAt}>{selection.session.lastSeenAt}</time> : "—"}
                  </dd>
                  <dt className="text-muted-foreground">{t("sessionPage.userAgent")}</dt>
                  <dd className="font-mono wrap-anywhere whitespace-pre-wrap">{selection.session.userAgent || "—"}</dd>
                </dl>
                <DialogFooter>
                  <DialogClose asChild><Button variant="outline">{t("sessionPage.close")}</Button></DialogClose>
                </DialogFooter>
              </>
            ) : (
              <>
                <DialogHeader>
                  <DialogTitle>{t("sessionPage.revokeTitle", { device: selectedDevice })}</DialogTitle>
                  <DialogDescription>
                    {t(selection.session.id === currentSessionId ? "sessionPage.revokeCurrent" : "sessionPage.revokeOther")}
                  </DialogDescription>
                </DialogHeader>
                <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
                  <dt className="text-muted-foreground">{t("sessionPage.ip")}</dt>
                  <dd className="wrap-anywhere">{selection.session.ip || "—"}</dd>
                  <dt className="text-muted-foreground">{t("sessionPage.sessionId")}</dt>
                  <dd className="font-mono wrap-anywhere">{selection.session.id}</dd>
                </dl>
                {revoke.isError && <p role="alert" className="text-sm text-destructive">{t("sessionPage.revokeError")}</p>}
                <DialogFooter>
                  <DialogClose asChild>
                    <Button variant="outline" aria-disabled={revoke.isPending}>{t("common.cancel")}</Button>
                  </DialogClose>
                  <Button
                    variant="destructive"
                    disabled={revoke.isPending}
                    onClick={() => revoke.mutate({ id: selection.session.id })}
                  >
                    {t(revoke.isPending ? "sessionPage.revoking" : "sessionPage.revokeConfirm")}
                  </Button>
                </DialogFooter>
              </>
            )}
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
