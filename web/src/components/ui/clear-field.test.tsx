import { act, fireEvent, render, screen } from "@testing-library/react";
import { createRef, useState, type ReactNode } from "react";
import { beforeEach, expect, it, vi } from "vitest";

import { I18nProvider } from "@/lib/i18n";

import { Input } from "./input";
import { Textarea } from "./textarea";

beforeEach(() => {
  localStorage.setItem("zerx.locale", "en");
});

function Provider({ children }: { children: ReactNode }) {
  return <I18nProvider>{children}</I18nProvider>;
}

it("clears a controlled search field through onChange before calling onClear", async () => {
  const ref = createRef<HTMLInputElement>();
  const edits: string[] = [];
  const onSubmit = vi.fn((event: React.SubmitEvent) => event.preventDefault());

  function SearchForm() {
    const [value, setValue] = useState("initial query");
    return (
      <form onSubmit={onSubmit}>
        <Input
          type="search"
          aria-label="Search"
          ref={ref}
          value={value}
          onChange={(event) => {
            const next = event.currentTarget.value;
            edits.push(`change:${next}`);
            setValue(next);
          }}
          onClear={() => edits.push("clear")}
        />
      </form>
    );
  }

  render(<SearchForm />, { wrapper: Provider });
  const input = screen.getByRole("searchbox", { name: "Search" });
  const clear = screen.getByRole("button", { name: "Clear input" });

  await act(async () => {
    clear.focus();
    fireEvent.click(clear);
  });

  expect(edits).toEqual(["change:", "clear"]);
  expect(ref.current).toBe(input);
  expect(input).toHaveValue("");
  expect(input).toHaveFocus();
  expect(clear).not.toBeInTheDocument();
  expect(onSubmit).not.toHaveBeenCalled();
});

it("resets other filters from an empty search field and returns focus", () => {
  const onInput = vi.fn();
  const onChange = vi.fn();

  function SearchFilters() {
    const [status, setStatus] = useState("active");
    return (
      <>
        <Input
          type="search"
          aria-label="Search"
          value=""
          onInput={onInput}
          onChange={onChange}
          resetActive={status !== ""}
          clearLabel="Reset filters"
          onClear={() => setStatus("")}
        />
        <select aria-label="Status" value={status} onChange={(event) => setStatus(event.target.value)}>
          <option value="">All</option>
          <option value="active">Active</option>
        </select>
      </>
    );
  }

  render(<SearchFilters />, { wrapper: Provider });
  const reset = screen.getByRole("button", { name: "Reset filters" });
  reset.focus();
  fireEvent.click(reset);

  expect(screen.getByRole("combobox", { name: "Status" })).toHaveValue("");
  expect(screen.getByRole("searchbox", { name: "Search" })).toHaveFocus();
  expect(reset).not.toBeInTheDocument();
  expect(onInput).not.toHaveBeenCalled();
  expect(onChange).not.toHaveBeenCalled();
});

it("clears an uncontrolled field, then follows native form reset", async () => {
  const onChange = vi.fn();
  render(
    <>
      <form id="profile"><button type="reset">Restore defaults</button></form>
      <Input
        form="profile"
        aria-label="Name"
        defaultValue="Ada"
        onChange={(event) => onChange(event.target.value)}
      />
    </>,
    { wrapper: Provider },
  );

  const input = screen.getByRole("textbox", { name: "Name" });
  fireEvent.click(screen.getByRole("button", { name: "Clear input" }));
  expect(input).toHaveValue("");
  expect(screen.queryByRole("button", { name: "Clear input" })).not.toBeInTheDocument();
  expect(onChange).toHaveBeenCalledExactlyOnceWith("");

  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Restore defaults" })));
  expect(input).toHaveValue("Ada");
  expect(screen.getByRole("button", { name: "Clear input" })).toBeInTheDocument();
  expect(onChange).toHaveBeenCalledTimes(1);
});

it("clears all textarea lines and preserves callback ref cleanup", () => {
  const onInput = vi.fn();
  const onChange = vi.fn();
  const release = vi.fn();
  const ref = vi.fn((node: HTMLTextAreaElement | null) => node ? release : undefined);
  const { unmount } = render(
    <Textarea
      aria-label="Notes"
      ref={ref}
      onInput={(event) => onInput(event.currentTarget.value)}
      onChange={(event) => onChange(event.currentTarget.value)}
    />,
    { wrapper: Provider },
  );

  const notes = screen.getByRole("textbox", { name: "Notes" });
  expect(screen.queryByRole("button", { name: "Clear input" })).not.toBeInTheDocument();
  fireEvent.input(notes, { target: { value: "one\ntwo" } });
  fireEvent.click(screen.getByRole("button", { name: "Clear input" }));

  expect(notes).toHaveValue("");
  expect(notes).toHaveFocus();
  expect(onInput.mock.calls).toEqual([["one\ntwo"], [""]]);
  expect(onChange.mock.calls).toEqual([["one\ntwo"], [""]]);
  expect(ref).toHaveBeenCalledExactlyOnceWith(notes);
  unmount();
  expect(release).toHaveBeenCalledTimes(1);
});

it("hides clear for read-only, disabled, and non-clearable controls", () => {
  render(
    <>
      <Input disabled defaultValue="disabled" />
      <Input readOnly defaultValue="read only" />
      <Input type="color" defaultValue="#1677ff" />
      <Textarea disabled defaultValue="disabled" />
      <Textarea readOnly defaultValue="read only" />
    </>,
    { wrapper: Provider },
  );

  expect(screen.queryByRole("button", { name: "Clear input" })).not.toBeInTheDocument();
});

it("keeps the clear button when a controlled owner retains its value", async () => {
  render(<Input value="retained" onChange={() => {}} />, { wrapper: Provider });

  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Clear input" })));

  expect(screen.getByRole("textbox")).toHaveValue("retained");
  expect(screen.getByRole("button", { name: "Clear input" })).toBeInTheDocument();
});
