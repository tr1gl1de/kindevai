// @vitest-environment node
// KIN-119: the web UI follows the Kindevai Brand System v1.0 — brand palette in the theme tokens (light + dark),
// Inter / Source Serif 4 / JetBrains Mono served from the app itself (no font CDN), page title and favicon.
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { baseCss, baseParts } from "./baseCss";

const web = fileURLToPath(new URL("../../", import.meta.url));
const read = (f: string) => readFileSync(`${web}${f}`, "utf8");
const css = baseCss().replace(/\/\*[\s\S]*?\*\//g, "");

// The value a `<selector> { … }` block of styles.css gives a custom property, its var() fallback when it has one.
function token(selector: string, name: string): string {
  const start = css.indexOf(`${selector} {`);
  if (start < 0) throw new Error(`styles.css has no ${selector} block`);
  const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("}", start));
  const m = new RegExp(`${name}\\s*:\\s*([^;]+);`).exec(body);
  if (!m) throw new Error(`${selector} does not set ${name}`);
  const v = m[1]!.trim();
  return (/(#[0-9a-fA-F]{6})\)?$/.exec(v)?.[1] ?? v).toLowerCase();
}

const DARK = ':root[data-theme="dark"]';

describe("brand palette", () => {
  it.each([
    [":root", "--bg", "#f9f6ec"], // Cream
    [":root", "--surface", "#ffffff"],
    [":root", "--text", "#242420"], // Charcoal
    [":root", "--primary", "#ffb928"], // Honey: the main action
    [":root", "--primary-text", "#242420"], // never white on Honey
    [":root", "--border-strong", "#817f74"],
    [":root", "--danger", "#b42335"],
    [DARK, "--bg", "#191916"],
    [DARK, "--surface", "#242420"],
    [DARK, "--text", "#f9f6ec"],
    [DARK, "--primary", "#ffb928"],
    [DARK, "--primary-text", "#242420"],
    [DARK, "--accent", "#ffb928"],
    [DARK, "--danger", "#ff9aa5"],
  ])("%s sets %s to %s", (selector, name, hex) => {
    expect(token(selector, name)).toBe(hex);
  });

  it("keeps the Telegram Mini App theme in charge of the primary button", () => {
    expect(css).toMatch(/--primary:\s*var\(--tg-theme-button-color,/);
    expect(css).toMatch(/--primary-text:\s*var\(--tg-theme-button-text-color,/);
    // A hover shade of Honey under Telegram's (often white) button text would be unreadable.
    expect(css.match(/--primary-hover:\s*var\(--tg-theme-button-color,/g)).toHaveLength(3);
  });

  it("fills primary buttons and the skip link with the primary tokens", () => {
    for (const selector of [".button.primary", ".skip-link"]) {
      const body = css.slice(css.indexOf(`${selector} {`));
      expect(body.slice(0, body.indexOf("}"))).toMatch(/background:\s*var\(--primary\);[\s\S]*color:\s*var\(--primary-text\);/);
    }
  });
});

describe("typography", () => {
  it("uses Inter for the interface, Source Serif 4 for display and JetBrains Mono for code, with system fallbacks (KIN-672)", () => {
    expect(css).toMatch(/--font-ui:\s*"Inter Variable",[^;]*system-ui/);
    expect(css).toMatch(/--font-display:\s*"Source Serif 4 Variable",[^;]*serif/);
    expect(css).toMatch(/--font-mono:\s*"JetBrains Mono Variable",[^;]*monospace/);
    expect(css).toMatch(/font-family:\s*var\(--font-ui\)/);
    expect(css).toMatch(/code,\s*pre,\s*kbd,\s*samp[^{}]*\{[^}]*font-family:\s*var\(--font-mono\)/);
  });

  it("serves the fonts from the app bundle, never from a font CDN", () => {
    const main = read("src/main.tsx");
    // Only the weight axis: no italic, no optical size, no static files.
    const fonts = [...main.matchAll(/import "(@fontsource[^"]+)";/g)].map((m) => m[1]);
    expect(fonts).toEqual(["inter", "source-serif-4", "jetbrains-mono"].map((f) => `@fontsource-variable/${f}/wght.css`));
    for (const f of fonts) {
      const faces = read(`node_modules/${f}`).match(/@font-face\s*\{[^}]*\}/g)!;
      expect(faces.filter((x) => /unicode-range/.test(x) && /url\(\.\/files\//.test(x))).toHaveLength(faces.length);
      for (const subset of ["latin", "cyrillic"]) expect(faces.some((x) => x.includes(`-${subset}-wght-normal.woff2`))).toBe(true);
    }
    expect(read("package.json")).not.toContain("nunito");
    for (const f of ["index.html", "src/styles.css", ...baseParts.map((p) => `src/${p}`), "src/main.tsx"]) {
      expect(`${f}: ${read(f)}`).not.toMatch(/fonts\.(googleapis|gstatic)\.com|fonts\.bunny\.net|use\.typekit/);
    }
  });

  // KIN-164: Vite inlines small assets as data: URLs, and the CSP (default-src 'self') blocks a data: font — the
  // JetBrains Mono cyrillic-ext subset was one, a console error on every page. Fonts always ship as files.
  it("never inlines a font as a data: URL", async () => {
    const { default: config } = await import("../../vite.config");
    const limit = config.build?.assetsInlineLimit;
    if (typeof limit !== "function") throw new Error("build.assetsInlineLimit must decide per file");
    for (const f of ["a.woff2", "a.woff", "a.ttf", "a.otf"]) expect({ f, inline: limit(f, Buffer.alloc(16)) }).toEqual({ f, inline: false });
    // A build in this checkout (make build) is checked too: no stylesheet carries a data: font.
    const assets = `${web}dist/app/assets`;
    if (!existsSync(assets)) return;
    for (const f of readdirSync(assets).filter((n) => n.endsWith(".css"))) {
      expect(`${f}: ${readFileSync(`${assets}/${f}`, "utf8")}`).not.toMatch(/url\(\s*["']?data:(font\/|application\/(x-)?font)/);
    }
  });
});

// KIN-164: in the Mini App --accent (current nav, segment rings, chart series, icons) follows Telegram's link colour,
// which webapp.ts keeps at 4.5:1 on --bg and --surface; the button colour is tuned against its label only.
describe("Telegram accent", () => {
  it.each([":root", DARK])("%s takes --accent from the readable link colour", (selector) => {
    const start = css.indexOf(`${selector} {`);
    const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("}", start));
    expect(body).toMatch(/--accent:\s*var\(--tg-theme-link-color,/);
  });
});

describe("page identity", () => {
  const html = read("index.html");

  it("titles the page Kindevai", () => {
    expect(html).toMatch(/<title>Kindevai<\/title>/);
  });

  it.each([
    ['rel="icon" href="/favicon.svg" type="image/svg+xml"', "public/favicon.svg"],
    ['rel="icon" href="/favicon.ico" sizes="32x32"', "public/favicon.ico"],
  ])("links %s and ships the file", (link, file) => {
    expect(html).toContain(link);
    expect(existsSync(`${web}${file}`)).toBe(true);
  });
});
