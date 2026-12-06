/// <reference types="node" />
import { readFileSync } from "node:fs";
import { Script } from "node:vm";

import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ThemeToggle } from "@/components/theme-toggle";
import { I18nProvider } from "@/lib/i18n";
import { ThemeProvider } from "@/lib/theme";

const startup = new Script(readFileSync("public/theme-init.js", "utf8"));
const root = document.documentElement;

function boot(systemDark = false) {
  root.classList.remove("dark");
  root.removeAttribute("style");
  const media = Object.assign(new EventTarget(), { matches: systemDark });
  vi.stubGlobal("matchMedia", () => media);
  startup.runInNewContext({ localStorage, document, window });
  return media;
}

function openAppearance() {
  localStorage.setItem("zerx.locale", "en");
  const view = render(
    <I18nProvider>
      <ThemeProvider>
        <ThemeToggle />
      </ThemeProvider>
    </I18nProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Appearance" }));
  return view;
}

function contrast(first: string, second: string) {
  const luminance = (color: string) => {
    const [red = 0, green = 0, blue = 0] = (color.match(/[\da-f]{2}/gi) ?? []).map((pair) => {
      const channel = Number.parseInt(pair, 16) / 255;
      return channel <= 0.04045 ? channel / 12.92 : Math.pow((channel + 0.055) / 1.055, 2.4);
    });
    return 0.2126 * red + 0.7152 * green + 0.0722 * blue + 0.05;
  };
  const a = luminance(first);
  const b = luminance(second);
  return Math.max(a, b) / Math.min(a, b);
}

const palette = root.style;

afterEach(() => {
  root.classList.remove("dark");
  root.removeAttribute("style");
  root.removeAttribute("lang");
  Reflect.deleteProperty(window, "zkitTheme");
  vi.unstubAllGlobals();
});

describe("appearance preferences", () => {
  it("uses system mode and Ant blue before mounting React when preferences are missing or malformed", () => {
    boot(true);
    expect(root).toHaveClass("dark");
    expect(palette.colorScheme).toBe("dark");
    expect(palette.getPropertyValue("--primary")).toBe("#1677ff");

    localStorage.setItem("zerx.theme", "invalid");
    localStorage.setItem("zerx.accent", "device-cmyk(0 0 1 0)");
    boot();
    expect(root).not.toHaveClass("dark");
    expect(palette.getPropertyValue("--primary")).toBe("#1677ff");
  });

  it("accepts a native color or precise hex, reloads the choice, and resets only the accent", () => {
    boot();
    const view = openAppearance();
    const picker = screen.getByLabelText("Accent color");
    const hex = screen.getByRole("textbox", { name: "Hex color code" });
    const apply = screen.getByRole("button", { name: "Apply" });
    expect(hex).toHaveValue("#1677ff");
    expect(screen.getByRole("button", { name: "Reset accent color" })).toBeDisabled();

    fireEvent.change(picker, { target: { value: "#38b28c" } });
    expect(hex).toHaveValue("#38b28c");
    fireEvent.change(hex, { target: { value: "green" } });
    fireEvent.click(apply);
    expect(hex).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByRole("alert")).toBeVisible();
    expect(palette.getPropertyValue("--primary")).toBe("#38b28c");
    fireEvent.change(hex, { target: { value: "#F0D" } });
    fireEvent.click(apply);
    expect(picker).toHaveValue("#ff00dd");
    expect(localStorage.getItem("zerx.accent")).toBe("#ff00dd");

    fireEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect(root).toHaveClass("dark");
    expect(palette.getPropertyValue("--primary")).toBe("#ff00dd");
    view.unmount();
    boot();
    expect(root).toHaveClass("dark");
    expect(palette.getPropertyValue("--primary")).toBe("#ff00dd");

    openAppearance();
    expect(screen.getByRole("radio", { name: "Dark" })).toBeChecked();
    expect(screen.getByRole("textbox", { name: "Hex color code" })).toHaveValue("#ff00dd");
    fireEvent.click(screen.getByRole("button", { name: "Reset accent color" }));
    expect(palette.getPropertyValue("--primary")).toBe("#1677ff");
    expect(localStorage.getItem("zerx.accent")).toBeNull();
    expect(localStorage.getItem("zerx.theme")).toBe("dark");
    expect(root).toHaveClass("dark");
  });

  it("follows changes to the OS scheme only after the system option is selected", () => {
    localStorage.setItem("zerx.theme", "light");
    const media = boot();
    openAppearance();
    act(() => {
      media.matches = true;
      media.dispatchEvent(Object.assign(new Event("change"), { matches: true }));
    });
    expect(root).not.toHaveClass("dark");
    fireEvent.click(screen.getByRole("radio", { name: "System" }));
    expect(root).toHaveClass("dark");
    expect(localStorage.getItem("zerx.theme")).toBeNull();
    act(() => {
      media.matches = false;
      media.dispatchEvent(Object.assign(new Event("change"), { matches: false }));
    });
    expect(root).not.toHaveClass("dark");
  });

  it.each(["#000000", "#ffffff", "#ffff00", "#10002a", "#757575", "#1677ff"])(
    "keeps fill labels and surface accents readable with %s before React mounts",
    (accent) => {
      localStorage.setItem("zerx.accent", accent);
      boot();
      const fill = palette.getPropertyValue("--primary");
      const onFill = palette.getPropertyValue("--primary-foreground-fallback");
      const lightText = palette.getPropertyValue("--primary-text-light");
      const darkText = palette.getPropertyValue("--primary-text-dark");

      expect(fill).toBe(accent);
      expect(contrast(onFill, fill)).toBeGreaterThanOrEqual(4.5);
      // Include pure light/dark selection text and tinted surfaces in either scheme.
      for (const surface of ["#ffffff", "#e9ebef", "#d2d4d7"]) {
        expect(contrast(lightText, surface)).toBeGreaterThanOrEqual(4.5);
      }
      for (const surface of ["#000000", "#191c21", "#3d4147"]) {
        expect(contrast(darkText, surface)).toBeGreaterThanOrEqual(4.5);
      }
    },
  );
});
