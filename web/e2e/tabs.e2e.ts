import { expect, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-306: a row of tabs wider than the screen, when a tab grows after the row has scrolled to the current one (a
// counter arrives). Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const phones = (name: string) => test.skip(!["mobile-light-en", "miniapp-dark-en"].includes(name), "the row fits a wide screen");

const row = (page: Page) =>
  page.getByRole("tablist").evaluate((el) => {
    const tab = el.querySelector('[aria-selected="true"]')!;
    return {
      fade: el.getAttribute("data-more"),
      hidden: Math.max(0, Math.round(tab.getBoundingClientRect().right - el.getBoundingClientRect().right)),
      left: Math.round(el.scrollLeft),
      width: el.scrollWidth,
    };
  });

/** The machine's last tab, with the GitHub tab's counter held back until `release`. */
async function openLastTab(page: Page, v: Variant) {
  await prepare(page, v, screens.find((s) => s.name === "machine-access")!);
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route("**/api/ghrunners?*", async (route) => {
    await held;
    await route.fallback();
  });
  await page.goto(`/machines/${ids().runner}?tab=access`);
  await expect(page.getByRole("tab", { selected: true })).toBeVisible();
  await expect.poll(async () => (await row(page)).fade).toBe("start");
  return release;
}

test("the current tab stays whole, without a fade, when a tab before it grows", async ({ page }, info) => {
  phones(info.project.name);
  const release = await openLastTab(page, info.project.metadata as Variant);
  const before = await row(page);
  release();
  await expect.poll(async () => (await row(page)).width).toBeGreaterThan(before.width);
  await settle(page);
  expect(await row(page)).toMatchObject({ fade: "start", hidden: 0 });
});

test("a row the user scrolled away stays where it is, and its fade follows", async ({ page }, info) => {
  phones(info.project.name);
  const release = await openLastTab(page, info.project.metadata as Variant);
  const before = await row(page);
  await page.getByRole("tablist").evaluate((el) => el.scrollTo({ left: 0 }));
  await expect.poll(async () => (await row(page)).fade).toBe("end");
  release();
  await expect.poll(async () => (await row(page)).width).toBeGreaterThan(before.width);
  await settle(page);
  expect(await row(page)).toMatchObject({ fade: "end", left: 0 });
});
