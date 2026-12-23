// KIN-166: the presentation kit — what `make demo-capture` shoots and how it frames each shot in the Kindevai Brand
// System (docs/brand, KB KIN-A-25): Cream (light) or the dark ground with Charcoal, the lockup, a Honey accent.
// No soft shadows: a blurred gradient eats the 256-colour palette the PNGs are reduced to and bands the screens.
// Pure functions only (unit-tested by `make test`); kit.capture.ts drives the browser.

import type { Ids } from "../support/demo";
import type { Lang, Theme } from "../support/matrix";

export type Text = Record<Lang, string>;

/** The seeded task the timeline shot shows: completed, its pull request merged (cmd/ai-platform/demoseed.go). */
export const MERGED_TASK = "Save cards for returning customers";

export interface CaptureIds extends Ids {
  mergedTask: string;
}

export interface Hero {
  /** File name stem: docs/demo/<key>-<theme>-<lang>.png. */
  key: string;
  path: (ids: CaptureIds) => string;
  /** A heading the shot scrolls to the top of the page (under the app header), when the subject is below the fold. */
  scrollTo?: Text;
  caption: Text;
}

// Captions in the brand voice (short, active, concrete); each one states only what the screen shows.
export const heroes: Hero[] = [
  {
    key: "overview",
    path: () => "/",
    caption: {
      en: "What needs you, what runs now and what is done, on one screen",
      ru: "Что ждёт вас, что в работе и что уже готово — на одном экране",
    },
  },
  {
    key: "task-merged",
    path: (ids) => `/tasks/${ids.mergedTask}`,
    caption: {
      en: "Every task in one timeline, from the plan to the merged pull request",
      ru: "Каждая задача в одной ленте — от плана до слитого пул-реквеста",
    },
  },
  {
    key: "runner-limits",
    path: (ids) => `/machines/${ids.runner}?tab=limits`,
    scrollTo: { en: "Limits of AI programs", ru: "Лимиты программ ИИ" },
    caption: {
      en: "Your machines run AI programs on your own subscriptions, limits in view",
      ru: "Ваши машины запускают программы ИИ по вашим подпискам — лимиты на виду",
    },
  },
  {
    key: "approvals",
    path: () => "/approvals",
    caption: {
      en: "Risky changes wait for your approval",
      ru: "Рискованные изменения ждут вашего одобрения",
    },
  },
];

/** The Mini App shot: two phones, the Overview and the merged task, as Telegram opens them. */
export const miniApp = {
  key: "miniapp",
  paths: [() => "/", (ids: CaptureIds) => `/tasks/${ids.mergedTask}`],
  caption: {
    en: "Tasks and approvals in Telegram, as a Mini App",
    ru: "Задачи и решения — в Telegram, в Mini App",
  } satisfies Text,
};

export const variants: { theme: Theme; lang: Lang }[] = (["light", "dark"] as const).flatMap((theme) =>
  (["en", "ru"] as const).map((lang) => ({ theme, lang })),
);

export function heroFile(key: string, theme: Theme, lang: Lang): string {
  return `${key}-${theme}-${lang}.png`;
}

/** Brand System v1.0 colours (web/src/styles.css tokens). */
export const palette: Record<Theme, { ground: string; surface: string; text: string; muted: string; border: string }> = {
  light: { ground: "#f9f6ec", surface: "#ffffff", text: "#242420", muted: "#5c6056", border: "#d9d5c9" },
  dark: { ground: "#191916", surface: "#242420", text: "#f9f6ec", muted: "#bdbdae", border: "#46463c" },
};
export const HONEY = "#ffb928";
export const CHARCOAL = "#242420";

export const slogan: Text = {
  en: "Collective intelligence. Individual care.",
  ru: "Коллективный интеллект. Индивидуальная забота.",
};

/** Data URLs the frames embed: the page is set with setContent, so nothing is fetched. */
export interface Assets {
  lockup: Record<Theme, string>;
  avatar: string;
  /** @font-face rules of the UI font (Nunito Sans Variable) with the files inlined. */
  fontCss: string;
}

export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]!);
}

function page(a: Assets, theme: Theme, size: { width: number; height: number }, css: string, body: string): string {
  const p = palette[theme];
  return `<!DOCTYPE html><html><head><meta charset="utf-8"><style>${a.fontCss}
*{box-sizing:border-box;margin:0}
html,body{width:${size.width}px;height:${size.height}px;background:${p.ground};color:${p.text};
font-family:"Nunito Sans Variable",system-ui,sans-serif;-webkit-font-smoothing:antialiased;overflow:hidden}
.stage{position:relative;width:100%;height:100%;padding:56px 80px;display:flex;flex-direction:column}
.top{display:flex;align-items:center;justify-content:space-between;height:40px}
.top img{height:40px}
.top .slogan{font-size:18px;line-height:24px;color:${p.muted};font-weight:600}
.caption{margin-top:28px;font-size:34px;line-height:44px;font-weight:800;letter-spacing:-.01em}
.caption::after{content:"";display:block;width:72px;height:6px;border-radius:3px;background:${HONEY};margin-top:14px}
${css}</style></head><body><div class="stage"><div class="top"><img alt="Kindevai" src="${a.lockup[theme]}">
<span class="slogan">${esc(slogan[langOf(body)])}</span></div>${body}</div></body></html>`;
}

// The body carries its language in a data attribute, so page() can pick the slogan without another parameter.
function langOf(body: string): Lang {
  return /data-lang="ru"/.test(body) ? "ru" : "en";
}

/** Size of a framed desktop shot in CSS pixels (rendered at 2x). */
export const HERO_SIZE = { width: 1600, height: 1240 };

/** A desktop screenshot (1440×900 CSS px) in a window on the brand ground, under its caption. */
export function heroHtml(a: Assets, theme: Theme, lang: Lang, caption: string, shot: string): string {
  const p = palette[theme];
  const css = `.window{margin-top:36px;width:1440px;border-radius:16px;overflow:hidden;background:${p.surface};
border:1px solid ${p.border}}
.bar{height:36px;display:flex;align-items:center;gap:8px;padding:0 16px;border-bottom:1px solid ${p.border}}
.bar i{width:12px;height:12px;border-radius:50%;background:${p.border}}
.bar i:first-child{background:${HONEY}}
.window img{display:block;width:1440px;height:900px}`;
  return page(a, theme, HERO_SIZE, css,
    `<h1 class="caption" data-lang="${lang}">${esc(caption)}</h1>
<div class="window"><div class="bar"><i></i><i></i><i></i></div><img alt="" src="${shot}"></div>`);
}

const PHONE = { width: 390, height: 720 };

/** Telegram's own Mini App header colours for its default light/dark themes (support/matrix.ts telegramTheme). */
const tgHeader: Record<Theme, { bg: string; text: string; hint: string }> = {
  light: { bg: "#ffffff", text: "#000000", hint: "#707579" },
  dark: { bg: "#212121", text: "#ffffff", hint: "#aaaaaa" },
};

function phoneCss(theme: Theme): string {
  const h = tgHeader[theme];
  return `.phone{width:${PHONE.width + 28}px;border-radius:56px;background:${CHARCOAL};padding:14px;
border:1px solid ${theme === "light" ? CHARCOAL : "#46463c"}}
.screen{border-radius:44px;overflow:hidden;background:${h.bg}}
.head{height:88px;padding:40px 20px 0;display:flex;align-items:center;gap:10px;background:${h.bg};color:${h.text};
font-size:17px;line-height:22px;font-weight:700}
.head img{width:32px;height:32px;border-radius:50%}
.head small{display:block;font-size:13px;line-height:16px;font-weight:400;color:${h.hint}}
.screen>img{display:block;width:${PHONE.width}px;height:${PHONE.height}px}`;
}

function phone(a: Assets, sub: string, content: string): string {
  return `<div class="phone"><div class="screen"><div class="head"><img alt="" src="${a.avatar}"><div>Kindevai<small>${esc(sub)}</small></div></div>${content}</div></div>`;
}

export const miniAppLabel: Text = { en: "mini app", ru: "мини-приложение" };
export const botLabel: Text = { en: "bot", ru: "бот" };

/** Mini App screenshots (390×720 CSS px each) in phone frames on the brand ground, under the caption. */
export function miniAppHtml(a: Assets, theme: Theme, lang: Lang, caption: string, shots: string[]): string {
  const css = `${phoneCss(theme)}.phones{flex:1;display:flex;justify-content:center;align-items:center;gap:96px;margin-top:8px}`;
  const phones = shots.map((s) => phone(a, miniAppLabel[lang], `<img alt="" src="${s}">`)).join("");
  return page(a, theme, HERO_SIZE, css, `<h1 class="caption" data-lang="${lang}">${esc(caption)}</h1><div class="phones">${phones}</div>`);
}

/** The bot's message about a merged task (internal/alerts/domain/testdata/demo-capture-notice.golden.json). */
export interface Notice {
  text: string;
  button: string;
}

/** The bot's message for one run: the golden template with the run's title, project and pull request number. */
export function fillNotice(n: Notice, v: { title: string; project: string; pr: number }): Notice {
  return {
    text: n.text.replaceAll("{title}", v.title).replaceAll("{project}", v.project).replaceAll("{pr}", String(v.pr)),
    button: n.button,
  };
}

export const VIDEO_SIZE = { width: 1440, height: 900 };

export const notifyCaption: Text = {
  en: "Telegram tells you when the change is merged",
  ru: "Telegram сообщает, когда изменение влито",
};
export const openCaption: Text = {
  en: "One tap opens the task in the Mini App",
  ru: "Одно касание открывает задачу в Mini App",
};

/** The recording's Telegram scene: the bot's message with its button in a phone, or (opened) the Mini App's page. */
export function telegramHtml(a: Assets, lang: Lang, notice: Notice, opened?: string): string {
  const theme: Theme = "light";
  const css = `${phoneCss(theme)}.row{flex:1;display:flex;align-items:center;justify-content:center;gap:96px;margin-top:-16px}
.phone{transform:scale(.86);transform-origin:center}
.chat{height:${PHONE.height}px;background:#e6ebee;padding:24px 14px;display:flex;flex-direction:column;justify-content:flex-end;gap:6px}
.msg{align-self:flex-start;max-width:350px;background:#ffffff;color:#000000;border-radius:16px 16px 16px 4px;padding:10px 14px;
font-size:18px;line-height:25px;white-space:pre-wrap;box-shadow:0 1px 1px rgba(0,0,0,.12)}
.btn{align-self:stretch;max-width:358px;text-align:center;background:rgba(36,36,32,.35);color:#ffffff;border-radius:10px;
padding:10px;font-size:17px;line-height:22px;font-weight:700;border:0;font-family:inherit}
.side{width:520px}
.side .caption{margin-top:0}`;
  const content = opened
    ? `<img alt="" src="${opened}">`
    : `<div class="chat"><div class="msg">${esc(notice.text)}</div><button class="btn" id="open">${esc(notice.button)}</button></div>`;
  const caption = opened ? openCaption[lang] : notifyCaption[lang];
  return page(a, theme, VIDEO_SIZE, css,
    `<div class="row"><div class="side"><h1 class="caption" data-lang="${lang}">${esc(caption)}</h1></div>
${phone(a, opened ? miniAppLabel[lang] : botLabel[lang], content)}</div>`);
}
