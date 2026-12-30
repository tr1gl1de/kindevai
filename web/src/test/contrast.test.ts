// @vitest-environment node
// KIN-110, KIN-111: every foreground/background colour pair the stylesheets use meets WCAG 2.2 AA in both themes —
// 4.5:1 for text (1.4.3), 3:1 for borders, focus rings, chart lines and other non-text UI (1.4.11) — and no
// stylesheet bypasses the theme with a hard-coded colour. axe cannot check contrast in jsdom (no layout), so this
// is the real guard. Telegram theme variables are not ours to check; the fallbacks after them are, and warning
// surfaces must stay readable with any Telegram palette (KIN-114, at the end).
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { applyThemeParams, FILLS } from "../features/telegram/client";
import { baseCss } from "./baseCss";

const srcDir = fileURLToPath(new URL("..", import.meta.url));
const stripComments = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, "");

const css = stripComments(baseCss());
const featureSheets = readdirSync(`${srcDir}/features`, { withFileTypes: true })
  .filter((d) => d.isDirectory())
  .flatMap((d) =>
    readdirSync(`${srcDir}/features/${d.name}`)
      .filter((f) => f.endsWith(".css"))
      .map((f) => `features/${d.name}/${f}`),
  );
const sheets: Record<string, string> = {
  "styles.css": css,
  ...Object.fromEntries(
    featureSheets.map((f) => [f, stripComments(readFileSync(`${srcDir}/${f}`, "utf8"))]),
  ),
};

// The colour custom properties declared by the `<selector> { … }` block of styles.css, each resolved to the 6-digit
// hex colour it falls back to (null when it has none, which a test rejects). Non-colour tokens (sizes) are skipped.
function tokens(selector: string): Record<string, string | null> {
  const start = css.indexOf(`${selector} {`);
  if (start < 0) throw new Error(`styles.css has no ${selector} block`);
  const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("}", start));
  const out: Record<string, string | null> = {};
  for (const m of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    if (!/#|\b(rgba?|hsla?)\(|var\(--tg-theme-/.test(m[2]!)) continue; // not --tg-safe-area-* (KIN-163)
    const hex = /#[0-9a-fA-F]{6}\b(?![^)]*#)/.exec(m[2]!.trim());
    out[m[1]!] = hex && /#[0-9a-fA-F]{6}\)?$/.test(m[2]!.trim()) ? hex[0] : null;
  }
  return out;
}

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
}

function ratio(a: string, b: string): number {
  const [lo, hi] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (hi! + 0.05) / (lo! + 0.05);
}

// Light is the default; dark applies when the OS prefers it, unless the Telegram Mini App set data-theme="light",
// and whenever it set data-theme="dark" (KIN-111: the Telegram theme wins over the OS scheme).
const themes = {
  light: tokens(":root"),
  dark: tokens(':root:not([data-theme="light"])'),
};

it("uses the same dark tokens for the OS dark scheme and the Telegram dark theme", () => {
  expect(tokens(':root[data-theme="dark"]')).toEqual(themes.dark);
  expect(Object.keys(themes.dark).sort()).toEqual(Object.keys(themes.light).sort());
});

// Page surfaces content sits on: the page, cards/topbar/code blocks, and warn cards, badges and banners.
const SURFACES = ["--bg", "--surface", "--warn-bg"];
const TEXT = 4.5;
const UI = 3;

// [foreground, backgrounds, minimum ratio] for every pair the stylesheets use.
const PAIRS: [string, string[], number][] = [
  ["--text", SURFACES, TEXT], // body, inputs, buttons, badges, maintenance banner
  ["--muted", SURFACES, TEXT], // hints, counters, log events, chart labels, muted text in warn cards
  ["--link", SURFACES, TEXT], // links, also inside the maintenance banner
  ["--danger", SURFACES, TEXT], // field errors, stderr lines, over-limit counter
  ["--bg", ["--text"], TEXT], // .notice toast
  // KIN-119: primary buttons and the skip link are filled with brand Honey (--primary). Their text identifies them, so
  // the fill needs no 3:1 against the page (WCAG 1.4.11 exempts it); the text on it needs 4.5:1, hovered too. The one
  // icon-only primary, Send in the composer, is identified by its arrow, which has the same 9:1 on the fill.
  ["--primary-text", ["--primary", "--primary-hover"], TEXT], // primary buttons, skip link
  ["--danger-text", ["--danger"], TEXT], // danger buttons, critical badges
  ["--focus", SURFACES, UI], // focus ring: drawn with a 2px offset, so it sits on the surface, never on the fill
  ["--accent", SURFACES, UI], // current nav/revision/segment, spinner, chart series, secret and warning edges
  ["--control", SURFACES, UI], // KIN-186: checked checkboxes, radios and range thumbs (accent-color)
  ["--danger", SURFACES, UI], // invalid inputs, failed-state badge borders, critical threshold
  ["--warn-border", SURFACES, UI], // warn badges/cards, warning threshold
  ["--border-strong", SURFACES, UI], // chart axes, avatars, tags
  ["--field-edge", SURFACES, UI], // KIN-567: the edge of a field and of a box, the fill of a chart and a meter
  ["--success", SURFACES, UI], // success badge icons and borders (KIN-120); the badge text names the state
  ["--info", SURFACES, UI], // info badge icons and borders (KIN-120)
  ["--warn-text", SURFACES, TEXT], // text on warning surfaces (KIN-114)
  ["--attention-text", ["--bg", "--surface"], TEXT], // KIN-686: the count of what waits, in the rail and the tab bar
  ["--warn-muted", ["--warn-bg"], TEXT], // hints on warning surfaces
  ["--warn-link", ["--warn-bg"], TEXT], // links on warning surfaces, e.g. the maintenance banner
  // KIN-140: the runner terminal is a dark screen in both themes; xterm draws its text, ANSI colours and cursor on it.
  ["--terminal-fg", ["--terminal-bg", "--terminal-selection"], TEXT],
  ["--terminal-red", ["--terminal-bg"], TEXT],
  ["--terminal-green", ["--terminal-bg"], TEXT],
  ["--terminal-yellow", ["--terminal-bg"], TEXT],
  ["--terminal-blue", ["--terminal-bg"], TEXT],
  ["--terminal-cursor", ["--terminal-bg"], UI],
  ["--border-strong", ["--terminal-bg"], UI], // the screen's frame
  // KIN-483: syntax colours in code blocks (on --bg) and wherever a block sits on a card (--surface).
  ["--syntax-keyword", ["--bg", "--surface"], TEXT],
  ["--syntax-string", ["--bg", "--surface"], TEXT],
  ["--syntax-number", ["--bg", "--surface"], TEXT],
  ["--syntax-comment", ["--bg", "--surface"], TEXT],
  ["--syntax-title", ["--bg", "--surface"], TEXT],
  ["--syntax-deleted", ["--bg", "--surface"], TEXT],
];

// Colour tokens with no contrast requirement, and why.
const DECORATIVE: Record<string, string> = {
  "--border": "dividers and card/table outlines next to a contrasting fill or text; never a control's only boundary",
};

describe.each(Object.entries(themes))("%s theme", (_, t) => {
  const cases = PAIRS.flatMap(([fg, bgs, min]) => bgs.map((bg) => [fg, bg, min] as const));

  it("resolves every colour token to a 6-digit hex fallback", () => {
    expect(Object.entries(t).filter(([, hex]) => hex === null)).toEqual([]);
  });

  it.each(cases)("%s on %s has at least %s:1", (fg, bg, min) => {
    expect(t[fg]).toMatch(/^#[0-9a-fA-F]{6}$/);
    expect(t[bg]).toMatch(/^#[0-9a-fA-F]{6}$/);
    expect(ratio(t[fg]!, t[bg]!)).toBeGreaterThanOrEqual(min);
  });

  // KIN-672: tone parts, a line only whispers; it is still there where it is the last sign (a table's rows).
  it("keeps the decorative line quiet on every ground: seen, at most 1.45:1", () => {
    for (const bg of ["--bg", "--surface"]) {
      expect(ratio(t["--border"]!, t[bg]!)).toBeGreaterThan(1.15);
      expect(ratio(t["--border"]!, t[bg]!)).toBeLessThanOrEqual(1.45);
    }
  });

  it("checks or exempts every colour token it declares", () => {
    const covered = new Set([...PAIRS.flatMap(([fg, bgs]) => [fg, ...bgs]), ...Object.keys(DECORATIVE)]);
    expect(Object.keys(t).filter((name) => !covered.has(name))).toEqual([]);
  });
});

// KIN-485: a state badge (and a chosen segment) is tinted with its tone: color-mix(in srgb, <tone> var(--tint),
// transparent) over the ground it sits on. Its words keep the text colour (4.5:1) and its icon the full tone (3:1) on
// that tint, on every ground, in both themes. On a warning surface the text is --warn-text (blocks.css).
const TINT = Number.parseFloat(/--tint:\s*([\d.]+)%/.exec(css)![1]!) / 100;
function tinted(tone: string, ground: string): string {
  const ch = (hex: string, i: number) => parseInt(hex.slice(i, i + 2), 16);
  return `#${[1, 3, 5].map((i) => Math.round(ch(tone, i) * TINT + ch(ground, i) * (1 - TINT)).toString(16).padStart(2, "0")).join("")}`;
}
const TONES = ["--info", "--success", "--danger", "--warn-border", "--accent"];

describe.each(Object.entries(themes))("%s theme, tinted badges (KIN-485)", (_, t) => {
  it("declares a tint between 5 and 25 %", () => {
    expect(TINT).toBeGreaterThanOrEqual(0.05);
    expect(TINT).toBeLessThanOrEqual(0.25);
  });
  const cases = TONES.flatMap((tone) => SURFACES.map((ground) => [tone, ground] as const));
  it.each(cases)("%s tint on %s keeps the text at 4.5:1", (tone, ground) => {
    const text = ground === "--warn-bg" ? t["--warn-text"]! : t["--text"]!;
    expect(ratio(text, tinted(t[tone]!, t[ground]!))).toBeGreaterThanOrEqual(TEXT);
  });
  // A chosen segment (--accent) has no icon; its ring is checked on the ground.
  it.each(cases.filter(([tone]) => tone !== "--accent"))("%s tint on %s keeps the icon in the tone at 3:1", (tone, ground) => {
    expect(ratio(t[tone]!, tinted(t[tone]!, t[ground]!))).toBeGreaterThanOrEqual(UI);
  });
});

// Every `selector { declarations }` rule of a sheet, at any nesting depth.
function rules(sheet: string): { selector: string; body: string }[] {
  return [...sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({
    selector: m[1]!.trim().replace(/\s+/g, " "),
    body: m[2]!,
  }));
}

const LITERAL =
  /#[0-9a-fA-F]{3,8}\b|\b(rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|light-dark)\(|\b(white|black|red|green|blue|yellow|orange|purple|pink|teal|silver|gray|grey|navy|maroon|olive|lime|aqua|fuchsia|cyan|magenta|gold|brown)\b/i;
// Literal colours that are not a theme pair: the dialog's scrim token (tokens.css), the same ink in both themes, declared on
// ::backdrop itself because older engines do not hand it the tokens of :root.
const LITERAL_ALLOWED = new Set(["::backdrop"]);

// `property: value` pairs of a rule body; url(…) is dropped first, so data URLs neither split nor match.
function declarations(body: string): [string, string][] {
  return body
    .replace(/url\([^)]*\)/g, "url()")
    .split(";")
    .filter((d) => d.includes(":"))
    .map((d) => [d.slice(0, d.indexOf(":")).trim(), d.slice(d.indexOf(":") + 1).trim()]);
}
const varsIn = (value: string) => [...value.matchAll(/var\((--[\w-]+)/g)].map((m) => m[1]!);

/**
 * KIN-567: fills that are a mix over whatever lies under them (an ordinary button, what is chosen), with the text a rule may
 * set on them. No single pair says whether they read, so each is computed below over every ground, under the hover veil too.
 */
const MIXES: Record<string, { of: string; text: string[] }> = {
  "--action-fill": { of: "--text", text: ["--text", "--muted", "--link"] },
  "--state-selected": { of: "--primary", text: ["--text", "--muted"] },
  "--state-hover": { of: "--text", text: ["--text", "--muted", "--control"] }, // --control: the edge of a hovered option
  // KIN-672: raw text on a well: code in its syntax colours, a log's errors, a file's icon.
  "--well": { of: "--text", text: ["--text", "--muted", "--link", "--accent", "--danger", "--syntax-keyword", "--syntax-string", "--syntax-number", "--syntax-comment", "--syntax-title", "--syntax-deleted"] },
  "--state-press": { of: "--text", text: ["--text"] },
};

const declared = new Set([...css.matchAll(/(--[\w-]+)\s*:/g)].map((m) => m[1]!));
// --warn-tint is --warn-bg in light and a mix over the surface in dark; its text is computed below.
const WARN_TINT = ["--warn-text", "--warn-muted", "--warn-link"];
const paired = (fg: string, bg: string) => (bg === "--warn-tint" && WARN_TINT.includes(fg)) || PAIRS.some(([f, bgs]) => f === fg && bgs.includes(bg)) || !!MIXES[bg]?.text.includes(fg);

describe.each(Object.entries(themes))("%s theme, mixed fills (KIN-567)", (theme, t) => {
  const share = (token: string) => {
    const m = new RegExp(`${token}: color-mix\\(in srgb, var\\((--[\\w-]+)\\) (\\d+)%, transparent\\)`).exec(css);
    if (!m) throw new Error(`${token} is not a color-mix over transparent`);
    return { of: m[1]!, part: Number(m[2]) / 100 };
  };
  const over = (top: string, part: number, ground: string) =>
    `#${[1, 3, 5].map((i) => Math.round(parseInt(top.slice(i, i + 2), 16) * part + parseInt(ground.slice(i, i + 2), 16) * (1 - part)).toString(16).padStart(2, "0")).join("")}`;
  const cases = Object.entries(MIXES).flatMap(([fill, { of, text }]) => SURFACES.flatMap((ground) => text.map((fg) => [fg, fill, ground, of] as const)));

  it.each(cases)("%s on %s over %s has at least 4.5:1, hovered too if it stays that colour", (fg, fill, ground, of) => {
    const mix = share(fill);
    expect(mix.of).toBe(of);
    const filled = over(t[of]!, mix.part, t[ground]!);
    const hovered = over(t["--text"]!, share("--state-hover").part, filled);
    // Muted words on a track (a segment not chosen) turn to --text under the pointer, so only --text meets the veil.
    // Code is never a target itself, so its syntax colours do not meet the veil either.
    for (const bg of fg === "--muted" || fg.startsWith("--syntax-") ? [filled] : [filled, hovered]) expect(ratio(t[fg]!, bg)).toBeGreaterThanOrEqual(TEXT);
  });

  it.each(WARN_TINT)("%s on a warning badge has 4.5:1", (fg) => {
    const part = Number(/--warn-tint: color-mix\(in srgb, var\(--warn-border\) (\d+)%, var\(--surface\)\)/.exec(css)![1]) / 100;
    const ground = theme === "light" ? t["--warn-bg"]! : over(t["--warn-border"]!, part, t["--surface"]!);
    expect(ratio(t[fg]!, ground)).toBeGreaterThanOrEqual(TEXT);
  });

  // The end of a bar is where its fill meets its track, so the two are told apart by themselves.
  it.each([["--chart", "--field-edge"], ["--warn-border", "--warn-border"], ["--danger", "--danger"]])("the fill of a bar in %s has 3:1 on its own track", (_name, fill) => {
    const parts = [...css.matchAll(/--meter-track: color-mix\(in srgb, var\(--(?:fill|chart)\) (\d+)%, var\(--surface\)\)/g)].map((m) => Number(m[1]) / 100);
    expect(parts.length).toBeGreaterThan(0);
    for (const part of parts) expect(ratio(t[fill]!, over(t[fill]!, part, t["--surface"]!))).toBeGreaterThanOrEqual(UI);
  });

  // KIN-673: a toggle that is on is a --surface sheet with a --field-edge ring (direction.test.ts).
  it.each(["--bg", "--surface"])("the ring of a toggle that is on has 3:1 on its sheet and on %s around it", (ground) => {
    for (const bg of [t["--surface"]!, t[ground]!]) expect(ratio(t["--field-edge"]!, bg)).toBeGreaterThanOrEqual(UI);
  });

  it("the word on a raised thumb has 4.5:1", () => {
    const m = /--thumb-raised: color-mix\(in srgb, var\(--text\) (\d+)%, var\(--surface\)\)/.exec(css)!;
    for (const thumb of [t["--surface"]!, over(t["--text"]!, Number(m[1]) / 100, t["--surface"]!)]) expect(ratio(t["--text"]!, thumb)).toBeGreaterThanOrEqual(TEXT);
  });

  it.each(SURFACES)("the mark of what is chosen has 3:1 on the selected tint and on the track over %s", (ground) => {
    const selected = over(t["--primary"]!, share("--state-selected").part, t[ground]!);
    const track = over(t["--text"]!, share("--action-fill").part, t[ground]!);
    for (const bg of [selected, track]) expect(ratio(t["--accent"]!, bg)).toBeGreaterThanOrEqual(UI);
  });

  it("selected and hovered are different fills", () => {
    const selected = over(t["--primary"]!, share("--state-selected").part, t["--surface"]!);
    const hovered = over(t["--text"]!, share("--state-hover").part, t["--surface"]!);
    expect(selected).not.toBe(hovered);
  });
});

// KIN-631: in the Mini App the words are nudged against the same fills, computed from Telegram's colours.
it("tells the Mini App the shares of the fills", () => {
  const share = (token: string) => Number(new RegExp(`${token}: color-mix\\(in srgb, var\\(--[\\w-]+\\) (\\d+)%, transparent\\)`).exec(css)?.[1]) / 100;
  expect(FILLS).toEqual({ action: share("--action-fill"), press: share("--state-press"), selected: share("--state-selected"), hover: share("--state-hover") });
});

// KIN-631: a muted word on a tint is too faint; a plain badge has no tint and is muted (KIN-675).
it("writes a tinted badge in the text colour wherever it stands", () => {
  const toned = rules(css).filter((r) => /\.tone-(warning|danger)/.test(r.selector) && !r.selector.includes(".badge-icon"));
  expect(toned.some((r) => /(^|[;\s])color: var\(--text\)/.test(r.body) && r.selector.includes(".tone-danger"))).toBe(true);
});

describe.each(Object.keys(sheets))("%s", (file) => {
  const sheetRules = rules(sheets[file]!).filter(({ selector }) => !selector.startsWith(":root"));

  it("takes every colour from a theme token", () => {
    const offenders = sheetRules
      .filter(({ selector }) => !LITERAL_ALLOWED.has(selector))
      .flatMap(({ selector, body }) =>
        declarations(body)
          .filter(([, value]) => LITERAL.test(value))
          .map(([prop, value]) => `${selector} { ${prop}: ${value} }`),
      );
    expect(offenders).toEqual([]);
  });

  it("refers only to declared tokens", () => {
    // Set at run time: by Telegram, and by Radix on the layer it places (the room it has, KIN-432).
    const unknown = sheetRules.flatMap(({ selector, body }) =>
      varsIn(body)
        .filter((name) => !declared.has(name) && !name.startsWith("--tg-theme-") && !name.startsWith("--radix-"))
        .map((name) => `${selector}: ${name}`),
    );
    expect(unknown).toEqual([]);
  });

  // A rule that sets its own background makes a pair with the text colour and the borders it sets: each such pair
  // must be one PAIRS checks (a border in the fill's own colour, or a decorative one, draws nothing to check).
  it("checks every colour pair a rule sets together", () => {
    const unchecked = sheetRules.flatMap(({ selector, body }) => {
      const decls = declarations(body);
      const bg = decls.filter(([p]) => /^background(-color)?$/.test(p)).flatMap(([, v]) => varsIn(v))[0];
      if (!bg) return [];
      return decls
        .filter(([p]) => p === "color" || /^(border|outline)(-[a-z]+)*$/.test(p))
        .flatMap(([, v]) => varsIn(v))
        .filter((fg) => fg in themes.light && fg !== bg && !(fg in DECORATIVE) && !paired(fg, bg))
        .map((fg) => `${selector}: ${fg} on ${bg}`);
    });
    expect(unchecked).toEqual([]);
  });

  it("draws control boundaries and chart axes with --border-strong, not the decorative --border", () => {
    const control = /(^|[\s,])(input|select|textarea)\b|\.button\b|\.segmented label|\.chart-plot$/;
    const offenders = sheetRules
      .filter(({ selector, body }) => control.test(selector) && /border[\w-]*\s*:[^;]*var\(--border\)/.test(body))
      .map(({ selector }) => selector);
    expect(offenders).toEqual([]);
  });
});

// KIN-114: Telegram's theme params replace --text, --muted and --link, and nothing bounds them against our --warn-bg
// (Telegram's own light hint #707579 and link #2481cc reach only 4.3:1 and 3.8:1 on it). So every rule that paints
// --warn-bg points those tokens, and its own colour, at warn tokens Telegram never sets. Resolved like the browser
// does — the rule's custom properties first, then the theme block, var() fallbacks when Telegram leaves one unset —
// the text, hints and links on each warning surface must reach 4.5:1 whatever palette Telegram sends.
const TELEGRAM_PALETTES: Record<string, { theme: keyof typeof themes; params: Record<string, string> }> = {
  "Telegram light": {
    theme: "light",
    params: { bg_color: "#ffffff", secondary_bg_color: "#f4f4f5", text_color: "#000000", hint_color: "#707579", link_color: "#2481cc", button_color: "#3390ec", button_text_color: "#ffffff" },
  },
  "Telegram dark": {
    theme: "dark",
    params: { bg_color: "#17212b", secondary_bg_color: "#232e3c", text_color: "#f5f5f5", hint_color: "#708499", link_color: "#6ab3f3", button_color: "#5288c1", button_text_color: "#ffffff" },
  },
  // KIN-694: a button the colour of the page, so the selected tint is no darker than the page and the neutral fills are.
  "pale button light": {
    theme: "light",
    params: { bg_color: "#ffffff", secondary_bg_color: "#f4f4f5", text_color: "#000000", hint_color: "#707579", link_color: "#2481cc", button_color: "#f0f0f0", button_text_color: "#000000" },
  },
  // A palette that would make warning text vanish if any of it reached a warning surface.
  // Telegram's background picks the theme (applyThemeParams), so its light/dark side always matches the theme.
  "hostile light": {
    theme: "light",
    params: { bg_color: "#ffffff", secondary_bg_color: "#efefef", text_color: "#fff6e0", hint_color: "#fff6e0", link_color: "#fff6e0" },
  },
  "hostile dark": {
    theme: "dark",
    params: { bg_color: "#000000", secondary_bg_color: "#2a2a2a", text_color: "#2b2412", hint_color: "#2b2412", link_color: "#2b2412" },
  },
};

function rawTokens(selector: string): Record<string, string> {
  const start = css.indexOf(`${selector} {`);
  const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("}", start));
  return Object.fromEntries([...body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)].map((m) => [m[1]!, m[2]!.trim()]));
}
// The dark block overrides the light base, as the cascade does.
const rawThemes = { light: rawTokens(":root"), dark: { ...rawTokens(":root"), ...rawTokens(':root[data-theme="dark"]') } };

// Resolves a colour value: `#hex`, or `var(--name[, fallback])` looked up in the scopes (innermost first), where
// --tg-theme-* comes from Telegram's params and falls back when Telegram does not send it.
function resolve(value: string, scopes: Record<string, string>[], tg: Record<string, string>, depth = 0): string {
  if (depth > 10) throw new Error(`var() cycle in ${value}`);
  const v = value.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(v)) return v.toLowerCase();
  const m = /^var\((--[\w-]+)\s*(?:,\s*(.+))?\)$/.exec(v);
  if (!m) throw new Error(`cannot resolve ${v}`);
  const name = m[1]!;
  const fallback = m[2];
  const tgKey = name.startsWith("--tg-theme-") ? name.slice("--tg-theme-".length).replaceAll("-", "_") : null;
  const found = tgKey !== null ? tg[tgKey] : scopes.find((s) => name in s)?.[name];
  if (found !== undefined) return resolve(found, scopes, tg, depth + 1);
  if (fallback === undefined) throw new Error(`${name} is not set`);
  return resolve(fallback, scopes, tg, depth + 1);
}

const warnRules = Object.entries(sheets).flatMap(([file, sheet]) =>
  rules(sheet)
    .filter(({ selector, body }) => !selector.startsWith(":root") && /background(-color)?\s*:\s*var\(--warn-bg\)/.test(body))
    .flatMap(({ selector, body }) => selector.split(",").map((s) => ({ where: `${file} ${s.trim()}`, decls: Object.fromEntries(declarations(body)) }))),
);

it("finds the warning surfaces", () => {
  expect(warnRules.length).toBeGreaterThanOrEqual(10);
});

describe.each(Object.entries(TELEGRAM_PALETTES))("warning surfaces with the %s palette", (_, { theme, params }) => {
  const root = rawThemes[theme];
  const cases = warnRules.flatMap(({ where, decls }) => {
    const scopes = [decls, root];
    const bg = resolve("var(--warn-bg)", scopes, params);
    // Without its own colour the surface inherits the page text colour, computed outside it.
    const own = decls.color ?? null;
    return [
      [where, "colour", own === null ? resolve("var(--text)", [root], params) : resolve(own, scopes, params), bg],
      [where, "--text", resolve("var(--text)", scopes, params), bg],
      [where, "--muted", resolve("var(--muted)", scopes, params), bg],
      [where, "--link", resolve("var(--link)", scopes, params), bg],
    ] as const;
  });

  it.each(cases)("%s: %s %s on %s has at least 4.5:1", (_where, _token, fg, bg) => {
    expect(ratio(fg, bg)).toBeGreaterThanOrEqual(TEXT);
  });

  // Controls and code blocks inside a warning card keep Telegram's --bg/--surface fill but take the card's
  // redefined --text and --muted.
  const nested = ["--bg", "--surface"].flatMap((fill) =>
    ["--warn-text", "--warn-muted"].map((fg) => {
      const scopes = [root];
      return [fg, fill, resolve(`var(${fg})`, scopes, params), resolve(`var(${fill})`, scopes, params)] as const;
    }),
  );
  it.each(nested)("%s on a nested %s fill (%s on %s) has at least 4.5:1", (_fg, _fill, fg, bg) => {
    expect(ratio(fg, bg)).toBeGreaterThanOrEqual(TEXT);
  });
});

// KIN-694: Telegram's hint colour alone misses 4.5:1 (#707579 is 4.2:1 on #f4f4f5), so the Mini App never paints it raw:
// applyThemeParams (features/telegram/client.ts) nudges it before --muted reads it. Checked here as the browser resolves
// it, over every resting and pressed ground muted words stand on: the page, the surface (a card), and one fill mixed over
// either. Fills stacked on fills are not among them: muted words do not go there (docs/design/calm-ui.md).
function inMiniApp(params: Record<string, string>): Record<string, string> {
  const set: Record<string, string> = {};
  const style = Object.assign([] as string[], {
    setProperty: (name: string, value: string) => void (set[name.slice("--tg-theme-".length).replaceAll("-", "_")] = value),
    removeProperty: () => "",
  });
  applyThemeParams(JSON.stringify(params), { style, dataset: {} } as unknown as HTMLElement);
  return set;
}

function mixed(token: string, scopes: Record<string, string>[], params: Record<string, string>, ground: string): string {
  const m = new RegExp(`${token}: color-mix\\(in srgb, var\\((--[\\w-]+)\\) (\\d+)%, transparent\\)`).exec(css)!;
  const [top, part] = [resolve(`var(${m[1]})`, scopes, params), Number(m[2]) / 100];
  return `#${[1, 3, 5].map((i) => Math.round(parseInt(top.slice(i, i + 2), 16) * part + parseInt(ground.slice(i, i + 2), 16) * (1 - part)).toString(16).padStart(2, "0")).join("")}`;
}

describe.each(Object.entries(TELEGRAM_PALETTES))("muted words with the %s palette (KIN-694)", (_, { theme, params }) => {
  const scopes = [rawThemes[theme]];
  const tg = inMiniApp(params);
  const muted = resolve("var(--muted)", scopes, tg);
  const grounds = ["--bg", "--surface"].flatMap((name) => {
    const ground = resolve(`var(${name})`, scopes, tg);
    const fills = ["--well", "--action-fill", "--state-press", "--state-selected"].map((fill) => [`${fill} over ${name}`, mixed(fill, scopes, tg, ground)] as const);
    return [[name, ground] as const, ...fills];
  });

  it.each(grounds)("reach 4.5:1 on the resting or pressed ground %s", (_name, ground) => {
    expect(ratio(muted, ground)).toBeGreaterThanOrEqual(TEXT);
  });
});

// KIN-686: the count of what waits for the person stands on the page (the rail) or the surface (the tab bar), at rest,
// under the pointer, and on the fill of the current place. It is told from the words beside it by its colour as well.
describe.each([["light", "light", {}], ["dark", "dark", {}], ...Object.entries(TELEGRAM_PALETTES).map(([name, p]) => [name, p.theme, inMiniApp(p.params)] as const)] as [string, keyof typeof rawThemes, Record<string, string>][])(
  "the count of what waits, %s (KIN-686)", (_, theme, tg) => {
    const scopes = [rawThemes[theme]];
    const attention = resolve("var(--attention-text)", scopes, tg);
    const grounds = ["--bg", "--surface"].flatMap((name) => {
      const ground = resolve(`var(${name})`, scopes, tg);
      const current = mixed("--action-fill", scopes, tg, ground);
      return [[name, ground], [`${name}, hovered`, mixed("--state-hover", scopes, tg, ground)],
        [`${name}, current`, current], [`${name}, current and hovered`, mixed("--state-hover", scopes, tg, current)]] as const;
    });
    it.each(grounds)("has 4.5:1 on %s", (_name, ground) => {
      expect(ratio(attention, ground)).toBeGreaterThanOrEqual(TEXT);
    });
    it("is a colour of its own, not the text's", () => {
      expect(attention).not.toBe(resolve("var(--text)", scopes, tg));
    });
  });

it("takes the attention colour from the brand's warning, for that count alone (KIN-686)", () => {
  for (const t of Object.values(themes)) expect(t["--attention-text"]).toBe(t["--warn-link"]);
  const users = Object.values(sheets).flatMap((sheet) => rules(sheet).filter((r) => /var\(--attention-text\)/.test(r.body)).map((r) => r.selector));
  expect(users).toEqual([":is(.wb-rail, .tab-link) .nav-count"]);
});

// KIN-675, KIN-694: a plain badge is muted in the Mini App as everywhere; no sheet works around the hint colour.
it("keeps a plain badge muted in the Mini App too", () => {
  const sheetRules = rules(sheets["styles.css"]!);
  expect(sheetRules.filter((r) => r.selector.includes("data-tg") && r.selector.includes(".badge"))).toEqual([]);
  expect(declarations(sheetRules.find((r) => r.selector === ".badge")!.body)).toContainEqual(["color", "var(--muted)"]);
});

// KIN-186: checkboxes, radios and ranges take the brand control colour, never the browser's default blue — set once for
// every input in styles.css (dark amber in light, Honey in dark, Telegram's button colour in the Mini App).
describe("form control accent", () => {
  const accentRules = Object.entries(sheets).flatMap(([file, sheet]) =>
    rules(sheet)
      .filter(({ body }) => /accent-color\s*:/.test(body))
      .map(({ selector, body }) => ({ file, selector, value: /accent-color\s*:\s*([^;]+)/.exec(body)![1]!.trim() })),
  );

  it("sets accent-color on every input from the --control token", () => {
    const global = accentRules.find((r) => r.file === "styles.css" && r.selector.split(",").map((x) => x.trim()).includes("input"));
    expect(global?.value).toBe("var(--control)");
  });

  it("never overrides it with another colour", () => {
    expect(accentRules.filter((r) => r.value !== "var(--control)")).toEqual([]);
  });

  it("follows Telegram's button colour in the Mini App", () => {
    expect(rawThemes.light["--control"]).toMatch(/^var\(--tg-theme-button-color,/);
    expect(rawThemes.dark["--control"]).toMatch(/^var\(--tg-theme-button-color,/);
    expect(resolve("var(--control)", [rawThemes.light], TELEGRAM_PALETTES["Telegram light"]!.params)).toBe("#3390ec");
    expect(resolve("var(--control)", [rawThemes.dark], TELEGRAM_PALETTES["Telegram dark"]!.params)).toBe("#5288c1");
  });
});

// KIN-463, KIN-635: a placeholder is a visible cue, so in every field it takes the --muted token (checked above against every
// surface, and on the fill of a disabled field with the mixes) at full opacity, never the browser's own grey.
describe("placeholder of every field", () => {
  const placeholders = Object.entries(sheets).flatMap(([file, sheet]) =>
    rules(sheet)
      .filter(({ selector }) => selector.includes("::placeholder"))
      .map(({ selector, body }) => ({ file, selector, decls: Object.fromEntries(declarations(body)) })),
  );

  it("sets it once for every input and textarea", () => {
    const all = placeholders.find((r) => r.selector.split(",").some((s) => s.trim() === "::placeholder"));
    expect(all, "no ::placeholder rule for every field").toBeDefined();
    expect([all!.decls.color, all!.decls.opacity]).toEqual(["var(--muted)", "1"]);
  });

  it("is never given another colour or faded", () => {
    expect(placeholders.filter((r) => (r.decls.color ?? "var(--muted)") !== "var(--muted)" || (r.decls.opacity ?? "1") !== "1")).toEqual([]);
  });
});
