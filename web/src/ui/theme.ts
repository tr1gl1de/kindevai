/**
 * The colour theme the user picked in the user menu (KIN-157): "system" follows prefers-color-scheme, "light" and
 * "dark" set data-theme on <html>, which styles.css already honours. Stored per browser; in the Telegram Mini App the
 * theme comes from Telegram (webapp.ts) and this choice is neither shown nor applied.
 */
export type ThemeChoice = "system" | "light" | "dark";
export const THEMES: readonly ThemeChoice[] = ["system", "light", "dark"];
export const THEME_KEY = "kindevai.theme";
/** The header's colour (--surface in tokens.css) per theme. */
const BAR = { light: "#ffffff", dark: "#242420" };

export function readTheme(): ThemeChoice {
  try {
    const v = window.localStorage.getItem(THEME_KEY);
    return v === "light" || v === "dark" ? v : "system";
  } catch {
    return "system"; // storage blocked
  }
}

export function applyTheme(choice: ThemeChoice, root: HTMLElement = document.documentElement) {
  if (choice === "system") delete root.dataset.theme;
  else root.dataset.theme = choice;
  // The browser's bar (index.html) has one colour per system theme; a chosen theme wins over both.
  for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
    const scheme = choice === "system" ? (meta.getAttribute("media")?.includes("dark") ? "dark" : "light") : choice;
    meta.setAttribute("content", BAR[scheme]);
  }
}

export function saveTheme(choice: ThemeChoice) {
  applyTheme(choice);
  try {
    if (choice === "system") window.localStorage.removeItem(THEME_KEY);
    else window.localStorage.setItem(THEME_KEY, choice);
  } catch {
    // storage blocked: the choice lasts for this page view
  }
}
