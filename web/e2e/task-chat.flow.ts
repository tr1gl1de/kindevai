import { expect, test } from "@playwright/test";
import { signIn } from "./support/flow";

// KIN-421: the task chat on a fresh `make demo` seed (playwright.demo.config.ts), where the in-process demo runner answers
// like a CLI: ask a question about a seeded task, see the answer stream in with the thinking folded over it, then the
// stored answer with what it took. Both beside the task in the workbench and in the classic page's tab; a phone width for the classic one.
test.use({ actionTimeout: 15_000 });

const HISTORY = "Everything said and done about the task";
// The work is done: a message to its chat is a question (KIN-435; while the plan or the work is open it is about them).
const TASK = "Save cards for returning customers";

async function openTask(page: import("@playwright/test").Page, shell: "ide" | "classic") {
  await page.goto(`/tasks?state=all&shell=${shell}`);
  await page.getByRole("link", { name: TASK }).first().click();
  await expect(page.getByRole("heading", { level: 1, name: TASK })).toBeVisible();
  // KIN-435: beside the task in the workbench, a tab of the classic page.
  if (shell === "classic") {
    await page.getByRole("tab", { name: "Task chat" }).click();
    await expect(page).toHaveURL(/[?&]tab=chat/);
  }
  await composerUnclipped(page);
}

/**
 * The chat column has the view's height: once it is scrolled into view the composer is whole on the screen, nothing
 * (the status line, the phone's tab bar) lies over its bottom, and the Send/Stop button can be pressed.
 */
async function composerUnclipped(page: import("@playwright/test").Page) {
  const composer = page.getByRole("region", { name: "Task chat" }).locator("form.composer");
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
  const log = await page.getByRole("log", { name: HISTORY }).boundingBox();
  expect(log!.y + log!.height).toBeLessThanOrEqual(box!.y + 1);
}

async function askAndWatch(page: import("@playwright/test").Page, question: string) {
  const box = page.getByRole("textbox", { name: "Message about the task" });
  await box.fill(question);
  await box.press("Enter");
  await expect(box).toHaveValue("");
  const log = page.getByRole("log", { name: HISTORY });
  await expect(log.getByText(question)).toBeVisible();
  // While it is written: the answer grows under a folded "Thinking", and Stop stands in place of Send.
  await expect(log.getByText("Thinking")).toBeVisible({ timeout: 30_000 });
  const chat = page.getByRole("region", { name: "Task chat" });
  await expect(chat.getByRole("button", { name: "Stop" })).toBeVisible();
  // Done: the stored answer, its code block, what it took; Send is back.
  await expect(log.getByText("make lint test build")).toBeVisible({ timeout: 60_000 });
  await expect(log.getByText(/claude · claude-opus-4-5 · took/).last()).toBeVisible({ timeout: 30_000 });
  await expect(log.getByText("Thinking")).toHaveCount(0);
  await expect(chat.getByRole("button", { name: "Ask", exact: true })).toBeVisible();
}

test("ask the agent about a task in the workbench: the answer streams in and is kept", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await signIn(page);
  await openTask(page, "ide");
  await askAndWatch(page, "What is left on this task?");
  await composerUnclipped(page);
  await page.goto("/tasks?shell=classic"); // leave the browser on the classic shell for the other flows
});

// KIN-422: who may steer the agent can simply ask while it works: one tap, and the next message is an instruction again.
test("ask while the agent works, on a phone 320 px wide: the answer comes, the work goes on", async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 320, height: 700 }, hasTouch: true, isMobile: true, locale: "en-US" });
  const page = await context.newPage();
  await signIn(page);
  await page.goto("/tasks?state=all&shell=ide");
  await page.getByRole("link", { name: "Retry failed card captures with backoff" }).first().click();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  const task = `/api${new URL(page.url()).pathname}`;
  await page.goto(`${new URL(page.url()).pathname}/talk`);
  const chat = page.getByRole("region", { name: "Task chat" });
  const work = async () => {
    const d = (await (await page.request.get(task)).json()) as { task: { state: string; planRevision: number }; execution: { steps: { fence: number }[] } };
    return [d.task.state, d.task.planRevision, ...d.execution.steps.map((s) => s.fence)];
  };
  const before = await work();
  const modes = chat.getByRole("group", { name: "What the message is" });
  await expect(modes.getByRole("radio", { name: "Instruct" })).toBeChecked();
  const places = await modes.locator("label").all();
  expect(places).toHaveLength(3);
  const row = new Set<number>();
  for (const place of places) {
    const box = (await place.boundingBox())!;
    expect(box.height).toBeGreaterThanOrEqual(44);
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(await place.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    row.add(Math.round(box.y));
  }
  expect(row.size).toBe(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await modes.getByRole("radio", { name: "Ask" }).tap();
  const question = "Which errors are tried again?";
  await chat.getByRole("textbox", { name: "Message about the task" }).fill(question);
  await chat.getByRole("button", { name: "Ask", exact: true }).tap();
  const log = chat.getByRole("log");
  await expect(log.getByText(question)).toBeVisible();
  await expect(modes.getByRole("radio", { name: "Instruct" })).toBeChecked();
  await expect(log.getByText(/claude · claude-opus-4-5 · took/).last()).toBeVisible({ timeout: 90_000 });
  expect(await work()).toEqual(before);
  await context.close();
});

// KIN-422: with the text twice as large the row of modes takes a second line instead of the page's width.
for (const lang of ["en", "ru"]) {
  test(`every mode fits a phone 320 px wide with the text at 200 % (${lang})`, async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, viewport: { width: 320, height: 900 }, hasTouch: true, isMobile: true, locale: "en-US" });
    const page = await context.newPage();
    await signIn(page);
    await page.goto("/tasks?state=all&shell=ide");
    await page.getByRole("link", { name: "Retry failed card captures with backoff" }).first().click();
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    const path = new URL(page.url()).pathname;
    await page.evaluate((l) => localStorage.setItem("kindevai.locale", l), lang);
    const hour = { used: 0, max: 30 };
    for (const [kind, kinds] of [["note", ["question", "note", "interrupt"]], ["plan", ["question", "plan"]]] as const) {
      await page.route(`**/api${path}/talk`, (r) => r.fulfill({ json: { kind, maxMessageChars: 4000, hour, modes: kinds.map((k) => ({ kind: k, maxMessageChars: 4000 })) } }));
      await page.goto(`${path}/talk`);
      const labels = page.locator(".task-feed-modes label");
      await expect(labels).toHaveCount(kinds.length);
      // As a phone's text size setting does it: the text alone.
      await page.evaluate(() => {
        const sizes = [...document.querySelectorAll<HTMLElement>(".task-feed *")].map((el) => [el, getComputedStyle(el)] as const)
          .map(([el, s]) => [el, parseFloat(s.fontSize), parseFloat(s.lineHeight)] as const);
        for (const [el, size, line] of sizes) {
          el.style.fontSize = `${size * 2}px`;
          if (line) el.style.lineHeight = `${line * 2}px`;
        }
      });
      if (kinds.length === 3) expect(new Set(await labels.evaluateAll((all) => all.map((el) => Math.round(el.getBoundingClientRect().y)))).size).toBeGreaterThan(1);
      for (const label of await labels.all()) {
        const box = (await label.boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(320);
        expect(await label.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      }
      expect(await page.locator(".task-feed-modes .segments").evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
      await page.unroute(`**/api${path}/talk`);
    }
    await context.close();
  });
}

for (const height of [900, 600]) {
  test(`beside a finished task its chat opens at its end with the field in view, the files under it (1440×${height})`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height });
    await signIn(page);
    await page.goto("/tasks?state=all&shell=ide");
    await page.getByRole("link", { name: TASK }).first().click();
    const panel = page.locator("#wb-right");
    const log = panel.getByRole("log");
    await expect(panel.getByRole("heading", { name: "Files" }).first()).toBeAttached();
    await expect(log.getByText(/The agent finished/).last()).toBeVisible();
    await expect.poll(() => log.evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight))).toBeLessThanOrEqual(2);
    await expect(panel.getByRole("button", { name: "Ask", exact: true })).toBeInViewport({ ratio: 1 });
    await expect(panel.getByRole("button", { name: "Jump to latest" })).toHaveCount(0);
    await page.goto("/tasks?shell=classic"); // leave the browser on the classic shell for the other flows
  });
}

test("ask the agent on the classic task page on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await signIn(page);
  await openTask(page, "classic");
  await askAndWatch(page, "Why are the cards saved this way?");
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
  const chat = page.getByRole("region", { name: "Task chat" });
  const composer = chat.locator("form.composer");
  const box = chat.getByRole("textbox", { name: "Message about the task" });
  const tabs = page.locator(".tab-bar");
  // The room the tab bar takes from the page.
  const bar = () => page.locator(".shell").evaluate((el) => getComputedStyle(el).paddingBottom);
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
  // Down to the edge: what is left is the gap of the focus ring, not the bar's 60 px.
  await expect.poll(below).toBeLessThanOrEqual(24);
  expect(before).toBeGreaterThanOrEqual(60);
  // Brought to the edge, as a browser scrolls to the field: a gap stays, the focus ring is whole.
  await composer.evaluate((el) => el.scrollIntoView({ block: "end" }));
  expect(await below()).toBeGreaterThanOrEqual(8);
  await chat.evaluate((el) => el.scrollIntoView({ block: "end" }));

  await box.pressSequentially("Two");
  await box.press("Enter");
  await box.pressSequentially("lines");
  await expect(box).toHaveValue("Two\nlines");
  await chat.getByRole("button", { name: "Ask", exact: true }).tap();
  await expect(box).toHaveValue("");
  await expect(box).toBeFocused(); // the tap on Send left the keyboard up

  await box.blur();
  await expect(tabs).toBeVisible();
  await expect.poll(bar).toBe("60px");
  await chat.evaluate((el) => el.scrollIntoView({ block: "end" }));
  await expect.poll(below).toBe(before);
  await context.close();
});

// KIN-577: a tap on a control outside the composer takes the field's focus at its mousedown. The tab bar and its room
// come back only after the click is delivered, so the control is still under the finger. The waiting merge is stubbed.
for (const motion of ["no-preference", "reduce"] as const) {
  test(`with the field focused, one tap on the review card above the chat acts (reduced motion: ${motion})`, async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, locale: "en-US", reducedMotion: motion });
    const page = await context.newPage();
    const review = {
      approvalId: "ap1", fingerprint: "fp", planRevision: 1, planHash: "h".repeat(64), risk: "L2", canDecide: true, ci: "passed",
      pulls: [], reviewer: { verdict: "approve", summary: "ok", findings: 0 }, reworkRound: 0, reworkLimit: 3,
    };
    const messages = Array.from({ length: 6 }, (_, i) => ({ id: `m${i}`, role: i % 2 ? "assistant" : "user", text: `Line ${i}`, author: "x", createdAt: "2026-12-01T08:00:00Z" }));
    await page.route(/\/api\/tasks\/[^/]+\/chat(\?.*)?$/, (route) => route.fulfill({ json: { review, messages, active: null, wait: null, canAsk: true, maxMessageChars: 4000 } }));
    // A merge waits only for a task that is being verified; the demo's task is finished.
    await page.route(/\/api\/tasks\/[^/?]+$/, async (route) => {
      const response = await route.fetch();
      const d = (await response.json()) as { task: object };
      await route.fulfill({ response, json: { ...d, task: { ...d.task, state: "VERIFYING" } } });
    });
    let merges = 0;
    await page.route(/\/api\/approvals\/ap1\/approve$/, (route) => {
      merges++;
      return route.fulfill({ json: {} });
    });
    await signIn(page);
    await openTask(page, "classic");
    const chat = page.getByRole("region", { name: "Task chat" });
    const box = chat.getByRole("textbox", { name: "Message about the task" });
    for (const [name, acted] of [
      ["Rework", () => expect(page.getByRole("textbox", { name: "What should change?" })).toBeVisible()],
      ["Merge into dev", () => expect.poll(() => merges).toBe(1)],
    ] as const) {
      await box.tap();
      await expect(page.locator(".tab-bar")).toBeHidden();
      const button = page.getByRole("button", { name });
      await button.evaluate((el) => el.scrollIntoView({ block: "center" }));
      await button.tap();
      await acted();
    }
    // Rework gave the focus to its own field; without a field the bar is back.
    await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
    await expect(page.locator(".tab-bar")).toBeVisible();
    await context.close();
  });
}
