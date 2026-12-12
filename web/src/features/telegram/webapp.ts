// Telegram Mini App launch data, read without Telegram's SDK script (the CSP allows only same-origin scripts).
// Telegram opens the app with `#tgWebAppData=<initData>&tgWebAppThemeParams=<json>&…` in the URL fragment.
// initData is passed to the server verbatim; only the server's signature check makes it trustworthy. Values read
// here (user name, language, start parameter) are used for display and routing only.

export interface TelegramLaunch {
  /** Raw signed initData, sent to the server as is. */
  initData: string;
  /** startapp parameter (signed as part of initData), e.g. "link_…" or "invite_…". */
  startParam: string;
  /** Telegram client language, for the first-run UI language only. */
  languageCode: string;
}

const STORAGE_KEY = "kindevai.tg-launch";
/** Telegram's last theme params of this tab, so a reload (which loses the URL fragment) keeps its theme (KIN-114). */
const THEME_KEY = "kindevai.tg-theme";

/** Parses launch data from a URL fragment; null outside Telegram. */
export function parseLaunch(hash: string): TelegramLaunch | null {
  const params = new URLSearchParams(hash.replace(/^#/, ""));
  const initData = params.get("tgWebAppData");
  if (!initData) return null;
  const data = new URLSearchParams(initData);
  let languageCode = "";
  try {
    const user = JSON.parse(data.get("user") ?? "{}") as { language_code?: unknown };
    if (typeof user.language_code === "string") languageCode = user.language_code;
  } catch {
    // unsigned display data only; ignore malformed input
  }
  return { initData, startParam: data.get("start_param") ?? "", languageCode };
}

function session(): Storage | null {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}

/**
 * Launch data of this tab: from the fragment on first load (then removed from the address bar), from session
 * storage after a reload. Null in a normal browser tab.
 */
export function readLaunch(loc: Location = window.location): TelegramLaunch | null {
  const fresh = parseLaunch(loc.hash);
  const store = session();
  if (fresh) {
    try {
      store?.setItem(STORAGE_KEY, JSON.stringify(fresh));
    } catch {
      // storage full or blocked: the launch still works for this page view
    }
    try {
      store?.removeItem(THEME_KEY); // a theme from an earlier launch in this tab no longer applies
    } catch {
      // storage blocked: nothing was saved either
    }
    applyThemeParams(new URLSearchParams(loc.hash.slice(1)).get("tgWebAppThemeParams"));
    window.history.replaceState(window.history.state, "", loc.pathname + loc.search);
    return fresh;
  }
  let saved: TelegramLaunch | null;
  try {
    const raw = store?.getItem(STORAGE_KEY);
    saved = raw ? (JSON.parse(raw) as TelegramLaunch) : null;
  } catch {
    return null;
  }
  if (saved) {
    try {
      applyThemeParams(store?.getItem(THEME_KEY) ?? null);
    } catch {
      // storage blocked: the theme follows on the client's next theme_changed
    }
  }
  return saved;
}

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
 * KIN-164: the colour mixed towards black (dark) or white until it reaches AA against every background, keeping its
 * hue; unchanged when it already does. Opaque #rrggbb out.
 */
function readable(fg: string, backgrounds: string[], dark: boolean): string {
  const ok = (c: string) => backgrounds.every((bg) => contrast(c, bg) >= AA);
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
 * they are painted on (--bg, --surface); the button towards the opposite of its label.
 */
function withReadableText(colours: Map<string, string>, darkTheme: boolean) {
  const get = (name: string) => {
    const v = colours.get(`--tg-theme-${name}`);
    return v && hexRe.test(v) ? v : undefined;
  };
  // The tokens' own fallbacks (styles.css) where Telegram leaves a background out.
  const backgrounds = [get("bg-color") ?? (darkTheme ? "#191916" : "#f9f6ec"), get("secondary-bg-color") ?? (darkTheme ? "#242420" : "#ffffff")];
  for (const name of ["text-color", "hint-color", "link-color"]) {
    const v = get(name);
    if (v) colours.set(`--tg-theme-${name}`, readable(v, backgrounds, !darkTheme));
  }
  const button = get("button-color");
  const label = get("button-text-color");
  if (button && label) colours.set("--tg-theme-button-color", readable(button, [label], relativeLuminance(label) > 0.179));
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

type Receive = (eventType: string, eventData: unknown) => void;

interface TelegramHost {
  TelegramWebviewProxy?: { postEvent(type: string, data: string): void };
  Telegram?: { WebView?: { receiveEvent?: Receive } };
  TelegramGameProxy?: { receiveEvent?: Receive };
  TelegramGameProxy_receiveEvent?: Receive;
}

/** The web client (web.telegram.org) hosts the app in an iframe; signalReady and followTheme talk only to it. */
const WEB_CLIENT_ORIGIN = "https://web.telegram.org";

function postEvent(type: string, data: object) {
  const host = window as unknown as TelegramHost;
  try {
    if (host.TelegramWebviewProxy) host.TelegramWebviewProxy.postEvent(type, JSON.stringify(data));
    else if (window.parent !== window)
      window.parent.postMessage(JSON.stringify({ eventType: type, eventData: data }), WEB_CLIENT_ORIGIN);
  } catch {
    // the client ignores unknown hosts; nothing to do
  }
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

/** Shows or hides Telegram's Back button in the Mini App header (no-op outside Telegram). */
export function setupBackButton(visible: boolean) {
  postEvent("web_app_setup_back_button", { is_visible: visible });
}

/** Allows or stops closing the Mini App with a downward swipe over the page (Bot API 7.7; older clients ignore it). */
export function setupVerticalSwipes(allowed: boolean) {
  postEvent("web_app_setup_swipe_behavior", { allow_vertical_swipe: allowed });
}

export type MainButtonState =
  | { is_visible: false }
  | { is_visible: true; is_active: boolean; is_progress_visible: boolean; text: string };

/** Sets up Telegram's Main button at the bottom of the Mini App; its colours follow the Telegram theme. */
export function setupMainButton(state: MainButtonState) {
  postEvent("web_app_setup_main_button", state);
}

/** First Mini App start: use the Telegram language unless the user already picked one. */
export function seedLocale(launch: TelegramLaunch | null, storageKey: string) {
  if (!launch?.languageCode) return;
  try {
    if (window.localStorage.getItem(storageKey)) return;
    window.localStorage.setItem(storageKey, launch.languageCode.toLowerCase().startsWith("ru") ? "ru" : "en");
  } catch {
    // storage blocked: the browser language is used instead
  }
}

export type StartKind = "link" | "invite" | "approval" | "alert" | "task" | "tasks" | "artifact" | "issue" | "board" | "blockers";

/**
 * Splits a start parameter into its kind and token: link/invite flows before sign-in, approval/alert/task/tasks deep
 * links from Telegram notifications (KIN-40, KIN-62, KIN-144) after it; artifact_<task>_<file> (KIN-134) for a file
 * the bot could not send; issue_<KEY-n>, board_<project> and blockers_all|<project> (KIN-249) for the built-in tracker.
 */
export function startTarget(startParam: string): { kind: StartKind; token: string } | null {
  const m = /^(link|invite|approval|alert|tasks|task|artifact|issue|board|blockers)_([A-Za-z0-9_-]{1,57})$/.exec(startParam);
  return m ? { kind: m[1] as StartKind, token: m[2]! } : null;
}

/** URL fragment that opens a task page at its plan chat (KIN-145); the notification's web link carries it too. */
export const taskChatHash = "#chat";

/** URL fragment that opens a task page at one returned file's preview (KIN-134). */
export const fileHash = (artifactId: string) => `#file-${artifactId}`;

/** The page a notification's deep link opens after sign-in; null for the pre-sign-in flows. */
export function startPath(target: { kind: StartKind; token: string }): string | null {
  switch (target.kind) {
    case "approval":
      return `/approvals/${target.token}`;
    case "alert":
      return "/alerts";
    case "task":
      return `/tasks/${target.token}${taskChatHash}`; // task page (KIN-25) with its plan chat in view (KIN-145)
    case "tasks":
      return "/tasks"; // the digest of folded task updates (KIN-144)
    case "artifact": {
      // KIN-134: a file too large for Telegram: its task page opens that file's preview (with its download).
      const m = /^([A-Za-z0-9-]+)_([A-Za-z0-9-]+)$/.exec(target.token);
      return m ? `/tasks/${m[1]}${fileHash(m[2]!)}` : null;
    }
    case "issue": // KIN-249: a card, from the notification of its blocker
      return /^[A-Za-z][A-Za-z0-9]{1,9}-\d{1,9}$/.test(target.token) ? `/issues/${target.token}` : null;
    case "board":
      return `/projects/${target.token}/board`;
    case "blockers": // everything that waits, or one project's
      return target.token === "all" ? "/blockers" : `/blockers?projectId=${target.token}`;
    default:
      return null;
  }
}
