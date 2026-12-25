import { expect, type Page } from "@playwright/test";
import { axeViolations } from "./support/axe";
import type { Variant } from "./support/matrix";
import { prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";
import { smallTouchTargets } from "./support/touch";

// KIN-434: what jsdom cannot show about the Radix checkbox, switch and radio group: the browser's own keyboard and focus
// (Space, Enter, the arrows, Tab in and out of a group), a 44 px target for every box, axe in a real layout, and no
// <style> added under the server's CSP. Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const styles = (page: Page) => page.evaluate(() => document.querySelectorAll("style").length);

async function gallery(page: Page, variant: Variant, layer: "atoms" | "molecules") {
  const name = layer === "atoms" ? "gallery" : "gallery-molecules";
  await prepare(page, variant, screens.find((s) => s.name === name)!);
  await page.goto(layer === "atoms" ? "/gallery/gallery.html" : "/gallery/gallery.html?layer=molecules");
  await settle(page);
}

test("checkbox and switch take Space; a checkbox ignores Enter", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await gallery(page, info.project.metadata as Variant, "atoms");
  const before = await styles(page);

  const box = page.getByRole("checkbox", { name: "Ask me before a merge" }).first();
  await box.focus();
  await expect(box).not.toBeChecked();
  await page.keyboard.press("Space");
  await expect(box).toBeChecked();
  await page.keyboard.press("Enter");
  await expect(box).toBeChecked();
  await page.keyboard.press("Space");
  await expect(box).not.toBeChecked();
  // A click on the words is a click on the box.
  await box.locator("xpath=ancestor::label").getByText("Ask me before a merge").click();
  await expect(box).toBeChecked();

  const toggle = page.getByRole("switch", { name: "Mute notifications" }).first();
  await toggle.focus();
  await expect(toggle).toBeChecked();
  await page.keyboard.press("Space");
  await expect(toggle).not.toBeChecked();

  expect(await styles(page)).toBe(before);
  expect(errors).toEqual([]);
});

test("every checkbox, radio and switch is a 44 px target on a phone", async ({ page }, info) => {
  test.skip(info.project.name !== "mobile-light-en", "a phone is where the target size counts");
  const boxes = (targets: { target: string }[]) => targets.filter((t) => /^button\.(checkbox|radio|switch-track)\b/.test(t.target));
  for (const layer of ["atoms", "molecules"] as const) {
    await gallery(page, info.project.metadata as Variant, layer);
    expect(boxes(await smallTouchTargets(page)), layer).toEqual([]);
  }
});

test("a radio group is one Tab stop and the arrows move and choose", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await gallery(page, info.project.metadata as Variant, "molecules");
  const before = await styles(page);

  const group = page.getByRole("radiogroup", { name: "When it works" }).first();
  const always = group.getByRole("radio", { name: "Always" });
  const schedule = group.getByRole("radio", { name: "On a schedule" });
  await expect(always).toBeChecked();
  // Tab from the element before the group lands on the chosen option, not on the first of all.
  await schedule.focus();
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Tab");
  await expect(always).toBeFocused();
  // Radix moves the focus one task after the keydown and chooses only while the arrow is still held, so the key goes up
  // once the choice is made, as a finger does; `press` releases it at once and loses the choice on a busy machine (KIN-661).
  await page.keyboard.down("ArrowDown");
  await expect(schedule).toBeFocused();
  await expect(schedule).toBeChecked();
  await page.keyboard.up("ArrowDown");
  await expect(always).not.toBeChecked();
  await page.keyboard.down("ArrowUp");
  await expect(always).toBeChecked();
  await page.keyboard.up("ArrowUp");
  // Tab leaves the group at once.
  await page.keyboard.press("Tab");
  expect(await group.evaluate((g) => g.contains(document.activeElement))).toBe(false);

  const radios = (await axeViolations(page)).filter((v) => v.targets.some((t) => /radio|checkbox|switch/.test(t)));
  expect(radios).toEqual([]);
  expect(await styles(page)).toBe(before);
  expect(errors).toEqual([]);
});

test("a combobox opens by keyboard, finds by typing, takes Enter and gives the focus back", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await gallery(page, info.project.metadata as Variant, "molecules");
  const before = await styles(page);

  const field = page.getByRole("combobox", { name: "Repository" }).first();
  await field.focus();
  await page.keyboard.press("Enter");
  const search = page.getByRole("combobox", { name: "Find a repository" });
  await expect(search).toBeFocused();
  await expect(field).toHaveAttribute("aria-expanded", "true");
  await page.keyboard.type("docs");
  // cmdk ranks what matches best first, and the first one is the active one.
  const options = page.getByRole("dialog", { name: "Repository" }).getByRole("option");
  await expect(options.first()).toHaveText("acme/docs");
  await expect(options.first()).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(search).toHaveCount(0);
  await expect(field).toHaveText("acme/docs");
  await expect(field).toBeFocused();

  // Escape closes the panel and keeps the value; the arrows move through what is shown.
  await page.keyboard.press("Space");
  await expect(search).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(options.filter({ hasText: "acme/mobile" })).toHaveAttribute("aria-selected", "true");
  const open = (await axeViolations(page)).filter((v) => v.targets.some((t) => /combobox|cmdk/.test(t)));
  expect(open).toEqual([]);
  await page.keyboard.press("Escape");
  await expect(search).toHaveCount(0);
  await expect(field).toHaveText("acme/docs");
  await expect(field).toBeFocused();

  expect(await styles(page)).toBe(before);
  expect(errors).toEqual([]);
});
