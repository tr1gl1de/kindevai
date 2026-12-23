import { expect } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-632: a chat whose box gets lower (a phone's tab bar or keyboard comes back) keeps the reader who was at its end at
// the end, and leaves the one who scrolled up where they are. Whether it did was a race, so the walk runs 20 times.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const RUNS = 20;

for (let run = 1; run <= RUNS; run++) {
  test(`a sent message stays in view when the chat's box gets lower (${run}/${RUNS})`, async ({ page }, info) => {
    test.skip(info.project.name !== "mobile-dark-ru", "one phone");
    const s = screens.find((x) => x.name === "talk-offline")!;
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
}
