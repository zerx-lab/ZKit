import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { I18nProvider } from "@/lib/i18n";

import { DateRangePicker, type DateRange } from "./date-range-picker";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(2026, 11, 6, 12));
  localStorage.setItem("zerx.locale", "en");
});

afterEach(() => {
  vi.useRealTimers();
});

function renderPicker(initial: DateRange = ["", ""]) {
  const onChange = vi.fn();
  function Harness() {
    const [value, setValue] = useState<DateRange>(initial);
    return (
      <DateRangePicker
        value={value}
        onChange={(next) => {
          onChange(next);
          setValue(next);
        }}
      />
    );
  }
  render(<I18nProvider><Harness /></I18nProvider>);
  return onChange;
}

const day = (name: string) => within(screen.getByRole("dialog")).getByRole("button", { name });

it("orders a range picked end-first and closes after the second pick", () => {
  const onChange = renderPicker();
  fireEvent.click(screen.getByRole("button", { name: "Start date" }));

  fireEvent.click(day("Friday, December 18, 2026"));
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.click(day("Thursday, December 3, 2026"));

  expect(onChange).toHaveBeenCalledExactlyOnceWith(["2026-12-03", "2026-12-18"]);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "End date 2026-12-18" })).toBeInTheDocument();
});

it("discards a half-picked or edited draft on Escape", async () => {
  const onChange = renderPicker(["2026-12-01", "2026-12-05"]);
  fireEvent.click(screen.getByRole("button", { name: "Start date 2026-12-01" }));
  fireEvent.click(day("Monday, December 7, 2026"));
  fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });

  expect(onChange).not.toHaveBeenCalled();
  // Radix restores focus on the tick after the popover unmounts.
  await waitFor(() => expect(screen.getByRole("button", { name: "Start date 2026-12-01" })).toHaveFocus());
});

it("applies a quick range and clears both dates", () => {
  const onChange = renderPicker();
  fireEvent.click(screen.getByRole("button", { name: "End date" }));
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Last 7 days" }));
  expect(onChange).toHaveBeenLastCalledWith(["2026-11-30", "2026-12-06"]);

  fireEvent.click(screen.getByRole("button", { name: "Clear dates" }));
  expect(onChange).toHaveBeenLastCalledWith(["", ""]);
});

it("keeps the clamped day when paging months by keyboard", () => {
  renderPicker(["2027-01-31", "2027-01-31"]);
  fireEvent.click(screen.getByRole("button", { name: "Start date 2027-01-31" }));
  const jan31 = day("Sunday, January 31, 2027");
  expect(jan31).toHaveFocus();

  fireEvent.keyDown(jan31, { key: "PageDown" });
  expect(day("Sunday, February 28, 2027")).toHaveFocus();
});
