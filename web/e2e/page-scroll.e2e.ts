import { expect, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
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

// A window too short for a pane (a phone on its side with a desktop width): the page flows and the window scrolls to the
// page's end, never past it.
test("a very short desktop window scrolls the page itself, without an empty area", async ({ page }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant: the rule depends on the window's size only");
  const v = info.project.metadata as Variant;
  const s = screens.find((x) => x.name === "task-plan")!;
  await page.setViewportSize({ width: 1280, height: 440 });
  await prepare(page, v, s);
  await page.goto(s.path(ids()));
  await settle(page);
  const m = await measure(page);
  expect(await page.locator("#main").evaluate((main) => getComputedStyle(main).overflowY), "main does not scroll on its own").toBe("visible");
  expect(m.scrollHeight, "the window scrolls").toBeGreaterThan(m.innerHeight);
  expect(m.scrollHeight, `empty area below the content: ${JSON.stringify(m)}`).toBeLessThanOrEqual(m.contentBottom + 1);
});
