import { expect, type Locator, type Page } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import type { Variant } from "./support/matrix";
import { prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";
import { smallTouchTargets } from "./support/touch";

// KIN-429: what jsdom cannot show about the shared chat parts, on the gallery's live chat (gallery/Organisms.tsx
// ChatDemo): the real keyboard in the composer, a text that grows, an answer that streams while the list follows it,
// the list that stays where the reader scrolled to and "Jump to latest", the phone's width and touch targets, and no
// <style> added under the server's CSP. Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const screen = screens.find((s) => s.name === "gallery-organisms")!;

async function open(page: Page, variant: Variant) {
  await prepare(page, variant, screen);
  await page.goto("/gallery/gallery.html?layer=organisms");
  await settle(page);
}

/** How far the list is from its end, in px. */
const fromEnd = (log: Locator) => log.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight);

test("Enter sends, Shift+Enter starts a line, the answer streams in view and Stop is there meanwhile", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await open(page, info.project.metadata as Variant);
  const styles = await page.evaluate(() => document.querySelectorAll("style").length);
  const log = page.getByRole("log", { name: "Chat about the task" });
  const box = page.getByRole("textbox", { name: "Message to the agent", exact: true });
  await expect.poll(() => fromEnd(log)).toBeLessThan(2); // opens at the newest message

  await box.focus();
  const before = (await box.boundingBox())!.height;
  await page.keyboard.type("Is the retry tested?");
  await page.keyboard.press("Shift+Enter");
  await page.keyboard.type("And on a slow bank?");
  await expect(box).toHaveValue("Is the retry tested?\nAnd on a slow bank?");
  expect((await box.boundingBox())!.height).toBeGreaterThan(before);

  await page.keyboard.press("Enter");
  await expect(box).toHaveValue("");
  await expect(box).toBeFocused();
  const mine = log.getByRole("article", { name: "You" }).last();
  await expect(mine.locator(".message-bubble")).toHaveText("Is the retry tested?\nAnd on a slow bank?");
  const stop = page.getByRole("button", { name: "Stop" });
  await expect(stop).toBeVisible();
  await expect(log.getByRole("article", { name: "Agent" }).last()).toHaveAttribute("aria-busy", "true");
  // While it streams the list keeps the newest words in view.
  await expect.poll(() => fromEnd(log)).toBeLessThan(2);

  await stop.click();
  await expect(page.locator("form", { has: box }).getByRole("button", { name: "Send" })).toBeVisible();
  await expect(log.getByRole("article", { name: "Agent" }).last()).not.toHaveAttribute("aria-busy");
  await expect(page.locator(".gallery-chat output").first()).toHaveText(/^Answer ready: /);

  // Edit and resend the last question: it goes back into the composer, which takes the focus.
  await mine.getByRole("button", { name: "Edit and resend" }).click();
  await expect(box).toHaveValue("Is the retry tested?\nAnd on a slow bank?");
  await expect(box).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(log.getByRole("article", { name: "You" })).toHaveCount(4);
  // It answers to the end by itself: Send comes back.
  await expect(page.locator("form", { has: box }).getByRole("button", { name: "Send" })).toBeVisible({ timeout: 20_000 });
  await expect(page.locator(".gallery-chat output").first()).toHaveText(/^Answer ready: The plan keeps two steps/);

  expect(await page.evaluate(() => document.querySelectorAll("style").length)).toBe(styles);
  expect(errors).toEqual([]);
});

test("a step opens with Enter and Space, stays open while the answer streams without moving anything (KIN-484)", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await open(page, info.project.metadata as Variant);
  const log = page.getByRole("log", { name: "Chat about the task" });
  const step = log.locator(".activity-fold-head").first();
  await step.focus();
  await page.keyboard.press("Enter");
  await expect(step).toHaveAttribute("aria-expanded", "true");
  const body = page.locator(`#${await step.getAttribute("aria-controls")}`);
  await expect(body).toBeVisible();
  await page.keyboard.press("Space");
  await expect(step).toHaveAttribute("aria-expanded", "false");
  await expect(body).toBeHidden();
  await page.keyboard.press("Enter");

  // The reader opens the live thinking of an answer being written: it stays open while words stream into it, and neither
  // its row nor the composer under the list moves (the list only follows the end).
  const box = page.getByRole("textbox", { name: "Message to the agent", exact: true });
  await box.fill("Is the retry tested?");
  await page.keyboard.press("Enter");
  const answer = log.getByRole("article", { name: "Agent" }).last();
  await expect(answer).toHaveAttribute("aria-busy", "true");
  const live = answer.locator(".activity-fold-head");
  await live.click();
  await expect(live).toHaveAttribute("aria-expanded", "true");
  const text = answer.locator(".activity-fold-body p");
  const measure = async () => ({
    row: await live.evaluate((el) => ({ h: el.getBoundingClientRect().height, top: el.getBoundingClientRect().top - el.closest("article")!.getBoundingClientRect().top })),
    composer: (await box.boundingBox())!.y,
  });
  const first = await measure();
  const before = (await text.textContent())!.length;
  await expect.poll(async () => (await text.textContent())!.length).toBeGreaterThan(before + 20); // it keeps growing
  await expect(answer).toHaveAttribute("aria-busy", "true");
  await expect(live).toHaveAttribute("aria-expanded", "true");
  expect(await measure()).toEqual(first);
  // Still open when the answer is complete.
  await expect(answer).not.toHaveAttribute("aria-busy", { timeout: 20_000 });
  await expect(live).toHaveAttribute("aria-expanded", "true");
  expect(errors).toEqual([]);
});

test("the list stays where the reader scrolled to, and Jump to latest brings the newest back", async ({ page, errors }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await open(page, info.project.metadata as Variant);
  const log = page.getByRole("log", { name: "Chat about the task" });
  const box = page.getByRole("textbox", { name: "Message to the agent", exact: true });
  const jump = page.getByRole("button", { name: "Jump to latest" });
  await expect(jump).toHaveCount(0);

  // The keyboard scrolls the list too.
  await log.focus();
  await page.keyboard.press("Home");
  await expect.poll(() => log.evaluate((el) => el.scrollTop)).toBe(0);
  await expect(jump).toBeVisible();
  await expect(log).toBeFocused(); // offering the button takes no focus

  // An answer comes while the reader is above: the list does not move.
  await log.getByRole("article", { name: "Agent" }).last().getByRole("button", { name: "Retry answer" }).evaluate((b: HTMLElement) => b.click());
  await expect(page.getByRole("button", { name: "Stop" })).toBeVisible();
  await expect(page.locator("form", { has: box }).getByRole("button", { name: "Send" })).toBeVisible({ timeout: 20_000 });
  expect(await log.evaluate((el) => el.scrollTop)).toBe(0);
  await expect(jump).toBeVisible();

  await jump.click();
  await expect.poll(() => fromEnd(log)).toBeLessThan(2);
  await expect(jump).toHaveCount(0);
  await expect(log).toBeFocused();

  // Sending always goes to the end, even from above.
  await log.evaluate((el) => (el.scrollTop = 0));
  await expect(jump).toBeVisible();
  await box.fill("One more");
  await box.press("Enter");
  await expect.poll(() => fromEnd(log)).toBeLessThan(2);
  await expect(jump).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("the composer stays under the list in its column, even when the column runs past the screen", async ({ page, errors }, info) => {
  test.skip(!["mobile-light-en", "desktop-light-en"].includes(info.project.name), "one phone and one desktop");
  await open(page, info.project.metadata as Variant);
  const chat = page.locator(".gallery-chat").first();
  // The column's top in view, its bottom below the screen: a composer pinned to the screen would cover the list.
  await chat.evaluate((el) => window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY - 40));
  await page.setViewportSize({ width: page.viewportSize()!.width, height: 400 });
  const list = (await chat.getByRole("log").boundingBox())!;
  const composer = (await chat.locator(".composer").boundingBox())!;
  expect(composer.y).toBeGreaterThanOrEqual(list.y + list.height - 1);
  expect(errors).toEqual([]);
});

test("on a phone the chat fits 320 px, its targets are 44 px, and axe finds nothing", async ({ page, errors }, info) => {
  test.skip(!["mobile-light-en", "mobile-dark-ru"].includes(info.project.name), "checked on phones");
  const variant = info.project.metadata as Variant;
  await open(page, variant);
  await page.setViewportSize({ width: 320, height: 700 });
  const chat = page.locator(".gallery-chat").first();
  await chat.scrollIntoViewIfNeeded();
  // Nothing of the chat reaches past the screen's edge (the gallery's other parts are checked at 390 px by the suite).
  const past = await chat.evaluate((root) => [root, ...root.querySelectorAll("*")]
    // A long line of code scrolls inside its block, a wide table inside its frame (markdown.css): the agent's answer is a
    // padded card, so at 320 px a Russian table is wider than its room and scrolls, as designed.
    .filter((el) => el.getBoundingClientRect().right > window.innerWidth + 0.5 && !el.closest(".visually-hidden, pre > *, .md-table > *"))
    .map((el) => `${el.tagName.toLowerCase()}.${el.className}`));
  expect(past).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  const small = (await smallTouchTargets(page)).filter((t) => /composer|message|code-block|activity|Jump|К последнему/.test(t.target));
  expect(small).toEqual([]);
  expect(unknownViolations(await axeViolations(page), screen.name, variant)).toEqual([]);
  expect(errors).toEqual([]);
});

// KIN-502: a focused control never rests under the floating "Jump to latest" button, but only the keyboard moves the list.
// Scrolls the list so that a button of it sits in the jump button's band; returns where (after the scroll).
async function buttonUnderJump(page: Page) {
  const log = page.locator(".message-list").first();
  await log.focus();
  await page.keyboard.press("Home");
  const jump = page.locator(".message-list-jump button");
  await expect(jump).toBeVisible();
  await log.evaluate((el) => {
    const j = el.parentElement!.querySelector(".message-list-jump")!.getBoundingClientRect();
    const b = [...el.querySelectorAll("button")].find((x) => {
      const r = x.getBoundingClientRect();
      return r.left < j.right && r.right > j.left && r.height > 0;
    })!;
    el.scrollTop += b.getBoundingClientRect().bottom - j.top - 4;
  });
  return log.evaluate((el) => {
    const j = el.parentElement!.querySelector(".message-list-jump")!.getBoundingClientRect();
    const r = [...el.querySelectorAll("button")]
      .map((x) => x.getBoundingClientRect())
      .find((x) => x.left < j.right && x.right > j.left && x.bottom > j.top && x.top < j.bottom)!;
    // A point of the button beside the jump button, which would take the click itself.
    return { x: r.left < j.left - 4 ? r.left + 2 : r.right - 2, y: Math.min(r.bottom, j.bottom) - 2, top: el.scrollTop };
  });
}

test("a mouse click on a control near the jump button does not scroll the list", async ({ page }, info) => {
  test.skip(info.project.name !== "mobile-dark-ru", "on the phone the buttons reach the jump button's band");
  await open(page, info.project.metadata as Variant);
  const at = await buttonUnderJump(page);
  const log = page.locator(".message-list").first();
  await page.mouse.click(at.x, at.y);
  expect(await log.evaluate((el) => el.scrollTop)).toBe(at.top);
});

test("a tall focusable under the jump button is not scrolled out of the list's top", async ({ page }, info) => {
  test.skip(info.project.name !== "mobile-dark-ru", "on the phone the buttons reach the jump button's band");
  await open(page, info.project.metadata as Variant);
  await buttonUnderJump(page);
  const log = page.locator(".message-list").first();
  await log.evaluate((el) => {
    const pre = document.createElement("pre");
    pre.id = "tall";
    pre.tabIndex = 0;
    pre.style.height = `${el.clientHeight}px`;
    el.querySelector(".message-list-content")!.prepend(pre);
  });
  await page.keyboard.press("Shift+Tab"); // a keyboard stop: focus-visible
  await page.locator("#tall").focus();
  const top = await page.evaluate(() => document.getElementById("tall")!.getBoundingClientRect().top - document.querySelector(".message-list")!.getBoundingClientRect().top);
  expect(top).toBeGreaterThanOrEqual(-1); // taller than the free area: left to the browser, its top and ring stay in the list
});
