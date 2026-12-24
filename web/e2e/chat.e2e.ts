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

// KIN-631: a control of a message that the Tab key reached was left under the list's edge (WCAG 2.4.11).
test("what the keyboard is on stays in view when Jump to latest takes its row and when an answer starts", async ({ page }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await open(page, info.project.metadata as Variant);
  const log = page.getByRole("log", { name: "Chat about the task" });
  const jump = page.getByRole("button", { name: "Jump to latest" });
  const first = log.getByRole("button").first();
  const hidden = () => log.evaluate((el) => {
    const [at, list] = [document.activeElement!.getBoundingClientRect(), el.getBoundingClientRect()];
    return Math.max(0, Math.round(list.top - at.top), Math.round(at.bottom - list.bottom));
  });

  // The list is at its end; the browser scrolls the control just into view at the lower edge.
  await log.focus();
  await page.keyboard.press("End"); // the keyboard is in use: the focus shows
  await log.evaluate((list) => {
    // One that can stand at the lower edge with the end of the list clearly under it.
    const under = (b: Element) => b.getBoundingClientRect().bottom - list.getBoundingClientRect().bottom;
    const b = [...list.querySelectorAll("button")].filter((x) => list.scrollTop + under(x) > 0 && under(x) < -80).at(-1)!;
    b.focus({ preventScroll: true });
    list.scrollTop += under(b);
  });
  await expect(jump).toBeVisible();
  expect(await log.evaluate((el) => el.contains(document.activeElement) && el !== document.activeElement)).toBe(true);
  await expect.poll(hidden).toBe(0);

  // An answer starts before the browser has told of the scroll to the control.
  await jump.click();
  await expect(jump).toHaveCount(0);
  await page.keyboard.press("End");
  const retry = log.getByRole("article", { name: "Agent" }).last().getByRole("button", { name: "Retry answer" });
  await first.evaluate((b: HTMLElement, again) => {
    const list = b.closest(".message-list")!;
    b.focus({ preventScroll: true });
    list.scrollTop += b.getBoundingClientRect().top - list.getBoundingClientRect().top;
    (again as HTMLElement).click();
  }, await retry.elementHandle());
  await expect(page.getByRole("button", { name: "Stop" })).toBeVisible();
  await expect(jump).toBeVisible();
  expect(await hidden()).toBe(0);
});

// An answer comes a few pixels at a time: no single step is far, together they carry the control out of the list.
test("an answer that grows in small steps does not carry away what the keyboard is on, and is followed otherwise", async ({ page }, info) => {
  test.skip(info.project.name !== "desktop-light-en", "one variant is enough: the behaviour does not change with them");
  await open(page, info.project.metadata as Variant);
  const log = page.getByRole("log", { name: "Chat about the task" });
  const jump = page.getByRole("button", { name: "Jump to latest" });
  const grow = () => log.evaluate(async (list) => {
    const line = list.querySelector(".message-list-content")!.appendChild(document.createElement("div"));
    for (let px = 8; px <= 800; px += 8) {
      line.style.height = `${px}px`;
      await new Promise(requestAnimationFrame);
    }
  });

  // Somebody who writes meanwhile is at the end all the time.
  await log.focus();
  await page.keyboard.press("End");
  await page.getByRole("textbox", { name: "Message to the agent", exact: true }).focus();
  await grow();
  expect(await fromEnd(log)).toBeLessThan(2);
  await expect(jump).toHaveCount(0);

  await page.reload();
  await log.focus();
  await page.keyboard.press("End");
  await expect.poll(() => fromEnd(log)).toBeLessThan(2);
  await log.evaluate((list) => {
    const edge = list.getBoundingClientRect();
    const whole = (b: Element) => b.getBoundingClientRect().top >= edge.top && b.getBoundingClientRect().bottom <= edge.bottom;
    [...list.querySelectorAll("button")].find(whole)!.focus({ preventScroll: true });
  });
  await grow();
  await expect(jump).toBeVisible();
  const [at, list] = await log.evaluate((el) => [document.activeElement!, el].map((x) => { const b = x.getBoundingClientRect(); return { top: b.top, bottom: b.bottom }; }));
  expect(at!.top).toBeGreaterThanOrEqual(list!.top - 1);
  expect(at!.bottom).toBeLessThanOrEqual(list!.bottom + 1);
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

// KIN-502, KIN-582: the "Jump to latest" button has a row of its own, so no control is ever under it.
test("the jump button never lies over the message list", async ({ page }, info) => {
  await open(page, info.project.metadata as Variant);
  const log = page.locator(".message-list").first();
  await log.focus();
  await page.keyboard.press("Home");
  const jump = page.locator(".message-list-jump button").first();
  await expect(jump).toBeVisible();
  const list = (await log.boundingBox())!;
  expect((await jump.boundingBox())!.y).toBeGreaterThanOrEqual(list.y + list.height - 0.5);
});
