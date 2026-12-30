import { expect, test, type Page } from "@playwright/test";
import { DEMO_LOGIN, DEMO_PASSWORD } from "./support/demo";
import { confirmStepUps } from "./support/stepUp";

// KIN-247: the Blockers & queue pages clicked through on a fresh `make demo` seed (playwright.demo.config.ts): from the
// Overview to what waits for the Owner, to the pull request's CI, the filters kept in the URL over a reload, the
// chain of blocked cards, then the agent queue in start order and per runner. It changes nothing in the demo.
test.use({ actionTimeout: 15_000 });

const entry = (page: Page, title: string) => page.getByRole("article", { name: title });

test("blockers say who acts and where, and the queue says what starts next", async ({ page }) => {
  await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: the panel asks for a step-up before guarded actions
  await page.goto("/");
  await page.getByRole("button", { name: "Use login and password" }).click();
  await page.getByLabel("Login").fill(DEMO_LOGIN);
  await page.getByLabel("Password").fill(DEMO_PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();

  // The Overview's one link opens "Waiting for you" (KIN-680); its blockers filter, then what is mine.
  await page.getByRole("link", { name: /^Show all \d+$/ }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Waiting for you" })).toBeVisible();
  await page.getByRole("navigation", { name: "Show what waits" }).getByRole("link", { name: /^Blockers/ }).click();
  await page.getByRole("radio", { name: /^For me/ }).click();
  await expect(page).toHaveURL(/mine=1/);
  await expect(page.getByRole("main").getByRole("heading", { level: 2, name: /^Waiting for you/ })).toBeVisible();
  await expect(page.getByRole("heading", { level: 2, name: /^Waiting for others/ })).toHaveCount(0);

  // A refused merge leads to the pull request on the task page, not to its top.
  const merge = entry(page, "Settle payouts in the merchant's currency");
  await expect(merge).toContainText("GitHub refused the merge");
  await merge.getByRole("link", { name: /^Open the task's pull request/ }).click();
  await expect(page).toHaveURL(/\/tasks\/[^/]+#ci$/);
  await expect(page.getByRole("heading", { name: "Pull requests" })).toBeFocused();
  await expect(page.getByRole("heading", { name: "Pull requests" })).toBeInViewport();

  // Cards that wait for other cards: the chain and its root; the filter survives a reload.
  await page.goBack();
  await page.getByRole("radio", { name: /^All/ }).click();
  await page.getByLabel("What holds it").selectOption({ label: "Waits for another card (2)" });
  await expect(page).toHaveURL(/\/blockers\?kind=dependency$/); // both changes, also when the second comes at once (KIN-300)
  await page.reload();
  await expect(page.getByRole("article")).toHaveCount(2);
  const chained = entry(page, "Charge saved cards for subscriptions");
  await expect(chained).toContainText("Start with");
  await expect(chained).toContainText("Upgrade the payment SDK to v12");
  await page.getByRole("button", { name: "Clear filters" }).click();
  await expect(page).not.toHaveURL(/kind=/);

  // The queue: running work, then the start order with the reason and an estimate.
  await page.getByRole("link", { name: "Agent queue" }).click();
  const running = page.getByRole("region", { name: /^Running now/ });
  await expect(running.getByRole("article", { name: "Retry failed card captures with backoff" })).toContainText(/Working for \d+ min/);
  const secure = page.getByRole("region", { name: /^Up next/ }).getByRole("article", { name: "Add 3-D Secure 2 challenge flow" });
  await expect(secure).toContainText("High");
  await expect(secure).toContainText("All suitable machines are busy");
  await expect(secure).toContainText(/Estimate: starts in about/);
  await expect(page.getByRole("region", { name: /^Waiting/ }).getByRole("article", { name: "Encrypt card fingerprints at rest" })).toBeVisible();

  await page.getByRole("radio", { name: "Machine" }).click();
  await expect(page.getByRole("region", { name: "win-ws-07" })).toContainText("The machine that holds this work is offline");
});
