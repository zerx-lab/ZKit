import { useMutation, useQuery } from "@connectrpc/connect-query";
import {
  createFileRoute,
  Link,
  Outlet,
  redirect,
  useLocation,
  useNavigate,
} from "@tanstack/react-router";
import { ChevronDownIcon, ChevronRightIcon, LogOutIcon, PanelLeftIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { BrandLogo } from "@/components/brand-logo";
import { LanguageSwitcher } from "@/components/language-switcher";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import {
  logout,
  me,
  revokeSession,
} from "@/gen/zerx/v1/auth-AuthService_connectquery";
import type { Menu } from "@/gen/zerx/v1/menu_pb";
import { getUserMenus } from "@/gen/zerx/v1/menu-MenuService_connectquery";
import { auth, getSessionId } from "@/lib/auth";
import { useI18n } from "@/lib/i18n";
import { menuIcon } from "@/lib/menu-icons";
import { useIsMobile } from "@/lib/use-mobile";
import { useSidebarGroups } from "@/lib/use-sidebar-groups";
import { queryClient } from "@/lib/query-client";
import { PermissionProvider } from "@/lib/permissions";
import { SiteProvider, useSite } from "@/lib/site";
import { cn } from "@/lib/utils";

export const Route = createFileRoute("/_authed")({
  beforeLoad: ({ context, location }) => {
    if (!context.auth.isAuthenticated()) {
      throw redirect({ to: "/login", search: { redirect: location.href } });
    }
  },
  component: AuthedLayout,
});

function AuthedLayout() {
  return (
    <PermissionProvider>
      <SiteProvider>
        <AuthedShell />
      </SiteProvider>
    </PermissionProvider>
  );
}

const EMPTY_MENUS: Menu[] = [];

const COLLAPSED_KEY = "zerx.sidebar.collapsed";

function getStoredCollapsed(): boolean {
  try {
    return localStorage.getItem(COLLAPSED_KEY) === "1";
  } catch {
    return false;
  }
}

function AuthedShell() {
  const { t } = useI18n();
  const site = useSite();
  const location = useLocation();
  const isMobile = useIsMobile();
  const [collapsed, setCollapsed] = useState(getStoredCollapsed);
  const drawer = useRef<HTMLDialogElement>(null);
  const { data, isPending } = useQuery(getUserMenus);
  const menus = data?.menus ?? EMPTY_MENUS;
  const { isGroupOpen, toggleGroup, activeGroupId } = useSidebarGroups(menus, location.pathname);

  // The drawer always shows full labels; the icon rail is desktop-only.
  const railCollapsed = !isMobile && collapsed;

  // Persist in an effect so the state updater stays pure (mirrors
  // use-sidebar-groups).
  useEffect(() => {
    try {
      localStorage.setItem(COLLAPSED_KEY, collapsed ? "1" : "0");
    } catch {
      // ignore: persistence is best-effort.
    }
  }, [collapsed]);

  // Navigating with the keyboard or browser history also dismisses the drawer.
  useEffect(() => {
    drawer.current?.close();
  }, [location.pathname]);

  const sidebar = (
    <>
        <div className={cn("flex h-12 shrink-0 items-center gap-2.5 border-b border-sidebar-border", railCollapsed ? "justify-center" : "px-4")}>
          {site.logo ? (
            <img src={site.logo} alt="" className="size-6 shrink-0 rounded-sm object-contain" />
          ) : (
            <BrandLogo className="size-6" />
          )}
          {!railCollapsed && (
            <span className="truncate text-sm font-semibold tracking-tight text-foreground">
              {site.name || t("app.name")}
            </span>
          )}
          {isMobile && (
            <Button variant="ghost" size="icon" className="ml-auto" aria-label={t("nav.closeNav")} onClick={() => drawer.current?.close()}>
              <PanelLeftIcon className="size-4" />
            </Button>
          )}
        </div>
        <nav aria-label={t("nav.workspace")} className="flex flex-1 flex-col gap-px overflow-y-auto p-2" onClick={(event) => {
          if (event.target instanceof Element && event.target.closest("a[href]")) drawer.current?.close();
        }}>
          {isPending ? (
            <div className="flex flex-col gap-2 p-1">
              {Array.from({ length: 6 }).map((_, i) => (
                <Skeleton key={i} className="h-8 w-full" />
              ))}
            </div>
          ) : (
            menus.map((menu) => (
              <SidebarNode
                key={String(menu.id)}
                menu={menu}
                collapsed={railCollapsed}
                isGroupOpen={isGroupOpen}
                onToggleGroup={toggleGroup}
                activeGroupId={activeGroupId}
              />
            ))
          )}
        </nav>
    </>
  );

  return (
    <div className="flex h-dvh min-w-0 overflow-hidden bg-background">
      <a href="#workspace-content" className="sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:not-sr-only focus:rounded-md focus:bg-card focus:p-3">
        {t("nav.skipToContent")}
      </a>
      {isMobile ? (
        <dialog
          ref={drawer}
          id="workspace-navigation"
          aria-label={t("nav.workspace")}
          className="fixed inset-0 m-0 h-dvh max-h-none w-screen max-w-none bg-transparent p-0 text-foreground backdrop:bg-black/50"
          onClick={(event) => { if (event.target === event.currentTarget) drawer.current?.close(); }}
        >
          <div className="flex h-full w-60 max-w-[85vw] flex-col border-r border-sidebar-border bg-sidebar">{sidebar}</div>
        </dialog>
      ) : (
        <aside id="workspace-navigation" className={cn("flex h-full shrink-0 flex-col border-r border-sidebar-border bg-sidebar transition-[width] duration-100", collapsed ? "w-[54px]" : "w-60")}>
          {sidebar}
        </aside>
      )}
      <div className="flex min-w-0 flex-1 flex-col">
        <Header
          mobile={isMobile}
          collapsed={railCollapsed}
          onToggle={() => isMobile ? drawer.current?.showModal() : setCollapsed((value) => !value)}
          menus={menus}
        />
        <main id="workspace-content" tabIndex={-1} className="flex min-h-0 min-w-0 flex-1 flex-col overflow-auto bg-background p-3 outline-none md:p-4">
          <Outlet />
        </main>
      </div>
    </div>
  );
}

function SidebarNode({
  menu,
  collapsed,
  isGroupOpen,
  onToggleGroup,
  activeGroupId,
}: {
  menu: Menu;
  collapsed: boolean;
  isGroupOpen: (id: string) => boolean;
  onToggleGroup: (id: string) => void;
  activeGroupId: string | undefined;
}) {
  const { t } = useI18n();
  const Icon = menuIcon(menu.icon);

  // Group heading (no path): a collapsible section.
  if (menu.path === "") {
    const groupId = String(menu.id);
    const children = menu.children.map((child) => (
      <SidebarNode
        key={String(child.id)}
        menu={child}
        collapsed={collapsed}
        isGroupOpen={isGroupOpen}
        onToggleGroup={onToggleGroup}
        activeGroupId={activeGroupId}
      />
    ));

    // Icon-rail (sidebar collapsed): ignore per-group collapse, always show all
    // children flat with a divider; no clickable chevron.
    if (collapsed) {
      return (
        <>
          <div aria-hidden="true" className="my-1 border-t border-sidebar-border" />
          {children}
        </>
      );
    }

    const isOpen = isGroupOpen(groupId);
    const isActiveGroup = activeGroupId === groupId;
    const panelId = `sidebar-group-${groupId}`;

    return (
      <div className="mt-3 flex flex-col gap-px first:mt-0">
        <button
          type="button"
          onClick={() => onToggleGroup(groupId)}
          aria-expanded={isOpen}
          aria-controls={panelId}
          aria-label={`${t(isOpen ? "common.collapse" : "common.expand")} ${t(menu.title)}`}
          className={cn(
            "group/eyebrow flex min-h-7 w-full items-center justify-between gap-2 rounded-sm px-2.5 py-1 transition-colors duration-150 hover:text-foreground focus-visible:-outline-offset-1 pointer-coarse:min-h-11",
            isActiveGroup ? "text-foreground" : "text-muted-foreground",
          )}
        >
          <span data-slot="eyebrow" className="truncate text-xs font-semibold">{t(menu.title)}</span>
          <ChevronDownIcon
            className={cn(
              "size-3.5 shrink-0 opacity-70 transition-transform duration-200 group-hover/eyebrow:opacity-100",
              !isOpen && "-rotate-90",
            )}
          />
        </button>
        <div
          id={panelId}
          {...(!isOpen && { inert: true })}
          className={cn(
            "grid transition-[grid-template-rows] duration-200",
            isOpen ? "grid-rows-[1fr]" : "grid-rows-[0fr]",
          )}
        >
          <div className="flex min-h-0 flex-col gap-px overflow-hidden">{children}</div>
        </div>
      </div>
    );
  }

  // Plugin pages share one splat route (/p/$); the typed Link needs the part
  // after "/p/" as the _splat param (supports grouped sub-paths like
  // /p/shop/products). Core menus keep their static path.
  const isPlugin = menu.path.startsWith("/p/");
  const linkProps = isPlugin
    ? ({ to: "/p/$", params: { _splat: menu.path.slice(3) } } as const)
    : ({ to: menu.path } as const);
  const link = (
    <Link
      {...linkProps}
      aria-label={collapsed ? t(menu.title) : undefined}
      className={cn(
        "relative flex min-h-8 items-center gap-2.5 rounded-sm px-2.5 py-1.5 text-sm text-sidebar-foreground transition-colors duration-100 pointer-coarse:min-h-11",
        "hover:bg-sidebar-accent hover:text-sidebar-accent-foreground focus-visible:-outline-offset-1",
        "data-[status=active]:bg-primary/10 data-[status=active]:font-medium data-[status=active]:text-primary data-[status=active]:hover:bg-primary/14 data-[status=active]:hover:text-primary dark:data-[status=active]:bg-primary/16",
        "data-[status=active]:before:absolute data-[status=active]:before:top-1/2 data-[status=active]:before:-left-2 data-[status=active]:before:h-4 data-[status=active]:before:-translate-y-1/2 data-[status=active]:before:rounded-r-full data-[status=active]:before:border-l-[3px] data-[status=active]:before:border-primary",
        "[&[data-status=active]>svg]:text-primary",
        collapsed && "justify-center px-0",
      )}
    >
      <Icon className="size-4 shrink-0" />
      {!collapsed && <span className="truncate">{t(menu.title)}</span>}
    </Link>
  );

  // Collapsed icon-rail: labels are hidden, so surface the title via tooltip
  // (keyboard-focusable, unlike the native title attribute).
  if (collapsed) {
    return (
      <Tooltip>
        <TooltipTrigger asChild>{link}</TooltipTrigger>
        <TooltipContent side="right" sideOffset={4}>
          {t(menu.title)}
        </TooltipContent>
      </Tooltip>
    );
  }

  return link;
}

function findMenuTitle(menus: Menu[], pathname: string): string | undefined {
  for (const m of menus) {
    if (m.path !== "" && (pathname === m.path || pathname.startsWith(`${m.path}/`))) {
      return m.title;
    }
    const child = findMenuTitle(m.children, pathname);
    if (child) {
      return child;
    }
  }
  return undefined;
}

function Header({
  mobile,
  collapsed,
  onToggle,
  menus,
}: {
  mobile: boolean;
  collapsed: boolean;
  onToggle: () => void;
  menus: Menu[];
}) {
  const { t } = useI18n();
  const location = useLocation();
  const navigate = useNavigate();
  const { data } = useQuery(me);
  const user = data?.user;
  const revokeMutation = useMutation(revokeSession);
  const logoutMutation = useMutation(logout);

  const titleKey = findMenuTitle(menus, location.pathname);
  const title = titleKey ? t(titleKey) : t("app.name");
  const initial = (user?.name || user?.email || "?").charAt(0).toUpperCase();

  const handleLogout = async () => {
    const sid = getSessionId();
    if (sid) {
      try {
        await revokeMutation.mutateAsync({ id: sid });
      } catch {
        // ignore: log out locally regardless.
      }
    }
    auth.clearTokens();
    queryClient.clear();
    void navigate({ to: "/login" });
  };

  const handleLogoutAll = async () => {
    try {
      await logoutMutation.mutateAsync({});
    } catch {
      // ignore
    }
    auth.clearTokens();
    queryClient.clear();
    void navigate({ to: "/login" });
  };

  return (
    <header className="flex h-12 shrink-0 items-center gap-2 border-b bg-sidebar px-3 md:gap-3 md:px-4">
      <Button
        variant="ghost"
        size="icon"
        className="text-muted-foreground"
        onClick={onToggle}
        aria-controls="workspace-navigation"
        aria-haspopup={mobile ? "dialog" : undefined}
        aria-expanded={mobile ? undefined : !collapsed}
        aria-label={t(mobile ? "nav.openNav" : collapsed ? "nav.expandNav" : "nav.collapseNav")}
      >
        <PanelLeftIcon className="size-4" />
      </Button>
      <div className="flex min-w-0 items-center gap-1.5 text-sm">
        <span className="hidden text-muted-foreground sm:inline">{t("nav.workspace")}</span>
        <ChevronRightIcon aria-hidden="true" className="hidden size-3.5 shrink-0 text-faint-foreground sm:block" />
        <span className="truncate font-medium">{title}</span>
      </div>
      <div className="ml-auto flex shrink-0 items-center gap-0.5 text-muted-foreground">
        <ThemeToggle />
        <LanguageSwitcher />
        <span aria-hidden="true" className="mx-1.5 hidden h-4 border-l sm:block" />
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" className="gap-2 px-1.5 text-foreground">
              {user?.avatar ? (
                <img
                  src={user.avatar}
                  alt={user.name || user.email}
                  className="size-6 rounded-full object-cover"
                />
              ) : (
                <span className="flex size-6 items-center justify-center rounded-full bg-secondary text-xs font-semibold text-secondary-foreground">
                  {initial}
                </span>
              )}
              {user ? (
                <span className="hidden max-w-40 truncate text-sm font-normal md:inline">
                  {user.name || user.email}
                </span>
              ) : null}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuLabel>
              <div className="flex flex-col">
                <span className="truncate font-medium">{user?.name}</span>
                <span className="truncate text-xs font-normal text-muted-foreground">
                  {user?.email}
                </span>
              </div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => void handleLogout()}>
              <LogOutIcon className="size-4" />
              {t("common.signOut")}
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => void handleLogoutAll()}>
              <LogOutIcon className="size-4" />
              {t("common.signOutAll")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </header>
  );
}
