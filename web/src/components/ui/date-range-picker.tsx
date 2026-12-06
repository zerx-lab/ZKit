import { CalendarIcon, ChevronLeftIcon, ChevronRightIcon, ChevronsLeftIcon, ChevronsRightIcon, MoveRightIcon, XCircleIcon } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/** Local calendar day as `YYYY-MM-DD`; empty string means unset. Lexicographic order is date order. */
type Day = string;
export type DateRange = [Day, Day];
type Month = { y: number; m: number }; // m is 0-based
type Mode = "date" | "month" | "year";

const pad = (n: number) => String(n).padStart(2, "0");
const toDay = (date: Date): Day => `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
const dayOf = (y: number, m: number, d: number): Day => toDay(new Date(y, m, d));
const parse = (day: Day) => {
  const [y = 0, m = 1, d = 1] = day.split("-").map(Number);
  return new Date(y, m - 1, d);
};
const addDays = (day: Day, n: number) => {
  const date = parse(day);
  return dayOf(date.getFullYear(), date.getMonth(), date.getDate() + n);
};
const monthOf = (day: Day): Month => {
  const date = parse(day);
  return { y: date.getFullYear(), m: date.getMonth() };
};
const addMonths = ({ y, m }: Month, n: number): Month => {
  const total = y * 12 + m + n;
  return { y: Math.floor(total / 12), m: ((total % 12) + 12) % 12 };
};
const monthIndex = ({ y, m }: Month) => y * 12 + m;
/** Same day n months later, clamped to the target month's length (Jan 31 + 1 → Feb 28). */
const addMonthsToDay = (day: Day, n: number) => {
  const date = parse(day);
  const target = addMonths({ y: date.getFullYear(), m: date.getMonth() }, n);
  const last = new Date(target.y, target.m + 1, 0).getDate();
  return dayOf(target.y, target.m, Math.min(date.getDate(), last));
};
const sorted = (a: Day, b: Day): DateRange => (a <= b ? [a, b] : [b, a]);
const today = () => toDay(new Date());

function monthGrid({ y, m }: Month, weekStart: number): Day[] {
  const offset = (new Date(y, m, 1).getDay() - weekStart + 7) % 7;
  return Array.from({ length: 42 }, (_, i) => dayOf(y, m, 1 - offset + i));
}

export interface DateRangePickerProps {
  value: DateRange;
  onChange: (value: DateRange) => void;
  className?: string;
  "aria-label"?: string;
}

/**
 * Range picker with Ant Design interaction: pick start then end (order-insensitive),
 * hover preview, two linked months, month/year panels, quick ranges, keyboard grid.
 * Escape discards the draft; clicking outside keeps a complete draft.
 */
export function DateRangePicker({ value, onChange, className, "aria-label": ariaLabel }: DateRangePickerProps) {
  const { t, locale } = useI18n();
  const tag = locale === "zh" ? "zh-CN" : "en-US";
  const weekStart = locale === "zh" ? 1 : 0;

  const [open, setOpen] = useState(false);
  const [active, setActive] = useState<0 | 1>(0);
  const [draft, setDraft] = useState<DateRange>(value);
  const [hover, setHover] = useState<Day | null>(null);
  const [preset, setPreset] = useState<DateRange | null>(null);
  const [view, setView] = useState<Month>(() => monthOf(today()));
  const [mode, setMode] = useState<Mode>("date");
  const [modePanel, setModePanel] = useState<0 | 1>(0);
  const [pickerYear, setPickerYear] = useState(0);
  const [focusDay, setFocusDay] = useState<Day>(today);

  const anchorRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const partRefs = [useRef<HTMLButtonElement>(null), useRef<HTMLButtonElement>(null)] as const;
  const keyboardMove = useRef(false);
  const restoreFocus = useRef(false);
  const opener = useRef<0 | 1>(0);

  const fmt = useMemo(() => ({
    title: new Intl.DateTimeFormat(tag, { year: "numeric", month: "long" }),
    full: new Intl.DateTimeFormat(tag, { dateStyle: "full" }),
    monthShort: new Intl.DateTimeFormat(tag, { month: "short" }),
    weekday: new Intl.DateTimeFormat(tag, { weekday: locale === "zh" ? "narrow" : "short" }),
  }), [tag, locale]);

  const weekdays = useMemo(
    () => Array.from({ length: 7 }, (_, i) => {
      const label = fmt.weekday.format(new Date(2024, 0, 7 + weekStart + i)); // 2024-01-07 is a Sunday
      return locale === "zh" ? label : label.slice(0, 2);
    }),
    [fmt, weekStart, locale],
  );

  const presets: [string, DateRange][] = useMemo(() => {
    const now = today();
    const cur = monthOf(now);
    const prev = addMonths(cur, -1);
    return [
      [t("datePicker.today"), [now, now]],
      [t("datePicker.last7Days"), [addDays(now, -6), now]],
      [t("datePicker.last30Days"), [addDays(now, -29), now]],
      [t("datePicker.thisMonth"), [dayOf(cur.y, cur.m, 1), dayOf(cur.y, cur.m + 1, 0)]],
      [t("datePicker.lastMonth"), [dayOf(prev.y, prev.m, 1), dayOf(prev.y, prev.m + 1, 0)]],
    ];
  }, [t]);

  // Keyboard navigation moves focus after the grid re-renders with the new month.
  useEffect(() => {
    if (!keyboardMove.current) return;
    keyboardMove.current = false;
    contentRef.current?.querySelector<HTMLButtonElement>(`[data-day="${focusDay}"]`)?.focus();
  }, [focusDay, view]);

  function openAt(part: 0 | 1) {
    setActive(part);
    if (open) return;
    opener.current = part;
    const anchor = value[part] || value[0] || value[1] || today();
    let left = monthOf(value[0] || anchor);
    if (part === 1 && value[1] && monthIndex(monthOf(value[1])) > monthIndex(left) + 1) left = addMonths(monthOf(value[1]), -1);
    setDraft(value);
    setView(left);
    setMode("date");
    setFocusDay(anchor);
    setHover(null);
    setPreset(null);
    setOpen(true);
  }

  function close(commitDraft: boolean, refocus: boolean) {
    if (commitDraft && draft[0] && draft[1] && (draft[0] !== value[0] || draft[1] !== value[1])) onChange(draft);
    restoreFocus.current = refocus;
    setOpen(false);
    setHover(null);
    setPreset(null);
  }

  function commit(next: DateRange) {
    setDraft(next);
    onChange(next);
    restoreFocus.current = true;
    setOpen(false);
    setHover(null);
    setPreset(null);
  }

  function pick(day: Day) {
    if (active === 0) {
      setDraft([day, draft[1] && day <= draft[1] ? draft[1] : ""]);
      setActive(1);
    } else if (!draft[0]) {
      setDraft(["", day]);
      setActive(0);
    } else {
      commit(sorted(draft[0], day));
    }
    setFocusDay(day);
  }

  function ensureVisible(day: Day) {
    const idx = monthIndex(monthOf(day));
    if (idx < monthIndex(view)) setView(monthOf(day));
    else if (idx > monthIndex(view) + 1) setView(addMonths(monthOf(day), -1));
  }

  function onGridKey(event: KeyboardEvent<HTMLDivElement>) {
    if (!(event.target instanceof HTMLElement) || !event.target.dataset.day) return;
    const steps: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };
    let next: Day | null = null;
    if (event.key in steps) next = addDays(focusDay, steps[event.key] ?? 0);
    else if (event.key === "Home") next = addDays(focusDay, -((parse(focusDay).getDay() - weekStart + 7) % 7));
    else if (event.key === "End") next = addDays(focusDay, 6 - ((parse(focusDay).getDay() - weekStart + 7) % 7));
    else if (event.key === "PageUp") next = addMonthsToDay(focusDay, event.shiftKey ? -12 : -1);
    else if (event.key === "PageDown") next = addMonthsToDay(focusDay, event.shiftKey ? 12 : 1);
    if (!next) return;
    event.preventDefault();
    keyboardMove.current = true;
    setFocusDay(next);
    setHover(next);
    ensureVisible(next);
  }

  // Ranges shown in the grid: the committed/draft range, plus a dashed preview while picking.
  const shown: DateRange | null = preset ?? (draft[0] && draft[1] ? draft : null);
  const fixed = active === 1 ? draft[0] : draft[1];
  const preview: DateRange | null = !preset && hover && fixed ? sorted(fixed, hover) : null;
  const endpoints = new Set([...(preset ?? draft), ...(preview && hover ? [hover] : [])].filter(Boolean));

  const todayDay = today();
  const visibleMonths = [view, addMonths(view, 1)];
  const focusVisible = visibleMonths.some((mo) => monthIndex(mo) === monthIndex(monthOf(focusDay)));
  const tabbableDay = focusVisible ? focusDay : dayOf(view.y, view.m, 1);

  function navButton(label: string, onClick: () => void, icon: ReactNode, className?: string) {
    return (
      <button
        type="button"
        aria-label={label}
        title={label}
        onClick={onClick}
        className={cn("grid size-7 place-items-center rounded-sm text-faint-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:-outline-offset-1", className)}
      >
        {icon}
      </button>
    );
  }

  const headerLink = "rounded-sm px-1 font-semibold transition-colors duration-100 hover:text-primary focus-visible:-outline-offset-1";

  function renderDatePanel(month: Month, index: 0 | 1) {
    const days = monthGrid(month, weekStart);
    const title = fmt.title.formatToParts(new Date(month.y, month.m, 1));
    return (
      <div key={index} className={cn("w-[17.5rem] p-3", index === 1 && "hidden border-l sm:block")}>
        <div className="mb-2 flex h-7 items-center gap-0.5">
          <span className={cn("flex gap-0.5", index === 1 && "invisible")}>
            {navButton(t("datePicker.prevYear"), () => setView(addMonths(view, -12)), <ChevronsLeftIcon className="size-4" />)}
            {navButton(t("datePicker.prevMonth"), () => setView(addMonths(view, -1)), <ChevronLeftIcon className="size-4" />)}
          </span>
          <div className="flex flex-1 items-center justify-center text-sm" aria-live="polite">
            {title.map((part, i) =>
              part.type === "year" ? (
                <button key={i} type="button" className={headerLink} aria-label={`${t("datePicker.chooseYear")} ${part.value}`} onClick={() => { setPickerYear(month.y); setModePanel(index); setMode("year"); }}>{part.value}</button>
              ) : part.type === "month" ? (
                <button key={i} type="button" className={headerLink} aria-label={`${t("datePicker.chooseMonth")} ${part.value}`} onClick={() => { setPickerYear(month.y); setModePanel(index); setMode("month"); }}>{part.value}</button>
              ) : (
                <span key={i} className="font-semibold">{part.value.trim()}</span>
              ),
            )}
          </div>
          <span className={cn("flex gap-0.5", index === 0 && "sm:invisible")}>
            {navButton(t("datePicker.nextMonth"), () => setView(addMonths(view, 1)), <ChevronRightIcon className="size-4" />)}
            {navButton(t("datePicker.nextYear"), () => setView(addMonths(view, 12)), <ChevronsRightIcon className="size-4" />)}
          </span>
        </div>
        <table role="grid" aria-label={fmt.title.format(new Date(month.y, month.m, 1))} className="w-full table-fixed border-collapse text-sm">
          <thead>
            <tr>
              {weekdays.map((w) => (
                <th key={w} scope="col" className="h-8 text-center text-xs font-normal text-muted-foreground">{w}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {Array.from({ length: 6 }, (_, row) => (
              <tr key={row}>
                {days.slice(row * 7, row * 7 + 7).map((day) => {
                  const inMonth = monthIndex(monthOf(day)) === monthIndex(month);
                  if (!inMonth) {
                    return (
                      <td key={day} role="gridcell" className="h-8 p-0 text-center">
                        <button type="button" tabIndex={-1} aria-hidden="true" onClick={() => pick(day)} className="size-7 rounded-sm text-faint-foreground/60 transition-colors duration-100 hover:bg-accent">
                          {parse(day).getDate()}
                        </button>
                      </td>
                    );
                  }
                  const isEndpoint = endpoints.has(day);
                  const band = shown && day >= shown[0] && day <= shown[1] && shown[0] !== shown[1];
                  const dash = preview && day >= preview[0] && day <= preview[1] && preview[0] !== preview[1];
                  const edge = (r: DateRange) => (day === r[0] ? "start" : day === r[1] ? "end" : "mid");
                  return (
                    <td key={day} role="gridcell" aria-selected={isEndpoint || !!band} className="relative h-8 p-0 text-center">
                      {band && (
                        <span aria-hidden="true" className={cn("absolute inset-y-0.5 bg-primary/10", edge(shown) === "start" ? "start-1/2 end-0" : edge(shown) === "end" ? "start-0 end-1/2" : "inset-x-0")} />
                      )}
                      {dash && (
                        <span aria-hidden="true" className={cn("absolute inset-y-0.5 border-y border-dashed border-primary/60", edge(preview) === "start" ? "start-1/2 end-0 border-s rounded-s-sm" : edge(preview) === "end" ? "start-0 end-1/2 border-e rounded-e-sm" : "inset-x-0")} />
                      )}
                      <button
                        type="button"
                        data-day={day}
                        tabIndex={day === tabbableDay ? 0 : -1}
                        aria-label={fmt.full.format(parse(day))}
                        aria-current={day === todayDay ? "date" : undefined}
                        onClick={() => pick(day)}
                        onMouseEnter={() => setHover(day)}
                        onFocus={() => setFocusDay(day)}
                        className={cn(
                          "relative size-7 rounded-sm border border-transparent tabular-nums transition-colors duration-100 focus-visible:outline-offset-1",
                          isEndpoint ? "bg-action font-medium text-action-foreground" : "hover:bg-accent",
                          !isEndpoint && day === todayDay && "border-primary text-primary",
                        )}
                      >
                        {parse(day).getDate()}
                      </button>
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  }

  function renderPicker() {
    const isYear = mode === "year";
    const decade = Math.floor(pickerYear / 10) * 10;
    const cells = isYear
      ? Array.from({ length: 12 }, (_, i) => decade - 1 + i)
      : Array.from({ length: 12 }, (_, i) => i);
    const selected = [draft[0], draft[1]].filter(Boolean).map(monthOf);
    const now = monthOf(todayDay);
    return (
      <div className="w-[17.5rem] p-3">
        <div className="mb-2 flex h-7 items-center gap-0.5">
          {navButton(t(isYear ? "datePicker.prevDecade" : "datePicker.prevYear"), () => setPickerYear(pickerYear - (isYear ? 10 : 1)), <ChevronsLeftIcon className="size-4" />)}
          <div className="flex flex-1 justify-center text-sm" aria-live="polite">
            {isYear ? (
              <span className="font-semibold tabular-nums">{decade}–{decade + 9}</span>
            ) : (
              <button type="button" className={cn(headerLink, "tabular-nums")} aria-label={`${t("datePicker.chooseYear")} ${pickerYear}`} onClick={() => setMode("year")}>{pickerYear}</button>
            )}
          </div>
          {navButton(t(isYear ? "datePicker.nextDecade" : "datePicker.nextYear"), () => setPickerYear(pickerYear + (isYear ? 10 : 1)), <ChevronsRightIcon className="size-4" />)}
        </div>
        <div className="grid grid-cols-3 gap-x-2 gap-y-4 py-3">
          {cells.map((cell) => {
            const label = isYear ? String(cell) : fmt.monthShort.format(new Date(pickerYear, cell, 1));
            const outside = isYear && (cell < decade || cell > decade + 9);
            const isSelected = isYear
              ? selected.some((s) => s.y === cell)
              : selected.some((s) => s.y === pickerYear && s.m === cell);
            const isNow = isYear ? now.y === cell : now.y === pickerYear && now.m === cell;
            return (
              <button
                key={cell}
                type="button"
                onClick={() => {
                  if (isYear) {
                    setPickerYear(cell);
                    setMode("month");
                    return;
                  }
                  const target = { y: pickerYear, m: cell };
                  setView(modePanel === 0 ? target : addMonths(target, -1));
                  setMode("date");
                }}
                className={cn(
                  "mx-auto h-7 w-16 rounded-sm border border-transparent text-sm tabular-nums transition-colors duration-100 focus-visible:outline-offset-1",
                  isSelected ? "bg-action font-medium text-action-foreground" : "hover:bg-accent",
                  !isSelected && isNow && "border-primary text-primary",
                  outside && !isSelected && "text-faint-foreground",
                )}
              >
                {label}
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  const placeholders = [t("datePicker.start"), t("datePicker.end")] as const;
  const hasValue = !!(value[0] || value[1]);
  const showing = open ? draft : value;

  return (
    <Popover open={open} onOpenChange={(next) => { if (!next) close(true, false); }}>
      <PopoverAnchor asChild>
        <div
          ref={anchorRef}
          role="group"
          aria-label={ariaLabel ?? t("datePicker.range")}
          data-open={open || undefined}
          className={cn(
            "group/range relative inline-flex h-8 w-64 max-w-full items-center gap-1.5 rounded-sm border border-input bg-card ps-2.5 pe-2 text-sm shadow-[0_1px_2px_0_rgb(0_0_0/0.04)] transition-colors duration-150 hover:border-input-hover focus-within:border-ring data-open:border-ring pointer-coarse:h-10",
            className,
          )}
        >
          {([0, 1] as const).map((part) => (
            <span key={part} className="contents">
              {part === 1 && <MoveRightIcon aria-hidden="true" className="size-3.5 shrink-0 text-faint-foreground" />}
              <button
                ref={partRefs[part]}
                type="button"
                aria-label={showing[part] ? `${placeholders[part]} ${showing[part]}` : placeholders[part]}
                aria-haspopup="dialog"
                aria-expanded={open && active === part}
                data-active={open && active === part ? "" : undefined}
                onClick={() => openAt(part)}
                onKeyDown={(event) => {
                  if (event.key === "ArrowDown" && !open) {
                    event.preventDefault();
                    openAt(part);
                  }
                }}
                className={cn(
                  "relative h-full min-w-0 flex-1 truncate text-start tabular-nums outline-none focus-visible:outline-none",
                  "after:absolute after:inset-x-0 after:-bottom-px after:border-b-2 after:border-primary after:opacity-0 after:transition-opacity after:duration-150 data-active:after:opacity-100 focus-visible:after:opacity-100",
                  showing[part] ? "text-foreground" : "text-faint-foreground",
                )}
              >
                {showing[part] || placeholders[part]}
              </button>
            </span>
          ))}
          <span className="relative grid size-4 shrink-0 place-items-center">
            <CalendarIcon aria-hidden="true" className={cn("size-4 text-faint-foreground transition-opacity duration-150", hasValue && "group-hover/range:opacity-0 group-focus-within/range:opacity-0")} />
            {hasValue && (
              <button
                type="button"
                aria-label={t("datePicker.clear")}
                onClick={() => {
                  setDraft(["", ""]);
                  onChange(["", ""]);
                  if (open) close(false, true);
                }}
                className="absolute inset-0 grid place-items-center rounded-full text-faint-foreground opacity-0 transition-opacity duration-150 group-hover/range:opacity-100 group-focus-within/range:opacity-100 hover:text-muted-foreground focus-visible:opacity-100"
              >
                <XCircleIcon className="size-4" />
              </button>
            )}
          </span>
        </div>
      </PopoverAnchor>
      <PopoverContent
        ref={contentRef}
        aria-label={t("datePicker.calendar")}
        className="flex p-0"
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          contentRef.current?.querySelector<HTMLButtonElement>('[data-day][tabindex="0"]')?.focus({ preventScroll: true });
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          if (restoreFocus.current) partRefs[opener.current].current?.focus();
        }}
        onEscapeKeyDown={(event) => {
          event.preventDefault();
          close(false, true);
        }}
        onInteractOutside={(event) => {
          if (event.target instanceof Node && anchorRef.current?.contains(event.target)) event.preventDefault();
        }}
      >
        <ul aria-label={t("datePicker.presets")} className="hidden w-28 shrink-0 flex-col gap-px border-e p-2 sm:flex">
          {presets.map(([label, range]) => (
            <li key={label}>
              <button
                type="button"
                onClick={() => commit(range)}
                onMouseEnter={() => setPreset(range)}
                onMouseLeave={() => setPreset(null)}
                onFocus={() => setPreset(range)}
                onBlur={() => setPreset(null)}
                className={cn(
                  "w-full rounded-sm px-2 py-1 text-start text-sm transition-colors duration-100 hover:bg-primary/8 hover:text-primary focus-visible:-outline-offset-1",
                  draft[0] === range[0] && draft[1] === range[1] && "text-primary",
                )}
              >
                {label}
              </button>
            </li>
          ))}
        </ul>
        <div className="flex" onKeyDown={mode === "date" ? onGridKey : undefined} onMouseLeave={() => setHover(null)}>
          {mode === "date" ? visibleMonths.map((month, i) => renderDatePanel(month, i as 0 | 1)) : renderPicker()}
        </div>
      </PopoverContent>
    </Popover>
  );
}
