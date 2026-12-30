// KIN-114: the Mini App follows Telegram's theme after a reload and when the user switches it inside Telegram,
// instead of falling back to the OS scheme.
import { afterEach, describe, expect, it, vi } from "vitest";
import { applyThemeParams, FILLS, followTheme, relativeLuminance } from "./client";
import { isLaunch, readLaunch as read } from "./webapp";

/** readLaunch with the theme module, as main.tsx loads it for a Mini App launch. */
const readLaunch = (loc?: Location) => read(loc, applyThemeParams);

const INIT = "query_id=AAQ&user=%7B%22id%22%3A42%7D&auth_date=1800000000&hash=abc";
const DARK = { bg_color: "#17212b", text_color: "#f5f5f5", hint_color: "#708499", link_color: "#75b9f4" };
const LIGHT = { bg_color: "#ffffff", text_color: "#000000", hint_color: "#50555a" };

const root = document.documentElement;
const tg = (name: string) => root.style.getPropertyValue(`--tg-theme-${name}`);
const at = (hash: string) => ({ hash, pathname: "/", search: "" }) as Location;
const launchHash = (theme: object) =>
  `#tgWebAppData=${encodeURIComponent(INIT)}&tgWebAppThemeParams=${encodeURIComponent(JSON.stringify(theme))}`;

type Receiver = { receiveEvent(type: string, data: unknown): void };
const host = window as unknown as {
  Telegram?: { WebView?: Receiver };
  TelegramGameProxy?: Receiver;
  TelegramWebviewProxy?: { postEvent(type: string, data: string): void };
};

let stop: (() => void) | undefined;

afterEach(() => {
  stop?.();
  stop = undefined;
  for (const name of [...root.style].filter((p) => p.startsWith("--tg-theme-"))) root.style.removeProperty(name);
  delete root.dataset.theme;
  delete root.dataset.tg;
  window.sessionStorage.clear();
  delete host.Telegram;
  delete host.TelegramGameProxy;
  delete host.TelegramWebviewProxy;
  vi.restoreAllMocks();
});

describe("Telegram theme", () => {
  // KIN-555: only a Telegram launch (fresh or reloaded) makes main.tsx download the theme chunk.
  it("tells a Telegram launch, also after a reload, from a normal visit", () => {
    expect(isLaunch(at(""))).toBe(false);
    expect(isLaunch(at(launchHash(DARK)))).toBe(true);
    readLaunch(at(launchHash(DARK)));
    expect(isLaunch(at(""))).toBe(true);
  });

  // KIN-431: compact density must never reach the Mini App, also in Telegram Desktop with a mouse.
  it("marks the root as the Mini App, also after a reload", () => {
    expect(root.dataset.tg).toBeUndefined();
    readLaunch(at(launchHash(DARK)));
    expect(root.dataset.tg).toBe("");
    delete root.dataset.tg;
    readLaunch(at(""));
    expect(root.dataset.tg).toBe("");
  });


  it("applies the launch theme again after a reload", () => {
    expect(readLaunch(at(launchHash(DARK)))).not.toBeNull();
    expect(root.dataset.theme).toBe("dark");

    // A reload starts with a fresh document: Telegram's hash is gone, only session storage is left.
    root.removeAttribute("style");
    delete root.dataset.theme;
    expect(readLaunch(at(""))).not.toBeNull();
    expect(root.dataset.theme).toBe("dark");
    expect(tg("bg-color")).toBe("#17212b");
    expect(tg("link-color")).toBe("#75b9f4");
  });

  it("asks the client for the current theme", () => {
    const postEvent = vi.fn<(type: string, data: string) => void>();
    host.TelegramWebviewProxy = { postEvent };
    stop = followTheme();
    expect(postEvent).toHaveBeenCalledWith("web_app_request_theme", "{}");
  });

  it("switches to the theme a mobile or desktop client sends with theme_changed", () => {
    readLaunch(at(launchHash(DARK)));
    stop = followTheme();

    host.Telegram!.WebView!.receiveEvent("theme_changed", { theme_params: LIGHT });
    expect(root.dataset.theme).toBe("light");
    expect(tg("bg-color")).toBe("#ffffff");
    expect(tg("hint-color")).toBe("#50555a");
    // The light theme sets no link colour: the dark one must not linger.
    expect(tg("link-color")).toBe("");

    host.TelegramGameProxy!.receiveEvent("theme_changed", { theme_params: DARK });
    expect(root.dataset.theme).toBe("dark");

    // The switched theme survives a reload.
    root.removeAttribute("style");
    delete root.dataset.theme;
    readLaunch(at(""));
    expect(root.dataset.theme).toBe("dark");
    expect(tg("link-color")).toBe("#75b9f4");
  });

  it("keeps receivers another script installed", () => {
    const earlier = vi.fn<(type: string, data: unknown) => void>();
    host.Telegram = { WebView: { receiveEvent: earlier } };
    stop = followTheme();
    host.Telegram.WebView!.receiveEvent("viewport_changed", { height: 600 });
    expect(earlier).toHaveBeenCalledWith("viewport_changed", { height: 600 });
    stop();
    stop = undefined;
    expect(host.Telegram.WebView!.receiveEvent).toBe(earlier);
  });

  it("ignores events without colour theme params and drops non-colour values", () => {
    readLaunch(at(launchHash(DARK)));
    stop = followTheme();
    const receive = host.Telegram!.WebView!.receiveEvent;
    receive("theme_changed", null);
    receive("theme_changed", { theme_params: "nope" });
    receive("popup_closed", { theme_params: LIGHT });
    expect(root.dataset.theme).toBe("dark");
    receive("theme_changed", { theme_params: { bg_color: "#ffffff", text_color: "red;}" } });
    expect(root.dataset.theme).toBe("light");
    expect(tg("text-color")).toBe("");
  });

  it("follows theme_changed from the Telegram web client only", () => {
    readLaunch(at(launchHash(DARK)));
    const parent = vi.spyOn(window, "parent", "get").mockReturnValue({ postMessage: vi.fn<() => void>() } as unknown as Window);
    try {
      stop = followTheme();
      const message = (origin: string, source: unknown) =>
        window.dispatchEvent(
          new MessageEvent("message", {
            data: JSON.stringify({ eventType: "theme_changed", eventData: { theme_params: LIGHT } }),
            origin,
            source: source as Window,
          }),
        );
      message("https://evil.example", window.parent);
      message("https://web.telegram.org", null);
      expect(root.dataset.theme).toBe("dark");
      message("https://web.telegram.org", window.parent);
      expect(root.dataset.theme).toBe("light");
    } finally {
      parent.mockRestore();
    }
  });

  it("takes the theme from an alpha background and falls back to the OS scheme without one", () => {
    readLaunch(at(launchHash(LIGHT)));
    stop = followTheme();
    const receive = host.Telegram!.WebView!.receiveEvent;
    receive("theme_changed", { theme_params: { bg_color: "#17212bff", text_color: "#f5f5f5" } });
    expect(root.dataset.theme).toBe("dark");
    receive("theme_changed", { theme_params: { bg_color: "#fffa", text_color: "#000000" } });
    expect(root.dataset.theme).toBe("light");
    // No usable background: a stale light/dark choice would pair our warn colours with the wrong Telegram colours.
    receive("theme_changed", { theme_params: { text_color: "#f5f5f5" } });
    expect(root.dataset.theme).toBeUndefined();
  });

  it("forgets the previous launch's theme on a launch without theme params", () => {
    readLaunch(at(launchHash(DARK)));
    readLaunch(at(`#tgWebAppData=${encodeURIComponent(INIT)}`));
    root.removeAttribute("style");
    delete root.dataset.theme;
    readLaunch(at(""));
    expect(root.dataset.theme).toBeUndefined();
    expect(tg("bg-color")).toBe("");
  });

  it("stops following the theme when asked", () => {
    readLaunch(at(launchHash(DARK)));
    const parent = vi.spyOn(window, "parent", "get").mockReturnValue({ postMessage: vi.fn<() => void>() } as unknown as Window);
    followTheme()();
    window.dispatchEvent(
      new MessageEvent("message", {
        data: JSON.stringify({ eventType: "theme_changed", eventData: { theme_params: LIGHT } }),
        origin: "https://web.telegram.org",
        source: parent.getMockImplementation()?.() ?? null,
      }),
    );
    expect(root.dataset.theme).toBe("dark");
  });

  it("does nothing outside Telegram", () => {
    expect(readLaunch(at(""))).toBeNull();
    expect(root.dataset.theme).toBeUndefined();
    expect([...root.style].filter((p) => p.startsWith("--tg-theme-"))).toEqual([]);
  });
});

// KIN-164: Telegram's own palettes miss WCAG AA in places (white on #3390ec is 3.6:1, the light hint #707579 is 4.3:1 on
// #f4f4f5, white on #8774e1 is 4.0:1). The Mini App keeps Telegram's hues but nudges such colours until text reaches
// 4.5:1 on the backgrounds it is painted on.
describe("Telegram theme contrast", () => {
  const TG_LIGHT = {
    bg_color: "#ffffff",
    text_color: "#000000",
    hint_color: "#707579",
    link_color: "#3390ec",
    button_color: "#3390ec",
    button_text_color: "#ffffff",
    secondary_bg_color: "#f4f4f5",
  };
  const TG_DARK = {
    bg_color: "#212121",
    text_color: "#ffffff",
    hint_color: "#aaaaaa",
    link_color: "#8774e1",
    button_color: "#8774e1",
    button_text_color: "#ffffff",
    secondary_bg_color: "#0f0f0f",
  };
  const ratio = (a: string, b: string) => {
    const [x, y] = [relativeLuminance(a), relativeLuminance(b)].sort((p, q) => q - p);
    return (x! + 0.05) / (y! + 0.05);
  };

  it.each([
    ["light", TG_LIGHT],
    ["dark", TG_DARK],
    ["dark blue", { ...DARK, secondary_bg_color: "#232e3c", button_color: "#5288c1", button_text_color: "#ffffff" }],
  ])("reaches 4.5:1 for text, hints, links and the button label (%s)", (_, theme) => {
    readLaunch(at(launchHash(theme)));
    for (const bg of [tg("bg-color"), tg("secondary-bg-color")]) {
      for (const fg of ["text-color", "hint-color", "link-color"]) {
        expect(ratio(tg(fg), bg), `${fg} on ${bg}`).toBeGreaterThanOrEqual(4.5);
      }
    }
    expect(ratio(tg("button-text-color"), tg("button-color")), "button label").toBeGreaterThanOrEqual(4.5);
  });

  // KIN-631: words also stand on fills mixed over the backgrounds: a segment not chosen, a panel, the current row.
  const over = (top: string, share: number, ground: string) =>
    `#${[1, 3, 5].map((i) => Math.round(parseInt(top.slice(i, i + 2), 16) * share + parseInt(ground.slice(i, i + 2), 16) * (1 - share)).toString(16).padStart(2, "0")).join("")}`;

  it.each([
    ["light", TG_LIGHT],
    ["dark", TG_DARK],
    ["dark blue", { ...DARK, secondary_bg_color: "#232e3c", button_color: "#5288c1", button_text_color: "#ffffff" }],
    ["without a button colour", { ...TG_LIGHT, button_color: undefined, button_text_color: undefined }],
  ])("reaches 4.5:1 for text, hints and links on the fills over the backgrounds (%s)", (_, theme) => {
    readLaunch(at(launchHash(theme)));
    for (const bg of [tg("bg-color"), tg("secondary-bg-color")]) {
      const action = over(tg("text-color"), FILLS.action, bg);
      const selected = over(tg("button-color") || "#ffb928", FILLS.selected, bg);
      const press = over(tg("text-color"), FILLS.press, bg);
      const hovered = (fill: string) => over(tg("text-color"), FILLS.hover, fill);
      for (const fill of [action, selected]) expect(ratio(tg("hint-color"), fill), `hint on ${fill}`).toBeGreaterThanOrEqual(4.5);
      // Muted words turn to the text colour under the pointer (contrast.test.ts), so only text and links meet the veil.
      for (const fill of [action, selected, press].flatMap((f) => [f, hovered(f)])) {
        expect(ratio(tg("text-color"), fill), `text on ${fill}`).toBeGreaterThanOrEqual(4.5);
      }
      for (const fill of [action, press].flatMap((f) => [f, hovered(f)])) {
        expect(ratio(tg("link-color"), fill), `link on ${fill}`).toBeGreaterThanOrEqual(4.5);
      }
    }
  });

  // KIN-694: a theme may leave the hint out; our own muted fallback is then nudged the same way.
  it("reaches 4.5:1 with the fallback hint too", () => {
    readLaunch(at(launchHash({ bg_color: "#d0d0d0", secondary_bg_color: "#d0d0d0", text_color: "#000000" })));
    const pressed = over("#000000", FILLS.press, "#d0d0d0");
    for (const ground of ["#d0d0d0", pressed]) expect(ratio(tg("hint-color"), ground)).toBeGreaterThanOrEqual(4.5);
  });

  it("leaves the hint to the tokens when their fallback already reads", () => {
    readLaunch(at(launchHash({ bg_color: "#ffffff", text_color: "#000000" })));
    expect(tg("hint-color")).toBe("");
  });

  it("keeps colours that already pass and the hue of those it changes", () => {
    readLaunch(at(launchHash(TG_LIGHT)));
    expect(tg("bg-color")).toBe("#ffffff");
    expect(tg("text-color")).toBe("#000000");
    expect(tg("button-text-color")).toBe("#ffffff");
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(tg("button-color").slice(i, i + 2), 16));
    expect(b).toBeGreaterThan(g!);
    expect(g).toBeGreaterThan(r!);
  });
});

describe("isLaunch (KIN-555)", () => {
  const STORE = "kindevai.tg-launch";
  const cases: [string, string, string | null][] = [
    ["a launch fragment", launchHash(DARK), null],
    ["a fragment with a start parameter", `#tgWebAppData=${encodeURIComponent(`${INIT}&start_param=task_abc`)}`, null],
    ["a saved launch", "", JSON.stringify({ initData: INIT, startParam: "", languageCode: "" })],
    ["corrupt saved launch", "", "{not json"],
    ["a saved null", "", "null"],
    ["an empty saved value", "", ""],
    ["a plain visit", "", null],
    ["an unrelated fragment", "#section", null],
  ];
  it.each(cases)("agrees with readLaunch for %s", (_name, hash, saved) => {
    window.sessionStorage.clear();
    if (saved !== null) window.sessionStorage.setItem(STORE, saved);
    expect(isLaunch(at(hash))).toBe(read(at(hash)) !== null);
  });
});
