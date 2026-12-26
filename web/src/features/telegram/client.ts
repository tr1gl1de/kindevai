// Telegram Mini App client glue that only a Mini App launch needs: the theme, the safe areas and the client's events.
// Kept out of webapp.ts so the first visit in a normal browser does not download it (KIN-555).
import { postEvent, THEME_KEY, WEB_CLIENT_ORIGIN, type Receive, type TelegramHost } from "./webapp";

const colorRe = /^#[0-9a-fA-F]{3,8}$/;

/** The red, green and blue bytes of a #rgb, #rgba, #rrggbb or #rrggbbaa colour (alpha ignored). */
function rgb(hex: string): [number, number, number] {
  const h = hex.length <= 5 ? [...hex.slice(1, 4)].map((c) => c + c).join("") : hex.slice(1, 7);
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)) as [number, number, number];
}

/** Relative luminance (WCAG) of a #rgb, #rgba, #rrggbb or #rrggbbaa colour (alpha ignored). */
export function relativeLuminance(hex: string): number {
  const [r, g, b] = rgb(hex).map((byte) => {
    const c = byte / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
}

function contrast(a: string, b: string): number {
  const [x, y] = [relativeLuminance(a), relativeLuminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

const hexRe = /^#([0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/;
/** WCAG AA for body text, with a little headroom so rounding in a contrast checker never lands under 4.5. */
const AA = 4.6;

/**
 * How much of the text and of the button colour the fills under words take: --action-fill, --state-press and
 * --state-selected of styles/tokens.css, and --state-hover, the veil over any of them under the pointer
 * (test/contrast.test.ts compares them).
 */
export const FILLS = { action: 0.08, press: 0.1, selected: 0.2, hover: 0.06 };

/** `top` laid over `ground` with this share of it, as color-mix(in srgb, top share, transparent) paints it. */
function over(top: string, share: number, ground: string): string {
  const [a, b] = [rgb(top), rgb(ground)];
  return `#${a.map((v, i) => Math.round(v * share + b[i]! * (1 - share)).toString(16).padStart(2, "0")).join("")}`;
}

/**
 * KIN-164: the colour mixed towards black (dark) or white until it reaches AA against every background, keeping its
 * hue; unchanged when it already does. `own` are backgrounds that take some of the colour itself. Opaque #rrggbb out.
 */
function readable(fg: string, backgrounds: string[], dark: boolean, own: (c: string) => string[] = () => []): string {
  const ok = (c: string) => [...backgrounds, ...own(c)].every((bg) => contrast(c, bg) >= AA);
  if (ok(fg)) return fg;
  const from = rgb(fg);
  const to = dark ? 0 : 255;
  for (let step = 1; step <= 40; step++) {
    const c = `#${from.map((v) => Math.round(v + ((to - v) * step) / 40).toString(16).padStart(2, "0")).join("")}`;
    if (ok(c)) return c;
  }
  return dark ? "#000000" : "#ffffff";
}

/**
 * Telegram sends its palette as is, and some of its defaults miss WCAG AA (white on the light button #3390ec is 3.6:1,
 * the light hint is 4.3:1 on its secondary background). Text, hints and links are nudged away from the backgrounds
 * they are painted on (--bg, --surface); the button towards the opposite of its label. Text and hints also stand on the
 * fills mixed over those (KIN-631: a segment not chosen, the current row), where the hint of the light theme had 3.7:1; links on a
 * panel and on a ghost button that is pressed.
 */
function withReadableText(colours: Map<string, string>, darkTheme: boolean) {
  const get = (name: string) => {
    const v = colours.get(`--tg-theme-${name}`);
    return v && hexRe.test(v) ? v : undefined;
  };
  // The tokens' own fallbacks (styles.css) where Telegram leaves a background out.
  const backgrounds = [get("bg-color") ?? (darkTheme ? "#191916" : "#f9f6ec"), get("secondary-bg-color") ?? (darkTheme ? "#242420" : "#ffffff")];
  const put = (name: string, v: string) => (colours.set(`--tg-theme-${name}`, v), v);
  const button = get("button-color");
  const label = get("button-text-color");
  const fill = button && label ? put("button-color", readable(button, [label], relativeLuminance(label) > 0.179)) : (button ?? "#ffb928");
  /** The fills of these shares over the backgrounds, each at rest and under the pointer. */
  const fills = (ink: string, ...shares: number[]) =>
    shares.flatMap((share) => backgrounds.map((bg) => over(ink, share, bg))).flatMap((f) => [f, over(ink, FILLS.hover, f)]);
  const selected = backgrounds.map((bg) => over(fill, FILLS.selected, bg));
  const [text, hint, link] = [get("text-color"), get("hint-color"), get("link-color")];
  const words = text
    ? put("text-color", readable(text, [...backgrounds, ...selected], !darkTheme, (c) => [...fills(c, FILLS.action, FILLS.press), ...selected.map((f) => over(c, FILLS.hover, f))]))
    : darkTheme ? "#f9f6ec" : "#242420";
  // Muted words turn to the text colour under the pointer (contrast.test.ts): no veil for them. They rest on the
  // backgrounds and on one fill over them; the pressed fill is the strongest neutral one, so it covers --action-fill and
  // --well. Fills stacked on fills are not covered: muted words do not go there (docs/design/calm-ui.md). Backgrounds of
  // opposite lightness (a dark page under a light secondary one) have no colour that reads on both: left as it comes.
  // A theme without a hint takes the fallback of --muted (tokens.css), set only where it needs the nudge.
  const muted = hint ?? (darkTheme ? "#bdbdae" : "#5c6056");
  const nudged = readable(muted, [...backgrounds, ...selected, ...backgrounds.map((bg) => over(words, FILLS.press, bg))], !darkTheme);
  if (hint || nudged !== muted) put("hint-color", nudged);
  // KIN-686: --attention-text (tokens.css), the count of what waits: ours, not Telegram's, so it is set only where its
  // grounds (the page and the surface, with the fill of the current place) need another shade.
  colours.delete("--tg-theme-attention-color");
  const attention = darkTheme ? "#ffd16a" : "#805300";
  const count = readable(attention, [...backgrounds, ...backgrounds.map((bg) => over(words, FILLS.hover, bg)), ...fills(words, FILLS.action)], !darkTheme);
  if (count !== attention) put("attention-color", count);
  if (link) put("link-color", readable(link, [...backgrounds, ...fills(words, FILLS.action, FILLS.press)], !darkTheme));
}

/**
 * Sets --tg-theme-* variables (which the design tokens prefer) from Telegram's theme params JSON, and data-theme
 * from its background, so the tokens Telegram does not provide follow its light or dark theme, not the OS scheme.
 * Telegram always sends a whole theme: variables an earlier theme set and this one does not are removed. Only colour
 * values are taken; the params are remembered for a reload of this tab.
 */
export function applyThemeParams(json: string | null, root: HTMLElement = document.documentElement) {
  if (!json) return;
  let params: unknown;
  try {
    params = JSON.parse(json);
  } catch {
    return;
  }
  if (!applyTheme(params, root)) return;
  try {
    window.sessionStorage.setItem(THEME_KEY, json);
  } catch {
    // storage full or blocked: the theme still applies to this page view
  }
}

/** Applies a theme params object; false (nothing changed) when it is not one. */
function applyTheme(params: unknown, root: HTMLElement): boolean {
  if (typeof params !== "object" || params === null || Array.isArray(params)) return false;
  const colours = new Map<string, string>();
  for (const [key, value] of Object.entries(params)) {
    if (/^[a-z_]+$/.test(key) && typeof value === "string" && colorRe.test(value)) {
      colours.set(`--tg-theme-${key.replaceAll("_", "-")}`, value);
    }
  }
  if (colours.size === 0) return false;
  for (const name of [...root.style].filter((p) => p.startsWith("--tg-theme-") && !colours.has(p))) {
    root.style.removeProperty(name);
  }
  const bg = colours.get("--tg-theme-bg-color");
  if (bg && hexRe.test(bg)) {
    // Below 0.179 black text would contrast less than white text: a dark background.
    root.dataset.theme = relativeLuminance(bg) < 0.179 ? "dark" : "light";
    withReadableText(colours, root.dataset.theme === "dark");
  } else {
    // Without Telegram's background a light/dark choice from an earlier theme would be stale: follow the OS.
    delete root.dataset.theme;
  }
  for (const [name, value] of colours) root.style.setProperty(name, value);
  return true;
}

/** Tells the Telegram client the app is ready and may take the full height (no-op outside Telegram). */
export function signalReady() {
  postEvent("web_app_ready", {});
  postEvent("web_app_expand", {});
}

/**
 * Listens to events from the Telegram client: mobile and desktop clients call window.Telegram.WebView.receiveEvent
 * (older ones TelegramGameProxy), the web client posts a message from the parent frame. Receivers another script
 * set keep getting every event. Returns a function that stops listening.
 */
export function onTelegramEvent(handler: Receive): () => void {
  const host = window as unknown as TelegramHost;
  let active = true;
  const onEvent: Receive = (eventType, eventData) => {
    if (active) handler(eventType, eventData);
  };
  const chain = (earlier: Receive | undefined): Receive => (eventType, eventData) => {
    onEvent(eventType, eventData);
    earlier?.(eventType, eventData);
  };

  host.Telegram ??= {};
  host.Telegram.WebView ??= {};
  host.TelegramGameProxy ??= {};
  const webView = host.Telegram.WebView;
  const gameProxy = host.TelegramGameProxy;
  const before = {
    webView: webView.receiveEvent,
    gameProxy: gameProxy.receiveEvent,
    legacy: host.TelegramGameProxy_receiveEvent,
  };
  const ours = { webView: chain(before.webView), gameProxy: chain(before.gameProxy), legacy: chain(before.legacy) };
  webView.receiveEvent = ours.webView;
  gameProxy.receiveEvent = ours.gameProxy;
  host.TelegramGameProxy_receiveEvent = ours.legacy;

  const onMessage = (e: MessageEvent) => {
    if (window.parent === window || e.source !== window.parent || e.origin !== WEB_CLIENT_ORIGIN) return;
    if (typeof e.data !== "string") return;
    try {
      const msg = JSON.parse(e.data) as { eventType?: unknown; eventData?: unknown };
      if (typeof msg.eventType === "string") onEvent(msg.eventType, msg.eventData);
    } catch {
      // not a Telegram event
    }
  };
  window.addEventListener("message", onMessage);

  // Restores a receiver only while ours is still installed, so a wrapper set after ours is not dropped; a wrapper
  // of ours left inside another script's chain stays silent.
  return () => {
    active = false;
    window.removeEventListener("message", onMessage);
    if (webView.receiveEvent === ours.webView) webView.receiveEvent = before.webView;
    if (gameProxy.receiveEvent === ours.gameProxy) gameProxy.receiveEvent = before.gameProxy;
    if (host.TelegramGameProxy_receiveEvent === ours.legacy) host.TelegramGameProxy_receiveEvent = before.legacy;
  };
}

/**
 * Follows the theme the user picks in Telegram (KIN-114): applies the theme_changed event and asks the client for
 * its current theme. Returns a function that removes the listeners.
 */
export function followTheme(root: HTMLElement = document.documentElement): () => void {
  const stop = onTelegramEvent((eventType, eventData) => {
    if (eventType !== "theme_changed" || typeof eventData !== "object" || eventData === null) return;
    const params = (eventData as { theme_params?: unknown }).theme_params;
    if (typeof params === "object" && params !== null) applyThemeParams(JSON.stringify(params), root);
  });
  postEvent("web_app_request_theme", {});
  return stop;
}

const SIDES = ["top", "bottom", "left", "right"] as const;

/**
 * Follows Telegram's safe areas (KIN-163): the device's (notch, home indicator) and the content one under
 * Telegram's own controls in full-screen mode, as --tg-safe-area-inset-* and --tg-content-safe-area-inset-* pixel
 * variables the layout adds to env(safe-area-inset-*). Only finite numbers from 0 to 1000 are taken.
 */
export function followSafeArea(root: HTMLElement = document.documentElement): () => void {
  const prefix: Record<string, string> = {
    safe_area_changed: "--tg-safe-area-inset-",
    content_safe_area_changed: "--tg-content-safe-area-inset-",
  };
  const stop = onTelegramEvent((eventType, eventData) => {
    const name = prefix[eventType];
    if (!name || typeof eventData !== "object" || eventData === null) return;
    for (const side of SIDES) {
      const v = (eventData as Record<string, unknown>)[side];
      if (typeof v === "number" && Number.isFinite(v) && v >= 0 && v <= 1000) root.style.setProperty(name + side, `${v}px`);
    }
  });
  postEvent("web_app_request_safe_area", {});
  postEvent("web_app_request_content_safe_area", {});
  return stop;
}
