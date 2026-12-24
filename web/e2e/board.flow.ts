import { expect, test, type Locator, type Page } from "@playwright/test";
import { DEMO_PASSWORD } from "./support/demo";
import { signIn } from "./support/flow";
import { confirmStepUps } from "./support/stepUp";

// KIN-245: the kanban board clicked through on a fresh `make demo` seed (playwright.demo.config.ts): open Acme
// Payments' board from its project page, drag a card with the mouse, move one with the keyboard, filter by priority
// (kept in the URL over a reload) and create a card inline. Every change is checked again after a reload, so it was
// saved, not only drawn.
test.describe.configure({ mode: "serial" });
test.use({ actionTimeout: 15_000 });

const column = (page: Page, name: string) => page.locator(".board-grid").getByRole("region", { name, exact: true });
const cardIn = (col: Locator, title: string) => col.locator("li.board-card").filter({ hasText: title });

test("the board moves cards by mouse and keyboard, filters in the URL and creates cards inline", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await signIn(page);

  // From the project page to its board.
  await page.goto("/projects");
  await page.getByRole("main").getByRole("link", { name: "Acme Payments" }).first().click(); // the side list names projects too
  await page.getByRole("link", { name: "Open board" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Acme Payments board" })).toBeVisible();
  await expect(column(page, "In progress").getByText("Over WIP limit.")).toBeVisible();
  await expect(cardIn(column(page, "To do"), "Charge saved cards for subscriptions").getByText(/^Blocked by /)).toBeVisible();

  // Mouse: drag "Export settlements as CSV" from Backlog to the end of To do.
  const dragged = cardIn(column(page, "Backlog"), "Export settlements as CSV");
  const from = (await dragged.locator(".board-card-key").boundingBox())!;
  const to = (await column(page, "To do").getByRole("button", { name: "Add card to To do" }).boundingBox())!;
  await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
  await page.mouse.down();
  await page.mouse.move(from.x + 40, from.y + 20, { steps: 5 });
  await page.mouse.move(to.x + to.width / 2, to.y - 24, { steps: 20 });
  await page.mouse.up();
  await expect(cardIn(column(page, "To do"), "Export settlements as CSV")).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: /moved to To do/ })).toBeVisible();

  // A drag by the title that ends where it began neither opens the card nor reloads the app.
  await page.evaluate(() => Object.assign(window, { sameDocument: true }));
  const title = (await cardIn(column(page, "To do"), "Add 3-D Secure 2 challenge flow").getByRole("link").boundingBox())!;
  const [tx, ty] = [title.x + 20, title.y + title.height / 2];
  await page.mouse.move(tx, ty);
  await page.mouse.down();
  await page.mouse.move(tx + 12, ty, { steps: 4 });
  await page.mouse.move(tx + 2, ty, { steps: 4 });
  await page.mouse.up();
  await page.waitForTimeout(300);
  await expect(page).toHaveURL(/\/board$/);
  expect(await page.evaluate(() => "sameDocument" in window)).toBe(true);

  // Keyboard: Space picks "Support instant SEPA payouts" up, → moves it to To do, Space drops it.
  const sepa = cardIn(column(page, "Backlog"), "Support instant SEPA payouts");
  await sepa.getByRole("button", { name: /^Move / }).focus();
  await page.keyboard.press("Space");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Space");
  await expect(cardIn(column(page, "To do"), "Support instant SEPA payouts")).toBeVisible();

  await page.reload();
  await expect(cardIn(column(page, "To do"), "Export settlements as CSV")).toBeVisible();
  await expect(cardIn(column(page, "To do"), "Support instant SEPA payouts")).toBeVisible();
  await expect(column(page, "Backlog").getByText("No cards here yet.")).toBeVisible();

  // Filters live in the URL and survive a reload. Beside the chat the line is short, so they are in a sheet (KIN-586).
  const filters = page.getByRole("button", { name: /^Filters/ });
  const sheet = page.getByRole("dialog");
  await filters.click();
  await sheet.getByLabel("Priority").selectOption("high");
  await sheet.getByRole("button", { name: "Show results" }).click();
  await expect(page).toHaveURL(/priority=high/);
  await expect(page.locator("li.board-card")).toHaveCount(2);
  await page.reload();
  await expect(page.locator("li.board-card")).toHaveCount(2);
  await page.getByRole("button", { name: "Filters: 1" }).click();
  await expect(sheet.getByLabel("Priority")).toHaveValue("high");
  await sheet.getByRole("button", { name: "Clear filters" }).click();
  await sheet.getByRole("button", { name: "Show results" }).click();
  await expect(page).not.toHaveURL(/priority=/);

  // Quick create in Backlog.
  await column(page, "Backlog").getByRole("button", { name: "Add card to Backlog" }).click();
  await page.getByLabel("Title").fill("Publish the payouts status page");
  await page.keyboard.press("Enter");
  await expect(cardIn(column(page, "Backlog"), "Publish the payouts status page")).toBeVisible();
  await page.reload();
  await expect(cardIn(column(page, "Backlog"), "Publish the payouts status page")).toBeVisible();
});
