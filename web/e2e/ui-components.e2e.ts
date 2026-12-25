import { expect } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens, type Screen } from "./support/screens";
import { smallTouchTargets } from "./support/touch";

// KIN-270: what jsdom cannot show about the shared components: the browser's own focus trap and inert page behind a
// dialog, list rows' heights, and the narrowest phone. Once per theme and language, on the desktop or on the phone.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
const screen = (name: string): Screen => screens.find((s) => s.name === name)!;
const only = (name: string, where: string[]) => test.skip(!where.includes(name), "checked in other variants");

test("a dialog keeps the focus inside, the page behind it inert, and gives the focus back", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  const s = screen("runner-add");
  await prepare(page, info.project.metadata as Variant, s);
  await page.goto(s.path(ids()));
  await settle(page);
  const opener = page.getByRole("button", { name: "Add machine" });
  await opener.click();
  const dialog = page.getByRole("dialog", { name: "Add machine" });
  await expect(dialog.getByRole("heading", { name: "Add machine" })).toBeFocused();
  await expect(dialog.locator(".add-runner-token")).toBeVisible();
  expect(await dialog.evaluate((d) => d.matches(":modal"))).toBe(true);
  // Tab goes round the dialog; between rounds the browser's own controls (then nothing on the page) have it.
  for (const key of ["Tab", "Shift+Tab"]) {
    for (let i = 0; i < 15; i++) {
      await page.keyboard.press(key);
      expect(await page.evaluate(() => document.activeElement === document.body || !!document.activeElement?.closest("dialog"))).toBe(true);
    }
  }
  // A click on the page behind does nothing, and neither closes the dialog.
  const link = (await page.getByRole("link", { name: "Projects", includeHidden: true }).first().boundingBox())!;
  await page.mouse.click(link.x + 5, link.y + 5);
  await expect(dialog).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/machines");
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(opener).toBeFocused();
  expect(errors).toEqual([]);
});

test("filters open in a sheet at the bottom edge and apply at once", async ({ page, errors }, info) => {
  only(info.project.name, ["mobile-light-ru", "mobile-dark-en"]);
  const variant = info.project.metadata as Variant;
  await prepare(page, variant, screen("tasks"));
  await page.goto("/tasks");
  await settle(page);
  const ru = variant.lang === "ru";
  await page.getByRole("button", { name: ru ? "Фильтры" : "Filters" }).click();
  const sheet = page.getByRole("dialog");
  const box = (await sheet.boundingBox())!;
  expect(Math.round(box.width)).toBe(variant.viewport.width);
  expect(Math.round(box.y + box.height)).toBe(variant.viewport.height);
  expect(unknownViolations(await axeViolations(page), "tasks", variant)).toEqual([]);
  expect(await smallTouchTargets(page)).toEqual([]);
  await sheet.getByLabel(ru ? "Состояние" : "State").selectOption("done");
  await expect(page).toHaveURL(/state=done/);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: ru ? "Фильтры: 1" : "Filters: 1" })).toBeFocused();
  expect(errors).toEqual([]);
});

test("a task is a list row of at most 96 px on a phone", async ({ page }, info) => {
  only(info.project.name, ["mobile-light-ru", "mobile-dark-en"]);
  await prepare(page, info.project.metadata as Variant, screen("tasks"));
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/tasks");
    await settle(page);
    const heights = await page.locator(".data-list-row").evaluateAll((rows) => rows.map((r) => r.getBoundingClientRect().height));
    expect(heights.length).toBeGreaterThan(10);
    expect(heights.reduce((a, b) => a + b, 0) / heights.length, `average row height at ${width} px`).toBeLessThanOrEqual(96);
  }
});

test("the lists and their filters fit a 320 px phone", async ({ page }, info) => {
  only(info.project.name, ["mobile-light-ru", "mobile-dark-en"]);
  await prepare(page, info.project.metadata as Variant, screen("tasks"));
  await page.setViewportSize({ width: 320, height: 640 });
  for (const path of ["/tasks", "/inbox", "/approvals", "/alerts", "/blockers", "/machines", "/github-runners", "/users", "/audit"]) {
    await page.goto(path);
    await settle(page);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect.soft(wide, `horizontal scroll on ${path} (px)`).toBeLessThanOrEqual(0);
    expect.soft(await smallTouchTargets(page), `touch targets on ${path}`).toEqual([]);
  }
  // On a phone the bar holds its main filter and the "Filters" button on one line; the rest is in the sheet.
  for (const path of ["/tasks", "/audit"]) {
    await page.goto(path);
    await settle(page);
    const bar = await page.locator(".filter-bar > *").evaluateAll((xs) => { const b = xs.map((x) => Math.round(x.getBoundingClientRect().bottom)); return Math.max(...b) - Math.min(...b); });
    expect.soft(bar, `the filter bar is one line on a 320 px phone: ${path} (px)`).toBeLessThanOrEqual(8);
  }
});

// KIN-284: the search button made the header of the demo break into two lines, and "2 hr 11 min" lost its end.
test("the header keeps to one line and no metric is cut on a 320 px phone", async ({ page }, info) => {
  only(info.project.name, ["mobile-light-ru", "mobile-dark-en"]);
  await prepare(page, info.project.metadata as Variant, screen("overview"));
  await page.setViewportSize({ width: 320, height: 640 });
  await page.goto("/?view=overview"); // KIN-657: a phone opens "/" with the chat
  await settle(page);
  const middles = await page.locator(".topbar :is(a, button):visible").evaluateAll((xs) => xs.map((x) => { const b = x.getBoundingClientRect(); return Math.round(b.top + b.height / 2); }));
  expect(Math.max(...middles) - Math.min(...middles), "header in one line (px)").toBeLessThanOrEqual(4);
  await page.locator(".kpi-section .section-toggle").click(); // KIN-643: the metrics are folded at first
  await expect(page.locator(".stat-value").first()).toBeVisible();
  expect(await page.locator(".stat-value").evaluateAll((xs) => xs.filter((x) => x.scrollWidth > x.clientWidth).map((x) => x.textContent))).toEqual([]);
  expect(await smallTouchTargets(page)).toEqual([]);
});

// KIN-634: on a phone (touch targets of 44 px) the set filters stand on one line under the button, whatever is set.
test("the audit's set filters leave the bar two rows high on a phone", async ({ page }, info) => {
  only(info.project.name, ["mobile-light-ru", "mobile-dark-en", "miniapp-light-en"]);
  await prepare(page, info.project.metadata as Variant, screen("audit"));
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    for (const query of [`actor=${"a-very-long-login-".repeat(6)}`, "actor=demo&from=2026-11-01&to=2026-11-30"]) {
      await page.goto(`/audit?${query}`);
      await settle(page);
      const bar = page.locator(".filter-bar");
      await expect(bar.locator(".filter-named")).toBeVisible();
      expect.soft(await bar.evaluate((el) => Math.round(el.getBoundingClientRect().height)), `height of the bar at ${width} px with ${query.slice(0, 20)} (px)`).toBeLessThanOrEqual(76);
      expect.soft(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), `horizontal scroll at ${width} px (px)`).toBeLessThanOrEqual(0);
    }
  }
});

test("filters keep to one line beside the context panel", async ({ page }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  await prepare(page, info.project.metadata as Variant, screen("tasks"));
  const lines = (sel: string) => page.locator(sel).evaluateAll((xs) => { const b = xs.map((x) => Math.round(x.getBoundingClientRect().bottom)); return Math.max(...b) - Math.min(...b); });
  // Two rows: one more row's height and the bar's gap (12 px) apart, with the 8 px of rounding the one-line rule allows.
  const twoRows = () => page.locator(".filter-bar > *").first().evaluate((x) => Math.round(x.getBoundingClientRect().height) + 12 + 8);
  const spill = () => page.locator(".filter-bar .field").evaluateAll((xs) => xs.map((x) => Math.round(x.scrollWidth - x.clientWidth)));
  // The workbench frame (KIN-391) toggles its panels with pressed buttons in the top bar. At 1440 px the centre is 626 px
  // wide with the rail, the left panel and the right (context) panel all open: a long filter bar (audit, blockers) then
  // breaks into two lines, which is allowed as long as nothing is cut. Beside the context panel alone it is one line.
  const set = async (name: RegExp, on: boolean) => {
    const toggle = page.getByRole("button", { name });
    if ((await toggle.getAttribute("aria-pressed")) !== String(on)) await toggle.click();
    await expect(toggle).toHaveAttribute("aria-pressed", String(on));
  };
  for (const path of ["/tasks", "/blockers", "/github-runners", "/audit"]) {
    await page.goto(path);
    await settle(page);
    await set(/^Right panel/, true); // KIN-271: closed on these pages until the user opens it; the choice then stays
    await set(/^Left panel/, false);
    await settle(page);
    // The audit log's bar (project, kind, actor and two dates) may take two rows. Where its fields would take more, as
    // beside both panels, it is a button and the sheet holds them (KIN-634): widths.e2e.ts checks that state.
    expect.soft(await lines(".filter-bar > *"), `lines of filters beside the context panel on ${path}`).toBeLessThanOrEqual(path === "/audit" ? await twoRows() : 8);
    expect.soft(Math.max(...(await spill())), `fields wider than their place on ${path} (px)`).toBeLessThanOrEqual(0);
    await set(/^Left panel/, true);
    await settle(page);
    expect.soft(await lines(".filter-bar > *"), `at most two lines of filters beside both panels on ${path}`).toBeLessThanOrEqual(await twoRows());
    expect.soft(Math.max(...(await spill())), `fields wider than their place beside both panels on ${path} (px)`).toBeLessThanOrEqual(0);
  }
});
