// This blocking external script applies saved preferences before the app paints.
(function () {
  const modeKey = "zerx.theme";
  const accentKey = "zerx.accent";
  const defaultAccent = "#1677ff";
  const systemTheme = window.matchMedia("(prefers-color-scheme: dark)");
  const root = document.documentElement;

  function read(key) {
    try {
      return localStorage.getItem(key);
    } catch {
      return null;
    }
  }

  function store(key, value) {
    try {
      if (value === null) localStorage.removeItem(key);
      else localStorage.setItem(key, value);
    } catch {
      // The current page can still use the preference when storage is blocked.
    }
  }

  function readMode() {
    const mode = read(modeKey);
    return mode === "light" || mode === "dark" ? mode : "system";
  }

  function normalizeAccent(value) {
    const hex = value.trim().replace(/^#/, "").toLowerCase();
    if (/^[\da-f]{6}$/.test(hex)) return `#${hex}`;
    if (/^[\da-f]{3}$/.test(hex)) return `#${hex[0]}${hex[0]}${hex[1]}${hex[1]}${hex[2]}${hex[2]}`;
    return null;
  }

  function readAccent() {
    return normalizeAccent(read(accentKey) ?? "") ?? defaultAccent;
  }

  function applyTheme(theme) {
    root.classList.toggle("dark", theme === "dark");
    root.style.colorScheme = theme;
  }

  function linearChannel(color, offset) {
    const channel = Number.parseInt(color.slice(offset, offset + 2), 16) / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  }

  function hexChannel(linear) {
    const channel = linear <= 0.0031308 ? linear * 12.92 : 1.055 * linear ** (1 / 2.4) - 0.055;
    return Math.round(channel * 255).toString(16).padStart(2, "0");
  }

  function applyAccent(accent) {
    if (root.style.getPropertyValue("--primary") === accent) return;

    const red = linearChannel(accent, 1);
    const green = linearChannel(accent, 3);
    const blue = linearChannel(accent, 5);
    const luminance = 0.2126 * red + 0.7152 * green + 0.0722 * blue;
    function toward(endpoint, target) {
      const weight = (target - luminance) / (endpoint - luminance);
      const mix = (channel) => hexChannel(channel + (endpoint - channel) * weight);
      return `#${mix(red)}${mix(green)}${mix(blue)}`;
    }

    // Preserve the exact fill. Limit surface text luminance to leave room for tinted wells.
    root.style.setProperty("--primary", accent);
    root.style.setProperty("--primary-foreground-fallback", luminance >= 0.17913 ? "#000000" : "#ffffff");
    root.style.setProperty("--primary-text-light", luminance <= 0.1 ? accent : toward(0, 0.1));
    root.style.setProperty("--primary-text-dark", luminance >= 0.42 ? accent : toward(1, 0.42));
  }

  const mode = readMode();
  applyTheme(mode === "system" ? (systemTheme.matches ? "dark" : "light") : mode);
  applyAccent(readAccent());

  // Share the startup path with React so live changes and reloads produce the same palette.
  window.zkitTheme = {
    modeKey,
    accentKey,
    defaultAccent,
    systemTheme,
    normalizeAccent,
    readMode,
    readAccent,
    store,
    applyTheme,
    applyAccent,
  };
})();
