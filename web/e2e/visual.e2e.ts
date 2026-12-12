import { expect } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { screens, type Screen } from "./support/screens";
import { measureOverview } from "./support/overviewLayout";
import { smallTouchTargets } from "./support/touch";
import { layOutName } from "./support/names";

// KIN-155: every key screen × the matrix (playwright.config.ts): a full-page screenshot compared with the committed
// baseline, plus page-level checks — no horizontal scroll, no console errors (CSP violations included), axe WCAG 2.2
// AA clean. The checks are soft, so one run reports all of them and still records the screenshot.

for (const s of screens) {
  test.describe(s.name, () => {
    if (!s.signedOut) test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

    test(`${s.name} looks right and passes the page checks`, async ({ page, errors }, info) => {
      const variant = info.project.metadata as Variant;
      test.skip(variant.miniApp && !!s.noMiniApp, "not a Mini App screen");
      await prepare(page, variant, s);
      await page.goto(s.path(ids()) + (variant.miniApp ? miniAppFragment(variant) : ""));
      await settle(page);
      if (s.open) {
        await s.open(page);
        await settle(page);
      }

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

