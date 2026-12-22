import { expect, test } from "@playwright/test";
import { signIn } from "./support/flow";

// KIN-421: the task chat on a fresh `make demo` seed (playwright.demo.config.ts), where the in-process demo runner answers
// like a CLI: ask a question about a seeded task, see the answer stream in with the thinking folded over it, then the
// stored answer with what it took. Both the workbench tab and the classic page's tab; a phone width for the classic one.
test.use({ actionTimeout: 15_000 });

const TASK = "Settle payouts in the merchant's currency";

async function openTask(page: import("@playwright/test").Page, shell: "ide" | "classic") {
  await page.goto(`/tasks?shell=${shell}`);
  await page.getByRole("link", { name: TASK }).first().click();
  await expect(page.getByRole("heading", { level: 1, name: TASK })).toBeVisible();
  await page.getByRole("tab", { name: "Ask the agent" }).click();
  await expect(page).toHaveURL(/[?&]tab=chat/);
  await composerUnclipped(page);
}

/**
 * The chat column has the view's height: once it is scrolled into view the composer is whole on the screen, nothing
 * (the status line, the phone's tab bar) lies over its bottom, and the Send/Stop button can be pressed.
 */
async function composerUnclipped(page: import("@playwright/test").Page) {
  // The task chat's own composer: the workbench's talk beside it has one too (KIN-430).
  const composer = page.getByRole("region", { name: "Chat with the agent" }).locator("form.composer");
  await composer.scrollIntoViewIfNeeded();
  const box = await composer.boundingBox();
  const view = page.viewportSize();
  expect(box).not.toBeNull();
  expect(box!.y).toBeGreaterThanOrEqual(0);
  expect(box!.y + box!.height).toBeLessThanOrEqual(view!.height);
  const covered = await composer.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const points = [[r.left + 8, r.bottom - 4], [r.left + r.width / 2, r.bottom - 4], [r.right - 8, r.bottom - 4]];
    return points.filter(([x, y]) => !el.contains(document.elementFromPoint(x!, y!))).length;
  });
  expect(covered).toBe(0);
  // The list and the composer share the column: the list starts above the composer, inside the screen.
  const log = await page.getByRole("log", { name: "Chat with the agent" }).boundingBox();
  expect(log!.y + log!.height).toBeLessThanOrEqual(box!.y + 1);
}

async function askAndWatch(page: import("@playwright/test").Page, question: string) {
  const box = page.getByRole("textbox", { name: "Your question to the agent" });
  await box.fill(question);
  await box.press("Enter");
  await expect(box).toHaveValue("");
  const log = page.getByRole("log", { name: "Chat with the agent" });
  await expect(log.getByText(question)).toBeVisible();
  // While it is written: the answer grows under a folded "Thinking", and Stop stands in place of Send.
  await expect(log.getByText("Thinking")).toBeVisible({ timeout: 30_000 });
  const chat = page.getByRole("region", { name: "Chat with the agent" });
  await expect(chat.getByRole("button", { name: "Stop" })).toBeVisible();
  // Done: the stored answer, its code block, what it took; Send is back.
  await expect(log.getByText("make lint test build")).toBeVisible({ timeout: 60_000 });
  await expect(log.getByText(/claude · claude-opus-4-5 · took/).last()).toBeVisible({ timeout: 30_000 });
  await expect(log.getByText("Thinking")).toHaveCount(0);
  await expect(chat.getByRole("button", { name: "Send", exact: true })).toBeVisible();
}

test("ask the agent about a task in the workbench: the answer streams in and is kept", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await signIn(page);
  await openTask(page, "ide");
  await askAndWatch(page, "What is left on this task?");
  await composerUnclipped(page);
  await page.goto("/tasks?shell=classic"); // leave the browser on the classic shell for the other flows
});

test("ask the agent on the classic task page on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await signIn(page);
  await openTask(page, "classic");
  await askAndWatch(page, "Why does it settle in the merchant's currency?");
  await composerUnclipped(page);
  const width = await page.evaluate(() => document.documentElement.scrollWidth);
  expect(width).toBeLessThanOrEqual(390); // no horizontal scroll at phone width
});

// KIN-577: a finger types. Enter is a new line, and while the field has the focus nothing is left between the composer
// and the bottom edge: the tab bar is hidden and its room goes with it. The keyboard itself no desktop browser shows.
test("on a phone Enter starts a line, and the focused composer comes down to the bottom edge", async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, locale: "en-US" });
  const page = await context.newPage();
  await signIn(page);
  await openTask(page, "classic");
  const chat = page.getByRole("region", { name: "Chat with the agent" });
  const composer = chat.locator("form.composer");
  const box = chat.getByRole("textbox", { name: "Your question to the agent" });
  const tabs = page.locator(".tab-bar");
  const bar = () => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--bottom-bar").trim());
  const below = async () => {
    const r = (await composer.boundingBox())!;
    return Math.round(page.viewportSize()!.height - r.y - r.height);
  };
  await expect(box).toHaveAttribute("enterkeyhint", "enter");
  await chat.evaluate((el) => el.scrollIntoView({ block: "end" }));
  const before = await below();
  expect(await bar()).toBe("60px");

  await box.tap();
  await expect(tabs).toBeHidden();
  expect(await bar()).toBe("0px");
  await expect.poll(below).toBeLessThanOrEqual(before - 59);

  await box.pressSequentially("Two");
  await box.press("Enter");
  await box.pressSequentially("lines");
  await expect(box).toHaveValue("Two\nlines");
  await chat.getByRole("button", { name: "Send", exact: true }).tap();
  await expect(box).toHaveValue("");
  await expect(box).toBeFocused(); // the tap on Send left the keyboard up

  await box.blur();
  await expect(tabs).toBeVisible();
  expect(await bar()).toBe("60px");
  await chat.evaluate((el) => el.scrollIntoView({ block: "end" }));
  await expect.poll(below).toBe(before);
  await context.close();
});
