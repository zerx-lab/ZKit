import { createContext, use, useEffect, useLayoutEffect, useState, type ReactNode } from "react";

export type Theme = "light" | "dark";
type ThemeMode = Theme | "system";

// Implemented by the blocking startup script in public/theme-init.js.
declare global {
  interface Window {
    zkitTheme: {
      modeKey: string;
      accentKey: string;
      defaultAccent: string;
      systemTheme: MediaQueryList;
      normalizeAccent: (value: string) => string | null;
      readMode: () => ThemeMode;
      readAccent: () => string;
      store: (key: string, value: string | null) => void;
      applyTheme: (theme: Theme) => void;
      applyAccent: (accent: string) => void;
    };
  }
}

interface ThemeContextValue {
  theme: Theme;
  mode: ThemeMode;
  setTheme: (mode: ThemeMode) => void;
  accent: string;
  defaultAccent: string;
  setAccent: (accent: string) => boolean;
  resetAccent: () => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
  const preferences = window.zkitTheme;
  const { defaultAccent, systemTheme } = preferences;
  const [mode, setMode] = useState(preferences.readMode);
  const [accent, setAccentState] = useState(preferences.readAccent);
  const [systemDark, setSystemDark] = useState(() => systemTheme.matches);
  const theme = mode === "system" ? (systemDark ? "dark" : "light") : mode;

  useEffect(() => {
    const onSystemChange = (event: MediaQueryListEvent) => setSystemDark(event.matches);
    const onStorageChange = (event: StorageEvent) => {
      if (event.key === null || event.key === preferences.modeKey) {
        setMode(preferences.readMode());
      }
      if (event.key === null || event.key === preferences.accentKey) {
        setAccentState(preferences.readAccent());
      }
    };
    systemTheme.addEventListener("change", onSystemChange);
    window.addEventListener("storage", onStorageChange);
    return () => {
      systemTheme.removeEventListener("change", onSystemChange);
      window.removeEventListener("storage", onStorageChange);
    };
  }, [preferences, systemTheme]);

  useLayoutEffect(() => preferences.applyTheme(theme), [preferences, theme]);
  useLayoutEffect(() => preferences.applyAccent(accent), [preferences, accent]);

  function setTheme(next: ThemeMode) {
    preferences.store(preferences.modeKey, next === "system" ? null : next);
    setMode(next);
  }

  function setAccent(value: string) {
    const next = preferences.normalizeAccent(value);
    if (next === null) return false;
    preferences.store(preferences.accentKey, next === defaultAccent ? null : next);
    setAccentState(next);
    return true;
  }

  return (
    <ThemeContext value={{
      theme,
      mode,
      setTheme,
      accent,
      defaultAccent,
      setAccent,
      resetAccent: () => setAccent(defaultAccent),
    }}>
      {children}
    </ThemeContext>
  );
}

export function useTheme(): ThemeContextValue {
  const ctx = use(ThemeContext);
  if (!ctx) {
    throw new Error("useTheme must be used within ThemeProvider");
  }
  return ctx;
}
