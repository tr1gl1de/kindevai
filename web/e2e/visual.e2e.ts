import { expect, test as base, type Page } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import { DEMO_NOW, DEMO_PASSWORD, pinLiveValues, type Ids } from "./support/demo";
import { telegramTheme, type Variant } from "./support/matrix";
import { screens, type Screen } from "./support/screens";
import { measureOverview } from "./support/overviewLayout";
import { smallTouchTargets } from "./support/touch";
import { layOutName } from "./support/names";

// KIN-155: every key screen × the matrix (playwright.config.ts): a full-page screenshot compared with the committed
// baseline, plus page-level checks — no horizontal scroll, no console errors (CSP violations included), axe WCAG 2.2
// AA clean. The checks are soft, so one run reports all of them and still records the screenshot.

const LOCALE_KEY = "kindevai.locale"; // src/i18n LOCALE_STORAGE_KEY

// Console errors of the page under test (a fixture, so the listener is attached before the first navigation).
const test = base.extend<{ errors: string[] }>({
  errors: async ({ page }, provide) => {
    const errors: string[] = [];
    page.on("console", (m) => {
      // Failed requests are judged by the response listener below (Chromium logs them without the URL).
      if (m.type() === "error" && !/^Failed to load resource:/.test(m.text())) errors.push(m.text().slice(0, 300));
    });
    page.on("response", (r) => {
      // No failure is expected: the signed-out session probe answers 200 (KIN-203).
      if (r.status() >= 400) errors.push(`HTTP ${r.status()} ${new URL(r.url()).pathname}`);
    });
    page.on("pageerror", (e) => errors.push(`uncaught: ${e.message}`));
    await provide(errors);
  },
});

function ids(): Ids {
  return JSON.parse(process.env.VISUAL_IDS ?? "null") as Ids;
}

function miniAppFragment(v: Variant): string {
  const user = JSON.stringify({ id: 1001, first_name: "Demo", language_code: v.lang });
  const initData = new URLSearchParams({ user, auth_date: "1764579600", hash: "0".repeat(64) }).toString();
  return (
    "#" +
    new URLSearchParams({
      tgWebAppData: initData,
      tgWebAppVersion: "8.0",
      tgWebAppPlatform: "ios",
      tgWebAppThemeParams: JSON.stringify(telegramTheme[v.theme]),
    }).toString()
  );
}

async function prepare(page: Page, v: Variant, s: Screen, delayMs = 0) {
  await page.clock.setFixedTime(new Date(DEMO_NOW));
  await page.addInitScript(([key, lang]) => window.localStorage.setItem(key!, lang!), [LOCALE_KEY, v.lang]);
  // Every API call goes through route.fetch() (no streaming endpoints exist; an SSE/WebSocket one would need a bypass).
  await page.route("**/api/**", async (route) => {
    // Setup status is rate-limited per client address (1/s), and every page load asks: the suite answers it with the
    // server's own answer from global-setup (or "setup required" for the wizard screen).
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/setup/status") {
      return route.fulfill({ json: s.setupRequired ? { setupRequired: true } : JSON.parse(process.env.VISUAL_SETUP ?? "null") });
    }
    if (s.fail?.test(path)) {
      return route.fulfill({ status: 500, json: { error: "internal", message: "internal" } });
    }
    if (delayMs) await new Promise((r) => setTimeout(r, delayMs));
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

for (const s of screens) {
  test.describe(s.name, () => {
    if (!s.signedOut) test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

    test(`${s.name} looks right and passes the page checks`, async ({ page, errors }, info) => {
      const variant = info.project.metadata as Variant;
      test.skip(variant.miniApp && !!s.noMiniApp, "not a Mini App screen");
      await prepare(page, variant, s);
      await page.goto(s.path(ids()) + (variant.miniApp ? miniAppFragment(variant) : ""));
      await settle(page);

      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect.soft(overflow, "horizontal scroll (px)").toBeLessThanOrEqual(0);
      expect.soft(unknownViolations(await axeViolations(page), s.name, variant), "axe WCAG 2.2 AA violations").toEqual([]);
      // Phones and the Mini App: every tap target is at least 44×44 px (ux.md; KIN-163).
      if (variant.mobile) expect.soft(await smallTouchTargets(page), "touch targets under 44×44 px").toEqual([]);

      if (s.name === "overview") {
        // KIN-185: one-line deltas, full KPI rows of equal height, and a short page (~2000 px wide, ~3500 px on phones).
        const o = await measureOverview(page);
        expect.soft(o.deltas, "KPI deltas over one line or under the compact size").toEqual([]);
        expect.soft(o.rows, "KPI rows with unequal tiles or an empty cell").toEqual([]);
        expect.soft(o.contentBottom, "overview content height (px)").toBeLessThanOrEqual(variant.viewport.width >= 1440 ? 2000 : 3500);
      }

      await expect.soft(page).toHaveScreenshot(`${s.name}.png`, { fullPage: true });
      // The failures the screen asks for are expected; anything else is a bug.
      const expected = (e: string) => !!s.fail && /^HTTP 500 /.test(e) && s.fail.test(e.slice("HTTP 500 ".length));
      expect.soft(errors.filter((e) => !expected(e)), "console errors").toEqual([]);
    });
  });
}

// KIN-187: loading → loaded does not move the page: every API answer is held back so the skeletons show first, and the
// layout shifts recorded until the page settles stay under 0.05 (the "good" CLS threshold is 0.1). Desktop, light, EN.
const clsScreens: Screen[] = [
  { name: "overview", path: () => "/" },
  { name: "task-chat", path: (i) => `/tasks/${i.chatTask}` },
];
for (const s of clsScreens) {
  test.describe(`${s.name} layout shift`, () => {
    test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
    test(`${s.name} keeps its layout while it loads`, async ({ page }, info) => {
      test.skip(info.project.name !== "desktop-light-en", "measured once, on the desktop");
      await page.addInitScript(() => {
        const w = window as unknown as { kindevaiCls: number };
        w.kindevaiCls = 0;
        new PerformanceObserver((list) => {
          for (const e of list.getEntries() as unknown as { value: number; hadRecentInput: boolean }[]) {
            if (!e.hadRecentInput) w.kindevaiCls += e.value;
          }
        }).observe({ type: "layout-shift", buffered: true });
      });
      await prepare(page, info.project.metadata as Variant, s, 700);
      await page.goto(s.path(ids()));
      await settle(page);
      const cls = await page.evaluate(() => (window as unknown as { kindevaiCls: number }).kindevaiCls);
      expect(cls, "cumulative layout shift").toBeLessThan(0.05);
    });
  });
}

// KIN-195: a machine or repository name wraps after a "/" when that fits, never after one of its hyphens, and only a
// name longer than its whole line wraps anywhere (a last resort): it never overflows a narrow screen. Once, on the
// desktop, with the app's stylesheet (the login page).
test.describe("names wrap", () => {
  test("names wrap at a slash, never at a hyphen, and anywhere only when nothing else fits", async ({ page }, info) => {
    test.skip(info.project.name !== "desktop-light-en", "measured once, on the desktop");
    await prepare(page, info.project.metadata as Variant, screens[0]!);
    await page.goto("/");
    await settle(page);

    // No hyphen, no slash, longer than the line: wraps inside the box.
    const long = await layOutName(page, "workstationseventyseveninthelondonofficebuilding", "Runner ", 160);
    expect(long.overflow, "overflow (px) of a long name without a break").toBeLessThanOrEqual(0);
    expect(long.lines).toBeGreaterThan(1);
    // Fits on a line of its own: moves to the next line whole, not broken at a hyphen.
    const fits = await layOutName(page, "anna-macbook-pro", "Disk on ", "fit");
    expect(fits.text).toEqual(["anna-macbook-pro"]);
    expect(fits.overflow).toBeLessThanOrEqual(0);
    // A path wider than the box: breaks after the slash only.
    const path = await layOutName(page, "atlas-mobile/atlas-app", "", "fit");
    expect(path.lines).toBe(1);
    const narrow = await layOutName(page, "atlas-mobile/atlas-app", "", 130);
    expect(narrow.text).toEqual(["atlas-mobile/", "atlas-app"]);
    // Hyphenated and longer than the line: stays inside the box.
    const hyphens = await layOutName(page, "build-agent-europe-west-production-0001", "", 120);
    expect(hyphens.overflow, "overflow (px) of a long hyphenated name").toBeLessThanOrEqual(0);
  });
});

// KIN-203: opening the runner terminal (the demo's simulated shell on build-01) logs no console error and trips no
// Content Security Policy rule — xterm.js styles itself at runtime and the CSP allows no inline styles — and the
// terminal looks as recorded. Once, on the desktop (one terminal session at a time per runner).
test.describe("runner terminal", () => {
  test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
  test("the terminal opens without console errors or CSP violations and looks right", async ({ page, errors }, info) => {
    test.skip(info.project.name !== "desktop-light-en", "opened once, on the desktop");
    await page.addInitScript(() => {
      const w = window as unknown as { kindevaiCsp: string[] };
      w.kindevaiCsp = [];
      document.addEventListener("securitypolicyviolation", (e) => w.kindevaiCsp.push(`${e.effectiveDirective} ${e.blockedURI}`));
    });
    await prepare(page, info.project.metadata as Variant, { name: "runner", path: (i) => `/runners/${i.runner}` });
    await page.goto(`/runners/${ids().runner}`);
    await settle(page);

    await page.getByRole("button", { name: "Open terminal" }).click();
    const dialog = page.getByRole("dialog").or(page.getByRole("alertdialog"));
    await dialog.getByLabel("Your password").fill(DEMO_PASSWORD);
    await dialog.getByRole("button", { name: "Confirm with password" }).click();
    const panel = page.locator(".terminal-panel");
    await expect(panel.getByText("Connected", { exact: true })).toBeVisible();
    await expect(panel.locator(".xterm-rows")).toContainText("kindevai@build-01:~$");
    await page.evaluate(() => document.fonts.ready.then(() => undefined));

    await expect.soft(panel).toHaveScreenshot("terminal.png");
    // A resize after opening re-measures the cells and rewrites xterm's styles: still nothing for the CSP to refuse.
    const before = await panel.locator(".xterm-screen").boundingBox();
    await page.setViewportSize({ width: 900, height: 700 });
    await expect.poll(async () => (await panel.locator(".xterm-screen").boundingBox())?.width).not.toBe(before?.width);
    const csp = await page.evaluate(() => (window as unknown as { kindevaiCsp: string[] }).kindevaiCsp);
    expect.soft(csp, "CSP violations").toEqual([]);
    expect.soft(errors, "console errors").toEqual([]);
  });
});
