import { expect } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { screens, type Screen } from "./support/screens";
import { checkCoreScreens, comparesPicture } from "./support/pictures";
import { layoutShift, recordLayoutShift } from "./support/layoutShift";
import { blankTail, centreStretch, flattenFrame, frameGap, holdableMedia, inPageFrame, measureOverview, pageTopInDocument, tabBarBack } from "./support/overviewLayout";
import { smallTouchTargets } from "./support/touch";
import { layOutName } from "./support/names";
import { cutTexts } from "./support/cutTexts";

// KIN-155: every key screen × the matrix (playwright.config.ts): a full-page screenshot compared with the committed
// baseline, plus page-level checks — no horizontal scroll, no console errors (CSP violations included), axe WCAG 2.2
// AA clean, no layout shift over 0.1 while the page loads (KIN-271). The checks are soft, so one run reports all of them
// and still records the screenshot.
// KIN-561: which of the pictures are compared is support/pictures.ts's to say; the checks run for every one.

checkCoreScreens(screens.map((s) => s.name));

for (const s of screens) {
  test.describe(s.name, () => {
    if (!s.signedOut) test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

    test(`${s.name} looks right and passes the page checks`, async ({ page, errors }, info) => {
      const variant = info.project.metadata as Variant;
      test.skip(variant.miniApp && !!s.noMiniApp, "not a Mini App screen");
      test.skip(!!s.tabBar && variant.viewport.width >= 1024, "has no tab bar");
      await prepare(page, variant, s);
      await recordLayoutShift(page);
      await page.goto(s.path(ids()) + (variant.miniApp ? miniAppFragment(variant) : ""));
      await settle(page, s.busy);
      const shift = await layoutShift(page);
      // KIN-604: the task page beside its two panels holds tighter: the work list and the talk come in whole.
      const limit = variant.viewport.width === 1440 && (s.name === "task-chat" || s.name === "task-decision") ? 0.03 : 0.1;
      expect.soft(shift.total, `layout shift while loading: ${shift.worst.join("; ")}`).toBeLessThanOrEqual(limit);
      if (s.open) {
        await s.open(page);
        await settle(page, s.busy);
      }

      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect.soft(overflow, "horizontal scroll (px)").toBeLessThanOrEqual(0);
      expect.soft(unknownViolations(await axeViolations(page), s.name, variant), "axe WCAG 2.2 AA violations").toEqual([]);
      // Phones and the Mini App: every tap target is at least 44×44 px (ux.md; KIN-163).
      if (variant.mobile) expect.soft(await smallTouchTargets(page), "touch targets under 44×44 px").toEqual([]);

      // KIN-632: what was cut or squeezed reads whole.
      expect.soft(await cutTexts(page, s.name), "texts cut or squeezed").toEqual([]);

      if (s.name === "overview") {
        // KIN-433: compact density only where a mouse and keyboard are; touch emulation and the Mini App keep 44 px, and a
        // nested warn card keeps its own surface.
        const probe = await page.evaluate(() => {
          const frame = document.querySelector("[data-density]") as HTMLElement;
          const host = document.createElement("div");
          host.className = "card";
          host.innerHTML = '<div class="card card-section warn" id="density-probe"></div><div class="card card-section" id="density-plain"></div>';
          frame.append(host);
          const bg = (id: string) => getComputedStyle(document.getElementById(id)!).backgroundColor;
          const result = { controlH: getComputedStyle(frame).getPropertyValue("--control-h").trim(), warn: bg("density-probe"), plain: bg("density-plain"),
            warnToken: (() => { const t = document.createElement("div"); t.className = "warn-surface"; frame.append(t); const c = getComputedStyle(t).backgroundColor; t.remove(); return c; })() };
          host.remove();
          return result;
        });
        expect.soft(probe.controlH, "--control-h").toBe(variant.mobile || variant.miniApp ? "44px" : "32px");
        expect.soft(probe.warn, "nested warn card keeps its background").toBe(probe.warnToken);
        if (!variant.mobile && !variant.miniApp) expect.soft(probe.plain, "flattened section has no surface").toBe("rgba(0, 0, 0, 0)");
        // KIN-271: the whole menu and the project tree fit a 1440×900 screen; the sidebar has nothing to scroll.
        const hidden = await page.evaluate(() => {
          const nav = document.querySelector(".sidebar");
          return nav ? nav.scrollHeight - nav.clientHeight : 0;
        });
        expect.soft(hidden, "menu below the fold (px)").toBeLessThanOrEqual(0);
        // KIN-185: one-line deltas, full KPI rows of equal height. KIN-273: on a 1440×900 screen what waits, what runs, the
        // capacity and the metrics are in view without scrolling, and the page is short: 1580 px, 2600 px on phones.
        // KIN-557: counted from the page's top, not the document's (the shell's chrome is 113 px). From 1440 px the page
        // is a ~990 px pane between two panels, not the 1300 px page the 1500 px budget was set for. Measured (EN, RU): 1516, 1540; limit 1540 + 40.
        const o = await measureOverview(page);
        expect.soft(o.deltas, "KPI deltas over one line or under the compact size").toEqual([]);
        expect.soft(o.rows, "KPI rows with unequal tiles or an empty cell").toEqual([]);
        expect.soft(o.contentBottom, "overview content height (px)").toBeLessThanOrEqual(variant.viewport.width >= 1440 ? 1580 : 2600);
        if (variant.viewport.width >= 1440) expect.soft(o.metricsBottom, "bottom of the metrics (px)").toBeLessThanOrEqual(variant.viewport.height);
      }

      if (s.name.startsWith("project-") || s.name === "project") {
        // KIN-315: the project's sections are on the first screen, phones included.
        // KIN-557: counted from the page's top, as the other budgets: the shell's chrome above the pane is not the page. The
        // tabs and the page's top are read in one evaluation, in one frame, so a pane that has scrolled does not skew it.
        const bottom = await inPageFrame(page, (pageTop) =>
          Math.round(document.querySelector(".project-tabs [role=tablist]")!.getBoundingClientRect().bottom + window.scrollY - pageTop));
        expect.soft(bottom, "bottom of the project's tabs (px)").toBeLessThanOrEqual(variant.viewport.width >= 1440 ? 300 : 420);
      }

      if (s.name === "machine" && variant.viewport.width >= 1440) {
        // KIN-275: whether the machine is all right and what it does now, without scrolling.
        const bottom = await page.locator(".tab-panel").evaluate((el) => Math.round(el.getBoundingClientRect().bottom + window.scrollY));
        expect.soft(bottom, "the machine's first tab (px)").toBeLessThanOrEqual(900);
      }

      if (s.name === "github-runners") {
        // KIN-276: a name never wraps and keeps its id, a row on a phone stays short, and the table has nothing to scroll.
        const list = await page.evaluate(() => ({
          rows: [...document.querySelectorAll(".gh-list .data-list-row")].map((x) => Math.round(x.getBoundingClientRect().height)),
          wrapped: [...document.querySelectorAll<HTMLElement>(".gh-name")].filter((x) => new Set([...x.children].map((c) => Math.round(c.getBoundingClientRect().top))).size > 1 || x.querySelector(".gh-name-id")!.getClientRects().length > 1).length,
          names: document.querySelectorAll(".gh-name").length,
          cut: [...document.querySelectorAll<HTMLElement>(".gh-name-id")].filter((x) => x.scrollWidth > x.clientWidth + 1).length,
          over: Math.max(0, ...[...document.querySelectorAll(".gh-list .table-wrap")].map((x) => x.scrollWidth - x.clientWidth)),
        }));
        expect.soft(list.names, "runners in the list").toBeGreaterThan(0);
        expect.soft(list.wrapped, "runner names over one line").toBe(0);
        expect.soft(list.cut, "runner ids that are cut").toBe(0);
        expect.soft(list.over, "horizontal scroll of the table (px)").toBeLessThanOrEqual(0);
        if (variant.viewport.width < 768) expect.soft(Math.max(...list.rows), "the tallest row (px)").toBeLessThanOrEqual(120);
      }
      if (s.name === "github-runners-deploy" && variant.viewport.width >= 1440) {
        // KIN-276, KIN-588: the button that starts the runners is in view without scrolling on a 1440×900 screen.
        const start = (await page.locator(".gh-deploy-actions .button").first().boundingBox())!;
        expect.soft(Math.round(start.y + start.height), "bottom of the start button (px)").toBeLessThanOrEqual(variant.viewport.height);
      }
      if (s.name === "approval") {
        // KIN-277: what is approved, its risk and the reason are on the first screen; on a desktop the decision is too.
        const bottom = async (selector: string) => {
          const box = await page.locator(selector).last().boundingBox();
          return Math.round((box?.y ?? Infinity) + (box?.height ?? 0));
        };
        expect.soft(await bottom(".approval-risk .badge"), "the risk (px)").toBeLessThanOrEqual(variant.viewport.height);
        if (variant.viewport.width >= 1440) expect.soft(await bottom(".approval-form button"), "the decision (px)").toBeLessThanOrEqual(variant.viewport.height);
      }

      if (s.name === "agents" && variant.viewport.width >= 1440) {
        // KIN-279: the roles, the switches, the limits and the emergency stop without a wall of forms (3127 px before).
        // KIN-408: the limits as one line of values with the sliders folded under it (about 1400 px in Russian).
        const height = await page.evaluate(pageHeight);
        expect.soft(height, "agents page height (px)").toBeLessThanOrEqual(1500);
      }

      // A fixed bar would sit in the middle of a full-page picture and hide what is under it: put it at the page's end.
      // A menu's picture is the window as a person sees it: nothing is moved or freed for it.
      if (!s.menu) await page.evaluate(() => {
        document.querySelector<HTMLElement>(".shell:has(.tab-bar)")?.style.setProperty("position", "relative");
        document.querySelector<HTMLElement>(".tab-bar")?.style.setProperty("position", "absolute");
        // The same for a bar that sticks to the bottom edge while there is something to save or to do (KIN-276).
        for (const bar of document.querySelectorAll<HTMLElement>(".gh-bulkbar, .gh-policy .form-footer.sticky")) bar.style.setProperty("position", "static");
        window.scrollTo(0, 0);
      });
      // KIN-549: before the frame is freed, look at it as it is. The last thing in the pane ends within a padding of the
      // pane's scrollable end: no blank tail, no empty dvh-sized box left under the content (the KIN-505 failure).
      const tail = await page.evaluate(blankTail);
      expect.soft(tail, "blank tail under the page's last content in its pane (px)").toBeLessThanOrEqual(48);
      // KIN-567: the frame fills the window, however short the page.
      const gap = await page.evaluate(frameGap);
      if (gap) expect.soft(gap, "window under the frame, window scroll (px)").toEqual({ under: 0, scroll: 0 });
      // KIN-505: from 1024 px the page scrolls inside the one-screen frame, not the window. For the full-page picture the
      // frame lets the page flow, as it does on paper: every dvh-based height stays as on screen, and the picture shows the
      // whole page. Checked, so a pane that still scrolls cannot crop the picture unnoticed.
      // KIN-549: the hybrid shell's rail and side panels scroll inside themselves on screen; in the picture they must not
      // set its height, so they are sized by the row (contain: size) and the page alone decides how tall it is.
      // KIN-567: never shorter than on screen, or a short page is drawn with an empty strip that no person sees.
      await page.evaluate(tabBarBack);
      const cropped = s.menu ? 0 : await page.evaluate(flattenFrame);
      // What is left of the picture's height beyond the page itself (the open tasks bar aside) is a pane stretching the row.
      const stretch = s.menu ? 0 : await page.evaluate(centreStretch);
      expect.soft(stretch, "centre taller than its page (px)").toBeLessThanOrEqual(1);
      expect.soft(stretch, "centre shorter than its page and its bars (px)").toBeGreaterThanOrEqual(-1);
      if (gap && !s.menu) expect.soft((await page.evaluate(frameGap))!.under, "strip under the frame in the picture (px)").toBeLessThanOrEqual(0);
      expect.soft(cropped, "page cut by its pane in the full-page picture (px)").toBeLessThanOrEqual(1);
      // A menu closes when the window resizes, as a capture of a long page does: its picture is the window only.
      if (comparesPicture(s.name, info.project.name)) await expect.soft(page).toHaveScreenshot(`${s.name}.png`, { fullPage: !s.menu });
      if (s.menu) await expect.soft(page.getByRole("menu"), "the menu after the picture").toBeVisible({ timeout: 1000 });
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
      await recordLayoutShift(page);
      await prepare(page, info.project.metadata as Variant, s, 700);
      await page.goto(s.path(ids()));
      await settle(page, s.busy);
      const shift = await layoutShift(page);
      expect(shift.total, `cumulative layout shift: ${shift.worst.join("; ")}`).toBeLessThan(0.05);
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
    const long = await layOutName(page, "workstationseventyseveninthelondonofficebuilding", "Machine ", 160);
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

// KIN-557: the page checks still catch a broken layout. A fixture of the centre column: its own border is not a stretch,
// a row stretched by a side pane is; the page's top is the pane's content top, not the document's.
test.describe("page check fixtures", () => {
  const centre = (extra: number) => `<style>body{margin:0}</style><div class="wb-centre" style="box-sizing:border-box;border:1px solid #000;height:${300 + extra}px;display:flex;flex-direction:column">
    <div style="height:40px">tabs</div><main id="main" style="box-sizing:border-box;padding:20px;flex:none;height:258px">page</main></div>`;
  test("a border is no stretch, a stretched centre is", async ({ page }) => {
    await page.setContent(centre(0));
    expect(await page.evaluate(centreStretch), "framed centre").toBeLessThanOrEqual(1);
    await page.setContent(centre(60));
    expect(await page.evaluate(centreStretch), "centre stretched by 60 px").toBeGreaterThan(50);
  });
  test("a pane that scrolls past its content has a tail; a short page in a tall pane has none", async ({ page }) => {
    const pane = (inner: string) => `<style>body{margin:0}</style><div style="height:400px;display:flex;flex-direction:column"><main id="main" style="box-sizing:border-box;flex:1;min-height:0;overflow-y:auto;padding:20px">${inner}</main></div>`;
    await page.setContent(pane('<p style="margin:0;height:100px">short</p>'));
    expect(await page.evaluate(blankTail), "short page, free room in the pane").toBe(0);
    await page.setContent(pane('<p style="margin:0 0 300px;height:100px">page</p>'));
    expect(await page.evaluate(blankTail), "room left under the content that makes the pane scroll").toBeGreaterThan(200);
    await page.setContent(pane('<p style="margin:0;height:100px">page</p><div style="height:100dvh"></div>'));
    expect(await page.evaluate(blankTail), "an empty dvh-sized box under the content (KIN-505)").toBeGreaterThan(300);
    await page.setContent(pane('<p style="margin:0;height:600px">long page</p>'));
    expect(await page.evaluate(blankTail), "a long page ending at its content").toBeLessThanOrEqual(1);
  });
  test("a flattened frame stays flat when a pane is mounted again", async ({ page }) => {
    // A full-page capture passes through a 1×1 window: the shell drops its side panels and mounts new ones (KIN-561).
    const pane = '<aside class="wb-left"><div style="height:900px">list</div></aside>';
    await page.setContent(`<div class="workbench" style="display:grid;grid-template-columns:200px 1fr;height:300px">${pane}<main id="main" style="overflow-y:auto">page</main></div>`);
    await page.evaluate(flattenFrame);
    const height = () => page.locator(".workbench").evaluate((e) => e.getBoundingClientRect().height);
    expect(await height(), "flat, as tall as the screen's frame").toBe(300);
    await page.locator(".wb-left").evaluate((e, html) => { e.outerHTML = html; }, pane);
    expect(await height(), "after the panel was mounted again").toBe(300);
  });
  test("a flattened frame keeps what the app knows of the window", async ({ page }) => {
    await page.setContent("<p>page</p>");
    await page.evaluate(holdableMedia);
    const wide = () => page.evaluate(() => window.matchMedia("(min-width: 300px)").matches);
    expect(await wide()).toBe(true);
    await page.evaluate(flattenFrame);
    await page.setViewportSize({ width: 200, height: 200 });
    expect(await wide(), "asked in the capture's small window").toBe(true);
  });
  test("a flattened frame keeps what a box was scrolled to", async ({ page }) => {
    await page.setViewportSize({ width: 800, height: 600 });
    await page.setContent('<div id="log" style="height:50vh;overflow-y:auto"><div style="height:1000px">log</div></div>');
    const top = () => page.locator("#log").evaluate((e) => e.scrollTop);
    await page.locator("#log").evaluate((e) => (e.scrollTop = 400));
    await page.evaluate(flattenFrame);
    await page.setViewportSize({ width: 800, height: 2400 }); // the box holds everything: nothing is scrolled
    await expect.poll(top).toBe(0);
    await page.setViewportSize({ width: 800, height: 600 });
    await expect.poll(top, { timeout: 2000 }).toBe(400);
  });
  // KIN-561: a box that stands at its end goes to the end it has now (a chat beside a phone's tab bar that came back),
  // and one the app itself left short stays short: the picture must show the product's fault.
  const chat = async (page: import("@playwright/test").Page) => {
    await page.setViewportSize({ width: 800, height: 600 });
    await page.setContent('<meta name="viewport" content="width=device-width"><div id="log" style="height:50vh;overflow-y:auto"><div style="height:1000px">log</div></div>');
    const log = page.locator("#log");
    await log.evaluate((e) => (e.scrollTop = e.scrollHeight));
    return {
      top: () => log.evaluate((e) => e.scrollTop),
      short: () => log.evaluate((e) => e.scrollHeight - e.clientHeight - e.scrollTop),
    };
  };
  test("a flattened frame keeps a box at its end there when its height changes", async ({ page }) => {
    const { short } = await chat(page);
    await page.evaluate(flattenFrame);
    await page.setViewportSize({ width: 800, height: 500 }); // the box is 50 px lower
    await expect.poll(short, { timeout: 2000 }).toBe(0);
  });
  test("a flattened frame leaves a box short of its end where the app left it", async ({ page }) => {
    const { top, short } = await chat(page);
    await page.setViewportSize({ width: 800, height: 500 }); // and nothing followed the end
    expect(await short()).toBe(50);
    await page.evaluate(flattenFrame);
    await page.setViewportSize({ width: 800, height: 2400 }); // the capture's window: the box holds everything
    await expect.poll(top).toBe(0);
    await page.setViewportSize({ width: 800, height: 500 });
    await expect.poll(top, { timeout: 2000 }).toBe(700);
    expect(await short()).toBe(50);
  });
  test("the page's top skips the shell's chrome", async ({ page }) => {
    await page.setContent('<style>body{margin:0}</style><div style="height:90px">chrome</div><main id="main" style="padding:20px">page</main>');
    expect(await page.evaluate(pageTopInDocument)).toBe(110);
  });
});

/** The page's full height: the window's, or the frame's main pane where the window does not scroll (KIN-505). */
function pageHeight(): number {
  const main = document.getElementById("main");
  const inFrame = main ? Math.round(main.getBoundingClientRect().top + window.scrollY + main.scrollHeight) : 0;
  return Math.max(document.documentElement.scrollHeight, inFrame);
}
