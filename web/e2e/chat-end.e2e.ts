import { expect, type Locator, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-632: a chat whose box gets lower (a phone's tab bar or keyboard comes back) keeps the reader who was at its end at
// the end, and leaves the one who scrolled up where they are. Whether it did was a race: when changing the list, run it
// with `--repeat-each=20`.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

/** The reader scrolls the list: a real wheel, or, where a browser has none (WebKit as a phone), what a finger leaves. */
async function scrollBy(page: Page, log: Locator, px: number) {
  await log.hover();
  if (page.context().browser()?.browserType().name() !== "webkit") return page.mouse.wheel(0, px);
  await log.evaluate((el, by) => {
    el.dispatchEvent(new Event("touchmove", { bubbles: true }));
    el.scrollBy(0, by);
  }, px);
}

/** The task's chat and the project's share the list. */
const chats = ["talk-offline", "orchestrator-chat-offline"];

for (const name of chats) test(`a sent message stays in view when the chat's box gets lower: ${name}`, async ({ page }, info) => {
  test.skip(info.project.name !== "mobile-dark-ru", "one phone");
  const s = screens.find((x) => x.name === name)!;
  await prepare(page, info.project.metadata as Variant, s);
  await page.goto(s.path(ids()));
  await settle(page);
  await page.route("**/api/**", (route) => route.abort("internetdisconnected"));
  await page.evaluate(() => window.dispatchEvent(new Event("offline")));
  const composer = page.locator(".composer").filter({ visible: true }).first();
  await composer.locator("textarea").fill("Сначала проверьте округление сумм в иенах, потом меняйте расчёт выплаты.");
  await composer.locator(".composer-send").click();
  await page.locator(".unsent").waitFor();
  const log = page.getByRole("log").filter({ visible: true }).first();
  const toGo = () => log.evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight));
  await composer.locator("textarea").blur(); // the tab bar comes back and takes its room from the chat
  await expect(page.locator(".tab-bar")).toBeVisible();
  await expect.poll(toGo, { message: "px to the end, the tab bar back" }).toBeLessThanOrEqual(1);
  await expect(page.locator(".unsent button").last()).toBeInViewport({ ratio: 1 });

  const size = page.viewportSize()!;
  await page.setViewportSize({ width: size.width, height: size.height - 200 });
  await expect.poll(toGo, { message: "px to the end, a lower window" }).toBeLessThanOrEqual(1);

  // Up the conversation: the next change of height moves nothing.
  await log.evaluate((el) => el.scrollTo(0, el.scrollTop - 200));
  await expect(page.locator(".message-list-jump")).toBeVisible();
  const place = await log.evaluate((el) => el.scrollTop);
  await page.setViewportSize(size);
  await page.setViewportSize({ width: size.width, height: size.height - 100 });
  await page.evaluate(() => new Promise((next) => requestAnimationFrame(() => requestAnimationFrame(next))));
  expect(Math.abs((await log.evaluate((el) => el.scrollTop)) - place), "the reader's line moved (px)").toBeLessThanOrEqual(1);
});

// KIN-633: the sizes change in every order, each told to the page or not before the next one; the reader's own scroll is
// the only thing that leaves the end. In the browser's own layout, clamping and order of events.
for (const name of chats) test(`only the reader leaves the end of a chat: ${name}`, async ({ page, errors }, info) => {
  test.skip(!["mobile-dark-ru", "mobile-light-en", "desktop-light-en"].includes(info.project.name), "two phones and a desktop");
  const s = screens.find((x) => x.name === name)!;
  await prepare(page, info.project.metadata as Variant, s);
  await page.goto(s.path(ids()));
  await settle(page);
  const log = page.getByRole("log").filter({ visible: true }).first();
  await expect.poll(() => log.evaluate((el) => el.scrollHeight - el.clientHeight), { message: "something to scroll" }).toBeGreaterThan(150);

  const lost = await log.evaluate(async (el) => {
    const loops: string[] = [];
    window.addEventListener("error", (e) => loops.push(e.message));
    const line = el.querySelector(".message-list-content")!.appendChild(document.createElement("div"));
    line.style.flex = "none";
    const frame = el.parentElement!;
    const natural = frame.getBoundingClientRect().height;
    let [box, tall] = [0, 200];
    const lay = () => {
      frame.style.flex = "none";
      frame.style.minBlockSize = "0";
      frame.style.maxBlockSize = "none";
      frame.style.height = `${natural - 60 + box}px`;
      line.style.height = `${tall}px`;
    };
    const next = () => new Promise(requestAnimationFrame);
    const toGo = () => el.scrollHeight - el.scrollTop - el.clientHeight;
    /** A loaded machine tells the observers late; a list that has lost its end never comes back, however long one waits. */
    const settled = async () => {
      await next();
      await next();
      for (let i = 0; i < 30 && toGo() > 1.5; i++) await next();
    };
    const told = [() => {}, () => void el.scrollHeight, next]; // one layout for all; one each; a frame each
    const steps: [string, () => void][] = [
      ["bar goes", () => (box += 60)], ["bar comes", () => (box -= 60)], ["field grows", () => (box -= 24)],
      ["answer grows", () => (tall += 40)], ["late image", () => (tall += 160)],
    ];
    const bad: string[] = [];
    lay();
    await settled();
    for (const [how, tell] of told.entries()) for (const a of steps) for (const b of steps) for (const c of steps) {
      const order = [a, b, c].map(([what]) => what);
      if (new Set(order).size < 3) continue;
      // A box that grew and is back at its height, laid out in between by a script and told to nobody, leaves no trace: the
      // list is higher and nothing has changed, which is just what a screen reader's scroll looks like. That one wins.
      if (how === 1 && order.includes("bar comes") && order.indexOf("bar goes") >= 0 && order.indexOf("bar goes") < order.indexOf("bar comes") && !order.includes("field grows")) continue;
      for (const [, change] of [a, b, c]) {
        change();
        lay();
        await tell();
      }
      await settled();
      if (toGo() > 1.5) bad.push(`${how}: ${order.join(", ")}: ${toGo()}`);
      el.scrollTop = el.scrollHeight; // each order on its own
      [box, tall] = [0, 200];
      lay();
      await settled();
    }
    return { bad: bad.slice(0, 5), loops };
  });
  expect(lost).toEqual({ bad: [], loops: [] });
  await expect(page.locator(".message-list-jump")).toHaveCount(0);

  // A few pixels up by the reader's hand: an answer that grows does not take the reader along.
  await scrollBy(page, log, -8);
  const toGo = () => log.evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight));
  await expect.poll(toGo).toBeGreaterThan(1);
  const top = () => log.evaluate((el) => el.scrollTop);
  const at = await top();
  await log.evaluate(async (el) => {
    const line = el.querySelector(".message-list-content")!.lastElementChild as HTMLElement;
    for (let px = 210; px <= 400; px += 10) {
      line.style.height = `${px}px`;
      await new Promise(requestAnimationFrame);
    }
  });
  expect(Math.abs((await top()) - at), "the reader's line moved (px)").toBeLessThanOrEqual(1);
  await expect(page.locator(".message-list-jump")).toBeVisible();

  // Scrolled back to the end: followed from then on.
  await scrollBy(page, log, 4000);
  await expect(page.locator(".message-list-jump")).toHaveCount(0);
  await log.evaluate((el) => ((el.querySelector(".message-list-content")!.lastElementChild as HTMLElement).style.height = "700px"));
  await expect.poll(toGo).toBeLessThanOrEqual(1);
  expect(errors).toEqual([]);
});
