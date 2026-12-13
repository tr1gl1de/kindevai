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
    await page.evaluate(() => window.scrollTo(0, 200)); // again while the swipe's momentum lasts
    await page.waitForTimeout(100);
    expect(await page.evaluate(() => window.scrollY)).toBe(200);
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

test("four columns and the edge of the next one fit in at 1440 px, and a wide screen shows them all", async ({ page }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  await open(page, info.project.metadata as Variant, "reduce");
  const whole = () =>
    page.locator(".board-grid").evaluate((grid) => {
      const right = grid.getBoundingClientRect().right;
      return [...grid.children].filter((c) => c.getBoundingClientRect().right <= right + 1).length;
    });
  expect(await whole()).toBe(4);
  expect((await page.locator(".board-column").nth(4).boundingBox())!.x).toBeLessThan(1400);
  await page.setViewportSize({ width: 1920, height: 1000 });
  expect(await whole()).toBe(6);
});
