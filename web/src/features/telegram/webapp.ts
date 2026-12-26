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
export const THEME_KEY = "kindevai.tg-theme";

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

const noTheme = () => {};

/** The launch saved in session storage by an earlier load of this tab; null when absent, corrupt or storage is blocked. */
function savedLaunch(store: Storage | null): TelegramLaunch | null {
  try {
    const raw = store?.getItem(STORAGE_KEY);
    return raw ? ((JSON.parse(raw) as TelegramLaunch | null) || null) : null;
  } catch {
    return null;
  }
}

/**
 * Whether readLaunch will find a launch: this tab was opened by Telegram (or reloaded inside it). main.tsx then loads
 * ./client for the theme before the first render; any other visit never downloads it (KIN-555). Same parsing as
 * readLaunch, so the two cannot disagree.
 */
export function isLaunch(loc: Location = window.location): boolean {
  return parseLaunch(loc.hash) !== null || savedLaunch(session()) !== null;
}

/**
 * Launch data of this tab: from the fragment on first load (then removed from the address bar), from session
 * storage after a reload. Null in a normal browser tab.
 */
export function readLaunch(loc: Location = window.location, applyThemeParams: (json: string | null) => void = noTheme): TelegramLaunch | null {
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
    markMiniApp();
    return fresh;
  }
  const saved = savedLaunch(store);
  if (saved) {
    try {
      applyThemeParams(store?.getItem(THEME_KEY) ?? null);
    } catch {
      // storage blocked: the theme follows on the client's next theme_changed
    }
    markMiniApp();
  }
  return saved;
}

/** KIN-431: the root says it is the Mini App (a finger there, also in Telegram Desktop): density stays comfortable. */
function markMiniApp(root: HTMLElement = document.documentElement) {
  root.dataset.tg = "";
}


export type Receive = (eventType: string, eventData: unknown) => void;

export interface TelegramHost {
  TelegramWebviewProxy?: { postEvent(type: string, data: string): void };
  Telegram?: { WebView?: { receiveEvent?: Receive } };
  TelegramGameProxy?: { receiveEvent?: Receive };
  TelegramGameProxy_receiveEvent?: Receive;
}

/** The web client (web.telegram.org) hosts the app in an iframe; signalReady and followTheme talk only to it. */
export const WEB_CLIENT_ORIGIN = "https://web.telegram.org";

export function postEvent(type: string, data: object) {
  const host = window as unknown as TelegramHost;
  try {
    if (host.TelegramWebviewProxy) host.TelegramWebviewProxy.postEvent(type, JSON.stringify(data));
    else if (window.parent !== window)
      window.parent.postMessage(JSON.stringify({ eventType: type, eventData: data }), WEB_CLIENT_ORIGIN);
  } catch {
    // the client ignores unknown hosts; nothing to do
  }
}


/**
 * Opens an https address in the device's browser, outside Telegram (Bot API 6.1+ `web_app_open_link`; KIN-456: a
 * passkey works there). No-op outside Telegram.
 */
export function openLink(url: string) {
  postEvent("web_app_open_link", { url });
}

/** Shows or hides Telegram's Back button in the Mini App header (no-op outside Telegram). */
export function setupBackButton(visible: boolean) {
  postEvent("web_app_setup_back_button", { is_visible: visible });
}

let unsent = 0;
const closing = () => postEvent("web_app_setup_closing_behavior", { need_confirmation: unsent > 0 });

/**
 * KIN-580: while there are words not sent, Telegram asks before the Mini App closes (no-op outside it). Returns the release;
 * counted, so one field emptied does not release another's.
 */
export function holdClosing(): () => void {
  if (unsent++ === 0) closing();
  return () => {
    if (--unsent === 0) closing();
  };
}

export type MainButtonState =
  | { is_visible: false }
  | { is_visible: true; is_active: boolean; is_progress_visible: boolean; text: string };

/**
 * Sets up Telegram's Main button at the bottom of the Mini App; its colours follow the Telegram theme. The app's own
 * tab bar steps aside while it is there (KIN-271, styles/tab-bar.css).
 */
export function setupMainButton(state: MainButtonState) {
  document.documentElement.toggleAttribute("data-tg-main-button", state.is_visible);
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

export type StartKind = "link" | "invite" | "approval" | "alert" | "task" | "tasks" | "artifact" | "issue" | "board" | "blockers" | "work" | "chat";

/**
 * Splits a start parameter into its kind and token: link/invite flows before sign-in, approval/alert/task/tasks deep
 * links from Telegram notifications (KIN-40, KIN-62, KIN-144) after it; artifact_<task>_<file> (KIN-134) for a file
 * the bot could not send; issue_<KEY-n>, board_<project> and blockers_all|<project> (KIN-249) for the built-in tracker;
 * work_<task> (the task page) and chat_<project> (the project chat) (KIN-575). task_<task> opens the plan chat.
 */
export function startTarget(startParam: string): { kind: StartKind; token: string } | null {
  const m = /^(link|invite|approval|alert|tasks|task|artifact|issue|board|blockers|work|chat)_([A-Za-z0-9_-]{1,57})$/.exec(startParam);
  return m ? { kind: m[1] as StartKind, token: m[2]! } : null;
}

/** URL fragment that opens a task page at its plan chat (KIN-145); the notification's web link carries it too. */
export const taskChatHash = "#chat";
/** The state of a link to it that says "write": it leads to the field, past the history (KIN-684). */
export const writeState = { write: true };

/** URL fragment that opens a task page at one returned file's preview (KIN-134). */
export const fileHash = (artifactId: string) => `#file-${artifactId}`;
