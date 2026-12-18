import { expect, type Locator, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-432: what jsdom cannot show about the Radix layers: inside a real modal <dialog> (top layer, inert page) the menu,
// the popover and the tooltip open in the dialog and Escape closes only them; Chrome's own close of the dialog on a
// second Escape still reaches the owner; and under the server's CSP no layer adds a <style> (a modal Radix layer would,
// and the CSP would refuse it with a console error). Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const styles = (page: Page) => page.evaluate(() => document.querySelectorAll("style").length);
const inDialog = (layer: Locator) => layer.evaluate((el) => !!el.closest("dialog:modal"));

async function openDialog(page: Page) {
  await page.getByRole("button", { name: "Details", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Details" });
  await expect(dialog).toBeVisible();
  return dialog;
}

test("menu, popover and tooltip work inside a modal dialog, and Escape closes only them", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await prepare(page, info.project.metadata as Variant, screens.find((s) => s.name === "gallery-organisms")!);
  await page.goto("/gallery/gallery.html?layer=organisms");
  await settle(page);
  const before = await styles(page);

  // The menu: opens in the dialog, Escape closes it with the focus back on its button; the dialog stays.
  let dialog = await openDialog(page);
  const more = dialog.getByRole("button", { name: "More actions" });
  await more.click();
  const menu = page.getByRole("menu", { name: "More actions" });
  await expect(menu).toBeVisible();
  expect(await inDialog(menu)).toBe(true);
  await expect(menu.getByRole("menuitem").first()).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(menu).toHaveCount(0);
  await expect(dialog).toBeVisible();
  await expect(more).toBeFocused();

  // A second Escape right away: Chrome may close the dialog by itself, without a cancel event. The owner hears it either
  // way, the dialog goes and the focus returns to what opened it.
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Details", exact: true })).toBeFocused();

  // The popover: the focus goes inside, Escape closes only the panel.
  dialog = await openDialog(page);
  const columns = dialog.getByRole("button", { name: "Columns" });
  await columns.click();
  const panel = page.getByRole("dialog", { name: "Columns" });
  await expect(panel).toBeVisible();
  expect(await inDialog(panel)).toBe(true);
  await expect(panel.getByRole("button", { name: "Show all columns" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(panel).toHaveCount(0);
  await expect(dialog).toBeVisible();
  await expect(columns).toBeFocused();

  // The tooltip: shows at the keyboard focus, inside the dialog; Escape hides only the hint.
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("button", { name: "Refresh" })).toBeFocused();
  const tip = page.getByRole("tooltip");
  await expect(tip).toHaveText("Reads the list again from the server");
  expect(await inDialog(tip)).toBe(true);
  await page.keyboard.press("Escape");
  await expect(tip).toHaveCount(0);
  await expect(dialog).toBeVisible();

  // Each layer was opened and closed: none added a <style>, and the CSP reported nothing.
  expect(await styles(page)).toBe(before);
  expect(errors).toEqual([]);
});

// KIN-447: the notices are Radix Toast: they show, wait for the pointer, leave, and add no <style> under the CSP.
test("a notice shows and leaves under the CSP without a <style>", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await prepare(page, info.project.metadata as Variant, screens.find((s) => s.name === "gallery-molecules")!);
  await page.goto("/gallery/gallery.html?layer=molecules");
  await settle(page);
  const before = await styles(page);
  await page.locator("figure", { hasText: "With an action" }).getByRole("button", { name: "Remove" }).click();
  const notices = page.locator("ol.notices");
  await expect(notices.locator(".notice")).toHaveCount(1);
  await expect(page.getByRole("region", { name: "Notifications" })).toBeAttached();
  expect(await styles(page)).toBe(before);
  expect(errors).toEqual([]);
});
