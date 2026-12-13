import { expect } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-276: the bulk bar sticks to the bottom edge, where a phone also shows the confirmation. In a real browser the second
// tap of a double tap lands on what has just opened there: it must not confirm stopping or removing a runner.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
const list = screens.find((s) => s.name === "github-runners")!;

test("a double tap on a bulk action asks and confirms nothing", async ({ page }, info) => {
  test.skip(!["desktop-light-en", "mobile-dark-ru", "miniapp-light-en"].includes(info.project.name), "three widths are enough");
  await prepare(page, info.project.metadata as Variant, list);
  const writes: string[] = [];
  await page.route("**/api/ghrunners/bulk", async (route) => {
    writes.push(route.request().postData() ?? "");
    await route.abort();
  });
  for (let action = 0; action < 4; action++) {
    for (const pause of [0, 80, 250]) {
      await page.goto("/github-runners");
      await settle(page);
      await page.locator(".gh-list :is(.cell-select, .data-list-row) input[type=checkbox]").first().check();
      const button = page.locator(".gh-bulk .button:not(.gh-bulk-clear)").nth(action);
      const box = (await button.boundingBox())!;
      const [x, y] = [box.x + box.width / 2, box.y + box.height / 2];
      await page.mouse.click(x, y);
      await page.waitForTimeout(pause);
      await page.mouse.click(x, y);
      await page.waitForTimeout(200);
      // Not by luck: no part of the pressed button is where the confirming one is.
      if (pause === 250) {
        await page.goto("/github-runners");
        await settle(page);
        await page.locator(".gh-list :is(.cell-select, .data-list-row) input[type=checkbox]").first().check();
        await button.click();
        const confirm = (await page.locator('[role="alertdialog"] .button').last().boundingBox())!;
        const apart = confirm.x >= box.x + box.width || box.x >= confirm.x + confirm.width || confirm.y >= box.y + box.height || box.y >= confirm.y + confirm.height;
        expect(apart, `action ${action + 1}: the confirming button stands where the pressed one was`).toBe(true);
      }
      expect(writes, `action ${action + 1}, ${pause} ms between the taps`).toEqual([]);
    }
  }
});
