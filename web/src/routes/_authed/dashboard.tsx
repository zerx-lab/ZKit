import { Code } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { createFileRoute } from "@tanstack/react-router";
import { CalendarDaysIcon, ChevronRightIcon, RefreshCwIcon } from "lucide-react";
import { useMemo, type ReactNode } from "react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Bar,
  CartesianGrid,
  CHART_COLORS,
  ChartContainer,
  ChartTooltipContent,
  ComposedChart,
  Line,
  XAxis,
  YAxis,
} from "@/components/ui/chart";
import { Skeleton } from "@/components/ui/skeleton";
import { TableHead } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { me } from "@/gen/zerx/v1/auth-AuthService_connectquery";
import { getDashboardStats } from "@/gen/zerx/v1/dashboard-DashboardService_connectquery";
import type { GetDashboardStatsResponse, TimePoint } from "@/gen/zerx/v1/dashboard_pb";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";

export const Route = createFileRoute("/_authed/dashboard")({
  component: DashboardPage,
});

const panelClass = "min-w-0 rounded-sm border border-border bg-card";
const tabClass = "relative h-full flex-none rounded-none border-0 px-3 text-muted-foreground hover:text-foreground data-[state=active]:bg-transparent data-[state=active]:text-foreground focus-visible:z-10 focus-visible:-outline-offset-1 aria-selected:after:absolute aria-selected:after:inset-x-2 aria-selected:after:bottom-0 aria-selected:after:border-b-2 aria-selected:after:border-current";
const tabContentClass = "min-w-0 flex-none focus-visible:-outline-offset-1";
const chartHeight = 232;

const dashboardTabs = [
  ["overview", "dashboard.overviewTab"],
  ["access", "dashboard.accessTab"],
  ["operations", "dashboard.operationsTab"],
] as const;

type SeriesKey = "newUsers" | "loginSuccess" | "loginFailure" | "operations";
type ChartRow = Partial<Record<SeriesKey, bigint>> & { date: string };
type ChartSeries = {
  key: SeriesKey;
  label: string;
  points?: TimePoint[];
  color: string;
  line?: boolean;
};
type StatsViewProps = {
  stats?: GetDashboardStatsResponse;
  pending: boolean;
  number: Intl.NumberFormat;
};

function sumPoints(points: TimePoint[] | undefined): bigint | undefined {
  if (!points?.length) return undefined;
  return points.reduce((sum, point) => sum + point.value, 0n);
}

function chartRows(series: ChartSeries[]): ChartRow[] {
  const rows = new Map<string, ChartRow>();
  for (const { key, points } of series) {
    for (const { date, value } of points ?? []) {
      let row = rows.get(date);
      if (!row) {
        row = { date };
        rows.set(date, row);
      }
      row[key] = value;
    }
  }
  return [...rows.values()].sort((left, right) => left.date.localeCompare(right.date));
}

function Count({ value, pending, number }: {
  value: bigint | undefined;
  pending: boolean;
  number: Intl.NumberFormat;
}) {
  if (pending) {
    return <Skeleton aria-hidden="true" className="h-[1em] w-10 motion-reduce:animate-none" />;
  }
  return value === undefined ? "—" : number.format(value);
}

function Panel({ title, description, children }: {
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <section className={panelClass}>
      <header className="border-b border-border px-4 py-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        <p className="mt-0.5 text-xs text-muted-foreground">{description}</p>
      </header>
      {children}
    </section>
  );
}

function AccountPanel() {
  const { t } = useI18n();
  const { data, error, isPending } = useQuery(me);
  const user = data?.user;

  return (
    <Panel title={t("dashboard.currentUser")} description={t("dashboard.accountSummaryDesc")}>
      <div className="p-4" aria-busy={isPending}>
        {isPending ? (
          <Skeleton aria-hidden="true" className="h-28 w-full motion-reduce:animate-none" />
        ) : user ? (
          <>
            <div className="flex items-center gap-3">
              <span aria-hidden="true" className="grid size-8 shrink-0 place-items-center rounded-sm bg-muted text-sm font-semibold">
                {(user.name || user.email || "?").charAt(0).toUpperCase()}
              </span>
              <div className="min-w-0 wrap-anywhere">
                <p className="text-sm font-semibold">{user.name || user.email}</p>
                {user.name && user.email && <p className="text-xs text-muted-foreground">{user.email}</p>}
              </div>
            </div>
            <dl className="mt-3 grid grid-cols-2 gap-3 border-t border-border pt-3 text-xs">
              <div className="min-w-0">
                <dt className="text-muted-foreground">{t("dashboard.accountId")}</dt>
                <dd className="mt-1 font-medium wrap-anywhere tabular-nums">{String(user.id)}</dd>
              </div>
              <div>
                <dt className="text-muted-foreground">{t("common.status")}</dt>
                <dd className="mt-1 font-medium">{user.status ? t("common.enabled") : t("common.disabled")}</dd>
              </div>
              <div className="col-span-2 min-w-0">
                <dt className="text-muted-foreground">{t("common.roles")}</dt>
                <dd className="mt-1 flex flex-wrap gap-1.5">
                  {user.roles.length > 0 ? user.roles.map((role) => {
                    const key = `roles.${role}`;
                    const label = t(key);
                    return (
                      <Badge key={role} variant="outline" className="h-auto min-w-0 rounded-sm px-1.5 py-0 whitespace-normal wrap-anywhere">
                        {label === key ? role : label}
                      </Badge>
                    );
                  }) : <span className="text-muted-foreground">—</span>}
                </dd>
              </div>
            </dl>
          </>
        ) : (
          <p role="status" className="text-sm text-muted-foreground">
            {error ? t("dashboard.accountUnavailable") : t("common.noData")}
          </p>
        )}
      </div>
    </Panel>
  );
}

function Overview({ stats, pending, number, unavailable }: StatsViewProps & { unavailable: boolean }) {
  const { t } = useI18n();
  const recentUsers = sumPoints(stats?.userGrowth);
  const todaySuccess = stats?.loginSuccess.at(-1);
  const todayFailure = stats?.loginFailure.at(-1);
  const metrics = [
    {
      label: t("dashboard.totalUsers"),
      value: stats?.totalUsers,
      caption: recentUsers === undefined ? undefined : t("dashboard.recentUsers", { count: number.format(recentUsers) }),
    },
    { label: t("dashboard.totalRoles"), value: stats?.totalRoles, caption: t("dashboard.roleCaption") },
    { label: t("dashboard.activeSessions"), value: stats?.activeSessions, caption: t("dashboard.sessionCaption") },
    {
      label: t("dashboard.todayLogins"),
      value: stats?.todayLogins,
      caption: todaySuccess && todayFailure && todaySuccess.date === todayFailure.date
        ? t("dashboard.todayLoginSummary", {
          success: number.format(todaySuccess.value),
          failure: number.format(todayFailure.value),
        })
        : undefined,
    },
  ];
  const totals = [
    { label: t("dashboard.loginSuccess"), value: sumPoints(stats?.loginSuccess) },
    { label: t("dashboard.loginFailure"), value: sumPoints(stats?.loginFailure) },
    { label: t("dashboard.operations"), value: sumPoints(stats?.operationCount) },
  ];

  return (
    <div className="grid gap-3">
      <section aria-busy={pending}>
        <h2 className="sr-only">{t("dashboard.currentSnapshot")}</h2>
        <dl className={cn(panelClass, "grid gap-px overflow-hidden bg-border @min-[28rem]/dashboard:grid-cols-2 @min-[55rem]/dashboard:grid-cols-4")}>
          {metrics.map(({ label, value, caption }) => (
            <div key={label} className="min-w-0 bg-card px-4 py-3">
              <dt className="text-xs font-medium text-muted-foreground">{label}</dt>
              <dd className="mt-1.5 text-2xl leading-none font-semibold tracking-tight wrap-anywhere tabular-nums">
                <Count value={value} pending={pending} number={number} />
              </dd>
              <dd className="mt-2 min-h-4 text-xs text-muted-foreground">
                {caption ?? (pending && <Skeleton aria-hidden="true" className="h-3 w-20 motion-reduce:animate-none" />)}
              </dd>
            </div>
          ))}
        </dl>
      </section>
      <div className={cn("grid items-start gap-3", !unavailable && "@min-[44rem]/dashboard:grid-cols-2")}>
        {!unavailable && (
          <Panel title={t("dashboard.activitySummary")} description={t("dashboard.period14")}>
            <dl aria-busy={pending} className="divide-y divide-border px-4">
              {totals.map(({ label, value }) => (
                <div key={label} className="flex min-h-10 flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-2.5">
                  <dt className="text-sm">{label}</dt>
                  <dd className="ml-auto text-right text-sm font-semibold tabular-nums">
                    <Count value={value} pending={pending} number={number} />
                  </dd>
                </div>
              ))}
            </dl>
          </Panel>
        )}
        <AccountPanel />
      </div>
    </div>
  );
}

function ChartPanel({ title, description, series, pending, number }: {
  title: string;
  description: string;
  series: ChartSeries[];
  pending: boolean;
  number: Intl.NumberFormat;
}) {
  const { locale, t } = useI18n();
  const rows = chartRows(series);
  const shortDate = new Intl.DateTimeFormat(locale, { month: "short", day: "numeric", timeZone: "UTC" });
  const fullDate = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeZone: "UTC" });
  const hasData = rows.length > 0;

  return (
    <figure className={panelClass} aria-busy={pending}>
      <figcaption className="border-b border-border px-4 py-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        <p className="mt-0.5 text-xs text-muted-foreground">{description}</p>
      </figcaption>
      <div className="p-3">
        <div className="rounded-sm border border-border bg-muted/45 p-3">
          <dl className="mb-2 flex flex-wrap gap-x-5 gap-y-1">
            {series.map(({ key, label, color, points, line }) => (
              <div key={key} className="flex items-center gap-1.5 text-xs">
                <dt className="flex items-center gap-1.5 text-muted-foreground">
                  <span
                    aria-hidden="true"
                    className={line ? "w-3 border-t-2" : "size-2 rounded-[2px]"}
                    style={line ? { borderColor: color } : { backgroundColor: color }}
                  />
                  {label}
                </dt>
                <dd className="font-semibold tabular-nums">
                  <Count value={sumPoints(points)} pending={pending} number={number} />
                </dd>
              </div>
            ))}
          </dl>
          {pending ? (
            <Skeleton aria-hidden="true" className="w-full motion-reduce:animate-none" style={{ height: chartHeight }} />
          ) : !hasData ? (
            <p className="grid place-items-center text-sm text-muted-foreground" style={{ minHeight: chartHeight }}>
              {t("common.noData")}
            </p>
          ) : (
            <ChartContainer
              height={chartHeight}
              className="[&_svg[tabindex]:focus-visible]:-outline-offset-1"
            >
              <ComposedChart
                data={rows}
                title={title}
                desc={description}
                accessibilityLayer
                margin={{ top: 8, right: 8, left: 0, bottom: 0 }}
              >
                <CartesianGrid vertical={false} strokeDasharray="2 4" className="stroke-border" />
                <XAxis
                  dataKey="date"
                  tick={{ fontSize: 11, fill: "var(--muted-foreground)" }}
                  tickLine={false}
                  axisLine={false}
                  minTickGap={20}
                  tickFormatter={(date: string) => shortDate.format(new Date(date))}
                />
                <YAxis
                  width="auto"
                  tick={{ fontSize: 11, fill: "var(--muted-foreground)" }}
                  tickLine={false}
                  axisLine={false}
                  allowDecimals={false}
                  tickFormatter={(value: number) => number.format(value)}
                />
                <ChartTooltipContent
                  cursor={{ fill: "var(--accent)", fillOpacity: 0.55, stroke: "var(--border)" }}
                  labelFormatter={(date) => typeof date === "string" ? fullDate.format(new Date(date)) : date}
                  formatter={(value) => typeof value === "number" ? number.format(value) : value}
                />
                {series.map(({ key, label, color, line }) => {
                  const dataKey = (row: ChartRow) => {
                    const value = row[key];
                    return value === undefined ? null : Number(value);
                  };
                  return line ? (
                    <Line
                      key={key}
                      dataKey={dataKey}
                      name={label}
                      stroke={color}
                      strokeWidth={2}
                      dot={{ r: 2 }}
                      activeDot={{ r: 4 }}
                      isAnimationActive={false}
                    />
                  ) : (
                    <Bar
                      key={key}
                      dataKey={dataKey}
                      name={label}
                      stackId="counts"
                      fill={color}
                      maxBarSize={28}
                      isAnimationActive={false}
                    />
                  );
                })}
              </ComposedChart>
            </ChartContainer>
          )}
        </div>
      </div>
      {hasData && (
        <details className="group border-t border-border">
          <summary className="flex min-h-8 cursor-pointer list-none items-center gap-1.5 px-4 py-2 text-xs font-medium hover:bg-muted focus-visible:-outline-offset-1 [&::-webkit-details-marker]:hidden">
            <ChevronRightIcon aria-hidden="true" className="size-3.5 group-open:rotate-90" />
            {t("dashboard.dailyValues")}
          </summary>
          <table className="w-full table-fixed border-t border-border text-xs">
            <caption className="sr-only">{title}</caption>
            <thead>
              <tr>
                <TableHead>{t("dashboard.date")}</TableHead>
                {series.map(({ key, label }) => (
                  <TableHead key={key} className="text-end whitespace-normal wrap-anywhere">{label}</TableHead>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {rows.map((row) => (
                <tr key={row.date}>
                  <th scope="row" className="px-3 py-2 text-left font-normal">
                    <time dateTime={row.date}>{fullDate.format(new Date(row.date))}</time>
                  </th>
                  {series.map(({ key }) => (
                    <td key={key} className="px-3 py-2 text-right wrap-anywhere tabular-nums">
                      <Count value={row[key]} pending={false} number={number} />
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </details>
      )}
    </figure>
  );
}

function AccessAnalytics({ stats, pending, number }: StatsViewProps) {
  const { t } = useI18n();

  return (
    <div className="grid items-start gap-3 @min-[57rem]/dashboard:grid-cols-2">
      <ChartPanel
        title={t("dashboard.loginTrend")}
        description={t("dashboard.loginTrendDesc")}
        series={[
          { key: "loginSuccess", label: t("dashboard.loginSuccess"), points: stats?.loginSuccess, color: CHART_COLORS.success },
          { key: "loginFailure", label: t("dashboard.loginFailure"), points: stats?.loginFailure, color: "var(--destructive)" },
        ]}
        pending={pending}
        number={number}
      />
      <ChartPanel
        title={t("dashboard.userGrowthTrend")}
        description={t("dashboard.userGrowthTrendDesc")}
        series={[{ key: "newUsers", label: t("dashboard.newUsers"), points: stats?.userGrowth, color: CHART_COLORS.primary, line: true }]}
        pending={pending}
        number={number}
      />
    </div>
  );
}

function DashboardPage() {
  const { locale, t } = useI18n();
  const { data, error, isPending, isFetching, refetch } = useQuery(getDashboardStats, {});
  const number = useMemo(() => new Intl.NumberFormat(locale), [locale]);
  const stats = error ? undefined : data;
  const dateLabel = new Intl.DateTimeFormat(locale, { dateStyle: "long" }).format(new Date());

  return (
    <div className="@container/dashboard mx-auto w-full min-w-0 max-w-[1440px]">
      <header className="mb-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight">{t("dashboard.title")}</h1>
          <p className="mt-1 text-sm text-muted-foreground">{t("dashboard.overviewDesc")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <CalendarDaysIcon aria-hidden="true" className="size-3.5" />
            {dateLabel}
          </span>
          <Button
            variant="outline"
            size="sm"
            className="aria-disabled:opacity-50"
            aria-disabled={isFetching}
            onClick={() => { if (!isFetching) void refetch(); }}
          >
            <RefreshCwIcon aria-hidden="true" className={cn("size-3.5", isFetching && "motion-safe:animate-spin")} />
            {t("common.refresh")}
          </Button>
        </div>
      </header>

      <Tabs defaultValue="overview" className="gap-0">
        <div className="flex flex-wrap items-center justify-between gap-x-3 border-b border-border">
          <TabsList aria-label={t("dashboard.sections")} className="h-8 max-w-full justify-start overflow-x-auto rounded-none border-0 bg-transparent p-0">
            {dashboardTabs.map(([value, label]) => (
              <TabsTrigger key={value} value={value} className={tabClass}>{t(label)}</TabsTrigger>
            ))}
          </TabsList>
          <span className="py-2 text-xs text-muted-foreground">{t("dashboard.period14")}</span>
        </div>
        <div aria-live="polite">
          {error && (
            <p className={cn(panelClass, "mt-3 px-4 py-3 text-sm text-muted-foreground")}>
              {t(error.code === Code.PermissionDenied ? "dashboard.noPermission" : "dashboard.statsUnavailable")}
            </p>
          )}
        </div>
        <TabsContent value="overview" className={tabContentClass}>
          <div className="pt-3">
            <Overview stats={stats} pending={isPending} number={number} unavailable={!!error} />
          </div>
        </TabsContent>
        <TabsContent value="access" className={tabContentClass} tabIndex={error ? -1 : 0}>
          {!error && (
            <div className="pt-3">
              <AccessAnalytics stats={stats} pending={isPending} number={number} />
            </div>
          )}
        </TabsContent>
        <TabsContent value="operations" className={tabContentClass} tabIndex={error ? -1 : 0}>
          {!error && (
            <div className="pt-3">
              <ChartPanel
                title={t("dashboard.operationTrend")}
                description={t("dashboard.operationTrendDesc")}
                series={[{ key: "operations", label: t("dashboard.operations"), points: stats?.operationCount, color: CHART_COLORS.primary }]}
                pending={isPending}
                number={number}
              />
            </div>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
