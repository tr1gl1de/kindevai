import { expect, test, type Browser, type Locator, type Page } from "@playwright/test";
import { execFile } from "node:child_process";
import { cp, mkdir, readFile, readdir, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import { promisify } from "node:util";
import path from "node:path";
import { fileURLToPath } from "node:url";
import sharp from "sharp";
import { DEMO_NOW, DEMO_PASSWORD, pinLiveValues, type Ids } from "../support/demo";
import { confirmStepUps } from "../support/stepUp";
import { telegramTheme, type Lang, type Theme } from "../support/matrix";
import { notice as toast } from "../support/flow";
import {
  HERO_SIZE,
  MERGED_TASK,
  VIDEO_SIZE,
  fillNotice,
  heroFile,
  heroHtml,
  heroes,
  miniApp,
  miniAppHtml,
  telegramHtml,
  variants,
  type Assets,
  type CaptureIds,
  type Notice,
} from "./kit";

// KIN-166: the presentation kit (`make demo-capture`, playwright.capture.config.ts) on its own pinned demo seed:
// - docs/demo/<screen>-<theme>-<lang>.png — the hero screens framed in the brand, 2x DPR, palette-optimised;
// - docs/demo/raw/ — the same screens unframed (not committed; the CI artifact carries them);
// - docs/demo/core-flow-en.webm — the core flow: a new task, Plan with AI, an approval, the merge, the Telegram message
//   and the Mini App it opens.
// Both tests write into a staging folder; the last one moves the complete kit into docs/demo, so a failed run never
// leaves old and new shots mixed there.
// The browser clock stands still at the seed's "now" and live API values are pinned to it (support/demo.ts), so
// the shots do not change between runs.

test.describe.configure({ mode: "serial" });

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../../..");
const out = path.join(repo, "docs", "demo");
const stage = path.join(repo, "web", "test-results", "capture", "kit");
const raw = path.join(stage, "raw");
const LOCALE_KEY = "kindevai.locale"; // src/i18n LOCALE_STORAGE_KEY

const state = () => JSON.parse(process.env.VISUAL_STATE ?? "{}") as { cookies: []; origins: [] };

async function dataUrl(file: string, type: string): Promise<string> {
  return `data:${type};base64,${(await readFile(file)).toString("base64")}`;
}

async function loadAssets(): Promise<Assets> {
  const brand = path.join(repo, "docs", "brand");
  // The UI font's own stylesheet, with the subsets the captions use inlined and the others dropped.
  const fonts = path.join(repo, "web", "node_modules", "@fontsource-variable", "nunito-sans");
  const faces = (await readFile(path.join(fonts, "wght.css"), "utf8")).match(/@font-face\s*{[^}]*}/g) ?? [];
  let fontCss = "";
  let subsets = 0;
  for (const face of faces) {
    const file = /url\(\.\/files\/(nunito-sans-(?:latin|latin-ext|cyrillic)-wght-normal\.woff2)\)/.exec(face)?.[1];
    if (file) subsets++;
    if (file) fontCss += face.replace(/url\([^)]*\)/, `url(${await dataUrl(path.join(fonts, "files", file), "font/woff2")})`);
  }
  if (subsets !== 3) throw new Error(`Nunito Sans: ${subsets} of the 3 subsets (latin, latin-ext, cyrillic) in wght.css`);
  return {
    lockup: {
      light: await dataUrl(path.join(brand, "lockup-light.svg"), "image/svg+xml"),
      dark: await dataUrl(path.join(brand, "lockup-dark.svg"), "image/svg+xml"),
    },
    avatar: await dataUrl(path.join(brand, "telegram", "bot-avatar.svg"), "image/svg+xml"),
    fontCss,
  };
}

/** PNG with a 256-colour palette (libimagequant): UI shots lose nothing visible and shrink 3–4x. */
async function optimise(png: Buffer): Promise<Buffer> {
  return sharp(png).png({ palette: true, quality: 90, effort: 7, compressionLevel: 9 }).toBuffer();
}

function miniAppFragment(theme: Theme, lang: Lang): string {
  const user = JSON.stringify({ id: 1001, first_name: "Demo", language_code: lang });
  const initData = new URLSearchParams({ user, auth_date: "1764579600", hash: "0".repeat(64) }).toString();
  return `#${new URLSearchParams({
    tgWebAppData: initData,
    tgWebAppVersion: "8.0",
    tgWebAppPlatform: "ios",
    tgWebAppThemeParams: JSON.stringify(telegramTheme[theme]),
  }).toString()}`;
}

/** The visual suite's stable page (e2e/visual.e2e.ts): fixed clock, the language, pinned live API values. */
async function prepare(page: Page, lang: Lang) {
  await page.clock.setFixedTime(new Date(DEMO_NOW));
  await page.addInitScript(([key, l]) => window.localStorage.setItem(key!, l!), [LOCALE_KEY, lang]);
  await page.route("**/api/**", async (route) => {
    if (new URL(route.request().url()).pathname === "/api/setup/status") {
      return route.fulfill({ json: JSON.parse(process.env.VISUAL_SETUP ?? "null") });
    }
    const res = await route.fetch();
    if (!(res.headers()["content-type"] ?? "").includes("json")) return route.fulfill({ response: res });
    return route.fulfill({ response: res, body: pinLiveValues(await res.text()) });
  });
}

async function settle(page: Page) {
  await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible();
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  await page.waitForLoadState("networkidle");
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
}

interface Shot {
  theme: Theme;
  lang: Lang;
  path: string;
  phone?: boolean;
  scrollTo?: string;
  scale?: number;
}

/** A viewport screenshot of one app page (desktop 1440×900 or the Mini App 390×720). */
async function shoot(browser: Browser, s: Shot): Promise<Buffer> {
  const ctx = await browser.newContext({
    storageState: state(),
    viewport: s.phone ? { width: 390, height: 720 } : { width: 1440, height: 900 },
    deviceScaleFactor: s.scale ?? 2,
    isMobile: !!s.phone,
    hasTouch: !!s.phone,
    colorScheme: s.theme,
    locale: s.lang === "ru" ? "ru-RU" : "en-US",
    timezoneId: "UTC",
    reducedMotion: "reduce",
  });
  ctx.setDefaultTimeout(15_000);
  try {
    const page = await ctx.newPage();
    await prepare(page, s.lang);
    await page.goto(s.path + (s.phone ? miniAppFragment(s.theme, s.lang) : ""));
    await settle(page);
    if (s.scrollTo) {
      // The section (its card) just under the sticky app header.
      const heading = page.getByRole("heading", { name: s.scrollTo, exact: true }).first();
      await heading.evaluate((el) => {
        const header = document.querySelector("header")?.getBoundingClientRect().height ?? 0;
        const card = el.closest("section") ?? el;
        window.scrollTo(0, card.getBoundingClientRect().top + window.scrollY - header - 24);
      });
    }
    return await page.screenshot({ animations: "disabled", caret: "hide" });
  } finally {
    await ctx.close();
  }
}

/** Renders a frame page at 2x and writes it, optimised, to docs/demo/<file>. */
async function render(browser: Browser, html: string, file: string) {
  const ctx = await browser.newContext({ viewport: HERO_SIZE, deviceScaleFactor: 2 });
  try {
    const page = await ctx.newPage();
    await page.setContent(html, { waitUntil: "load" });
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await writeFile(path.join(stage, file), await optimise(await page.screenshot()));
  } finally {
    await ctx.close();
  }
}

async function captureIds(browser: Browser): Promise<CaptureIds> {
  const ids = JSON.parse(process.env.VISUAL_IDS ?? "null") as Ids;
  const ctx = await browser.newContext({ storageState: state() });
  try {
    const res = await ctx.request.get("/api/tasks");
    expect(res.ok()).toBe(true);
    const merged = ((await res.json()) as { tasks: { id: string; title: string }[] }).tasks.find((t) => t.title === MERGED_TASK);
    if (!merged) throw new Error(`demo dataset: no task "${MERGED_TASK}"; did the seed change? (cmd/ai-platform/demoseed.go)`);
    return { ...ids, mergedTask: merged.id };
  } finally {
    await ctx.close();
  }
}

/** The name of the project a task (by title) belongs to, from the API. */
async function projectOf(page: Page, title: string): Promise<string> {
  const tasks = (await (await page.request.get("/api/tasks")).json()) as { tasks: { title: string; projectId: string }[] };
  const projects = (await (await page.request.get("/api/projects")).json()) as { id: string; name: string }[];
  const id = tasks.tasks.find((t) => t.title === title)?.projectId;
  return projects.find((p) => p.id === id)?.name ?? "";
}

const png = (b: Buffer) => `data:image/png;base64,${b.toString("base64")}`;

let ffmpegBin = "";

test.beforeAll(async () => {
  ffmpegBin = await ffmpeg(); // before minutes of capture, not after
  await rm(stage, { recursive: true, force: true });
  await mkdir(raw, { recursive: true });
});

test("hero screens, framed in the brand, light and dark, English and Russian", async ({ browser }) => {
  test.setTimeout(900_000); // 24 shots and 20 frames, one after the other
  const assets = await loadAssets();
  const ids = await captureIds(browser);
  for (const v of variants) {
    for (const h of heroes) {
      const shot = await shoot(browser, { ...v, path: h.path(ids), scrollTo: h.scrollTo?.[v.lang] });
      await writeFile(path.join(raw, heroFile(h.key, v.theme, v.lang)), await optimise(shot));
      await render(browser, heroHtml(assets, v.theme, v.lang, h.caption[v.lang], png(shot)), heroFile(h.key, v.theme, v.lang));
    }
    const phones: Buffer[] = [];
    for (const [i, p] of miniApp.paths.entries()) {
      const shot = await shoot(browser, { ...v, path: p(ids), phone: true });
      await writeFile(path.join(raw, heroFile(`${miniApp.key}-${i + 1}`, v.theme, v.lang)), await optimise(shot));
      phones.push(shot);
    }
    await render(browser, miniAppHtml(assets, v.theme, v.lang, miniApp.caption[v.lang], phones.map(png)), heroFile(miniApp.key, v.theme, v.lang));
  }
});

/** Shows where the presenter clicks (a recording has no pointer): a Honey ring on the target for a moment. */
async function point(page: Page, target: Locator) {
  await target.scrollIntoViewIfNeeded();
  await target.evaluate((el: HTMLElement) => {
    el.style.outline = "4px solid #ffb928";
    el.style.outlineOffset = "3px";
  });
  await page.waitForTimeout(700);
  await target.evaluate((el: HTMLElement) => {
    el.style.outline = "";
    el.style.outlineOffset = "";
  });
}

async function press(page: Page, target: Locator) {
  await point(page, target);
  await target.click();
}

test("the core flow, recorded: task, plan, approval, merge, Telegram message, Mini App", async ({ browser }) => {
  const assets = await loadAssets();
  const golden = JSON.parse(
    await readFile(path.join(repo, "internal", "alerts", "domain", "testdata", "demo-capture-notice.golden.json"), "utf8"),
  ) as Record<Lang, Notice>;
  const videos = path.join(repo, "web", "test-results", "capture", "video");
  const ctx = await browser.newContext({
    storageState: state(),
    viewport: VIDEO_SIZE,
    colorScheme: "light",
    locale: "en-US",
    timezoneId: "UTC",
    reducedMotion: "reduce",
    recordVideo: { dir: videos, size: VIDEO_SIZE },
  });
  ctx.setDefaultTimeout(15_000);
  const page = await ctx.newPage();
  const video = page.video();
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the L2 approval asks for a step-up
  try {
    await prepare(page, "en");
    await page.goto("/");
    await settle(page);
    await page.waitForTimeout(2500);

    // A new task.
    const title = "Show a receipt link after payment";
    await page.goto("/tasks");
    await settle(page);
    await press(page, page.getByRole("button", { name: "New task" }));
    await page.getByLabel("Title").pressSequentially(title, { delay: 35 });
    await press(page, page.getByRole("button", { name: "Create task" }));
    const heading = page.getByRole("heading", { level: 1, name: title });
    await expect(heading).toBeVisible();
    const taskUrl = page.url();
    const header = heading.locator("xpath=ancestor::header[1]");

    // Plan with AI: the demo plans, implements, reviews, opens the pull request and merges.
    await press(page, header.getByRole("button", { name: "Plan with AI" }));
    const confirm = page.getByRole("alertdialog");
    // The confirmation shows only on some installations: wait for it briefly instead of a one-off check.
    if (await confirm.waitFor({ timeout: 2_000 }).then(() => true, () => false)) {
      await press(page, confirm.getByRole("button", { name: "Plan with AI" }));
    }
    await page.waitForTimeout(4000);

    // Meanwhile a risky plan waits for the Owner: approve it in the Approval Center.
    await page.goto("/approvals");
    await settle(page);
    await page.waitForTimeout(1200);
    await press(page, page.getByRole("link", { name: "Review and decide (Run the plan: Drop the legacy CSV exporter)" }));
    await settle(page);
    await page.waitForTimeout(1500);
    await press(page, page.getByRole("button", { name: /^Approve revision/ }));
    await expect(toast(page, "Approved.")).toBeVisible();
    await page.waitForTimeout(1500);

    // Back to the new task: it runs to the merged pull request.
    await page.goto(taskUrl);
    await settle(page);
    await expect(header.getByText("Completed", { exact: true })).toBeVisible({ timeout: 120_000 });
    await expect(header.getByText("Merged", { exact: true })).toBeVisible();
    await page.waitForTimeout(3000);

    const pr = Number(/#(\d+)/.exec((await header.getByRole("link", { name: /#\d+/ }).first().textContent()) ?? "")?.[1]);
    const project = await projectOf(page, title);
    expect(pr).toBeGreaterThan(0);
    expect(project).not.toBe("");
    const opened = await shoot(browser, { theme: "light", lang: "en", path: new URL(taskUrl).pathname, phone: true, scale: 1 });

    // The bot's message about it, and the Mini App its button opens.
    const notice = fillNotice(golden.en, { title, project, pr });
    await page.goto("about:blank");
    await page.setContent(telegramHtml(assets, "en", notice), { waitUntil: "load" });
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await page.waitForTimeout(3500);
    await point(page, page.locator("#open"));
    await page.setContent(telegramHtml(assets, "en", notice, png(opened)), { waitUntil: "load" });
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await page.waitForTimeout(4000);
  } finally {
    await ctx.close();
  }
  await compress(await video!.path(), path.join(stage, "core-flow-en.webm"));
  // The whole kit is there: replace docs/demo's shots with it (raw/ entirely, the rest file by file).
  await rm(path.join(out, "raw"), { recursive: true, force: true });
  await cp(stage, out, { recursive: true });
});

/** Playwright's browser folder (https://playwright.dev/docs/browsers#managing-browser-binaries). */
function browsersRoot(): string {
  const env = process.env.PLAYWRIGHT_BROWSERS_PATH;
  if (env === "0") return path.join(repo, "web", "node_modules", "playwright-core", ".local-browsers");
  if (env) return env;
  if (process.platform === "darwin") return path.join(os.homedir(), "Library", "Caches", "ms-playwright");
  if (process.platform === "win32") return path.join(process.env.LOCALAPPDATA ?? os.homedir(), "ms-playwright");
  return path.join(process.env.XDG_CACHE_HOME ?? path.join(os.homedir(), ".cache"), "ms-playwright");
}

/** Playwright's own ffmpeg build, the newest one (`make demo-capture` installs it; it also records the video). */
async function ffmpeg(): Promise<string> {
  const root = browsersRoot();
  const dirs = (await readdir(root).catch(() => [] as string[]))
    .filter((d) => /^ffmpeg-\d+$/.test(d))
    .sort((a, b) => Number(b.slice(7)) - Number(a.slice(7)));
  const bin = { linux: "ffmpeg-linux", darwin: "ffmpeg-mac", win32: "ffmpeg-win64.exe" }[process.platform as string];
  if (!dirs[0] || !bin) throw new Error(`no Playwright ffmpeg under ${root}: run "npx playwright install ffmpeg" in web/`);
  return path.join(root, dirs[0], bin);
}

/** Re-encodes the recording (realtime VP9 at 3.6 Mbit/s) for size: constant quality, ~5x smaller, same look. */
async function compress(from: string, to: string) {
  await promisify(execFile)(ffmpegBin, ["-loglevel", "error", "-y", "-i", from, "-an", "-c:v", "libvpx-vp9", "-crf", "38",
    "-b:v", "0", "-deadline", "good", "-cpu-used", "4", "-row-mt", "1", to]);
}
