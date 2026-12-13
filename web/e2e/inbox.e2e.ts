import { expect } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-274: an approval is a security boundary. In a real browser the second tap of a double tap lands where the next page
// has put its own buttons: it must not decide anything there.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
const inbox = screens.find((s) => s.name === "inbox")!;

test("a double tap on a request opens it and approves nothing", async ({ page }, info) => {
  test.skip(!["desktop-light-en", "mobile-dark-ru"].includes(info.project.name), "two widths are enough");
  await prepare(page, info.project.metadata as Variant, inbox);
  const writes: string[] = [];
  await page.route("**/api/approvals/**", async (route) => {
    if (route.request().method() === "GET") return route.fallback();
    writes.push(route.request().url());
    await route.abort();
  });
  for (const list of ["/inbox", "/approvals"]) {
    await page.goto(list);
    await settle(page);
    const requests = page.locator('.inbox-action a[href^="/approvals/"]');
    const count = await requests.count();
    expect(count).toBeGreaterThan(2);
    for (let i = 0; i < count; i++) {
      await requests.nth(i).scrollIntoViewIfNeeded();
      const box = (await requests.nth(i).boundingBox())!;
      const [x, y] = [box.x + box.width / 2, box.y + box.height / 2];
      for (const pause of [80, 250, 0]) {
        await page.mouse.click(x, y);
        await page.waitForTimeout(pause);
      }
      await expect(page).toHaveURL(/\/approvals\/[^/]+$/);
      await settle(page);
      expect(writes, `${list}, request ${i + 1}`).toEqual([]);
      await page.goto(list);
      await settle(page);
    }
  }
});

// KIN-277: on the request's own page a tap that lands as the buttons appear decides nothing, and several deliberate ones
// decide once.
test("a tap on a button that has just appeared decides nothing; a double click decides once", async ({ page }, info) => {
  test.skip(!["desktop-light-en", "mobile-dark-ru"].includes(info.project.name), "two widths are enough");
  const approval = screens.find((s) => s.name === "approval")!;
  const { approval: id } = JSON.parse(process.env.VISUAL_IDS ?? "{}") as { approval: string };
  await prepare(page, info.project.metadata as Variant, approval);
  const writes: string[] = [];
  await page.route("**/api/approvals/**", async (route) => {
    if (route.request().method() === "GET") return route.fallback();
    writes.push(new URL(route.request().url()).pathname);
    await route.fulfill({ json: {} });
  });
  // The earliest tap there can be: as soon as the button is in the page.
  await page.addInitScript(() => {
    const seen = new MutationObserver(() => {
      const approve = document.querySelector<HTMLElement>(".approval-form button[type=submit]");
      if (!approve) return;
      seen.disconnect();
      approve.click();
      requestAnimationFrame(() => approve.click());
    });
    seen.observe(document, { childList: true, subtree: true });
  });
  await page.goto(`/approvals/${id}`);
  await settle(page);
  const approve = page.locator(".approval-form button[type=submit]");
  await expect(approve).toBeEnabled();
  await page.waitForTimeout(700);
  expect(writes).toEqual([]);
  await approve.dblclick();
  await expect(approve).toHaveCount(0);
  expect(writes).toEqual([`/api/approvals/${id}/approve`]);
});
