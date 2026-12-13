import { expect } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import type { Variant } from "./support/matrix";
import { prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";
import { smallTouchTargets } from "./support/touch";

// KIN-283: what jsdom cannot show about the command palette: real keys and focus, the strict CSP with cmdk, and room for
// the search button in the header of the narrowest phone.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
const projects = { ...screens.find((s) => s.name === "projects")!, open: undefined };
const only = (name: string, where: string[]) => test.skip(!where.includes(name), "checked in other variants");

test("the keyboard alone finds a page and opens it", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "desktop-dark-ru"]);
  await prepare(page, info.project.metadata as Variant, projects);
  const writes: string[] = [];
  page.on("request", (r) => r.method() !== "GET" && writes.push(`${r.method()} ${r.url()}`));
  const loaded: string[] = [];
  page.on("request", (r) => /Palette/.test(r.url()) && loaded.push(r.url()));
  await page.goto("/projects");
  await settle(page);
  expect(loaded, "loaded before its first use").toEqual([]);
  await page.keyboard.press("Control+k");
  const input = page.locator("dialog[open] input");
  await expect(input).toBeFocused();
  await expect(page.locator(".palette-row").first()).toBeVisible();
  const at = (await input.boundingBox())!;
  await page.keyboard.type("GitHub");
  await expect(page.locator('.palette-row[aria-selected="true"]')).toHaveAttribute("href", /github/);
  expect((await input.boundingBox())!.y, "the field stays in place").toBe(at.y);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/github/);
  await expect(page.locator("dialog")).toHaveCount(0);
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  // Escape gives the focus back, and the shortcut closes what it opened.
  for (const key of ["Escape", "Control+k"]) {
    await page.locator(".search button").focus();
    await page.keyboard.press("Control+k");
    await expect(page.locator("dialog[open] input")).toBeFocused();
    await page.keyboard.press(key);
    await expect(page.locator("dialog[open]")).toHaveCount(0);
    await expect(page.locator(".search button")).toBeFocused();
  }
  expect(writes).toEqual([]);
  expect(errors).toEqual([]);
});

test("a phone has a search button with room for a finger, down to 320 px", async ({ page, errors }, info) => {
  only(info.project.name, ["mobile-light-ru", "mobile-dark-en", "miniapp-light-en"]);
  const variant = info.project.metadata as Variant;
  await prepare(page, variant, projects);
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 700 });
    await page.goto("/projects");
    await settle(page);
    const button = page.locator(".search button");
    const box = (await button.boundingBox())!;
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await button.click();
    await expect(page.locator(".palette-row").first()).toBeVisible();
    expect(unknownViolations(await axeViolations(page), "palette", variant)).toEqual([]);
    expect(await smallTouchTargets(page)).toEqual([]);
    await page.locator("dialog[open] .dialog-head button").click();
    await expect(page.locator("dialog[open]")).toHaveCount(0);
  }
  expect(errors).toEqual([]);
});

test("a palette that did not load says so in view, and the page goes on working", async ({ page }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-light-ru"]);
  await prepare(page, info.project.metadata as Variant, projects);
  await page.route("**/assets/Palette-*.js", (r) => r.abort());
  await page.goto("/projects");
  await settle(page);
  await page.locator(".search button").first().click();
  const message = page.locator(".search .error-state");
  await expect(message).toBeInViewport({ ratio: 1 });
  expect((await message.boundingBox())!.y).toBeGreaterThan(300);
  await page.getByRole("link", { name: /Acme/ }).first().click();
  await expect(message).toHaveCount(0);
});

test("every address the palette offers opens a page of its own", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  test.slow(); // some thirty pages
  await prepare(page, info.project.metadata as Variant, projects);
  await page.goto("/projects");
  await settle(page);
  await page.locator(".search button").click();
  await expect(page.locator(".palette-row").first()).toBeVisible();
  const links = await page.locator(".palette-row").evaluateAll((rows) => rows.map((r) => r.getAttribute("href")!));
  // One of each kind, and every page of the menu and of Settings.
  expect(links).toEqual(expect.arrayContaining(["/inbox", "/machines", "/machines/add", "/settings", "/setup", "/queues", "/tasks?new=1"]));
  const opened: string[] = [];
  for (const to of links) {
    await page.goto(to);
    await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible(); // not settle(): its wait for a quiet network adds up
    const heading = await page.getByRole("heading", { level: 1 }).first().textContent();
    if (heading === "Page not found" || new URL(page.url()).pathname !== to.split("?")[0]) opened.push(`${to} -> ${page.url()} (${heading})`);
  }
  expect(opened.filter((o) => !o.startsWith("/board ->")), "missing or moved").toEqual([]); // /board leads to a project's board
  expect(errors).toEqual([]);
});
