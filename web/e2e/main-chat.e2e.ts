import { expect } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import { layoutShift, recordLayoutShift } from "./support/layoutShift";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-657: what the page checks of the visual suite do not say about "/" with the chat over all projects: it does not
// move while it loads, the field stands in the view without scrolling the page, and the Overview is one tap away. Takes
// no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

for (const name of ["main-chat", "main-chat-empty", "orchestrator-chat-cards"]) {
  const chat = screens.find((s) => s.name === name)!;
  test(`${name}: still while it loads, the field in view, the Overview one tap away`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    await recordLayoutShift(page);
    await prepare(page, v, chat, 500);
    await page.goto(chat.path(ids()) + (v.miniApp ? miniAppFragment(v) : ""));
    await settle(page);
    const field = page.locator(".project-chat textarea");
    await expect(field).toBeVisible();
    const shift = await layoutShift(page);
    expect.soft(shift.total, `layout shift: ${shift.worst.join("; ")}`).toBeLessThan(0.1);
    expect.soft(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), "horizontal scroll (px)").toBeLessThanOrEqual(0);
    const box = (await field.boundingBox())!;
    expect.soft(box.y + box.height, "the field's end under the window's end").toBeLessThanOrEqual(page.viewportSize()!.height);
    // KIN-658: the line over the chat opens by the keyboard, fits, passes axe and shuts by Escape.
    if (name === "main-chat") {
      const bar = page.locator(".work-status-toggle");
      await bar.focus();
      await page.keyboard.press("Enter");
      await expect(bar).toHaveAttribute("aria-expanded", "true");
      expect.soft(unknownViolations(await axeViolations(page), name, v), "axe, list open").toEqual([]);
      expect.soft(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), "horizontal scroll, list open (px)").toBeLessThanOrEqual(0);
      await page.keyboard.press("Escape");
      await expect(bar).toHaveAttribute("aria-expanded", "false");
      await expect(bar).toBeFocused();
    } else {
      await expect(page.locator(".work-status")).toContainText(/\S/);
    }
    if ((v.viewport.width >= 1024 && !v.miniApp) || !name.startsWith("main-chat")) return;
    if (name === "main-chat-empty") {
      const tall = await page.evaluate(() => document.documentElement.scrollHeight - window.innerHeight);
      expect.soft(tall, "the page scrolls under an empty chat (px)").toBeLessThanOrEqual(1);
    }
    await page.locator(".home-views label").nth(1).click();
    await expect(page.locator("h1.page-heading")).toBeVisible();
  });
}
