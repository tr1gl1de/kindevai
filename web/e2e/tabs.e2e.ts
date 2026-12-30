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

test("the row ends up in the same place whether the font and the counter come early or late", async ({ page }, info) => {
  phones(info.project.name);
  await prepare(page, info.project.metadata as Variant, screens.find((s) => s.name === "machine-storage")!);
  const url = `/machines/${ids().runner}?tab=storage`;
  const late: (() => void)[] = [];
  let hold = true;
  await page.route(/\.woff2|\/api\/ghrunners\?/, async (route) => {
    if (hold) await new Promise<void>((done) => late.push(done));
    await route.fallback();
  });
  await page.goto(url);
  await expect.poll(async () => (await row(page)).left).toBeGreaterThan(0);
  const before = await row(page);
  hold = false;
  late.forEach((release) => release());
  await expect.poll(async () => (await row(page)).width).not.toBe(before.width);
  await settle(page);
  const slow = await row(page);
  // Again with the font in the cache: it is there before the row is.
  await page.goto("/machines");
  await settle(page);
  await page.goto(url);
  await settle(page);
  expect(slow).toEqual(await row(page));
  expect(slow.hidden).toBe(0);
});

test("the row returns to its place after the window was narrower for a while", async ({ page }, info) => {
  phones(info.project.name);
  const { viewport } = info.project.metadata as Variant;
  await prepare(page, info.project.metadata as Variant, screens.find((s) => s.name === "machine-storage")!);
  await page.goto(`/machines/${ids().runner}?tab=storage`);
  await settle(page);
  const before = await row(page);
  await page.setViewportSize({ width: 320, height: viewport.height });
  await expect.poll(async () => (await row(page)).left).toBeGreaterThan(before.left);
  await page.setViewportSize(viewport);
  await expect.poll(() => row(page)).toEqual(before);
});

// KIN-686: a project's tabs wrapped into two and three lines; now they scroll like a machine's.
test("a project's tabs stay on one line, and the keyboard brings a hidden one into view", async ({ page }, info) => {
  phones(info.project.name);
  await prepare(page, info.project.metadata as Variant, screens.find((s) => s.name === "project")!);
  await page.goto(screens.find((s) => s.name === "project")!.path(ids()));
  await settle(page);
  const lines = await page.getByRole("tab").evaluateAll((all) => new Set(all.map((x) => Math.round(x.getBoundingClientRect().top))).size);
  expect(lines).toBe(1);
  expect((await row(page)).fade).toBe("end");
  await page.getByRole("tab", { selected: true }).focus();
  await page.keyboard.press("End");
  await expect(page.getByRole("tab").last()).toHaveAttribute("aria-selected", "true");
  await expect.poll(async () => (await row(page)).fade).toBe("start");
  expect((await row(page)).hidden).toBe(0);
});
