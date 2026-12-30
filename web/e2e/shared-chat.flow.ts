import { expect, test, type Locator, type Page } from "@playwright/test";
import { signIn } from "./support/flow";

// KIN-430, KIN-435: the plan discussion and the task's one chat are the same shared chat, in a real browser on
// a fresh `make demo` seed (playwright.demo.config.ts). The seeded task waits for approval with a short plan discussion
// (a question with a file, the AI's answer). Nothing is sent here, so the seed stays as the other flows expect it.
test.use({ actionTimeout: 15_000 });

const TASK = "Encrypt card fingerprints at rest";
const QUESTION = /Our KMS policy is attached/;

async function openTask(page: Page, shell: "ide" | "classic") {
  await page.goto(`/tasks?state=all&shell=${shell}`);
  await page.getByRole("link", { name: TASK }).first().click();
  await expect(page.getByRole("heading", { level: 1, name: TASK })).toBeVisible();
}

/** The list and the composer share one column: the list ends above the composer, which is whole on the screen. */
async function oneColumn(page: Page, chat: Locator, log: Locator) {
  const composer = chat.locator("form.composer");
  await composer.scrollIntoViewIfNeeded();
  const box = (await composer.boundingBox())!;
  const view = page.viewportSize()!;
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.y + box.height).toBeLessThanOrEqual(view.height);
  const list = (await log.boundingBox())!;
  expect(list.y + list.height).toBeLessThanOrEqual(box.y + 1);
  // The column is never taller than the view: a long thread scrolls inside the list.
  const column = (await chat.locator(".chat-column").or(chat.and(page.locator(".chat-column"))).first().boundingBox())!;
  expect(column.height).toBeLessThanOrEqual(view.height);
}

/** The shared chat's behaviour on the seeded thread: Copy, Edit puts the question back, Shift+Enter, Enter on nothing. */
interface Names { log: string; box: string; answer: RegExp; empty: string }
const PLAN: Names = { log: "Messages", box: "Message to the agent", answer: /^Agent/, empty: "Write a message or attach a file first." };
const FEED: Names = { log: "Everything said and done about the task", box: "Message about the task", answer: /^Agent/, empty: "Write the message." };

async function behaves(page: Page, chat: Locator, names = PLAN) {
  const log = chat.getByRole("log", { name: names.log });
  const question = log.getByRole("article", { name: "You" });
  await expect(question).toContainText(QUESTION);
  await expect(question.getByRole("link", { name: "kms-key-policy.md" })).toBeVisible(); // the file under the words
  const answer = log.getByRole("article", { name: names.answer });
  await expect(answer).toContainText("blind index");
  await expect(answer.getByRole("button", { name: "Copy message" })).toBeVisible();
  await oneColumn(page, chat, log);

  const box = chat.getByRole("textbox", { name: names.box });
  const before = await log.getByRole("article").count();
  await question.getByRole("button", { name: "Edit and resend" }).click();
  await expect(box).toBeFocused();
  await expect(box).toHaveValue(QUESTION);
  await box.press("End");
  await box.press("Shift+Enter");
  await expect(box).toHaveValue(/\n$/);
  await box.fill("");
  await box.press("Enter");
  await expect(chat.getByRole("alert")).toHaveText(names.empty);
  await expect(box).toBeFocused();
  await expect(log.getByRole("article")).toHaveCount(before); // nothing was sent
}

/** KIN-684: on the task page the plan is answered on demand: its field opens with the button. */
async function planReply(page: Page): Promise<Locator> {
  const region = page.getByRole("region", { name: "Plan discussion" });
  await expect(region.locator("form.composer")).toHaveCount(0);
  await region.getByRole("button", { name: "Reply to the plan" }).click();
  await expect(region.getByRole("textbox", { name: PLAN.box })).toBeFocused();
  return region;
}

test("the plan discussion on the task page is the shared chat", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await signIn(page);
  await openTask(page, "classic");
  await page.getByRole("tab", { name: "Plan" }).click();
  await behaves(page, await planReply(page));
});

test("the workbench talk holds the same chat while the plan may change", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await signIn(page);
  await openTask(page, "ide");
  const talk = page.getByRole("region", { name: "Task chat" });
  await behaves(page, talk, FEED);
  // The hybrid shell shows no code diffs. Tool calls are IDE-style folds (KIN-497): shut by default, and the only place
  // where pre/code may stand.
  await expect(talk.locator("pre:not(.activity-fold *), code:not(.activity-fold *)")).toHaveCount(0);
  await expect(talk.locator(".activity-fold-head[aria-expanded='true']")).toHaveCount(0);
  await expect(talk.locator(".diff")).toHaveCount(0);
  expect(await talk.evaluate((el) => /^(@@ |\+\+\+ )/m.test(el.textContent ?? ""))).toBe(false);
  await page.goto("/tasks?shell=classic"); // leave the browser on the classic shell for the other flows
});

test("on a phone the talk is a screen of its own, the chat without sideways scrolling", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await signIn(page);
  await openTask(page, "ide");
  await page.goto(`${new URL(page.url()).pathname}/talk`);
  const talk = page.getByRole("region", { name: "Task chat" });
  await behaves(page, talk, FEED);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.goto("/tasks?shell=classic");
});

test("while the agent works the workbench talk is the same chat, with the field to write to it", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await signIn(page);
  await page.goto("/tasks?state=all&shell=ide");
  await page.getByRole("link", { name: "Retry failed card captures with backoff" }).first().click();
  const talk = page.getByRole("region", { name: "Task chat" });
  const box = talk.getByRole("textbox", { name: FEED.box });
  await expect(box).toBeVisible();
  await expect(talk.getByRole("log", { name: FEED.log }).getByRole("article", { name: "Agent" }).last()).toContainText(/The agent works on/);
  await box.press("Enter");
  await expect(talk.getByRole("alert")).toHaveText("Write the message.");
  await expect(box).toBeFocused();
  await page.goto("/tasks?shell=classic");
});

/**
 * A long thread without touching the seed: the discussion's answer gets 30 more exchanges in this browser only, and an
 * uploaded file is answered here as a draft (nothing is stored on the server).
 */
async function longThread(page: Page) {
  await page.route(/\/api\/tasks\/[^/]+\/discussion(\?.*)?$/, async (route) => {
    const res = await route.fetch();
    const th = (await res.json()) as { messages: Record<string, unknown>[] };
    const at = "2026-12-15T12:00:00Z";
    for (let i = 0; i < 30; i++) {
      th.messages.push({ id: `long-${i}`, role: i % 2 ? "assistant" : "user", author: i % 2 ? "planner/claude" : "someone-else",
        planRevision: 1, text: `Line ${i}: ${"a longer sentence about the plan ".repeat(4)}`, status: "ANSWERED", createdAt: at, updatedAt: at });
    }
    await route.fulfill({ response: res, json: th });
  });
  await page.route(/\/api\/tasks\/[^/]+\/discussion\/attachments(\/.*)?$/, (route) =>
    route.request().method() === "POST"
      ? route.fulfill({ status: 201, json: { id: "draft-e2e", name: "notes.md", size: 120, kind: "text", contentType: "text/markdown", createdAt: "2026-12-15T12:00:00Z" } })
      : route.fulfill({ status: 204 }));
}

/** The composer is whole in the view and nothing (the tab bar, the status line) lies over its bottom. */
async function composerInView(page: Page, composer: Locator) {
  await composer.scrollIntoViewIfNeeded();
  const box = (await composer.boundingBox())!;
  const view = page.viewportSize()!;
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.y + box.height).toBeLessThanOrEqual(view.height);
  const covered = await composer.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return [[r.left + 8, r.bottom - 4], [r.left + r.width / 2, r.bottom - 4], [r.right - 8, r.bottom - 4]]
      .filter(([x, y]) => !el.contains(document.elementFromPoint(x!, y!))).length;
  });
  expect(covered).toBe(0);
}

/** A long thread, a file being sent and an alert: the list keeps a usable height and scrolls, the composer stays whole. */
async function bounded(page: Page, chat: Locator, names = PLAN) {
  const log = chat.getByRole("log", { name: names.log });
  await expect(log.getByText(/^Line 29:/)).toBeAttached();
  await chat.getByLabel("Attach files").setInputFiles({ name: "notes.md", mimeType: "text/markdown", buffer: Buffer.from("# Notes\n") });
  await expect(chat.getByRole("list", { name: "Files to send" }).getByText("notes.md")).toBeVisible();
  const box = chat.getByRole("textbox", { name: names.box });
  await box.fill("x".repeat(4001));
  await box.press("Enter");
  await expect(chat.getByRole("alert")).toContainText("longer than 4000 characters");
  const list = (await log.boundingBox())!;
  expect(list.height).toBeGreaterThanOrEqual(120);
  expect(await log.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true); // the thread scrolls inside the list
  const composer = chat.locator("form.composer");
  await composerInView(page, composer);
  // The phone's keyboard lifts the composer by its height (ui/Composer's --keyboard-inset): nothing clips it, the page
  // makes the room and the composer stays whole above the keyboard.
  await composer.evaluate((el) => el.style.setProperty("--keyboard-inset", "240px"));
  await composerInView(page, composer);
  // The keyboard's room lies under the composer, inside the page.
  expect(await composer.evaluate((el) => el.getBoundingClientRect().bottom + window.scrollY + 240 <= document.documentElement.scrollHeight)).toBe(true);
  await composer.evaluate((el) => el.style.setProperty("--keyboard-inset", "0px"));
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await chat.getByRole("button", { name: "Remove notes.md" }).click();
}

for (const height of [844, 500]) {
  test(`at 390×${height} a long plan discussion keeps its list usable and its composer whole (task page and talk)`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height });
    await signIn(page);
    await longThread(page);
    await openTask(page, "classic");
    await page.getByRole("tab", { name: "Plan" }).click();
    await bounded(page, await planReply(page));

    await openTask(page, "ide");
    await page.goto(`${new URL(page.url()).pathname}/talk`);
    await bounded(page, page.getByRole("region", { name: "Task chat" }), FEED);
    await page.goto("/tasks?shell=classic");
  });
}

/**
 * KIN-492: on a phone's approval page the discussion opens at its end with the newest answer's bottom in view (as an IDE
 * panel does), whatever the answer's length; the message with the file is a scroll away, and its row is whole: 44 px,
 * not covered by anything (Jump to latest included), Delete a 44 px target, no sideways scroll.
 */
test("on a phone the discussion opens at its end and the file row is whole when scrolled to", async ({ browser, baseURL }) => {
  // A touch screen: the compact density of a mouse (32 px controls) does not apply to it.
  const phone = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, locale: "en-US" });
  const page = await phone.newPage();
  let paragraphs = 1;
  await page.route(/\/api\/tasks\/[^/]+\/discussion(\?.*)?$/, async (route) => {
    const res = await route.fetch();
    const th = (await res.json()) as { messages: { role: string; text: string }[] };
    for (const m of th.messages) if (m.role === "assistant") m.text = Array.from({ length: paragraphs }, (_, i) => `Paragraph ${i + 1} of the answer.`).join("\n\n");
    await route.fulfill({ response: res, json: th });
  });
  await signIn(page);
  await page.goto("/approvals");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(page.locator("a[href*='/approvals/']").first()).toBeVisible(); // the list comes after the heading
  const hrefs = [...new Set(await page.locator("a[href*='/approvals/']").evaluateAll((a) => a.map((x) => x.getAttribute("href")!)))];
  let href = "";
  for (const h of hrefs) {
    await page.goto(h);
    const file = page.getByRole("region", { name: "Plan discussion" }).getByRole("link", { name: "kms-key-policy.md" });
    await file.waitFor({ timeout: 4_000 }).catch(() => undefined); // not every approval has this discussion
    if (await file.count()) {
      href = h;
      break;
    }
  }
  expect(href, "an approval with the seeded discussion").not.toBe("");

  for (paragraphs of [1, 4, 10]) {
    await page.goto(href);
    const log = page.getByRole("region", { name: "Plan discussion" }).getByRole("log", { name: "Messages" });
    const mine = log.getByRole("article", { name: "You" });
    await expect(mine).toBeVisible();
    await expect(log.getByRole("article")).toHaveCount(2);
    // Opens at the end: the newest answer's bottom is in view.
    await expect.poll(() => log.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight)).toBeLessThan(2);
    const list = (await log.boundingBox())!;
    const answer = (await log.getByRole("article", { name: /^Agent/ }).boundingBox())!;
    expect(answer.y + answer.height).toBeLessThanOrEqual(list.y + list.height + 1);
    expect(answer.y + answer.height).toBeGreaterThan(list.y);

    // The message with the file, scrolled to: its row is whole.
    const file = mine.getByRole("link", { name: "kms-key-policy.md" });
    await file.scrollIntoViewIfNeeded();
    const words = (await mine.locator(".message-bubble").boundingBox())!;
    const row = (await file.boundingBox())!;
    expect(row.y).toBeGreaterThanOrEqual(words.y + words.height - 1); // below the words, not under them
    expect(row.height).toBeGreaterThanOrEqual(44);
    const covered = await file.evaluate((a) => {
      const r = a.getBoundingClientRect();
      return [0.1, 0.5, 0.9].some((f) => !a.contains(document.elementFromPoint(r.left + r.width * f, r.top + r.height / 2)));
    });
    expect(covered).toBe(false);
    for (const del of await mine.getByRole("button", { name: "Delete" }).all()) expect((await del.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  }
  await phone.close();
});
