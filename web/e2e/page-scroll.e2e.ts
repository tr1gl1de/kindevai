import { expect, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { frameGap } from "./support/overviewLayout";
import { screens } from "./support/screens";

// KIN-505: the page itself never scrolls into empty space. On a desktop the frame is one screen tall and only its panes
// scroll (the window has nothing to scroll); on a phone the page scrolls, but it ends at its last content (the tab bar
// included), never below it. Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const mainScreens = ["overview", "task-blocked", "task-chat", "task-plan", "settings", "machines"];

/** The document's scroll height against the window, and the lowest bottom of anything visible on the page. */
const measure = (page: Page) =>
  page.evaluate(() => {
    const doc = document.scrollingElement!;
    let content = 0;
    for (const el of document.body.querySelectorAll<HTMLElement>("*")) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      const cs = getComputedStyle(el);
      if (cs.visibility === "hidden" || cs.position === "fixed") continue;
      if (el.closest(".sr-only, .visually-hidden, [aria-hidden=true]")) continue;
      content = Math.max(content, r.bottom + window.scrollY);
    }
    const body = getComputedStyle(document.body);
    return {
      scrollHeight: doc.scrollHeight,
      innerHeight: window.innerHeight,
      // The body's own bottom padding (the safe area) is part of the content's end.
      contentBottom: Math.ceil(content + parseFloat(body.paddingBottom)),
    };
  });

for (const name of mainScreens) {
  test(`${name}: the page does not scroll past its content`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    const s = screens.find((x) => x.name === name)!;
    await prepare(page, v, s);
    await page.goto(s.path(ids()) + (v.miniApp ? miniAppFragment(v) : ""));
    await settle(page);
    const m = await measure(page);
    // Desktop width, the Telegram Mini App on a desktop included: the frame is one screen tall.
    if (v.viewport.width >= 1024) {
      expect(m.scrollHeight, `document taller than the window: ${JSON.stringify(m)}`).toBeLessThanOrEqual(m.innerHeight + 1);
      // The page still scrolls, inside its pane, to its very end and no further.
      const end = await page.locator("#main").evaluate((main) => {
        const overflowY = getComputedStyle(main).overflowY;
        main.scrollTo(0, main.scrollHeight);
        const last = main.lastElementChild!.getBoundingClientRect().bottom;
        return { overflowY, last: Math.round(last), paneBottom: Math.round(main.getBoundingClientRect().bottom), scrolled: main.scrollTop > 0 || main.scrollHeight <= main.clientHeight };
      });
      expect(end.overflowY, "main is the page's scroll pane").toBe("auto");
      expect(end.scrolled, "the page scrolls inside its pane").toBe(true);
      expect(end.last, "the page's end is in view at the end of its scroll").toBeLessThanOrEqual(end.paneBottom);
      expect(await page.evaluate(() => document.scrollingElement!.scrollTop), "the window stays where it is").toBe(0);
    } else {
      // A phone: the page may scroll, but not into an empty strip below its content.
      expect(m.scrollHeight, `empty strip below the content: ${JSON.stringify(m)}`).toBeLessThanOrEqual(Math.max(m.innerHeight, m.contentBottom) + 1);
    }
  });
}

// A window too short for a pane (a phone on its side with a desktop width): the workbench frame (KIN-391) stays one
// screen tall and the page scrolls inside its pane to its very end, never past it and never into an empty area. (The
// classic frame let the window flow here; the workbench has no such mode, see KIN-559.)
test("a very short desktop window keeps the frame one screen and scrolls the page inside its pane", async ({ page }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant: the rule depends on the window's size only");
  const v = info.project.metadata as Variant;
  const s = screens.find((x) => x.name === "task-plan")!;
  await page.setViewportSize({ width: 1280, height: 440 });
  await prepare(page, v, s);
  await page.goto(s.path(ids()));
  await settle(page);
  const m = await measure(page);
  expect(m.scrollHeight, `the window has nothing to scroll: ${JSON.stringify(m)}`).toBeLessThanOrEqual(m.innerHeight + 1);
  const end = await page.locator("#main").evaluate((main) => {
    const overflowY = getComputedStyle(main).overflowY;
    const before = main.scrollHeight > main.clientHeight;
    main.scrollTo(0, main.scrollHeight);
    const last = main.lastElementChild!.getBoundingClientRect().bottom;
    return { overflowY, before, last: Math.round(last), paneBottom: Math.round(main.getBoundingClientRect().bottom) };
  });
  expect(end.overflowY, "main is the page's scroll pane").toBe("auto");
  expect(end.before, "the page does not fit the short pane, so it scrolls").toBe(true);
  expect(end.last, "the page's end is in view at the end of its scroll, with no empty area below it").toBeLessThanOrEqual(end.paneBottom);
  expect(end.last, "no empty area below the page's end").toBeGreaterThan(end.paneBottom - 120);
});

// The new view (?shell=ide, KIN-391): the frame is exactly one screen, the document has nothing to scroll and no empty
// area below the frame, and a pane scrolled to its end never hands the scroll (or the rubber band) on to the page.
const workbenchScreens = ["overview", "task-chat"];

for (const name of workbenchScreens) {
  test(`workbench ${name}: the page does not scroll below the frame`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    test.skip(v.miniApp || v.viewport.width < 1024, "the workbench is a desktop frame; phones and the Mini App keep the classic one");
    const s = screens.find((x) => x.name === name)!;
    await prepare(page, v, s);
    const path = s.path(ids());
    await page.goto(path + (path.includes("?") ? "&" : "?") + "shell=ide");
    await settle(page);
    await expect(page.locator(".workbench")).toBeVisible();
    const m = await measure(page);
    expect(m.scrollHeight, `document taller than the window: ${JSON.stringify(m)}`).toBeLessThanOrEqual(m.innerHeight + 1);
    const frame = await page.locator(".workbench").evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { top: Math.round(r.top), bottom: Math.round(r.bottom), height: window.innerHeight };
    });
    expect(frame.top, "the frame starts at the window's top").toBe(0);
    expect(frame.bottom, "the frame ends at the window's bottom, nothing under it").toBe(frame.height);
    const root = await page.evaluate(() => ({
      html: getComputedStyle(document.documentElement).overscrollBehaviorY,
      body: getComputedStyle(document.body).overscrollBehaviorY,
      main: getComputedStyle(document.getElementById("main")!).overscrollBehaviorY,
    }));
    expect(root.html, "the page does not rubber-band").toBe("none");
    expect(root.main, "the centre keeps its scroll to itself").toBe("contain");
    // Scrolling past the end of the centre leaves the window where it is.
    await page.locator("#main").hover();
    await page.mouse.wheel(0, 5000);
    await page.mouse.wheel(0, 5000);
    expect(await page.evaluate(() => document.scrollingElement!.scrollTop), "the window stays where it is").toBe(0);
    expect((await measure(page)).scrollHeight, "still nothing to scroll after the pane's end").toBeLessThanOrEqual(m.innerHeight + 1);
  });
}

// KIN-567: the frame fills the window at every size, for a short page as for a long one, and nothing outside its panes scrolls.
for (const [width, height] of [[1024, 768], [1280, 720], [1440, 900], [1440, 1080], [1920, 1200]] as const) {
  test(`the frame fills a ${width}×${height} window under short and long pages`, async ({ page }, info) => {
    test.skip(info.project.name !== "desktop-light-en", "one variant: the rule depends on the window's size only");
    const v = info.project.metadata as Variant;
    await page.setViewportSize({ width, height });
    for (const name of ["settings", "task-chat", "overview"]) {
      const s = screens.find((x) => x.name === name)!;
      await prepare(page, v, s);
      await page.goto(s.path(ids()));
      await settle(page);
      expect.soft(await page.evaluate(frameGap), name).toEqual({ under: 0, scroll: 0 });
    }
  });
}
