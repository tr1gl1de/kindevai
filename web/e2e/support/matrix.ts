// KIN-155: the visual matrix. Every project renders every screen (except where a screen opts out, see screens.ts).
// A project's name is its baseline folder: e2e/__screenshots__/<name>/<screen>.png.

export type Theme = "light" | "dark";
export type Lang = "en" | "ru";

export interface Variant {
  name: string;
  viewport: { width: number; height: number };
  theme: Theme;
  lang: Lang;
  /** Phone-class device: touch, mobile viewport meta. */
  mobile: boolean;
  /** Opened as a Telegram Mini App (launch data + Telegram theme params in the URL fragment). */
  miniApp: boolean;
}

const desktop = { width: 1440, height: 900 };
const tablet = { width: 834, height: 1112 };
const mobile = { width: 390, height: 844 };
const miniApp = { width: 390, height: 720 };

function variant(size: string, viewport: Variant["viewport"], theme: Theme, lang: Lang, phone = false, tg = false): Variant {
  return { name: `${size}-${theme}-${lang}`, viewport, theme, lang, mobile: phone, miniApp: tg };
}

export const matrix: Variant[] = [
  ...(["light", "dark"] as const).flatMap((theme) => [
    variant("desktop", desktop, theme, "en"),
    variant("tablet", tablet, theme, "en"),
    variant("mobile", mobile, theme, "en", true),
    variant("desktop", desktop, theme, "ru"),
    variant("mobile", mobile, theme, "ru", true),
    variant("miniapp", miniApp, theme, "en", true, true),
  ]),
];

/** Telegram's own default theme params (light/dark), as a client sends them in tgWebAppThemeParams. */
export const telegramTheme: Record<Theme, Record<string, string>> = {
  light: {
    bg_color: "#ffffff",
    text_color: "#000000",
    hint_color: "#707579",
    link_color: "#3390ec",
    button_color: "#3390ec",
    button_text_color: "#ffffff",
    secondary_bg_color: "#f4f4f5",
  },
  dark: {
    bg_color: "#212121",
    text_color: "#ffffff",
    hint_color: "#aaaaaa",
    link_color: "#8774e1",
    button_color: "#8774e1",
    button_text_color: "#ffffff",
    secondary_bg_color: "#0f0f0f",
  },
};
