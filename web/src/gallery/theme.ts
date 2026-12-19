import { telegramTheme } from "../../e2e/support/matrix";
import { applyThemeParams } from "../features/telegram/client";

export const THEMES = ["system", "light", "dark", "telegramLight", "telegramDark"] as const;
export type GalleryTheme = (typeof THEMES)[number];

export const DENSITIES = ["comfortable", "compact"] as const;
export type GalleryDensity = (typeof DENSITIES)[number];

/** KIN-431: shows the page in a density; compact tightens a desktop view only, a touch screen keeps its 44 px targets. */
export function showDensity(density: GalleryDensity, root = document.documentElement) {
  if (density === "compact") root.dataset.density = "compact";
  else delete root.dataset.density;
}

/** Shows the page in a theme, Telegram's own ones included; "system" follows the device. */
export function showTheme(theme: GalleryTheme, root = document.documentElement) {
  for (const name of [...root.style].filter((p) => p.startsWith("--tg-theme-"))) root.style.removeProperty(name);
  delete root.dataset.theme;
  if (theme === "telegramLight" || theme === "telegramDark") applyThemeParams(JSON.stringify(telegramTheme[theme === "telegramDark" ? "dark" : "light"]), root);
  else if (theme !== "system") root.dataset.theme = theme;
}
