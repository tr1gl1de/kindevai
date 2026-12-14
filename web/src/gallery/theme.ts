import { telegramTheme } from "../../e2e/support/matrix";
import { applyThemeParams } from "../features/telegram/webapp";

export const THEMES = ["system", "light", "dark", "telegramLight", "telegramDark"] as const;
export type GalleryTheme = (typeof THEMES)[number];

/** Shows the page in a theme, Telegram's own ones included; "system" follows the device. */
export function showTheme(theme: GalleryTheme, root = document.documentElement) {
  for (const name of [...root.style].filter((p) => p.startsWith("--tg-theme-"))) root.style.removeProperty(name);
  delete root.dataset.theme;
  if (theme === "telegramLight" || theme === "telegramDark") applyThemeParams(JSON.stringify(telegramTheme[theme === "telegramDark" ? "dark" : "light"]), root);
  else if (theme !== "system") root.dataset.theme = theme;
}
