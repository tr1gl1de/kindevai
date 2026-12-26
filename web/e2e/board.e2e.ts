import { expect, type CDPSession, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-278: moving a card in a real browser: what a finger does on a phone (scroll, or drag after a long press), what
// slides and for how long, and a refused move. Every move is answered by the suite, so the demo stays as seeded.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
const only = (name: string, where: string[]) => test.skip(!where.includes(name), "checked in other variants");
const board = screens.find((s) => s.name === "board")!;

/** Opens the demo board; every move is refused with a conflict once `answer` is called. */
async function open(page: Page, v: Variant, reducedMotion: "reduce" | "no-preference") {
  await prepare(page, v, board);
  const moves: { columnId: string }[] = [];
  let answer = () => {};
  const answered = new Promise<void>((r) => (answer = r));
  await page.route("**/api/issues/*/move", async (route) => {
    moves.push(route.request().postDataJSON() as { columnId: string });
    await answered;
    await route.fulfill({ status: 409, json: { error: "conflict", message: "conflict" } });
  });
  await page.emulateMedia({ reducedMotion });
  await page.goto(board.path(ids()));
  await settle(page);
  return { moves, answer };
}

const keys = (page: Page, column = 0) => page.locator(".board-column").nth(column).locator(".board-cards .board-card-key").allTextContents();
const touch = (cdp: CDPSession, type: "touchStart" | "touchMove" | "touchEnd", x = 0, y = 0) =>
  cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] });

test("a finger scrolls the board from a card, and drags the card only after a long press", async ({ page }, info) => {
  only(info.project.name, ["mobile-light-en", "miniapp-dark-en"]);
  const { moves, answer } = await open(page, info.project.metadata as Variant, "reduce");
  await page.getByRole("radio", { name: /To do/ }).check({ force: true });
  const before = await keys(page);
  expect(before.length).toBeGreaterThan(2);
  // KIN-685: a calm card is short, so the demo's column fits a tall phone; the swipe needs a page that can scroll.
  const size = page.viewportSize()!;
  await page.setViewportSize({ width: size.width, height: 560 });
  const cdp = await page.context().newCDPSession(page);
  const card = page.locator(".board-card").first();
  const top = async () => Math.round((await card.boundingBox())!.y);

  // A swipe that starts on the card's title.
  const at = (await card.locator(".board-card-title").boundingBox())!;
  const [x, y] = [at.x + 40, at.y + at.height / 2];
  const from = await top();
  await touch(cdp, "touchStart", x, y);
  for (let i = 1; i <= 12; i++) {
    await touch(cdp, "touchMove", x, y - i * 15);
    await page.waitForTimeout(16);
  }
  await touch(cdp, "touchEnd");
  await expect.poll(top, "the page scrolled").toBeLessThan(from - 60);
  expect(await page.locator(".board-card-overlay").count(), "nothing is dragged").toBe(0);
  expect(moves).toEqual([]);
  await expect(page).toHaveURL(/\/board$/);

  // A long press picks the card up, and the page stands still under it (far from the edges, where dragging scrolls it).
  await expect(async () => {
    await page.evaluate(() => window.scrollTo(0, 100)); // again while the swipe's momentum lasts
    await page.waitForTimeout(100);
    expect(await page.evaluate(() => window.scrollY)).toBe(100);
  }).toPass({ timeout: 10_000 });
  const py = y - (from - (await top()));
  await touch(cdp, "touchStart", x, py);
  await expect(page.locator(".board-card-overlay")).toBeVisible();
  const second = (await page.locator(".board-card").nth(1).boundingBox())!;
  const scrolled = await page.evaluate(() => window.scrollY);
  const steps = 10;
  for (let i = 1; i <= steps; i++) {
    await touch(cdp, "touchMove", x, py + ((second.height + 8) * i) / steps);
    await page.waitForTimeout(16);
  }
  expect(await page.evaluate(() => window.scrollY)).toBe(scrolled);
  await touch(cdp, "touchEnd");
  await expect.poll(() => keys(page)).toEqual([before[1], before[0], ...before.slice(2)]);
  expect(moves).toHaveLength(1);
  answer();
  // Refused: back where it was, and the card says so.
  await expect.poll(() => keys(page)).toEqual(before);
  await expect(page.locator(".board-card-refused")).toHaveText("Not moved: someone else changed the card first.");
});

test("the user's move slides the cards, a refused one slides back, and reduced motion moves nothing", async ({ page }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  const { answer } = await open(page, info.project.metadata as Variant, "no-preference");
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Animation.enable");
  await cdp.send("Animation.setPlaybackRate", { playbackRate: 0.001 });
  /** The cards that slide: what moves and for how long. */
  const sliding = () =>
    page.evaluate(() =>
      document.getAnimations().flatMap((a) => {
        const effect = a.effect as KeyframeEffect;
        const key = effect.target?.matches("li.board-card") && effect.target.querySelector(".board-card-key")?.textContent;
        return key && effect.getKeyframes().some((k) => "transform" in k) ? [{ key, ms: effect.getTiming().duration }] : [];
      }),
    );
  const card = (await keys(page))[0]!;
  const actions = () => page.getByRole("button", { name: `Actions for ${card}`, exact: true });
  await actions().click();
  await page.getByRole("menuitem", { name: "Move to To do" }).click();
  expect(await sliding()).toContainEqual({ key: card, ms: 180 });
  expect(await keys(page, 1)).toContain(card);
  await page.evaluate(() => document.getAnimations().forEach((a) => a.finish()));
  answer();
  await expect.poll(sliding).toContainEqual({ key: card, ms: 180 });
  expect((await keys(page))[0]).toBe(card);

  await page.evaluate(() => document.getAnimations().forEach((a) => a.finish()));
  await page.emulateMedia({ reducedMotion: "reduce" });
  await actions().click();
  await page.getByRole("menuitem", { name: "Move to bottom" }).click();
  expect(await sliding()).toEqual([]);
});

// KIN-278, KIN-391: the edge of the next column shows that there are more. The workbench frame's rail and side panels take
// their share of 1440 px, so the count follows from the board's own width: columns give way from 240 px to 180 px so that
// three whole ones fit beside the open panels (KIN-586); with both folded (Alt+0) a wide screen shows every column.
test("the whole columns that fit show with the edge of the next one, and a wide screen shows them all", async ({ page }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  await open(page, info.project.metadata as Variant, "reduce");
  const measure = () =>
    page.locator(".board-grid").evaluate((grid) => {
      const box = grid.getBoundingClientRect();
      const cols = [...grid.children].map((c) => c.getBoundingClientRect());
      return { whole: cols.filter((c) => c.right <= box.right + 1).length, total: cols.length, edge: cols.find((c) => c.right > box.right + 1)?.left ?? null, right: box.right, width: box.width, narrowest: Math.min(...cols.map((c) => c.width)) };
    });
  const narrow = await measure();
  expect(narrow.width, "the board is at least three narrow columns and their gaps wide").toBeGreaterThanOrEqual(3 * 180 + 2 * 16);
  expect(narrow.narrowest, "a column keeps its 180 px").toBeGreaterThanOrEqual(180);
  expect(narrow.whole, "three whole columns beside the open side panels").toBeGreaterThanOrEqual(3);
  expect(narrow.whole, "the board scrolls sideways: not every column fits at 1440 px").toBeLessThan(narrow.total);
  expect(narrow.edge, "the edge of the next column shows").toBeLessThan(narrow.right - 8);
  await page.keyboard.press("Alt+0"); // both side panels folded (Workbench useShellKeys)
  await expect(page.locator("#wb-toggle-right"), "Alt+0 folds the right panel").toHaveAttribute("aria-expanded", "false");
  await expect(page.locator("#wb-toggle-left"), "Alt+0 folds the left panel").toHaveAttribute("aria-expanded", "false");
  await page.setViewportSize({ width: 1920, height: 1000 });
  await expect.poll(async () => (await measure()).whole).toBe(narrow.total);
});

// KIN-586: nothing on a card appears only under a pointer: a finger sees every action at rest and can tap it.
test("every action of a card is there for a finger, without a hover", async ({ page }, info) => {
  only(info.project.name, ["mobile-light-en", "miniapp-dark-en"]);
  const { moves, answer } = await open(page, info.project.metadata as Variant, "reduce");
  await page.getByRole("radio", { name: /To do/ }).check({ force: true });
  const card = page.locator(".board-card").first();
  const key = (await card.locator(".board-card-key").textContent())!;
  const handle = card.getByRole("button", { name: `Move ${key}`, exact: true });
  const menu = card.getByRole("button", { name: `Actions for ${key}`, exact: true });
  const add = page.getByRole("button", { name: "Add card to To do" });
  for (const action of [handle, menu, card.locator(".board-card-open"), add]) {
    await expect(action).toBeVisible();
    // Seen, not merely in the page: no ancestor fades it out until a pointer comes.
    expect(await action.evaluate((el) => {
      for (let e: Element | null = el; e; e = e.parentElement) if (getComputedStyle(e).opacity !== "1") return false;
      return true;
    })).toBe(true);
    const box = (await action.boundingBox())!;
    expect(Math.min(box.width, box.height), "a 44 px target").toBeGreaterThanOrEqual(44);
  }

  await menu.tap();
  await page.getByRole("menuitem", { name: "Move to In progress" }).tap();
  await expect.poll(() => moves.length).toBe(1);
  answer();
  await expect(page.locator(".board-card-refused")).toBeVisible();

  await add.tap();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();

  await card.locator(".board-card-open").tap();
  await expect(page).toHaveURL(new RegExp(`/issues/${key}$`));
});

// KIN-586: no field of the filters is cut in the pane beside the chat: they move into a sheet, which says how many are
// set and clears them.
test("the filters of a narrow pane sit in a sheet that counts and clears them", async ({ page }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  await open(page, info.project.metadata as Variant, "reduce");
  const filters = page.getByRole("form", { name: "Filter cards" });
  await expect(filters.getByRole("combobox")).toHaveCount(0);
  await filters.getByRole("button", { name: "Filters", exact: true }).click();
  await page.getByRole("dialog").getByLabel("Priority").selectOption("high");
  await page.getByRole("dialog").getByRole("button", { name: "Show results" }).click();
  await filters.getByRole("button", { name: "Filters: 1" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Clear filters" }).click();
  await expect(page).not.toHaveURL(/priority=/);
});
